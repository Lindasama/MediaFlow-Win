package database

import (
	"context"
	"database/sql"
	"errors"
)

// Read the receipts from one SQLite snapshot, without holding an open
// transaction while the file server is being scanned.
func (s *Store) AuditFiles(ctx context.Context) (files []PublishedFile, untracked []string, err error) {
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		rows, e := tx.QueryContext(ctx, recordSQL+"WHERE status='COMPLETED' AND target_path IS NOT NULL ORDER BY id")
		if e != nil {
			return e
		}
		var records []Record
		for rows.Next() {
			r, readErr := readRecord(rows)
			if readErr != nil {
				return errors.Join(readErr, rows.Close())
			}
			records = append(records, r)
		}
		if e = errors.Join(rows.Err(), rows.Close()); e != nil {
			return e
		}
		for _, r := range records {
			if !r.Undo {
				untracked = append(untracked, r.Target)
				continue
			}
			bundle, readErr := receipts(ctx, tx, r.ID)
			if readErr != nil {
				return readErr
			}
			if len(bundle) == 0 || bundle[0].Path != r.Target {
				untracked = append(untracked, r.Target)
			}
			files = append(files, bundle...)
		}
		return nil
	})
	return
}
