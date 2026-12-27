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

func (e *Engine) webLibrary(p publication) string {
	return filepath.Join(e.root, "Anime", "WEBrip", filepath.Base(p.lib))
}

// File operations stay on the same volume. Never merge directories wholesale:
// a season can contain unmanaged subtitles or another release.
type archiveTxn struct {
	undo     []func() error
	obsolete []string
}

func (t *archiveTxn) move(from, to string) error {
	if err := absent(to); err != nil {
		return err
	}
	if err := os.Rename(from, to); err != nil {
		return err
	}
	t.undo = append(t.undo, func() error {
		if err := absent(from); err != nil {
			return err
		}
		return os.Rename(to, from)
	})
	return nil
}

// Artwork still used by other Serial seasons needs a separate copy.
func (t *archiveTxn) copyShared(ctx context.Context, from, to string) (int64, error) {
	info, err := os.Lstat(from)
	if err != nil {
		return 0, err
	}
	i := &item{source: from, target: to, info: info}
	t.undo = append(t.undo, func() error {
		if i.staged {
			return removeOwned(to + ".part")
		}
		if i.published {
			return removeOwned(to)
		}
		return nil
	})
	if err = i.copyPart(ctx, make([]byte, min(bufferSize, info.Size())), &meter{Progress: Progress{Total: info.Size()}}); err != nil {
		return 0, err
	}
	if err = i.verify(); err != nil {
		return 0, err
	}
	if err = i.publish(); err != nil {
		return 0, err
	}
	return i.modified, nil
}

func (t *archiveTxn) relocate(ctx context.Context, db *database.Store, key database.SeasonKey, f database.PublishedFile, dest string, shared, keep bool, protected os.FileInfo) (database.PublishedFile, error) {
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
			if err = t.move(from, from+".undo"); err != nil {
				return out, err
			}
			t.obsolete = append(t.obsolete, from+".undo")
		}
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out = database.PublishedFile{Path: dest, Size: f.Size, Modified: f.Modified}
	if keep {
		out.Modified, err = t.copyShared(ctx, from, to)
	} else {
		err = t.move(from, to)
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
	var txn archiveTxn
	committed := false
	defer func() {
		if !committed {
			for i := len(txn.undo) - 1; i >= 0; i-- {
				err = errors.Join(err, txn.undo[i]())
			}
		}
	}()
	moved := map[string]database.PublishedFile{}
	changes := make([]database.PublicationChange, len(items))
	for i, p := range items {
		dest := e.webLibrary(p)
		if err = ensureDirectory(filepath.Join(dest, filepath.Base(filepath.Dir(p.r.Target))), protected[p.r.ID]); err != nil {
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
	if err = db.ChangePublications(ctx, changes); err != nil {
		return err
	}
	committed = true
	for _, path := range txn.obsolete {
		err = errors.Join(err, removeOwned(path))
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
