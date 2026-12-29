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

type Store struct {
	db           *sql.DB
	legacySeries map[string][]string // immutable after Open, values rechecked in the transaction
}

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
CREATE INDEX IF NOT EXISTS media_size ON media_records(file_size);
CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT);
`

func Open(ctx context.Context, path string) (*Store, error) {
	if collationErr != nil {
		return nil, fmt.Errorf("register media sorting: %w", collationErr)
	}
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
	if _, err = db.ExecContext(ctx, schema+eventSchema); err != nil {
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
	if err = s.transaction(ctx, func(tx *sql.Tx) error { return initStorage(ctx, tx) }); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	if err = s.indexLegacySeries(ctx); err != nil {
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
			if err := upsert(ctx, tx, key, value); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM "+tableFor(key)+" WHERE key=?", key).Scan(&v)
	return v, err
}

// Discover commits the entire batch or none. Duplicate notifications must never
// rewind running, completed, or pending manual tasks.
func (s *Store) Discover(ctx context.Context, files []Source) (int64, error) {
	return s.discover(ctx, files, false, false, nil)
}

func (s *Store) DiscoverScan(ctx context.Context, files []Source) (int64, error) {
	return s.discover(ctx, files, true, false, nil)
}

func (s *Store) RestoreSelection(ctx context.Context, files []Source, ids []string) (int64, error) {
	if len(files) == 0 || len(ids) == 0 {
		return 0, ErrSelectionChanged
	}
	return s.discover(ctx, files, true, true, ids)
}

var ErrSelectionChanged = errors.New("所选文件已入队或已被排除，请重新扫描")

// DiscoverSelection rechecks every exclusion in the insertion transaction.
// A concurrent automatic scan must not leave a half-accepted selection.
func (s *Store) DiscoverSelection(ctx context.Context, files []Source) (int64, error) {
	if len(files) == 0 {
		return 0, errors.New("请先选择候选文件")
	}
	return s.discover(ctx, files, true, true, nil)
}

func (f Source) fingerprint() string {
	return f.Path + "_" + strconv.FormatInt(f.Size, 10)
}

func (s *Store) ScanReason(ctx context.Context, file Source) (string, error) {
	x, err := s.ScanExclusion(ctx, file)
	return x.Reason, err
}

func (s *Store) ScanExclusion(ctx context.Context, file Source) (Exclusion, error) {
	path, err := parser.Absolute(file.Path)
	if err != nil {
		return Exclusion{}, err
	}
	if file.Size < 0 {
		return Exclusion{}, errors.New("negative file size")
	}
	file.Path = path
	var reason string
	err = s.db.QueryRowContext(ctx, `SELECT CASE
		WHEN EXISTS(SELECT 1 FROM media_records WHERE file_size=?2 AND fingerprint=?1 COLLATE media_path) THEN 'record'
		WHEN EXISTS(SELECT 1 FROM scan_exclusions WHERE key GLOB 'dismissed:*' AND key=('dismissed:'||?1) COLLATE media_path) THEN 'dismissed'
		WHEN EXISTS(SELECT 1 FROM scan_exclusions WHERE key GLOB 'undone:*' AND key=('undone:'||?1) COLLATE media_path) THEN 'undone'
		ELSE '' END`, file.fingerprint(), file.Size).Scan(&reason)
	return file.exclusion(reason), err
}

func (s *Store) discover(ctx context.Context, files []Source, scan, strict bool, restore []string) (int64, error) {
	if len(files) == 0 {
		return 0, nil
	}
	var count int64
	err := s.transaction(ctx, func(tx *sql.Tx) (err error) {
		if len(restore) > 0 {
			if err := restoreExclusions(ctx, tx, restore, files); err != nil {
				return err
			}
		}
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO media_records(fingerprint,source_path,file_size,status,source_category)
			SELECT ?1,?2,?3,?4,?5
			WHERE NOT EXISTS (SELECT 1 FROM media_records WHERE file_size=?3 AND fingerprint=?1 COLLATE media_path)
			AND NOT EXISTS (SELECT 1 FROM scan_exclusions WHERE key GLOB 'dismissed:*' AND key=?6 COLLATE media_path)
			AND NOT (?7 AND EXISTS(SELECT 1 FROM scan_exclusions WHERE key GLOB 'undone:*' AND key=?8 COLLATE media_path))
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
			if strict && n != 1 {
				return ErrSelectionChanged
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
			if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO scan_exclusions(key,value) VALUES(?, '1')", "dismissed:"+fp); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE key='mapped:v1:'||?", id); err != nil {
				return err
			}
		}
		return nil
	})
}

var next = map[Status][]Status{
	Detected:     {Scraping, Failed},
	Scraping:     {Transferring, ManualReview, Failed},
	Transferring: {Verifying, ManualReview, Failed},
	Verifying:    {Completed, ManualReview, Failed},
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
	query := "UPDATE media_records SET status=?,error_msg=NULLIF(?,''),updated_at=CURRENT_TIMESTAMP WHERE id=? AND status=?"
	if from == Failed && to == Detected {
		query += " AND NOT EXISTS(SELECT 1 FROM file_operations WHERE key='fileop:v1:'||media_records.id)"
	}
	result, err := s.db.ExecContext(ctx, query, to, message, id, from)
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
