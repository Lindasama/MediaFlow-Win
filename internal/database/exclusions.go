package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"mediaflow/internal/parser"
)

// IDs bind the reason to the case-insensitive path and exact byte count.
// Clients can select rows, but cannot specify a source path to open.
type Exclusion struct {
	ID     string `json:"restore_id,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Reason string `json:"reason"`
}

func (f Source) RestoreID(kind string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(kind+":"+strings.ToLower(f.fingerprint()))))
}

func (f Source) exclusion(kind string) Exclusion {
	x := Exclusion{Path: f.Path, Size: f.Size, Kind: kind}
	switch kind {
	case "record":
		x.Reason = "已有任务或入库记录"
		return x
	case "dismissed":
		x.Reason = "已删除的待确认任务"
	case "undone":
		x.Reason = "已回滚"
	default:
		return x
	}
	x.ID = f.RestoreID(kind)
	return x
}

type exclusionQuery interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func listExclusions(ctx context.Context, q exclusionQuery) (items []Exclusion, err error) {
	// Dismissal takes precedence if a repeat webhook was dismissed after undo.
	rows, err := q.QueryContext(ctx, `SELECT key FROM scan_exclusions WHERE key GLOB 'dismissed:*' OR key GLOB 'undone:*' ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	items = []Exclusion{}
	seen := make(map[string]bool)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		kind, fp, _ := strings.Cut(key, ":")
		cut := strings.LastIndexByte(fp, '_')
		if cut <= 0 {
			return nil, errors.New("排除记录的文件指纹无效，请检查数据库")
		}
		n, err := strconv.ParseInt(fp[cut+1:], 10, 64)
		if err != nil || n < 0 || strconv.FormatInt(n, 10) != fp[cut+1:] {
			return nil, errors.New("排除记录中的文件大小无效")
		}
		path, err := parser.Absolute(fp[:cut])
		if err != nil || !strings.EqualFold(path, fp[:cut]) {
			return nil, errors.New("排除记录中的路径无效")
		}
		folded := strings.ToLower(fp)
		if seen[folded] {
			continue
		}
		seen[folded] = true
		items = append(items, Source{Path: path, Size: n}.exclusion(kind))
	}
	return items, rows.Err()
}

func (s *Store) Exclusions(ctx context.Context) ([]Exclusion, error) {
	return listExclusions(ctx, s.db)
}

var ErrExclusionChanged = errors.New("排除记录已变化或编号重复，请刷新后重试")

func (s *Store) RestoreExclusions(ctx context.Context, ids []string) error {
	return s.transaction(ctx, func(tx *sql.Tx) error {
		return restoreExclusions(ctx, tx, ids, nil)
	})
}

// When enqueuing, never clear an exclusion outside the selected sources.
// Remove both historical markers so an older undo cannot mask a dismissal.
func restoreExclusions(ctx context.Context, tx *sql.Tx, ids []string, files []Source) error {
	if len(ids) == 0 || len(ids) > 500 {
		return errors.New("每次请选择 1 至 500 个排除项")
	}
	items, err := listExclusions(ctx, tx)
	if err != nil {
		return err
	}
	allowed := make(map[string]bool, len(files))
	for _, f := range files {
		allowed[strings.ToLower(f.fingerprint())] = true
	}
	index := make(map[string]string, len(items))
	for _, x := range items {
		fp := Source{Path: x.Path, Size: x.Size}.fingerprint()
		if files == nil || allowed[strings.ToLower(fp)] {
			index[x.ID] = fp
		}
	}
	for _, id := range ids {
		fp, ok := index[id]
		if !ok {
			return ErrExclusionChanged
		}
		delete(index, id)
		result, err := tx.ExecContext(ctx, `DELETE FROM scan_exclusions WHERE key COLLATE media_path IN (?,?)`, "dismissed:"+fp, "undone:"+fp)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrExclusionChanged
		}
	}
	return nil
}
