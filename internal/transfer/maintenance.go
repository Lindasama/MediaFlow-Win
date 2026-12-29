package transfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mediaflow/internal/config"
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
	if !r.Undo {
		return publication{}, false
	}
	return e.animeEdition(r)
}

func (e *Engine) animeEdition(r database.Record) (publication, bool) {
	lib, err := e.library(r)
	if err != nil || r.Season <= 0 || r.Episode <= 0 || r.MetadataID <= 0 || r.MediaType != "tv" {
		return publication{}, false
	}
	for _, group := range []string{"Serial", "WEBrip", "BDrip"} {
		if strings.EqualFold(filepath.Dir(lib), filepath.Join(e.rootFor(lib), "Anime", group)) {
			return publication{r: r, lib: lib, group: group}, true
		}
	}
	return publication{}, false
}

func (e *Engine) seasonGroups(ctx context.Context, db *database.Store, key database.SeasonKey) (map[database.SeasonKey][]publication, error) {
	records, err := db.PublishedEpisodes(ctx, key)
	if err != nil {
		return nil, err
	}
	groups := map[database.SeasonKey][]publication{}
	for _, r := range records {
		if p, ok := e.publication(r); ok {
			k := database.SeasonKey{Provider: r.Provider, ID: r.MetadataID, Season: r.Season}
			groups[k] = append(groups[k], p)
		}
	}
	return groups, nil
}

// A single-key publication supplies a broadcast snapshot from the scrape.
// Timed passes only query providers when auto-archive needs a decision.
func (e *Engine) Maintain(ctx context.Context, db *database.Store, key database.SeasonKey, lookup SeasonLookup, refresh func(string)) error {
	var cleanup error
	if key.ID == 0 && e.retention > 0 && e.layout != "" && e.layout != "legacy" {
		cleanup = e.expireEditions(ctx, db, refresh)
	}
	if e.layout == "legacy" || e.layout == "" || key.ID == 0 && !e.archive && !e.upgrade {
		return cleanup
	}
	groups, err := e.seasonGroups(ctx, db, key)
	if err != nil {
		return err
	}
	failures := cleanup
	for k, items := range groups {
		if ctx.Err() != nil {
			return errors.Join(failures, ctx.Err())
		}
		if err := e.checkSeason(ctx, db, k, items, lookup, refresh, key.ID > 0, nil); err != nil {
			failures = errors.Join(failures, fmt.Errorf("%s S%02d: %w", items[0].r.Title, k.Season, err))
		}
	}
	return failures
}

func finished(provider string, b tmdb.Broadcast) bool {
	return b.Count > 0 && b.Count <= 9999 && (b.Ended && !b.Airing || provider == "tmdb" && b.FinalePending)
}

// Manual rechecks have a pause callback. They inspect every receipt even
// when automation is disabled. No network request holds a publication lock.
func (e *Engine) checkSeason(ctx context.Context, db *database.Store, k database.SeasonKey, items []publication, lookup SeasonLookup, refresh func(string), probe bool, paused func() bool) error {
	serial, bd, lower := false, false, false
	for _, p := range items {
		serial = serial || p.group == "Serial"
		bd = bd || p.group == "BDrip"
		lower = lower || p.group != "BDrip"
	}
	upgrade := e.upgrade && bd && lower
	query := probe || e.archive && serial
	problem := duplicateEditions(items)
	if !query && !upgrade && problem == nil {
		return nil
	}
	var broadcast tmdb.Broadcast
	var failures error
	if query {
		if lookup == nil {
			return errors.New("缺少放送状态查询服务")
		}
		b, err := lookup(ctx, k.Provider, k.ID, k.Season)
		if err != nil {
			failures = fmt.Errorf("放送状态查询失败: %w", err)
		} else {
			broadcast = b
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var checked *seasonCheck
	var fileErr error
	if paused != nil {
		checked = &seasonCheck{}
		fileErr = e.inspectSeason(ctx, db, items, checked)
	}
	count := 0
	if e.archive && serial && finished(k.Provider, broadcast) && broadcast.Count <= len(items) {
		count = broadcast.Count
	}
	if problem == nil && fileErr == nil && (count > 0 || upgrade) && (paused == nil || !paused()) {
		if refresh == nil {
			return errors.New("缺少媒体库刷新回调")
		}
		problem = e.maintainSeason(ctx, db, k, items, count, refresh)
	}
	failures = errors.Join(failures, problem)
	if ctx.Err() != nil {
		return errors.Join(failures, ctx.Err())
	}
	if query || problem != nil || upgrade {
		if err := e.saveCheck(ctx, db, k, broadcast, query, failures, checked); err != nil {
			return errors.Join(failures, fileErr, err)
		}
		if query && len(items) > 0 && finished(k.Provider, broadcast) {
			season := e.describe(k, items, seasonCheck{Broadcast: broadcast}, false)
			if len(season.Missing) > 0 {
				db.Notify("缺集", "warning", fmt.Sprintf("%s S%02d · 缺少 %d 集，前几集为 %v", season.Title, k.Season, len(season.Missing), season.Missing[:min(len(season.Missing), 12)]))
			}
		}
	}
	return errors.Join(failures, fileErr)
}

// Check the entire season before retiring even one older release.
func duplicateEditions(items []publication) error {
	type edition struct {
		episode int
		disc    bool
	}
	seen := make(map[edition]string)
	var conflicts error
	for _, p := range items {
		k := edition{p.r.Episode, p.group == "BDrip"}
		if path, ok := seen[k]; ok {
			conflicts = errors.Join(conflicts, fmt.Errorf("%w: E%02d 存在多个版本 %s 和 %s，请在历史记录中回滚不保留的版本，系统将自动复查", ErrConflict, k.episode, path, p.r.Target))
		} else {
			seen[k] = p.r.Target
		}
	}
	return conflicts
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
	locked := map[string]bool{}
	for _, record := range []bool{true, false} {
		for _, name := range paths {
			path := names[name]
			if record {
				rel, err := filepath.Rel(e.rootFor(path), path)
				if err != nil {
					release()
					return nil, err
				}
				path = "record:" + rel
				if locked[strings.ToLower(path)] {
					continue
				}
				locked[strings.ToLower(path)] = true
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
		auto := e.upgrade && len(discs) == 1 && len(web) == 1 && config.ConfirmedDisc(discs[0].r.Source, discs[0].r.Category)
		if auto {
			keep, err := e.keepBoth(ctx, db, web[0].r)
			if err != nil {
				return errors.Join(failures, err)
			}
			auto = !keep
		}
		if auto {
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

func (e *Engine) sourceGuard(p *publication) (os.FileInfo, error) {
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
	return protected, nil
}

func (e *Engine) verifyPublication(ctx context.Context, db *database.Store, p *publication) (os.FileInfo, error) {
	r := p.r
	protected, err := e.sourceGuard(p)
	if err != nil {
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
	planned := make(map[string]bool, len(files))
	for _, f := range files {
		planned[strings.ToLower(f.Path)] = true
	}
	if err := checkTargetSubtitles(ctx, r.Target, planned); err != nil {
		return nil, err
	}
	p.files = files
	return protected, nil
}

func (e *Engine) retire(ctx context.Context, db *database.Store, old, bd *publication) error {
	if _, err := e.verifyPublication(ctx, db, bd); err != nil {
		return err
	}
	protected, err := e.verifyPublication(ctx, db, old)
	if err != nil {
		return err
	}
	if err = checkSubtitleCoverage(old, bd); err != nil {
		return err
	}
	return e.stash(ctx, db, old, bd, protected, "")
}

// Never automatically discard the only copy of an external subtitle.
func checkSubtitleCoverage(old, bd *publication) error {
	suffixes := func(p *publication) map[string]string {
		stem := strings.TrimSuffix(filepath.Base(p.r.Target), filepath.Ext(p.r.Target))
		out := make(map[string]string)
		for _, f := range p.files {
			if suffix, ok := subtitleSuffix(stem, filepath.Base(f.Path)); ok {
				out[strings.ToLower(suffix)] = f.Path
			}
		}
		return out
	}
	next := suffixes(bd)
	for suffix, path := range suffixes(old) {
		if next[suffix] == "" {
			return fmt.Errorf("%w: 替代版缺少原外挂字幕 %s，请核对两个版本", ErrConflict, path)
		}
	}
	return nil
}
