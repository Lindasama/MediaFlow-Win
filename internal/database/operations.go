package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// FileJournal survives a hard stop. The file layer records its reversible
// actions before renaming anything. Committed changes in the same SQLite
// transaction as the receipts, including when an undo deletes the record.
type FileJournal struct {
	Replacement *Record `json:",omitempty"`
	Record      Record
	Members     []Record
	Kind        string
	Libraries   []string
	Steps       []FileStep
	HoldPaths   []string
	Committed   bool
}

type FileStep struct {
	Resume         bool   `json:",omitempty"`
	From, To       string // empty From denotes an exclusively created staging file
	Size, Modified int64
	FileID         string
}

const (
	RebindFiles  = "rebind"
	PublishFiles = "publish"
	RepairFiles  = "repair"
	BatchRemove  = "batch-remove"
	ArchiveFiles = "archive"
	RemoveFiles  = "remove"
	StashFiles   = "stash"
	RestoreFiles = "restore"
	PurgeFiles   = "purge"
)

func journalKey(id int64) string { return "fileop:v1:" + strconv.FormatInt(id, 10) }

func journals(ctx context.Context, tx *sql.Tx) (list []FileJournal, err error) {
	rows, err := tx.QueryContext(ctx, "SELECT key,value FROM file_operations WHERE key GLOB 'fileop:v1:*'")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var key, raw string
		if err = rows.Scan(&key, &raw); err != nil {
			return nil, err
		}
		var op FileJournal
		if err = json.Unmarshal([]byte(raw), &op); err != nil {
			return nil, err
		}
		if op.Record.ID <= 0 || key != journalKey(op.Record.ID) || len(op.Libraries) == 0 {
			return nil, errors.New("无效的文件操作日志")
		}
		list = append(list, op)
	}
	return list, rows.Err()
}

func (s *Store) FileJournals(ctx context.Context) (list []FileJournal, err error) {
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		var e error
		list, e = journals(ctx, tx)
		return e
	})
	return list, err
}

func (s *Store) BeginFiles(ctx context.Context, op *FileJournal) error {
	if op.Record.ID <= 0 || len(op.Libraries) == 0 || op.Committed || len(op.Steps) != 0 {
		return errors.New("无效的文件操作")
	}
	return s.transaction(ctx, func(tx *sql.Tx) error {
		pending, err := journals(ctx, tx)
		if err != nil {
			return err
		}
		for _, prior := range pending {
			for _, a := range prior.Libraries {
				for _, b := range op.Libraries {
					if prior.Record.ID == op.Record.ID || strings.EqualFold(a, b) {
						return fmt.Errorf("任务 %d 有未完成的文件操作，请先恢复原媒体库后重启服务", prior.Record.ID)
					}
				}
			}
		}
		return setJSON(ctx, tx, journalKey(op.Record.ID), op)
	})
}

func (s *Store) SaveFiles(ctx context.Context, op *FileJournal) error {
	data, err := json.Marshal(op)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, "UPDATE file_operations SET value=? WHERE key=? AND json_extract(value,'$.Committed')=0", string(data), journalKey(op.Record.ID))
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("文件操作日志已变化")
	}
	return nil
}

func (s *Store) EndFiles(ctx context.Context, id int64, requeue bool) error {
	return s.transaction(ctx, func(tx *sql.Tx) error {
		if requeue {
			if _, err := tx.ExecContext(ctx, "UPDATE media_records SET status=?,error_msg=NULL,updated_at=CURRENT_TIMESTAMP WHERE id=? AND status IN (?,?,?) AND target_path IS NULL", Detected, id, Transferring, Verifying, Failed); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM file_operations WHERE key=?", journalKey(id))
		return err
	})
}

func (s *Store) FilesCommitted(ctx context.Context, id int64) (bool, error) {
	raw, err := s.Setting(ctx, journalKey(id))
	if err != nil {
		return false, err
	}
	var op FileJournal
	if err := json.Unmarshal([]byte(raw), &op); err != nil {
		return false, err
	}
	return op.Committed, nil
}

func (s *Store) fileTransaction(ctx context.Context, id int64, kind string, fn func(*sql.Tx) error) error {
	return s.transaction(ctx, func(tx *sql.Tx) error {
		key := journalKey(id)
		var op FileJournal
		err := getJSON(ctx, tx, key, &op)
		if errors.Is(err, sql.ErrNoRows) {
			if kind == RebindFiles || kind == RepairFiles || kind == BatchRemove {
				return errors.New("缺少媒体库操作日志，取消提交")
			}
			return fn(tx)
		}
		if err != nil {
			return err
		}
		if op.Record.ID != id || op.Kind != kind || op.Committed {
			return errors.New("文件操作与入库记录不符")
		}
		if err := fn(tx); err != nil {
			return err
		}
		op.Committed = true
		return setJSON(ctx, tx, key, op)
	})
}

// PriorFile returns the receipt only if every live owner belongs to this
// work. Episode-specific files must belong to this exact video as well.
func (s *Store) PriorFile(ctx context.Context, path string, r Record, shared bool) (f PublishedFile, err error) {
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		if e := getJSON(ctx, tx, fileKey(path), &f); e != nil {
			if errors.Is(e, sql.ErrNoRows) {
				return nil
			}
			return e
		}
		if !strings.EqualFold(f.Path, path) || len(f.Owners) == 0 || !shared && len(f.Owners) != 1 {
			return ErrOwnership
		}
		for _, id := range f.Owners {
			prev, e := readRecord(tx.QueryRowContext(ctx, recordSQL+"WHERE id=?", id))
			if e != nil && !errors.Is(e, sql.ErrNoRows) {
				return e
			}
			if prev.Status != Completed || !prev.Undo || prev.Target == "" || prev.MediaType != r.MediaType || prev.Provider != r.Provider || prev.MetadataID != r.MetadataID {
				return ErrOwnership
			}
			// A different release of the same episode may have exactly the
			// same library name. Never silently choose between those editions.
			if !shared && (prev.Season != r.Season || prev.Episode != r.Episode || !strings.EqualFold(prev.Target, r.Target) ||
				!strings.EqualFold(filepath.Base(prev.Source), filepath.Base(r.Source))) {
				return ErrOwnership
			}
			if strings.EqualFold(path, r.Target) && prev.Size != f.Size {
				return ErrOwnership
			}
		}
		return nil
	})
	return f, err
}

var ErrOwnership = errors.New("目标文件属于其他作品、版本或归属不明")
