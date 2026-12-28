package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"mediaflow/internal/parser"
)

type Counts struct {
	Records    int `json:"records"`
	Completed  int `json:"completed"`
	Series     int `json:"series"`
	Aliases    int `json:"aliases"`
	Files      int `json:"files"`
	Holds      int `json:"holds"`
	Events     int `json:"events"`
	Operations int `json:"operations"`
	Exclusions int `json:"exclusions"`
}

func (s *Store) Counts(ctx context.Context) (c Counts, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM media_records),(SELECT count(*) FROM media_records WHERE status='COMPLETED'),(SELECT count(*) FROM series_memory),(SELECT count(*) FROM series_aliases),(SELECT count(*) FROM file_owners),(SELECT count(*) FROM held_editions),(SELECT count(*) FROM notifications),(SELECT count(*) FROM file_operations),(SELECT count(*) FROM scan_exclusions)`).Scan(&c.Records, &c.Completed, &c.Series, &c.Aliases, &c.Files, &c.Holds, &c.Events, &c.Operations, &c.Exclusions)
	return
}

func readOnlyDB(path string) (*sql.DB, error) {
	native, err := parser.ReadPath(path)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+url.PathEscape(native)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// A missing or truncated active database must never be initialized as a
// fresh installation. Open without CREATE, allowing SQLite journal recovery.
func ValidateDeployment(ctx context.Context, path, id string) (err error) {
	native, err := parser.AppFile(path)
	if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+url.PathEscape(native)+"?mode=rw&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var stored string
	var version int
	if err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version != 2 {
		return errors.New("数据库为空或版本不符，请核对 data 目录")
	}
	if err = db.QueryRowContext(ctx, "SELECT deployment FROM migration_history WHERE version=2").Scan(&stored); err != nil {
		return err
	}
	if id == "" || stored != id {
		return errors.New("数据库与升级报告不匹配，已停止启动")
	}
	for _, table := range []string{"media_records", "settings", "notifications", "all_settings", "series_changes"} {
		if _, err = db.ExecContext(ctx, "SELECT * FROM "+table+" LIMIT 0"); err != nil {
			return err
		}
	}
	return nil
}

func BackupSQLite(ctx context.Context, path, target string) (err error) {
	db, err := readOnlyDB(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	dest, err := parser.AppFile(target)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		return os.ErrExist
	}
	var result string
	if err = db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New("原数据库未通过完整性检查")
	}
	_, err = db.ExecContext(ctx, "VACUUM INTO ?", dest)
	return err
}

// Hash logical records in a stable order, including unknown settings, without
// materializing databases in RAM. Old schemas are compared on existing fields.
func MigrationDigest(ctx context.Context, path string, columns string) (digest, used string, err error) {
	db, err := readOnlyDB(path)
	if err != nil {
		return "", "", err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var version int
	if err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return "", "", err
	}
	if version > 2 {
		return "", "", errors.New("数据库版本过高")
	}
	var names []string
	for _, name := range strings.Split(recordColumns, ",") {
		if columns != "" && !strings.Contains(","+columns+",", ","+name+",") {
			continue
		}
		var exists bool
		if err = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pragma_table_info('media_records') WHERE name=?)", name).Scan(&exists); err != nil {
			return "", "", err
		}
		if exists {
			names = append(names, name)
		}
	}
	if len(names) < 5 {
		return "", "", errors.New("没有可识别的任务表")
	}
	used = strings.Join(names, ",")
	if columns != "" && used != columns {
		return "", "", errors.New("迁移后任务字段不完整")
	}
	settings := "settings"
	if version == 2 {
		settings = "all_settings"
	}
	queries := []string{"SELECT json_array(" + used + ") FROM media_records ORDER BY id", "SELECT json_array(key,value) FROM " + settings + " ORDER BY key"}
	var events bool
	if err = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='notifications')").Scan(&events); err != nil {
		return "", "", err
	}
	if events {
		queries = append(queries, "SELECT json_array("+eventColumns+") FROM notifications ORDER BY id")
	}
	hash := sha256.New()
	for _, query := range queries {
		rows, e := db.QueryContext(ctx, query)
		if e != nil {
			return "", "", e
		}
		for rows.Next() {
			var v string
			if e = rows.Scan(&v); e != nil {
				return "", "", errors.Join(e, rows.Close())
			}
			hash.Write([]byte(v + "\n"))
		}
		if e = errors.Join(rows.Err(), rows.Close()); e != nil {
			return "", "", e
		}
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), used, nil
}

func (s *Store) MigrationCheck(ctx context.Context) error {
	if err := s.Integrity(ctx); err != nil {
		return err
	}
	if _, err := s.FileJournals(ctx); err != nil {
		return err
	}
	if _, err := s.HeldEditions(ctx); err != nil {
		return err
	}
	if _, _, err := s.AuditFiles(ctx); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT key,value FROM series_memory")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var k, raw string
		var m Series
		if err = rows.Scan(&k, &raw); err != nil {
			return err
		}
		if err = json.Unmarshal([]byte(raw), &m); err != nil || !m.valid() || k != seriesPrefix+m.Key {
			return errors.New("系列记忆异常，原始数据已保留")
		}
	}
	return errors.Join(rows.Err(), rows.Close())
}
