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

var ErrConflict = errors.New("目标冲突，已保留原件，请人工确认")
var ErrRecovery = errors.New("文件操作未完成，请检查媒体库并重启服务恢复")

// Check the entire bundle before the first rename, including shared artwork.
// An untracked transfer cannot establish ownership of an existing file.
func (b *bundle) preflight(ctx context.Context, c *claim) error {
	return b.checkFiles(ctx, c, true, true)
}

func (b *bundle) checkFiles(ctx context.Context, c *claim, dirExists, allowExternal bool) error {
	planned := map[string]bool{}
	var keep map[*item]bool
	for _, i := range b.items {
		path, err := parser.Absolute(i.target)
		if err != nil {
			return err
		}
		planned[strings.ToLower(path)] = true
		for _, suffix := range []string{".part", ".bak", ".undo"} {
			native, err := parser.Native(path + suffix)
			if err != nil {
				return err
			}
			if err = absent(native); err != nil {
				if errors.Is(err, os.ErrExist) && suffix == ".part" && i.resume {
					if err = i.resumable(ctx, c); err != nil {
						return err
					}
					continue
				}
				if errors.Is(err, os.ErrExist) {
					return fmt.Errorf("发现未清理的临时文件，已保留现场，请核对后重试: %w", err)
				}
				return err
			}
		}
		shared := filepath.Dir(path) == b.library && (artFile(path) || filepath.Base(path) == "tvshow.nfo" || filepath.Base(path) == "movie.nfo")
		if c != nil {
			i.prior, err = c.db.PriorFile(ctx, path, c.record, shared)
			if errors.Is(err, database.ErrOwnership) {
				return fmt.Errorf("%w: %s (%v)", ErrConflict, path, err)
			}
			if err != nil {
				return err
			}
		}
		info, err := os.Lstat(i.target)
		if errors.Is(err, os.ErrNotExist) && i.prior.Path == "" {
			continue
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil && i.prior.Path != "" && info.Mode().IsRegular() && info.Size() == i.prior.Size && info.ModTime().UnixNano() == i.prior.Modified && artFile(path) {
			reuse, checkErr := keepExistingArt(path, i.source)
			if checkErr != nil {
				return checkErr
			}
			if reuse {
				if keep == nil {
					keep = make(map[*item]bool)
				}
				keep[i] = true
				b.reused = append(b.reused, i.prior)
				continue
			}
		}
		if err != nil || i.prior.Path == "" || !info.Mode().IsRegular() || info.Size() != i.prior.Size || info.ModTime().UnixNano() != i.prior.Modified {
			// Only a new video can coexist with external work-level metadata
			// or an existing, unclaimed thumbnail for that exact episode.
			// Never relax replacement, rebind, episode NFO, or subtitle checks.
			externalThumb := c != nil && i.prior.Path == "" && strings.HasSuffix(path, "-thumb.jpg") && allowedFile(c.record, b.library, path)
			if allowExternal && c != nil && (shared || externalThumb) && b.items[0].prior.Path == "" && err == nil && info.Mode().IsRegular() && info.Size() > 0 {
				if keep == nil {
					keep = make(map[*item]bool)
				}
				keep[i] = true
				b.preserved = append(b.preserved, database.PublishedFile{Path: path, Size: info.Size(), Modified: info.ModTime().UnixNano()})
				if i.prior.Path != "" {
					b.superseded = append(b.superseded, i.prior)
				}
				continue
			}
			return fmt.Errorf("%w: %s 缺少有效清单或已被修改", ErrConflict, path)
		}
	}
	if len(keep) > 0 {
		if err := b.checkPreserved(c.record); err != nil {
			return err
		}
		write := b.items[:0]
		for _, i := range b.items {
			if keep[i] {
				b.total -= i.info.Size()
			} else {
				write = append(write, i)
			}
		}
		b.items = write
	}
	if old := b.items[0].prior; old.Path != "" {
		files, err := c.db.Files(ctx, old.Owners[0])
		if err != nil {
			return err
		}
		for _, f := range files {
			if planned[strings.ToLower(f.Path)] {
				continue
			}
			// Optional art may no longer be offered, or downloads may be
			// disabled. Keep its receipt only for the same verified release.
			if allowExternal && supplementalFile(f.Path) && allowedFile(c.record, b.library, f.Path) {
				shared := strings.EqualFold(filepath.Dir(f.Path), b.library)
				prior, err := c.db.PriorFile(ctx, f.Path, c.record, shared)
				if err != nil {
					return err
				}
				if prior.Path == "" || prior.Size != f.Size || prior.Modified != f.Modified {
					return ErrConflict
				}
				native, err := checkStamp(prior, nil)
				if err != nil {
					return fmt.Errorf("%w: %s (%v)", ErrConflict, f.Path, err)
				}
				for _, suffix := range []string{".part", ".bak", ".undo"} {
					if err = absent(native + suffix); err != nil {
						return err
					}
				}
				b.reused = append(b.reused, prior)
				continue
			}
			if len(f.Owners) == 1 {
				return fmt.Errorf("%w: 新版本缺少原配套文件 %s", ErrConflict, f.Path)
			}
		}
	}
	if !dirExists {
		return nil
	}
	return checkTargetSubtitles(ctx, b.video, planned)
}

func (i *item) backup(ctx context.Context, t *fileTxn) error {
	if i.prior.Path == "" {
		return absent(i.target)
	}
	return t.move(ctx, i.target, i.target+".bak", i.prior.Size, i.prior.Modified)
}

func (i *item) publish(ctx context.Context, t *fileTxn) error {
	return t.move(ctx, i.target+".part", i.target, i.info.Size(), i.modified)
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

func (b *bundle) attempt(ctx context.Context, report func(Progress), c *claim) (result Result, err error) {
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
	var db *database.Store
	var r database.Record
	if c != nil {
		c.record.Target = b.video
		db, r = c.db, c.record
	}
	if err = b.preflight(ctx, c); err != nil {
		return result, err
	}
	if b.reserve > 0 {
		available, spaceErr := (&Engine{root: b.library}).AvailableSpace()
		if spaceErr != nil {
			return result, spaceErr
		}
		if available < uint64(b.total-b.items[0].offset)+b.reserve {
			return result, ErrSpace
		}
	}
	t, err := beginFiles(ctx, db, r, database.PublishFiles, b.library)
	if err != nil {
		return result, err
	}
	defer func() {
		cleanup := t.finish()
		if t.log.Committed {
			result.CleanupErr = cleanup
		} else if cleanup != nil {
			err = fmt.Errorf("%w (%v): %v", ErrRecovery, err, cleanup)
		} else {
			result = Result{}
		}
	}()
	video := b.items[0]
	if err = video.backup(ctx, t); err != nil {
		if errors.Is(err, syscall.Errno(32)) || errors.Is(err, syscall.Errno(33)) {
			return result, errors.Join(ErrBusy, err)
		}
		return result, err
	}
	start := time.Now()
	meter := &meter{Progress: Progress{Target: b.video, Total: b.total, Status: database.Transferring}, start: start, last: start, report: report}
	meter.emit()
	buf := make([]byte, bufferSize)
	for _, i := range b.items {
		if err = i.copyPart(ctx, buf, meter, t); err != nil {
			return result, err
		}
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	if c != nil {
		if err = db.Transition(ctx, r.ID, database.Transferring, database.Verifying, ""); err != nil {
			return result, err
		}
		c.record.Status = database.Verifying
	}
	meter.Phase = ""
	meter.Status = database.Verifying
	meter.emit()
	if err = b.checkPreserved(r); err != nil {
		return result, err
	}
	for _, i := range b.items {
		if err = i.verify(); err != nil {
			return result, err
		}
		path, parseErr := parser.Absolute(i.target)
		if parseErr != nil {
			return result, parseErr
		}
		result.Files = append(result.Files, path)
		result.manifest = append(result.manifest, database.PublishedFile{Path: path, Size: i.info.Size(), Modified: i.modified})
	}
	for _, f := range b.reused {
		if _, err = checkStamp(f, sourceDir); err != nil {
			return result, err
		}
		result.manifest = append(result.manifest, f)
		result.Files = append(result.Files, f.Path)
	}
	for _, i := range b.items[1:] {
		if err = i.backup(ctx, t); err != nil {
			return result, err
		}
		if err = i.publish(ctx, t); err != nil {
			return result, err
		}
	}
	if err = video.verify(); err != nil {
		return result, err
	}
	if err = video.publish(ctx, t); err != nil {
		return result, err
	}
	result.Target, result.Library = b.video, b.library
	if db != nil {
		finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		t.committing = true
		if err = db.CompleteWithArt(finish, r.ID, b.video, b.pendingArt, result.manifest, b.superseded...); err != nil {
			return result, fmt.Errorf("入库登记失败: %w", err)
		}
	}
	t.log.Committed = true
	meter.Status = database.Completed
	meter.Percent = 100
	meter.Elapsed = time.Since(start)
	meter.Remaining = 0
	meter.emit()
	return result, nil
}
