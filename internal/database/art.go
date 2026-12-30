package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
)

func artKey(id int64) string { return "pending-art:" + strconv.FormatInt(id, 10) }

type ArtJob struct {
	ID    int64
	Names []string
}

// Drive both queries from the small, indexed pending-key range. Require the
// canonical key too, since SQLite accepts trailing characters in a numeric cast.
const pendingArtFrom = ` FROM settings AS a CROSS JOIN media_records AS m
 WHERE a.key GLOB 'pending-art:*' AND m.id=CAST(substr(a.key,length('pending-art:')+1) AS INTEGER)
 AND a.key='pending-art:'||m.id AND m.status='COMPLETED' AND m.target_path IS NOT NULL
 AND EXISTS (SELECT 1 FROM published_files WHERE key='files:'||m.id)`

func (s *Store) PendingArtCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*)"+pendingArtFrom).Scan(&n)
	return n, err
}

func (s *Store) PendingArt(ctx context.Context) (out []ArtJob, err error) {
	rows, err := s.db.QueryContext(ctx, "SELECT m.id,a.value"+pendingArtFrom+" ORDER BY m.id")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var j ArtJob
		var raw string
		if err = rows.Scan(&j.ID, &raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &j.Names); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}
func (s *Store) AttachArt(ctx context.Context, ch PublicationChange, remaining []string) error {
	return s.fileTransaction(ctx, ch.Record.ID, RepairFiles, func(tx *sql.Tx) error {
		if err := checkReceipt(ctx, tx, ch); err != nil {
			return err
		}
		var paths []string
		if err := getJSON(ctx, tx, manifestKey(ch.Record.ID), &paths); err != nil {
			return err
		}
		for _, f := range ch.After {
			var prev PublishedFile
			err := getJSON(ctx, tx, fileKey(f.Path), &prev)
			if err == nil {
				if prev.Size != f.Size || prev.Modified != f.Modified || !slices.Equal(prev.Owners, f.Owners) {
					return ErrOwnership
				}
			} else if !errors.Is(err, sql.ErrNoRows) || len(f.Owners) > 0 {
				return ErrOwnership
			}
			if slices.Contains(paths, f.Path) {
				return ErrOwnership
			}
			paths = append(paths, f.Path)
			f.Owners = append(f.Owners, ch.Record.ID)
			if err = setJSON(ctx, tx, fileKey(f.Path), f); err != nil {
				return err
			}
		}
		if err := setJSON(ctx, tx, manifestKey(ch.Record.ID), paths); err != nil {
			return err
		}
		if len(remaining) > 0 {
			return setJSON(ctx, tx, artKey(ch.Record.ID), remaining)
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE key=?", artKey(ch.Record.ID))
		return err
	})
}
