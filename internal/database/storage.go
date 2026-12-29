package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"mediaflow/internal/config"
	"strings"
)

// SQL identifiers are exclusively drawn from this fixed list. Keep the old
// keys byte-for-byte, including path case and the original spelling of titles.
var partitions = []struct{ prefix, table string }{
	{"series:v1:", "series_memory"}, {"series-alias:v1:", "series_aliases"},
	{"files:", "published_files"}, {"published:", "file_owners"},
	{"fileop:v1:", "file_operations"}, {"held:v1:", "held_editions"},
	{"edition:v1:", "edition_preferences"}, {"season:v1:", "season_status"},
	{"undone:", "scan_exclusions"}, {"dismissed:", "scan_exclusions"},
}

func tableFor(k string) string {
	for _, p := range partitions {
		if strings.HasPrefix(k, p.prefix) {
			return p.table
		}
	}
	return "settings"
}

func upsert(ctx context.Context, tx *sql.Tx, key, value string) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO "+tableFor(key)+"(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, value)
	return err
}

func splitSettings(ctx context.Context, tx *sql.Tx) error {
	for _, p := range partitions {
		if _, err := tx.ExecContext(ctx, "INSERT INTO "+p.table+"(key,value) SELECT key,value FROM settings WHERE key GLOB ?", p.prefix+"*"); err != nil {
			return fmt.Errorf("迁移 %s: %w", p.table, err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE key GLOB ?", p.prefix+"*"); err != nil {
			return err
		}
	}
	return nil
}

func initStorage(ctx context.Context, tx *sql.Tx) error {
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > 2 {
		return errors.New("数据库格式比当前程序新，请使用对应版本")
	}
	if version == 2 {
		return nil
	}
	view := "CREATE VIEW all_settings AS SELECT key,value FROM settings"
	seen := map[string]bool{}
	for _, p := range partitions {
		if seen[p.table] {
			continue
		}
		seen[p.table] = true
		if _, err := tx.ExecContext(ctx, "CREATE TABLE "+p.table+"(key TEXT PRIMARY KEY,value TEXT NOT NULL)"); err != nil {
			return err
		}
		view += " UNION ALL SELECT key,value FROM " + p.table
	}
	if _, err := tx.ExecContext(ctx, view); err != nil {
		return err
	}
	if err := splitSettings(ctx, tx); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `CREATE TABLE migration_history(version INTEGER PRIMARY KEY,at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,deployment TEXT);
 INSERT INTO migration_history(version) VALUES(2);
 CREATE TABLE series_changes(id INTEGER PRIMARY KEY,revision INTEGER NOT NULL);
 INSERT INTO series_changes VALUES(1,1);
 CREATE TRIGGER series_added AFTER INSERT ON series_memory BEGIN UPDATE series_changes SET revision=revision+1; END;
 CREATE TRIGGER series_updated AFTER UPDATE ON series_memory BEGIN UPDATE series_changes SET revision=revision+1; END;
 CREATE TRIGGER series_removed AFTER DELETE ON series_memory BEGIN UPDATE series_changes SET revision=revision+1; END;
 PRAGMA user_version=2;`)
	return err
}

func (s *Store) SetDeployment(ctx context.Context, id string) error {
	r, err := s.db.ExecContext(ctx, "UPDATE migration_history SET deployment=? WHERE version=2 AND deployment IS NULL", id)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("无法为数据库分配部署编号")
	}
	return nil
}

func (s *Store) SeriesRevision(ctx context.Context) (int64, error) {
	var revision int64
	err := s.db.QueryRowContext(ctx, "SELECT revision FROM series_changes WHERE id=1").Scan(&revision)
	return revision, err
}

// JSON configuration is authoritative after conversion. Retain unfamiliar
// keys from old versions and never erase task or recovery state.
func (s *Store) RemoveConfigCopies(ctx context.Context) error {
	fields, err := (config.Config{LANKey: "present", DataAllowlist: []string{"present"}}).Values()
	if err != nil {
		return err
	}
	return s.transaction(ctx, func(tx *sql.Tx) error {
		for key := range fields {
			if _, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE key=?", key); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) Integrity(ctx context.Context) error {
	var result string
	if err := s.db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New(result)
	}
	var bad int
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM all_settings GROUP BY key HAVING count(*)>1) OR EXISTS(SELECT 1 FROM pragma_foreign_key_check)`).Scan(&bad); err != nil {
		return err
	}
	if bad != 0 {
		return errors.New("键或外键冲突")
	}
	return nil
}
