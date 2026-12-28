package database

import (
	"context"
	"database/sql"
	"errors"
)

// Task holds the immutable source fingerprint and any previously confirmed ID.
type Task struct {
	ID int64
	Source
	Identity
}

func (s *Store) RecordStatus(ctx context.Context, id int64) (Status, error) {
	var status Status
	err := s.db.QueryRowContext(ctx, "SELECT status FROM media_records WHERE id=?", id).Scan(&status)
	return status, err
}

// Pending returns a snapshot. The scheduler still needs a conditional
// DETECTED -> SCRAPING transition to claim a row after checking readiness.
func (s *Store) Pending(ctx context.Context) (tasks []Task, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,source_path,file_size,source_category,COALESCE(media_type,''),COALESCE(tmdb_id,0),
 metadata_provider,COALESCE(metadata_id,tmdb_id,0),COALESCE(season,0),COALESCE(episode,0),COALESCE(title,'') FROM media_records WHERE status=? ORDER BY id`, Detected)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var t Task
		if err = rows.Scan(&t.ID, &t.Path, &t.Size, &t.Category, &t.Type, &t.TMDBID, &t.Provider, &t.MetadataID, &t.Season, &t.Episode, &t.Title); err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	return tasks, rows.Err()
}

// RecoverQueue runs before starting any worker. A crash during VERIFYING
// might have occurred after the final rename. Never replay that write blindly.
func (s *Store) RecoverQueue(ctx context.Context) error {
	return s.transaction(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE media_records SET status=?,error_msg=?,updated_at=CURRENT_TIMESTAMP
 WHERE status IN (?,?,?) AND EXISTS(SELECT 1 FROM file_operations WHERE key='fileop:v1:'||media_records.id)`,
			Failed, "文件操作尚未恢复，请检查原媒体库、占用和临时文件后重启服务", Detected, Transferring, Verifying); err != nil {
			return err
		}
		// Earlier Windows builds failed before saving identity if %TEMP% refused
		// MkdirTemp. Only recover that exact legacy error, never target failures.
		if _, err := tx.ExecContext(ctx, `UPDATE media_records SET status=?,error_msg=NULL,updated_at=CURRENT_TIMESTAMP
 WHERE status=? AND target_path IS NULL AND title IS NULL
 AND error_msg GLOB 'mkdir \\[?]\[A-Za-z]:\*\AppData\Local\Temp\MediaFlow-[0-9]*: Access is denied.'
 AND rtrim(substr(error_msg,1,length(error_msg)-length(': Access is denied.')),'0123456789')
     GLOB '*\AppData\Local\Temp\MediaFlow-'`, Detected, Failed); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE media_records SET status=?,error_msg=?,updated_at=CURRENT_TIMESTAMP
   WHERE status=?`, Failed, "Interrupted during verification. Check the media library before retrying.", Verifying); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE media_records SET status=?,error_msg=NULL,updated_at=CURRENT_TIMESTAMP
   WHERE status IN (?,?)`, Detected, Scraping, Transferring); err != nil {
			return err
		}
		// Preserve historical fingerprints and receipts. Never automatically
		// run two old rows for the same Windows source after upgrading.
		_, err := tx.ExecContext(ctx, `UPDATE media_records AS pending
 SET status=?,error_msg=?,updated_at=CURRENT_TIMESTAMP
 WHERE status=? AND EXISTS(SELECT 1 FROM media_records AS other
 WHERE other.file_size=pending.file_size AND other.id<>pending.id
 AND other.fingerprint=pending.fingerprint COLLATE media_path)`,
			ManualReview, "发现仅路径大小写不同的旧任务，请核对已有记录后保留一条", Detected)
		return err
	})
}

// FinishAttempt also covers failures outside the scraper/transfer clients.
// Keep delayed retries in DETECTED so they survive a process restart.
func (s *Store) FinishAttempt(ctx context.Context, id int64, message string, retry bool) error {
	return s.transaction(ctx, func(tx *sql.Tx) error {
		r, err := tx.ExecContext(ctx, `UPDATE media_records SET status=?,error_msg=?,updated_at=CURRENT_TIMESTAMP
   WHERE id=? AND status IN (?,?,?,?,?)`, Failed, message, id, Detected, Scraping, Transferring, Verifying, Failed)
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return sql.ErrNoRows
		}
		if !retry {
			return nil
		}
		_, err = tx.ExecContext(ctx, "UPDATE media_records SET status=? WHERE id=? AND status=?", Detected, id, Failed)
		return err
	})
}
