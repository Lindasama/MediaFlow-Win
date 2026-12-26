package transfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

// Episodes of a show share tvshow.nfo, poster.jpg and fanart.jpg.
// Serialize those commits, without blocking unrelated shows or retry timers.
var active sync.Map

func acquire(ctx context.Context, dir string) (func(), error) {
	key := strings.ToLower(dir)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		done := make(chan struct{})
		other, loaded := active.LoadOrStore(key, done)
		if !loaded {
			return func() { active.Delete(key); close(done) }, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-other.(chan struct{}):
		}
	}
}

// Check each ancestor before creating a child. MkdirAll alone would follow
// a junction and could write outside the NAS tree before validation.
func ensureDirectory(path string, sourceDir os.FileInfo) error {
	native, err := parser.Native(path)
	if err != nil {
		return err
	}
	info, err := os.Lstat(native)
	if errors.Is(err, os.ErrNotExist) {
		parent := filepath.Dir(path)
		if parent == path {
			return err
		}
		if err = ensureDirectory(parent, sourceDir); err != nil {
			return err
		}
		if err = os.Mkdir(native, 0755); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err = os.Lstat(native)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("unsafe target directory: %s", path)
	}
	_, err = parser.ReadPathOutside(path, sourceDir)
	return err
}

func absent(path string) error {
	_, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return &os.PathError{Op: "refuse overwrite", Path: path, Err: os.ErrExist}
}

func (i *item) backup() error {
	info, err := os.Lstat(i.target)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unsafe existing target: %s", i.target)
	}
	bak := i.target + ".bak"
	if err = absent(bak); err != nil {
		return err
	}
	if err = os.Rename(i.target, bak); err != nil {
		return err
	}
	i.backedUp = true
	return nil
}

func (i *item) publish() error {
	if err := absent(i.target); err != nil {
		return err
	}
	if err := os.Rename(i.target+".part", i.target); err != nil {
		return err
	}
	i.staged = false
	i.published = true
	return nil
}

// Roll back only files created or moved by this attempt. Restore the original
// video last. A conflicting new file must leave the backup intact for recovery.
func (b *bundle) rollback() error {
	var result error
	for n := len(b.items) - 1; n >= 0; n-- {
		i := b.items[n]
		if i.staged {
			result = errors.Join(result, removeOwned(i.target+".part"))
		}
		if i.published {
			result = errors.Join(result, removeOwned(i.target))
		}
		if i.backedUp {
			err := absent(i.target)
			if err == nil {
				err = os.Rename(i.target+".bak", i.target)
			}
			if err != nil {
				result = errors.Join(result, fmt.Errorf("restore %s.bak: %w", i.target, err))
			}
		}
	}
	return result
}

func removeOwned(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

var ErrBusy = errors.New("target video is in use")

// Result distinguishes a committed video from non-fatal backup cleanup errors.
// Paths are unprefixed UNC paths suitable for SQLite and the Emby client.
type Result struct {
	manifest        []database.PublishedFile
	Target, Library string
	Files           []string
	CleanupErr      error
}

func (b *bundle) attempt(ctx context.Context, report func(Progress), verify func() error) (result Result, err error) {
	release, err := acquire(ctx, b.library)
	if err != nil {
		return result, err
	}
	defer release()
	sourceDir, err := os.Stat(filepath.Dir(b.items[0].source))
	if err != nil {
		return result, err
	}
	if err = ensureDirectory(filepath.Dir(b.video), sourceDir); err != nil {
		return result, err
	}
	for _, i := range b.items {
		if err = absent(i.target + ".part"); err != nil {
			return result, err
		}
		if err = absent(i.target + ".bak"); err != nil {
			return result, err
		}
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	video := b.items[0]
	if err = video.backup(); err != nil {
		// ERROR_SHARING_VIOLATION and ERROR_LOCK_VIOLATION, including LinkError.
		if errors.Is(err, syscall.Errno(32)) || errors.Is(err, syscall.Errno(33)) {
			return result, errors.Join(ErrBusy, err)
		}
		return result, err
	}
	defer func() {
		if !video.published {
			err = errors.Join(err, b.rollback())
		}
	}()
	start := time.Now()
	meter := &meter{Progress: Progress{Target: b.video, Total: b.total, Status: database.Transferring}, start: start, last: start, report: report}
	meter.emit()
	buf := make([]byte, bufferSize)
	for _, i := range b.items {
		if err = i.copyPart(ctx, buf, meter); err != nil {
			return result, err
		}
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	if verify != nil {
		if err = verify(); err != nil {
			return result, err
		}
	}
	meter.Status = database.Verifying
	meter.emit()
	paths := make([]string, 0, len(b.items))
	for _, i := range b.items {
		path, parseErr := parser.Absolute(i.target)
		if parseErr != nil {
			return result, parseErr
		}
		paths = append(paths, path)
	}
	for _, i := range b.items[1:] {
		if err = ctx.Err(); err != nil {
			return result, err
		}
		if err = i.verify(); err != nil {
			return result, err
		}
		if err = i.backup(); err != nil {
			return result, err
		}
		if err = i.publish(); err != nil {
			return result, err
		}
	}
	if err = video.verify(); err != nil {
		return result, err
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	if err = video.publish(); err != nil {
		return result, err
	}
	result = Result{Target: b.video, Library: b.library, Files: paths}
	for index, i := range b.items {
		result.manifest = append(result.manifest, database.PublishedFile{Path: paths[index], Size: i.info.Size(), Modified: i.modified})
		if i.backedUp {
			result.CleanupErr = errors.Join(result.CleanupErr, removeOwned(i.target+".bak"))
		}
	}
	meter.Status = database.Completed
	meter.Percent = 100
	meter.Elapsed = time.Since(start)
	meter.Remaining = 0
	meter.emit()
	return result, nil
}
