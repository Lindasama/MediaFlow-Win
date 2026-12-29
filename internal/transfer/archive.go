package transfer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

func archiveRoot(library string) string { return filepath.Dir(filepath.Dir(filepath.Dir(library))) }
func (e *Engine) webLibrary(p publication) string {
	return filepath.Join(e.target("WEBrip"), "Anime", "WEBrip", filepath.Base(p.lib))
}

// Artwork still used by other Serial seasons needs a separate copy.
func (t *fileTxn) copyShared(ctx context.Context, from, to string) (int64, error) {
	info, err := os.Lstat(from)
	if err != nil {
		return 0, err
	}
	i := &item{source: from, target: to, info: info}
	if err = i.copyPart(ctx, make([]byte, min(bufferSize, info.Size())), &meter{Progress: Progress{Total: info.Size()}}, t); err != nil {
		return 0, err
	}
	if err = i.verify(); err != nil {
		return 0, err
	}
	if err = i.publish(ctx, t); err != nil {
		return 0, err
	}
	return i.modified, nil
}

func (t *fileTxn) relocate(ctx context.Context, db *database.Store, key database.SeasonKey, f database.PublishedFile, dest string, shared, keep bool, protected os.FileInfo) (database.PublishedFile, error) {
	var out database.PublishedFile
	from, err := checkStamp(f, protected)
	if err != nil {
		return out, err
	}
	to, err := parser.Native(dest)
	if err != nil {
		return out, err
	}
	for _, suffix := range []string{".part", ".bak", ".undo"} {
		if _, err := parser.Native(dest + suffix); err != nil {
			return out, err
		}
		if err := absent(to + suffix); err != nil {
			return out, err
		}
	}
	err = absent(to)
	if errors.Is(err, os.ErrExist) && shared {
		// An earlier archived season can already own the show's poster and NFO.
		out, err = db.ShowAsset(ctx, dest, key)
		if err != nil {
			return out, err
		}
		if _, err = checkStamp(out, protected); err != nil {
			return out, err
		}
		if !keep {
			if _, err = parser.Native(f.Path + ".undo"); err != nil {
				return out, err
			}
			if err = t.move(ctx, from, from+".undo", f.Size, f.Modified); err != nil {
				return out, err
			}
		}
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out = database.PublishedFile{Path: dest, Size: f.Size, Modified: f.Modified}
	if keep || !strings.EqualFold(filepath.VolumeName(from), filepath.VolumeName(to)) || (len(t.log.Libraries) == 2 && !strings.EqualFold(archiveRoot(t.log.Libraries[0]), archiveRoot(t.log.Libraries[1]))) {
		out.Modified, err = t.copyShared(ctx, from, to)
		if err == nil && !keep {
			if err = equalContent(ctx, from, to, f.Size); err != nil {
				return out, err
			}
			if _, err = parser.Native(f.Path + ".undo"); err == nil {
				err = t.move(ctx, from, from+".undo", f.Size, f.Modified)
			}
		}
	} else {
		err = t.move(ctx, from, to, f.Size, f.Modified)
	}
	return out, err
}

func (e *Engine) archiveSeason(ctx context.Context, db *database.Store, key database.SeasonKey, items []publication, refresh func(string)) (err error) {
	selected := map[int64]bool{}
	protected := map[int64]os.FileInfo{}
	for i := range items {
		p := &items[i]
		protected[p.r.ID], err = e.verifyPublication(ctx, db, p)
		if err != nil {
			return err
		}
		selected[p.r.ID] = true
	}
	first := items[0]
	if e.reserve > 0 && !strings.EqualFold(e.rootFor(first.lib), e.target("WEBrip")) {
		free, err := (&Engine{root: e.target("WEBrip")}).AvailableSpace()
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, pub := range items {
			for _, f := range pub.files {
				if seen[f.Path] {
					continue
				}
				seen[f.Path] = true
				if f.Size < 0 || uint64(f.Size) > free || free-uint64(f.Size) < e.reserve {
					return ErrSpace
				}
				free -= uint64(f.Size)
			}
		}
	}
	for _, p := range items[1:] {
		if !strings.EqualFold(p.lib, first.lib) {
			return errors.New("同季存在多个作品目录，请核对后归档")
		}
	}
	txn, err := beginFiles(ctx, db, first.r, database.ArchiveFiles, first.lib, e.webLibrary(first))
	if err != nil {
		return err
	}
	for _, p := range items[1:] {
		txn.log.Members = append(txn.log.Members, p.r)
	}
	defer func() {
		if !txn.log.Committed {
			err = errors.Join(err, txn.finish())
		}
	}()
	moved := map[string]database.PublishedFile{}
	changes := make([]database.PublicationChange, len(items))
	for i, p := range items {
		dest := e.webLibrary(p)
		seasonDir := filepath.Join(dest, filepath.Base(filepath.Dir(p.r.Target)))
		if err = ensureDirectory(seasonDir, protected[p.r.ID]); err != nil {
			return err
		}
		planned := make(map[string]bool)
		for _, f := range p.files {
			planned[strings.ToLower(filepath.Join(seasonDir, filepath.Base(f.Path)))] = true
		}
		if err = checkTargetSubtitles(ctx, filepath.Join(seasonDir, filepath.Base(p.r.Target)), planned); err != nil {
			return err
		}
		changes[i] = database.PublicationChange{Record: p.r, Before: p.files, After: make([]database.PublishedFile, len(p.files))}
	}
	// Publish sidecars before videos. Each shared file is processed once.
	for _, video := range []bool{false, true} {
		for i, p := range items {
			for j, f := range p.files {
				if (j == 0) != video {
					continue
				}
				if err = ctx.Err(); err != nil {
					return err
				}
				path := strings.ToLower(f.Path)
				out, ok := moved[path]
				if !ok {
					rel, eRel := filepath.Rel(p.lib, f.Path)
					if eRel != nil || !filepath.IsLocal(rel) {
						return errors.New("非媒体库文件")
					}
					dest := filepath.Join(e.webLibrary(p), rel)
					keep := false
					for _, owner := range f.Owners {
						if !selected[owner] {
							keep = true
						}
					}
					out, err = txn.relocate(ctx, db, key, f, dest, strings.EqualFold(filepath.Dir(f.Path), p.lib), keep, protected[p.r.ID])
					if err != nil {
						return err
					}
					if _, err = checkStamp(out, protected[p.r.ID]); err != nil {
						return err
					}
					moved[path] = out
				}
				changes[i].After[j] = out
			}
		}
	}
	txn.committing = true
	if err = db.ChangePublications(ctx, changes); err != nil {
		return err
	}
	txn.log.Committed = true
	if err = txn.finish(); err != nil {
		return err
	}
	cleaned := map[string]bool{}
	for _, p := range items {
		if !cleaned[p.lib] {
			err = errors.Join(err, cleanEmpty(filepath.Dir(p.r.Target), p.lib, protected[p.r.ID]))
			refresh(p.lib)
			refresh(e.webLibrary(p))
			cleaned[p.lib] = true
		}
	}
	return err
}
