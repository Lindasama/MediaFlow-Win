package transfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/tmdb"
)

type SeasonLookup func(context.Context, string, int, int) (tmdb.Broadcast, error)
type publication struct {
	r          database.Record
	lib, group string
	files      []database.PublishedFile
}

func (e *Engine) publication(r database.Record) (publication, bool) {
	lib, err := e.library(r)
	if err != nil || r.Season <= 0 || r.Episode <= 0 || r.MetadataID <= 0 || !r.Undo || r.MediaType != "tv" {
		return publication{}, false
	}
	for _, group := range []string{"Serial", "WEBrip", "BDrip"} {
		if strings.EqualFold(filepath.Dir(lib), filepath.Join(e.root, "Anime", group)) {
			return publication{r: r, lib: lib, group: group}, true
		}
	}
	return publication{}, false
}

// Maintain runs after a publication and on a timer. A zero key selects the
// whole current library. Network lookups never hold publication locks.
func (e *Engine) Maintain(ctx context.Context, db *database.Store, key database.SeasonKey, lookup SeasonLookup, refresh func(string)) error {
	if (!e.archive && !e.upgrade) || e.layout == "legacy" || e.layout == "" {
		return nil
	}
	records, err := db.PublishedEpisodes(ctx, key)
	if err != nil {
		return err
	}
	groups := map[database.SeasonKey][]publication{}
	for _, r := range records {
		if p, ok := e.publication(r); ok {
			k := database.SeasonKey{Provider: r.Provider, ID: r.MetadataID, Season: r.Season}
			groups[k] = append(groups[k], p)
		}
	}
	var failures error
	for k, items := range groups {
		if ctx.Err() != nil {
			return errors.Join(failures, ctx.Err())
		}
		serial, bd, lower := false, false, false
		for _, p := range items {
			serial = serial || p.group == "Serial"
			bd = bd || p.group == "BDrip"
			lower = lower || p.group != "BDrip"
		}
		count := 0
		if e.archive && serial {
			b, err := lookup(ctx, k.Provider, k.ID, k.Season)
			if err != nil {
				failures = errors.Join(failures, fmt.Errorf("%s S%02d 放送状态: %w", items[0].r.Title, k.Season, err))
			} else if (b.Ended && !b.Airing || k.Provider == "tmdb" && b.FinalePending) && b.Count > 0 && b.Count <= 9999 && b.Count <= len(items) {
				count = b.Count
			}
		}
		if count == 0 && !(e.upgrade && bd && lower) {
			continue
		}
		if err := e.maintainSeason(ctx, db, k, items, count, refresh); err != nil {
			failures = errors.Join(failures, fmt.Errorf("%s S%02d: %w", items[0].r.Title, k.Season, err))
		}
	}
	return failures
}

// Acquire the same two locks in the same order as TransferRecord and Undo.
func (e *Engine) lockLibraries(ctx context.Context, items []publication) (func(), error) {
	names := map[string]string{}
	for _, p := range items {
		names[strings.ToLower(p.lib)] = p.lib
		if p.group == "Serial" {
			names[strings.ToLower(e.webLibrary(p))] = e.webLibrary(p)
		}
	}
	var paths []string
	for path := range names {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	var unlock []func()
	release := func() {
		for i := len(unlock) - 1; i >= 0; i-- {
			unlock[i]()
		}
	}
	for _, record := range []bool{true, false} {
		for _, name := range paths {
			path := names[name]
			if record {
				rel, err := filepath.Rel(e.root, path)
				if err != nil {
					release()
					return nil, err
				}
				path = "record:" + rel
			}
			free, err := acquire(ctx, path)
			if err != nil {
				release()
				return nil, err
			}
			unlock = append(unlock, free)
		}
	}
	return release, nil
}

func (e *Engine) maintainSeason(ctx context.Context, db *database.Store, key database.SeasonKey, items []publication, count int, refresh func(string)) error {
	unlock, err := e.lockLibraries(ctx, items)
	if err != nil {
		return err
	}
	defer unlock()
	current, err := db.PublishedEpisodes(ctx, key)
	if err != nil {
		return err
	}
	n := 0
	for _, r := range current {
		if _, ok := e.publication(r); !ok {
			continue
		}
		if n >= len(items) || items[n].r.ID != r.ID || items[n].r.Target != r.Target {
			return nil
		}
		n++
	}
	if n != len(items) {
		return nil
	}
	byEpisode := map[int][]publication{}
	for _, p := range items {
		byEpisode[p.r.Episode] = append(byEpisode[p.r.Episode], p)
	}
	var failures error
	covered := len(byEpisode) == count && count > 0
	var move []publication
	for ep, versions := range byEpisode {
		if ep > count {
			covered = false
		}
		var discs, web []publication
		for _, p := range versions {
			if p.group == "BDrip" {
				discs = append(discs, p)
			} else {
				web = append(web, p)
			}
		}
		if e.upgrade && len(discs) == 1 && len(web) == 1 {
			old, newBD := web[0], discs[0]
			if err := e.retire(ctx, db, &old, &newBD); err != nil {
				failures = errors.Join(failures, fmt.Errorf("E%02d 蓝光洗版: %w", ep, err))
				covered = false
				continue
			}
			refresh(old.lib)
			refresh(newBD.lib)
			versions = discs
			byEpisode[ep] = discs
			web = nil
		}
		if len(web) > 1 || len(discs) > 1 {
			covered = false
			continue
		}
		for _, p := range versions {
			if p.group == "Serial" {
				move = append(move, p)
			}
		}
	}
	if !covered || len(move) == 0 {
		return failures
	}
	// Re-read receipts after retiring owners of shared show files.
	for _, versions := range byEpisode {
		for _, p := range versions {
			if p.group == "Serial" {
				continue
			}
			if _, err := e.verifyPublication(ctx, db, &p); err != nil {
				return errors.Join(failures, err)
			}
		}
	}
	return errors.Join(failures, e.archiveSeason(ctx, db, key, move, refresh))
}

func checkStamp(f database.PublishedFile, protected os.FileInfo) (string, error) {
	path, err := parser.ReadPathOutside(f.Path, protected)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() != f.Size || info.ModTime().UnixNano() != f.Modified {
		return "", fmt.Errorf("入库文件已修改，保留原件: %s", filepath.Base(f.Path))
	}
	return path, nil
}

func (e *Engine) verifyPublication(ctx context.Context, db *database.Store, p *publication) (os.FileInfo, error) {
	r := p.r
	src, err := parser.Absolute(r.Source)
	if err != nil {
		return nil, err
	}
	if overlap(filepath.Dir(src), p.lib) || overlap(filepath.Dir(src), e.webLibrary(*p)) {
		return nil, errors.New("下载目录与媒体库重叠")
	}
	var protected os.FileInfo
	parent, err := parser.ReadPath(filepath.Dir(src))
	if err == nil {
		protected, err = os.Stat(parent)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	files, err := db.Files(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	if len(files) < 1 || !strings.EqualFold(files[0].Path, r.Target) || files[0].Size != r.Size || len(files[0].Owners) != 1 || files[0].Owners[0] != r.ID {
		return nil, errors.New("入库视频归属已变化")
	}
	for _, f := range files {
		clean, err := parser.Absolute(f.Path)
		if err != nil || !strings.EqualFold(clean, f.Path) || !parser.Within(p.lib, clean) || !allowedFile(r, p.lib, clean) || len(f.Owners) > 1 && !strings.EqualFold(filepath.Dir(clean), p.lib) {
			return nil, errors.New("非独占分集或无效的入库清单")
		}
		if _, err := checkStamp(f, protected); err != nil {
			return nil, err
		}
	}
	p.files = files
	return protected, nil
}

func (e *Engine) retire(ctx context.Context, db *database.Store, old, bd *publication) error {
	if _, err := e.verifyPublication(ctx, db, bd); err != nil {
		return err
	}
	if _, err := e.verifyPublication(ctx, db, old); err != nil {
		return err
	}
	return e.removeBundle(ctx, old.r, old.lib, old.files, func() error {
		if _, err := checkStamp(bd.files[0], nil); err != nil {
			return err
		}
		return db.ChangePublications(ctx, []database.PublicationChange{{Record: old.r, Before: old.files}})
	})
}
