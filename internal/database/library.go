package database

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"

	"mediaflow/internal/parser"
)

type SeasonKey struct {
	Provider   string
	ID, Season int
}

// Only live publications have a files: receipt. Replaced downloads keep
// their fingerprint and history but no longer count toward a complete season.
func (s *Store) PublishedEpisodes(ctx context.Context, key SeasonKey) (list []Record, err error) {
	where := `WHERE status='COMPLETED' AND media_type='tv' AND season>0 AND episode>0
 AND target_path IS NOT NULL AND EXISTS(SELECT 1 FROM settings WHERE key='files:'||media_records.id)`
	var args []any
	if key.ID > 0 {
		where += " AND metadata_provider=? AND COALESCE(metadata_id,tmdb_id)=? AND season=?"
		args = []any{key.Provider, key.ID, key.Season}
	}
	rows, err := s.db.QueryContext(ctx, recordSQL+where+" ORDER BY id", args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		r, e := readRecord(rows)
		if e != nil {
			return nil, e
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

type PublicationChange struct {
	Record        Record
	Before, After []PublishedFile
}

// Shared show artwork may already belong to another archived season.
func (s *Store) ShowAsset(ctx context.Context, path string, key SeasonKey) (f PublishedFile, err error) {
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		if e := getJSON(ctx, tx, fileKey(path), &f); e != nil {
			return e
		}
		if !strings.EqualFold(f.Path, path) || len(f.Owners) == 0 {
			return errors.New("归档目标归属不明")
		}
		for _, id := range f.Owners {
			var ok bool
			if e := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM media_records WHERE id=? AND status='COMPLETED' AND media_type='tv' AND metadata_provider=? AND COALESCE(metadata_id,tmdb_id)=?)`, id, key.Provider, key.ID).Scan(&ok); e != nil {
				return e
			}
			if !ok {
				return errors.New("其他作品已使用归档目录")
			}
		}
		return nil
	})
	return f, err
}

// Update all paths and shared owners in one transaction. A nil destination
// retires an older edition only after the replacement has been published.
func (s *Store) ChangePublications(ctx context.Context, changes []PublicationChange) error {
	return s.transaction(ctx, func(tx *sql.Tx) error {
		for _, ch := range changes {
			r := ch.Record
			current, err := readRecord(tx.QueryRowContext(ctx, recordSQL+"WHERE id=?", r.ID))
			if err != nil {
				return err
			}
			if current.Status != Completed || !current.Undo || current.Target != r.Target || current.Provider != r.Provider || current.MetadataID != r.MetadataID || current.Season != r.Season || current.Episode != r.Episode {
				return errors.New("入库记录已变化")
			}
			files, err := receipts(ctx, tx, r.ID)
			if err != nil {
				return err
			}
			if len(files) == 0 || !reflect.DeepEqual(files, ch.Before) || !strings.EqualFold(files[0].Path, r.Target) {
				return errors.New("入库清单已变化")
			}
		}
		for _, ch := range changes {
			if err := detach(ctx, tx, ch.Record.ID); err != nil {
				return err
			}
		}
		for _, ch := range changes {
			if ch.After == nil {
				if _, err := tx.ExecContext(ctx, "UPDATE media_records SET target_path=NULL,error_msg='已由蓝光版替换' WHERE id=?", ch.Record.ID); err != nil {
					return err
				}
				continue
			}
			if len(ch.After) != len(ch.Before) {
				return errors.New("归档清单不完整")
			}
			target, err := parser.Absolute(ch.After[0].Path)
			if err != nil {
				return err
			}
			var exists bool
			if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM settings WHERE key=?)", fileKey(target)).Scan(&exists); err != nil {
				return err
			}
			if exists {
				return errors.New("归档目标已有入库记录")
			}
			if _, err = tx.ExecContext(ctx, "UPDATE media_records SET target_path=? WHERE id=?", target, ch.Record.ID); err != nil {
				return err
			}
			if err = remember(ctx, tx, ch.Record.ID, ch.After); err != nil {
				return err
			}
		}
		return nil
	})
}
