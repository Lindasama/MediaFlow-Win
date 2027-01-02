package transfer

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"os"
)

var ErrSpace = errors.New("等待磁盘空间")

type checkpoint struct {
	Source, Target, ID string
	Size, Modified     int64
}

func resumeKey(id int64) string { return fmt.Sprintf("resume:v1:%d", id) }
func (i *item) stamp(id string) checkpoint {
	return checkpoint{i.source, i.target, id, i.info.Size(), i.info.ModTime().UnixNano()}
}
func (i *item) resumable(ctx context.Context, c *claim) error {
	if c == nil || c.record.ID == 0 {
		return ErrConflict
	}
	raw, err := c.db.Setting(ctx, resumeKey(c.record.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: 断点未登记，未复用或覆盖 %s.part。请确认没有其他传输，将该文件移出媒体库后按原绑定重试", ErrConflict, i.target)
	}
	if err != nil {
		return fmt.Errorf("无法读取断点记录，保留原文件: %w", err)
	}
	var cp checkpoint
	if err = json.Unmarshal([]byte(raw), &cp); err != nil || cp.ID == "" || cp != i.stamp(cp.ID) {
		return fmt.Errorf("%w: 断点来源或目标不符", ErrConflict)
	}
	path, err := parser.ReadPath(i.target + ".part")
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	id, e := fileID(f)
	st, statErr := f.Stat()
	if err = errors.Join(e, statErr, f.Close()); err != nil {
		return err
	}
	if id != cp.ID || !st.Mode().IsRegular() || st.Size() > cp.Size {
		return fmt.Errorf("%w: 断点文件已替换", ErrConflict)
	}
	i.partial = cp
	i.offset = st.Size()
	return nil
}
func comparePrefix(ctx context.Context, a, b io.Reader, n int64) error {
	buf := make([]byte, 1<<20)
	other := make([]byte, len(buf))
	for n > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		k := min(n, int64(len(buf)))
		if _, err := io.ReadFull(a, buf[:k]); err != nil {
			return err
		}
		if _, err := io.ReadFull(b, other[:k]); err != nil {
			return err
		}
		if !bytes.Equal(buf[:k], other[:k]) {
			return fmt.Errorf("%w: 文件内容不一致，已保留现场", ErrConflict)
		}
		n -= k
	}
	return nil
}
func equalContent(ctx context.Context, from, to string, n int64) (err error) {
	a, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, a.Close()) }()
	b, err := os.Open(to)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, b.Close()) }()
	return comparePrefix(ctx, a, b, n)
}
func (i *item) openPart(ctx context.Context, src *os.File, t *fileTxn, m *meter) (*os.File, error) {
	path := i.target + ".part"
	exists := i.partial.ID != ""
	mode := os.O_CREATE | os.O_EXCL | os.O_WRONLY
	if exists {
		mode = os.O_RDWR
	}
	dst, err := os.OpenFile(path, mode, 0600)
	if err != nil {
		return nil, err
	}
	abort := func(e error) (*os.File, error) {
		e = errors.Join(e, dst.Close())
		if !exists {
			e = errors.Join(e, removeOwned(path))
		}
		return nil, e
	}
	if !i.resume || t.db == nil {
		if err = t.stage(ctx, dst); err != nil {
			return abort(err)
		}
		return dst, nil
	}
	id, err := fileID(dst)
	if err != nil {
		return abort(err)
	}
	if exists {
		info, e := dst.Stat()
		if e != nil {
			return abort(e)
		}
		if i.partial.ID != id || info.Size() != i.offset || !singleLink(dst) {
			return abort(ErrConflict)
		}
		m.Phase = "校验断点"
		m.emit()
		if err = comparePrefix(ctx, src, dst, i.offset); err != nil {
			return abort(err)
		}
		m.Resumed = i.offset
		m.Bytes += i.offset
		m.previous = m.Bytes
		m.Phase = "断点续传"
		m.emit()
	} else if id != "" {
		raw, e := json.Marshal(i.stamp(id))
		if e != nil {
			return abort(e)
		}
		if e = t.db.SaveSettings(ctx, map[string]string{resumeKey(t.log.Record.ID): string(raw)}); e != nil {
			return abort(e)
		}
	}
	clean, err := parser.Absolute(path)
	if err != nil {
		return abort(err)
	}
	if err = t.add(ctx, database.FileStep{To: clean, FileID: id, Resume: id != ""}); err != nil {
		return abort(err)
	}
	return dst, nil
}
