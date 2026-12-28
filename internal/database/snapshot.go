package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"mediaflow/internal/config"
)

// Logical snapshots carry data only. Never apply SQL, schema or triggers from
// a backup file. Preserve the current ID high water marks on rollback.
type Snapshot struct {
	Version                   int
	Config                    config.Config
	Records, Settings, Events json.RawMessage
}

const pendingRestore = "restore:v1:config"
const MirrorKey = "mirror:v1:sha256"
const recordColumns = "id,fingerprint,source_path,source_category,target_path,media_type,tmdb_id,metadata_provider,metadata_id,title,season,episode,file_size,status,error_msg,created_at,updated_at"
const eventColumns = "id,kind,level,message,record_id,created_at,is_read"

func snapshotReady(ctx context.Context, tx *sql.Tx) error {
	var busy bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM all_settings WHERE key GLOB 'fileop:v1:*' OR key=?) OR EXISTS(SELECT 1 FROM media_records WHERE status IN ('TRANSFERRING','SCRAPING','VERIFYING'))`, pendingRestore).Scan(&busy)
	if err != nil {
		return err
	}
	if busy {
		return errors.New("仍有运行中任务或待恢复的文件操作，请等待完成后再试")
	}
	return nil
}

func (s *Store) Snapshot(ctx context.Context, c config.Config) (Snapshot, error) {
	snap := Snapshot{Version: 1, Config: c}
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		if err := snapshotReady(ctx, tx); err != nil {
			return err
		}
		for _, part := range []struct {
			table, columns string
			dst            *json.RawMessage
		}{
			{"media_records", recordColumns, &snap.Records}, {"settings", "key,value", &snap.Settings}, {"notifications", eventColumns, &snap.Events},
		} {
			table := part.table
			if table == "settings" {
				table = "all_settings"
			}
			var raw string
			err := tx.QueryRowContext(ctx, "SELECT json_group_array(json_array("+part.columns+")) FROM "+table).Scan(&raw)
			if err != nil {
				return err
			}
			*part.dst = json.RawMessage(raw)
		}
		return nil
	})
	return snap, err
}

// Used after the HTTP server, health scans and all queue workers have drained.
// The config replacement is replayable even across a hard stop after commit.
func (s *Store) Restore(ctx context.Context, snap Snapshot) error {
	if snap.Version != 1 {
		return errors.New("不兼容的备份版本")
	}
	return s.transaction(ctx, func(tx *sql.Tx) error {
		if err := snapshotReady(ctx, tx); err != nil {
			return err
		}
		var localMirror string
		if err := tx.QueryRowContext(ctx, "SELECT coalesce((SELECT value FROM settings WHERE key=?),'')", MirrorKey).Scan(&localMirror); err != nil {
			return err
		}
		for _, part := range []struct {
			table, columns string
			data           json.RawMessage
		}{
			{"media_records", recordColumns, snap.Records}, {"settings", "key,value", snap.Settings}, {"notifications", eventColumns, snap.Events},
		} {
			if len(part.data) < 2 || part.data[0] != '[' {
				return errors.New("备份内容不完整")
			}
			var fields []string
			for i := range strings.Split(part.columns, ",") {
				fields = append(fields, fmt.Sprintf("json_extract(value,'$[%d]')", i))
			}
			if part.table == "settings" {
				for _, p := range partitions {
					if _, err := tx.ExecContext(ctx, "DELETE FROM "+p.table); err != nil {
						return err
					}
				}
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+part.table); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO "+part.table+"("+part.columns+") SELECT "+strings.Join(fields, ",")+" FROM json_each(?)", string(part.data)); err != nil {
				return err
			}
		}
		if err := snapshotReady(ctx, tx); err != nil {
			return err
		}
		if err := splitSettings(ctx, tx); err != nil {
			return err
		}
		if err := snapshotReady(ctx, tx); err != nil {
			return err
		}
		// The file beside this deployment does not belong to the snapshot.
		if _, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE key=?", MirrorKey); err != nil {
			return err
		}
		if localMirror != "" {
			if err := upsert(ctx, tx, MirrorKey, localMirror); err != nil {
				return err
			}
		}
		return scheduleConfig(ctx, tx, snap.Config)
	})
}

func scheduleConfig(ctx context.Context, tx *sql.Tx, c config.Config) error {
	raw, err := c.SealConfig()
	if err != nil {
		return err
	}
	return upsert(ctx, tx, pendingRestore, string(raw))
}

func (s *Store) FinishRestore(ctx context.Context, dir string, c *config.Config) (bool, error) {
	raw, err := s.Setting(ctx, pendingRestore)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	next, err := config.OpenConfig([]byte(raw))
	if err != nil {
		return false, err
	}
	next.AppDir = dir
	next.Hybrid, next.ConfigHash = c.Hybrid, c.ConfigHash
	if next.Hybrid {
		if err = s.RemoveConfigCopies(ctx); err != nil {
			return false, err
		}
	}
	if next, err = next.Commit(dir); err != nil {
		return false, err
	}
	if _, err = s.db.ExecContext(ctx, "DELETE FROM settings WHERE key=?", pendingRestore); err != nil {
		return false, err
	}
	*c = next
	return true, nil
}
