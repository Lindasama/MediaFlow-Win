package transfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

// A log spans both renames and the SQLite commit. Do not roll back an
// uncertain commit until SQLite can tell us which version owns the files.
type fileTxn struct {
	db         *database.Store
	log        database.FileJournal
	committing bool
}

func beginFiles(ctx context.Context, db *database.Store, r database.Record, kind string, libs ...string) (*fileTxn, error) {
	t := &fileTxn{db: db, log: database.FileJournal{Record: r, Kind: kind, Libraries: libs}}
	if db != nil {
		if err := db.BeginFiles(ctx, &t.log); err != nil {
			return nil, err
		}
	}
	return t, nil
}

func (t *fileTxn) save(ctx context.Context) error {
	if t.db == nil {
		return nil
	}
	return t.db.SaveFiles(ctx, &t.log)
}

func (t *fileTxn) add(ctx context.Context, s database.FileStep) error {
	t.log.Steps = append(t.log.Steps, s)
	if err := t.save(ctx); err != nil {
		t.log.Steps = t.log.Steps[:len(t.log.Steps)-1]
		return err
	}
	return nil
}

// Called only after O_EXCL succeeds, before the first byte is written.
func (t *fileTxn) stage(ctx context.Context, f *os.File) error {
	path, err := parser.Absolute(f.Name())
	if err != nil {
		return err
	}
	id, err := fileID(f)
	if err != nil {
		return err
	}
	return t.add(ctx, database.FileStep{To: path, FileID: id})
}

func (t *fileTxn) move(ctx context.Context, from, to string, size, modified int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a, err := parser.Absolute(from)
	if err != nil {
		return err
	}
	b, err := parser.Absolute(to)
	if err != nil {
		return err
	}
	if err = absent(to); err != nil {
		return err
	}
	s := database.FileStep{From: a, To: b, Size: size, Modified: modified}
	if err = matchStep(from, s); err != nil {
		return err
	}
	if err = t.add(ctx, s); err != nil {
		return err
	}
	if err = renameNew(from, to); err != nil {
		return err
	}
	return matchStep(to, s)
}

func matchStep(path string, s database.FileStep) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != s.Size || info.ModTime().UnixNano() != s.Modified {
		return fmt.Errorf("%w，文件已修改，保留现场 %s", ErrConflict, filepath.Base(path))
	}
	return nil
}

func (t *fileTxn) reverse(s database.FileStep, restarting bool) error {
	to, err := parser.Native(s.To)
	if err != nil {
		return err
	}
	if s.From == "" {
		f, err := os.Open(to)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		id, err := fileID(f)
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
		if id != s.FileID || restarting && id == "" {
			return fmt.Errorf("临时文件归属不明确，已保留 %s", s.To)
		}
		if s.Resume && s.FileID != "" {
			return nil
		}
		return removeOwned(to)
	}
	from, err := parser.Native(s.From)
	if err != nil {
		return err
	}
	// A stop between logging and moving, or after reversing and before
	// popping the log, leaves the original path and stamp intact.
	if err = matchStep(from, s); err == nil {
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = matchStep(to, s); err != nil {
		return err
	}
	return renameNew(to, from)
}

func (t *fileTxn) cleanup() error {
	// Check all of the published files before disposing of any old version.
	for _, s := range t.log.Steps {
		if s.From == "" || s.To == s.From+".bak" || s.To == s.From+".undo" {
			continue
		}
		path, err := parser.Native(s.To)
		if err != nil {
			return err
		}
		if err = matchStep(path, s); err != nil {
			return err
		}
	}
	for _, s := range t.log.Steps {
		if s.To != s.From+".bak" && s.To != s.From+".undo" {
			continue
		}
		path, err := parser.Native(s.To)
		if err != nil {
			return err
		}
		if err = matchStep(path, s); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err = removeOwned(path); err != nil {
			return err
		}
	}
	return nil
}

func (t *fileTxn) settle(ctx context.Context, restarting bool) error {
	if t.log.Committed {
		if err := t.cleanup(); err != nil {
			return err
		}
	} else {
		for n := len(t.log.Steps) - 1; n >= 0; n-- {
			if err := t.reverse(t.log.Steps[n], restarting); err != nil {
				return err
			}
			t.log.Steps = t.log.Steps[:n]
			if err := t.save(ctx); err != nil {
				return err
			}
		}
	}
	if t.db == nil {
		return nil
	}
	return t.db.EndFiles(ctx, t.log.Record.ID, restarting && !t.log.Committed && t.log.Kind == database.PublishFiles)
}

func (t *fileTxn) finish() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if t.committing && !t.log.Committed && t.db != nil {
		committed, err := t.db.FilesCommitted(ctx, t.log.Record.ID)
		if err != nil {
			return fmt.Errorf("暂无法确认数据库提交结果，已保留文件操作日志: %w", err)
		}
		t.log.Committed = committed
	}
	return t.settle(ctx, false)
}

// Validate every logged path against the original work, current destination
// and source directory before applying even the first recovery action.
func (e *Engine) validateLog(op database.FileJournal) error {
	invalid := errors.New("文件操作日志与当前媒体库不符，已保留现场")
	if op.Kind == database.RebindFiles {
		if op.Replacement == nil || op.Replacement.ID != op.Record.ID || op.Replacement.Source != op.Record.Source || len(op.Libraries) != 2 {
			return invalid
		}
		old := database.FileJournal{Kind: database.RemoveFiles, Record: op.Record, Libraries: op.Libraries[:1]}
		next := database.FileJournal{Kind: database.PublishFiles, Record: *op.Replacement, Libraries: op.Libraries[1:]}
		for _, step := range op.Steps {
			if step.From != "" && step.To == step.From+".undo" {
				old.Steps = append(old.Steps, step)
			} else {
				next.Steps = append(next.Steps, step)
			}
		}
		return errors.Join(e.validateLog(old), e.validateLog(next))
	}
	if op.Kind == database.BatchRemove {
		// Each undo step must be justified by a specific member, even for a
		// work spanning several seasons and more than one edition directory.
		matched := make([]bool, len(op.Steps))
		libs := map[string]bool{}
		for _, r := range append([]database.Record{op.Record}, op.Members...) {
			dir, err := e.library(r)
			if err != nil {
				return err
			}
			if len(op.Steps) > 0 && (r.Provider != op.Record.Provider || r.MetadataID != op.Record.MetadataID) {
				return invalid
			}
			for _, src := range e.sources {
				if overlap(src, dir) {
					return invalid
				}
			}
			libs[dir] = true
			sub := database.FileJournal{Kind: database.RemoveFiles, Record: r, Libraries: []string{dir}}
			for i, s := range op.Steps {
				if !matched[i] && parser.Within(dir, s.From) && allowedFile(r, dir, s.From) {
					sub.Steps = append(sub.Steps, s)
					matched[i] = true
				}
			}
			if err = e.validateLog(sub); err != nil {
				return err
			}
		}
		if len(op.Libraries) != len(libs) {
			return invalid
		}
		for _, dir := range op.Libraries {
			if !libs[dir] {
				return invalid
			}
			delete(libs, dir)
		}
		for _, ok := range matched {
			if !ok {
				return invalid
			}
		}
		return nil
	}
	lib, err := e.library(op.Record)
	if err != nil {
		return err
	}
	if len(op.Libraries) < 1 || !strings.EqualFold(lib, op.Libraries[0]) {
		return invalid
	}
	var dest string
	switch op.Kind {
	case database.ArchiveFiles:
		dest = e.webLibrary(publication{lib: lib})
		if len(op.Libraries) != 2 || !strings.EqualFold(dest, op.Libraries[1]) || !strings.EqualFold(filepath.Dir(lib), filepath.Join(e.rootFor(lib), "Anime", "Serial")) {
			return invalid
		}
	case database.PublishFiles, database.RepairFiles, database.RemoveFiles, database.StashFiles, database.RestoreFiles, database.PurgeFiles:
		if len(op.Libraries) != 1 || len(op.Members) != 0 {
			return invalid
		}
	default:
		return invalid
	}
	records := append([]database.Record{op.Record}, op.Members...)
	var protected []os.FileInfo
	for _, r := range records {
		dir, err := e.library(r)
		if err != nil || !strings.EqualFold(dir, lib) || r.Season != op.Record.Season {
			return invalid
		}
		src, err := parser.Absolute(r.Source)
		if err != nil || overlap(filepath.Dir(src), lib) || dest != "" && overlap(filepath.Dir(src), dest) {
			return invalid
		}
		parent, err := parser.ReadPath(filepath.Dir(src))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		info, err := os.Stat(parent)
		if err != nil {
			return err
		}
		protected = append(protected, info)
	}
	for _, s := range op.Steps {
		base := s.From
		switch {
		case op.Kind == database.StashFiles || op.Kind == database.RestoreFiles || op.Kind == database.PurgeFiles:
			base = originalHoldPath(op, lib, s)
			if base == "" {
				return invalid
			}
		case s.From == "" && strings.HasSuffix(s.To, ".part") && op.Kind != database.RemoveFiles:
			base = strings.TrimSuffix(s.To, ".part")
		case s.From == s.To+".part" && op.Kind != database.RemoveFiles:
			base = s.To
		case s.To == s.From+".bak" && (op.Kind == database.PublishFiles || op.Kind == database.RepairFiles && artFile(s.From)):
		case s.To == s.From+".undo" && op.Kind != database.PublishFiles && op.Kind != database.RepairFiles:
		case dest != "" && parser.Within(lib, s.From):
			rel, err := filepath.Rel(lib, s.From)
			if err != nil || !filepath.IsLocal(rel) || filepath.Join(dest, rel) != s.To {
				return invalid
			}
		default:
			return invalid
		}
		if dest != "" && parser.Within(dest, base) {
			rel, err := filepath.Rel(dest, base)
			if err != nil || !filepath.IsLocal(rel) {
				return invalid
			}
			base = filepath.Join(lib, rel)
		}
		allowed := false
		for _, r := range records {
			if allowedFile(r, lib, base) {
				allowed = true
				break
			}
		}
		if !allowed || !parser.Within(lib, base) {
			return invalid
		}
		for _, p := range []string{s.From, s.To} {
			if p == "" {
				continue
			}
			clean, err := parser.Absolute(p)
			if err != nil || clean != p || !parser.Within(lib, p) && (dest == "" || !parser.Within(dest, p)) {
				return invalid
			}
			if _, err = parser.ReadPath(filepath.Dir(p)); err != nil {
				return err
			}
			for _, src := range protected {
				if _, err = parser.ReadPathOutside(filepath.Dir(p), src); err != nil {
					return err
				}
			}
			if _, err = parser.ReadPath(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// Recover runs before any workers, scanners or maintenance jobs start.
// An unavailable share must not prevent other libraries from starting.
func (e *Engine) Recover(ctx context.Context, db *database.Store) error {
	ops, err := db.FileJournals(ctx)
	if err != nil {
		return err
	}
	var failures error
	for _, op := range ops {
		if err = ctx.Err(); err != nil {
			return errors.Join(failures, err)
		}
		if err = e.validateLog(op); err == nil {
			t := fileTxn{db: db, log: op}
			err = t.settle(ctx, true)
		}
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("任务 %d 恢复失败: %w", op.Record.ID, err))
		}
	}
	return failures
}
