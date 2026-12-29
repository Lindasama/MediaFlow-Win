package database

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
)

// Work includes live versions only. Held and replaced rows have no receipt.
func (s *Store) Work(ctx context.Context, provider string, id int, season *int) (out []Record, err error) {
	query := recordSQL + `WHERE status='COMPLETED' AND media_type='tv' AND target_path IS NOT NULL AND metadata_provider=? AND COALESCE(metadata_id,tmdb_id)=? AND EXISTS(SELECT 1 FROM published_files WHERE key='files:'||media_records.id)`
	args := []any{provider, id}
	if season != nil {
		query += " AND season=?"
		args = append(args, *season)
	}
	rows, err := s.db.QueryContext(ctx, query+" ORDER BY season,episode,id", args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		r, e := readRecord(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func checkReceipt(ctx context.Context, tx *sql.Tx, ch PublicationChange) error {
	r, err := readRecord(tx.QueryRowContext(ctx, recordSQL+"WHERE id=?", ch.Record.ID))
	if err != nil {
		return err
	}
	if r != ch.Record || r.Status != Completed || !r.Undo {
		return errors.New("入库记录已变化，请重新核对")
	}
	current, err := receipts(ctx, tx, r.ID)
	if err != nil {
		return err
	}
	if len(current) == 0 || current[0].Path != r.Target || !reflect.DeepEqual(current, ch.Before) {
		return errors.New("入库清单已变化，请重新核对")
	}
	return nil
}

// Refresh stamps in place. Updating the shared receipt preserves every owner.
func (s *Store) CommitRepair(ctx context.Context, ch PublicationChange) error {
	return s.fileTransaction(ctx, ch.Record.ID, RepairFiles, func(tx *sql.Tx) error {
		if err := checkReceipt(ctx, tx, ch); err != nil {
			return err
		}
		if len(ch.After) == 0 {
			return errors.New("没有修复文件")
		}
		before := map[string]PublishedFile{}
		for _, f := range ch.Before {
			before[f.Path] = f
		}
		for _, f := range ch.After {
			old, ok := before[f.Path]
			if !ok || f.Size <= 0 || strings.EqualFold(f.Path, ch.Record.Target) && f.Size != ch.Record.Size {
				return ErrOwnership
			}
			delete(before, f.Path)
			old.Size, old.Modified = f.Size, f.Modified
			if err := setJSON(ctx, tx, fileKey(f.Path), old); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) ForgetBatch(ctx context.Context, changes []PublicationChange, exclude bool) error {
	if len(changes) == 0 {
		return errors.New("未选择记录")
	}
	return s.fileTransaction(ctx, changes[0].Record.ID, BatchRemove, func(tx *sql.Tx) error {
		// All shared owners must match the snapshot before detaching any of them.
		for _, ch := range changes {
			if err := checkReceipt(ctx, tx, ch); err != nil {
				return err
			}
		}
		for _, ch := range changes {
			if err := forgetRecord(ctx, tx, ch.Record.ID, ch.Record.Target, exclude); err != nil {
				return err
			}
		}
		return nil
	})
}
