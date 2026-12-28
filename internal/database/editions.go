package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// Original keeps the live receipts for concurrency checks. Stored includes
// independent snapshots of the shared artwork, with their own timestamps.
type HeldEdition struct {
	Record           Record
	Original, Stored []PublishedFile
	SavedAt          time.Time
	Replacement      int64
}

func heldKey(id int64) string { return "held:v1:" + strconv.FormatInt(id, 10) }

func (s *Store) HeldEditions(ctx context.Context) (list []HeldEdition, err error) {
	rows, err := s.db.QueryContext(ctx, "SELECT key,value FROM held_editions WHERE key GLOB 'held:v1:*' ORDER BY key")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var k, data string
		var h HeldEdition
		if err = rows.Scan(&k, &data); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(data), &h); err != nil {
			return nil, err
		}
		if k != heldKey(h.Record.ID) || h.Record.ID <= 0 || h.SavedAt.IsZero() || len(h.Original) == 0 || len(h.Stored) != len(h.Original) {
			return nil, errors.New("旧版暂存清单不完整")
		}
		list = append(list, h)
	}
	return list, rows.Err()
}

func (s *Store) EditionPolicies(ctx context.Context) (policies map[string]string, err error) {
	rows, err := s.db.QueryContext(ctx, "SELECT key,value FROM edition_preferences WHERE key GLOB 'edition:v1:*'")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	policies = make(map[string]string)
	for rows.Next() {
		var k, v string
		if err = rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		if v != "keep" && v != "auto" {
			return nil, errors.New("版本保留策略无效")
		}
		policies[k] = v
	}
	return policies, rows.Err()
}

func (s *Store) StashEdition(ctx context.Context, h HeldEdition, keepKey string) error {
	id := h.Record.ID
	return s.fileTransaction(ctx, id, StashFiles, func(tx *sql.Tx) error {
		cur, err := readRecord(tx.QueryRowContext(ctx, recordSQL+"WHERE id=?", id))
		if err != nil {
			return err
		}
		if cur.Status != Completed || !cur.Undo || cur != h.Record || len(h.Stored) == 0 || len(h.Stored) != len(h.Original) {
			return errors.New("旧版记录已变化")
		}
		files, err := receipts(ctx, tx, id)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(h.Original, files) {
			return errors.New("旧版入库清单已变化")
		}
		var other bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM held_editions WHERE key=?)", heldKey(id)).Scan(&other); err != nil {
			return err
		}
		if other {
			return errors.New("已存在暂存版本")
		}
		if err = detach(ctx, tx, id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE media_records SET target_path=NULL,error_msg='旧版已暂存，可在版本管理中恢复' WHERE id=?", id); err != nil {
			return err
		}
		if keepKey != "" {
			if err = keepEdition(ctx, tx, keepKey); err != nil {
				return err
			}
		}
		return setJSON(ctx, tx, heldKey(id), h)
	})
}

func keepEdition(ctx context.Context, tx *sql.Tx, k string) error {
	if !strings.HasPrefix(k, "edition:v1:") {
		return errors.New("无效的版本策略")
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO edition_preferences(key,value) VALUES(?,'keep') ON CONFLICT(key) DO UPDATE SET value='keep'", k)
	return err
}

func (s *Store) ReleaseEdition(ctx context.Context, h HeldEdition, restored []PublishedFile, policy string) error {
	id := h.Record.ID
	kind := PurgeFiles
	if restored != nil {
		kind = RestoreFiles
	}
	return s.fileTransaction(ctx, id, kind, func(tx *sql.Tx) error {
		var prior HeldEdition
		if err := getJSON(ctx, tx, heldKey(id), &prior); err != nil {
			return err
		}
		if !reflect.DeepEqual(prior, h) {
			return errors.New("暂存清单已变化")
		}
		cur, err := readRecord(tx.QueryRowContext(ctx, recordSQL+"WHERE id=?", id))
		if err != nil {
			return err
		}
		if cur.Status != Completed || cur.Target != "" || cur.Undo || cur.Source != h.Record.Source || cur.Provider != h.Record.Provider || cur.MetadataID != h.Record.MetadataID || cur.Season != h.Record.Season || cur.Episode != h.Record.Episode {
			return errors.New("暂存记录已变化")
		}
		if restored != nil {
			if len(restored) != len(h.Original) || len(restored) == 0 {
				return errors.New("恢复清单不完整")
			}
			for i, f := range restored {
				if !strings.EqualFold(h.Original[i].Path, f.Path) {
					return errors.New("恢复目标不符")
				}
				var existing PublishedFile
				err = getJSON(ctx, tx, fileKey(f.Path), &existing)
				if err == nil {
					if i == 0 || !reflect.DeepEqual(existing, f) {
						return errors.New("恢复目录已有其他文件归属")
					}
				} else if !errors.Is(err, sql.ErrNoRows) {
					return err
				}
			}
			if err = remember(ctx, tx, id, restored); err != nil {
				return err
			}
			if err = keepEdition(ctx, tx, policy); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, "UPDATE media_records SET target_path=?,error_msg=NULL WHERE id=?", h.Record.Target, id)
		} else {
			_, err = tx.ExecContext(ctx, "UPDATE media_records SET error_msg='已清理暂存旧版' WHERE id=?", id)
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM held_editions WHERE key=?", heldKey(id))
		return err
	})
}
