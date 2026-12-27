// Package database persists discovery and task state in SQLite.
package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"

	"mediaflow/internal/parser"
	_ "modernc.org/sqlite"
)

type Status string

const (
	Detected     Status = "DETECTED"
	Scraping     Status = "SCRAPING"
	Transferring Status = "TRANSFERRING"
	Verifying    Status = "VERIFYING"
	Completed    Status = "COMPLETED"
	ManualReview Status = "MANUAL_REVIEW"
	Failed       Status = "FAILED"
)

type Source struct {
	Path     string
	Size     int64
	Category string
}

type Store struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS media_records (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 fingerprint TEXT UNIQUE NOT NULL,
 source_path TEXT NOT NULL,
 source_category TEXT NOT NULL DEFAULT '',
 target_path TEXT,
 media_type TEXT CHECK(media_type IN ('movie','tv')),
 tmdb_id INTEGER,
 metadata_provider TEXT NOT NULL DEFAULT 'tmdb',
 metadata_id INTEGER,
 title TEXT,
 season INTEGER,
 episode INTEGER,
 file_size INTEGER NOT NULL CHECK(file_size>=0),
 status TEXT NOT NULL CHECK(status IN ('DETECTED','SCRAPING','TRANSFERRING','VERIFYING','COMPLETED','MANUAL_REVIEW','FAILED')),
 error_msg TEXT,
 created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
 updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS media_queue ON media_records(status,id);
CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT);
`

func Open(ctx context.Context, path string) (*Store, error) {
	native, err := parser.AppFile(path)
	if err != nil {
		return nil, err
	}
	// Escape the '?' in the Windows extended-length prefix before DSN parsing.
	db, err := sql.Open("sqlite", "file:"+url.PathEscape(native)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, schema); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	s := &Store{db: db}
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		var exists bool
		if e := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('media_records') WHERE name='metadata_provider')`).Scan(&exists); e != nil {
			return e
		}
		if !exists {
			if _, e := tx.ExecContext(ctx, `ALTER TABLE media_records ADD COLUMN metadata_provider TEXT NOT NULL DEFAULT 'tmdb';
ALTER TABLE media_records ADD COLUMN metadata_id INTEGER;
UPDATE media_records SET metadata_id=tmdb_id WHERE tmdb_id IS NOT NULL`); e != nil {
				return e
			}
		}
		if e := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('media_records') WHERE name='source_category')`).Scan(&exists); e != nil {
			return e
		}
		if exists {
			return nil
		}
		_, e := tx.ExecContext(ctx, `ALTER TABLE media_records ADD COLUMN source_category TEXT NOT NULL DEFAULT ''`)
		return e
	})
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	if _, err = db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS media_season ON media_records(metadata_provider,COALESCE(metadata_id,tmdb_id),season)
 WHERE status='COMPLETED' AND media_type='tv'`); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) transaction(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

func (s *Store) SaveSettings(ctx context.Context, values map[string]string) error {
	return s.transaction(ctx, func(tx *sql.Tx) error {
		for key, value := range values {
			if key == "" {
				return errors.New("empty setting key")
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, value); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", key).Scan(&v)
	return v, err
}

// Discover commits the entire batch or none. Duplicate notifications must never
// rewind running, completed, or pending manual tasks.
func (s *Store) Discover(ctx context.Context, files []Source) (int64, error) {
	return s.discover(ctx, files, false)
}

func (s *Store) DiscoverScan(ctx context.Context, files []Source) (int64, error) {
	return s.discover(ctx, files, true)
}

func (f Source) fingerprint() string {
	return f.Path + "_" + strconv.FormatInt(f.Size, 10)
}

func (s *Store) ScanReason(ctx context.Context, file Source) (string, error) {
	var reason string
	err := s.db.QueryRowContext(ctx, `SELECT CASE
		WHEN EXISTS(SELECT 1 FROM media_records WHERE fingerprint=?1) THEN '已有任务或入库记录'
		WHEN EXISTS(SELECT 1 FROM settings WHERE key='dismissed:'||?1) THEN '已删除的待确认任务'
		WHEN EXISTS(SELECT 1 FROM settings WHERE key='undone:'||?1) THEN '已回滚'
		ELSE '' END`, file.fingerprint()).Scan(&reason)
	return reason, err
}

func (s *Store) discover(ctx context.Context, files []Source, scan bool) (int64, error) {
	if len(files) == 0 {
		return 0, nil
	}
	var count int64
	err := s.transaction(ctx, func(tx *sql.Tx) (err error) {
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO media_records(fingerprint,source_path,file_size,status,source_category)
			SELECT ?,?,?,?,? WHERE NOT EXISTS (SELECT 1 FROM settings WHERE key=? OR (? AND key=?))
			ON CONFLICT(fingerprint) DO NOTHING`)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, stmt.Close()) }()
		for _, file := range files {
			path, err := parser.Absolute(file.Path)
			if err != nil {
				return err
			}
			if file.Size < 0 {
				return errors.New("negative file size")
			}
			file.Path = path
			fp := file.fingerprint()
			result, err := stmt.ExecContext(ctx, fp, path, file.Size, Detected, file.Category, "dismissed:"+fp, scan, "undone:"+fp)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			count += n
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}

// Dismiss removes only unprocessed review records. Keep an exclusion for the
// exact source so neither a rescan nor a repeated notification recreates it.
func (s *Store) Dismiss(ctx context.Context, ids []int64) error {
	if len(ids) == 0 || len(ids) > 500 {
		return errors.New("每次可删除 1 至 500 个待确认任务")
	}
	return s.transaction(ctx, func(tx *sql.Tx) error {
		for _, id := range ids {
			if id <= 0 {
				return errors.New("无效的任务编号")
			}
			var fp string
			err := tx.QueryRowContext(ctx, `DELETE FROM media_records WHERE id=? AND target_path IS NULL
				AND (status='MANUAL_REVIEW' OR (status='FAILED' AND title IS NULL)) RETURNING fingerprint`, id).Scan(&fp)
			if errors.Is(err, sql.ErrNoRows) {
				return errors.New("任务已变更、重复或不在待确认列表，请刷新后重试")
			}
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO settings(key,value) VALUES(?, '1')", "dismissed:"+fp); err != nil {
				return err
			}
		}
		return nil
	})
}

var next = map[Status][]Status{
	Detected:     {Scraping, Failed},
	Scraping:     {Transferring, ManualReview, Failed},
	Transferring: {Verifying, Failed},
	Verifying:    {Completed, Failed},
	ManualReview: {Scraping},
	Failed:       {Detected},
}

// Transition uses a compare-and-set update so stale workers cannot advance a task.
func (s *Store) Transition(ctx context.Context, id int64, from, to Status, message string) error {
	if id <= 0 || !slices.Contains(next[from], to) {
		return fmt.Errorf("invalid transition %d: %s -> %s", id, from, to)
	}
	if to != Failed && to != ManualReview {
		message = ""
	}
	result, err := s.db.ExecContext(ctx, "UPDATE media_records SET status=?,error_msg=NULLIF(?,''),updated_at=CURRENT_TIMESTAMP WHERE id=? AND status=?", to, message, id, from)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	return nil
}
