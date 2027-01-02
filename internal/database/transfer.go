package database

import (
	"context"
	"database/sql"
	"errors"

	"mediaflow/internal/parser"
)

// ClaimTransfer checks the scrape result and source in the same operation
// that advances the task. A stale worker cannot transfer another record.
func (s *Store) ClaimTransfer(ctx context.Context, id int64, source string, m Identity) (int64, error) {
	p, mid, _, err := m.ids()
	if err != nil {
		return 0, err
	}
	if id <= 0 {
		return 0, errors.New("invalid transfer identity")
	}
	path, err := parser.Absolute(source)
	if err != nil {
		return 0, err
	}
	var size int64
	err = s.db.QueryRowContext(ctx, `UPDATE media_records SET status=?,error_msg=NULL,updated_at=CURRENT_TIMESTAMP
 WHERE id=? AND status=? AND file_size>0 AND source_path=? AND media_type=? AND title=? AND metadata_provider=? AND COALESCE(metadata_id,tmdb_id)=?
 AND COALESCE(season,0)=? AND COALESCE(episode,0)=? RETURNING file_size`,
		Transferring, id, Scraping, path, m.Type, m.Title, p, mid, m.Season, m.Episode).Scan(&size)
	return size, err
}

// CompleteTransfer stores the final path and status together after publication.
func (s *Store) CompleteTransfer(ctx context.Context, id int64, target string, files ...PublishedFile) error {
	return s.CompleteWithArt(ctx, id, target, nil, files)
}
func (s *Store) CompleteWithArt(ctx context.Context, id int64, target string, art []string, files []PublishedFile, external ...PublishedFile) error {
	path, err := parser.Absolute(target)
	if err != nil {
		return err
	}
	return s.fileTransaction(ctx, id, PublishFiles, func(tx *sql.Tx) error {
		for _, old := range external {
			if err := releaseExternal(ctx, tx, id, path, old); err != nil {
				return err
			}
		}
		result, err := tx.ExecContext(ctx, `UPDATE media_records SET target_path=?,status=?,error_msg=NULL,updated_at=CURRENT_TIMESTAMP
 WHERE id=? AND status=?`, path, Completed, id, Verifying)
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
		if _, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE key='resume:v1:'||?", id); err != nil {
			return err
		}
		if len(art) > 0 {
			if err := setJSON(ctx, tx, artKey(id), art); err != nil {
				return err
			}
		}
		return remember(ctx, tx, id, files)
	})
}
