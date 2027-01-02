package transfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/tmdb"
)

type PrepareRepair func(context.Context, string, *tmdb.Binding) (*tmdb.Prepared, error)

func needsScrape(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".nfo", ".jpg", ".png":
		return true
	}
	return false
}

// Rebuild metadata using the original binding. Never rerun title matching or
// classification: the receipt may already have moved from Serial to WEBrip.
func (e *Engine) RepairItem(ctx context.Context, db *database.Store, line LibraryItem, prepare PrepareRepair, report func(Progress)) (err error) {
	r := line.Record
	lib, err := e.library(r)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(e.sources, func(root string) bool { return parser.Within(root, r.Source) }) {
		return errors.New("原下载文件不在当前下载源内")
	}
	source, err := parser.ReadPath(r.Source)
	if err != nil {
		return err
	}
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != r.Size || r.Size <= 0 {
		return errors.New("原下载文件大小或类型已改变")
	}
	inputs := map[string]string{strings.ToLower(r.Target): r.Source}
	if slices.ContainsFunc(line.Paths, needsScrape) {
		if prepare == nil {
			return errors.New("无法重新生成元数据")
		}
		p, prepErr := prepare(ctx, r.Source, &tmdb.Binding{Retry: true, Provider: r.Provider, ID: r.MetadataID, MediaType: r.MediaType, Season: r.Season, Episode: r.Episode})
		if prepErr != nil {
			return prepErr
		}
		defer func() { err = errors.Join(err, p.Cleanup()) }()
		m := p.Metadata
		if m.Provider != r.Provider || m.ID != r.MetadataID || m.MediaType != r.MediaType || r.MediaType == "tv" && (m.Episode == nil || m.Episode.Season != r.Season || m.Episode.Number != r.Episode) {
			return errors.New("重新获取的元数据与原绑定不一致")
		}
		for _, name := range p.Files() {
			path := filepath.Join(lib, name)
			if name == "episode-thumb.jpg" && r.MediaType == "tv" {
				path = strings.TrimSuffix(r.Target, filepath.Ext(r.Target)) + "-thumb.jpg"
			}
			if r.MediaType == "tv" && strings.HasSuffix(name, ".nfo") && name != "tvshow.nfo" {
				original, err := parser.StagedName(r.Title, fmt.Sprintf(" - S%02dE%02d.nfo", r.Season, r.Episode))
				if err != nil {
					return err
				}
				path = filepath.Join(filepath.Dir(r.Target), original)
			}
			inputs[strings.ToLower(path)] = filepath.Join(p.Directory(), name)
		}
	}
	stem := strings.TrimSuffix(r.Target, filepath.Ext(r.Target))
	if slices.ContainsFunc(line.Paths, func(path string) bool { return path != r.Target && !needsScrape(path) }) {
		subs, err := subtitles(ctx, r.Source)
		if err != nil {
			return err
		}
		for _, s := range subs {
			inputs[strings.ToLower(stem+s.suffix)] = s.source
		}
	}
	unlock, err := e.lockLibraries(ctx, []publication{{r: r, lib: lib}})
	if err != nil {
		return err
	}
	defer unlock()
	current, err := e.PlanLibrary(ctx, db, LibraryRequest{Action: Repair, IDs: []int64{r.ID}})
	if err != nil {
		return err
	}
	if current.Items[0].Record != r {
		return errors.New("入库记录已变化")
	}
	ch := current.changes[0]
	b := bundle{library: lib, video: r.Target}
	guard, err := e.sourceGuard(&publication{r: r, lib: lib})
	if err != nil || guard == nil {
		return errors.Join(err, errors.New("无法核验下载源"))
	}
	for _, path := range line.Paths {
		if !slices.Contains(current.Items[0].Paths, path) {
			return fmt.Errorf("缺失文件状态已变化: %s", path)
		}
		src := inputs[strings.ToLower(path)]
		if src == "" {
			return fmt.Errorf("未找到原配套文件: %s", filepath.Base(path))
		}
		if err = b.add(src, path); err != nil {
			return err
		}
		item := b.items[len(b.items)-1]
		if !needsScrape(path) {
			index := slices.IndexFunc(ch.Before, func(f database.PublishedFile) bool { return f.Path == path })
			if index < 0 || item.info.Size() != ch.Before[index].Size {
				return fmt.Errorf("原文件大小已变化: %s", filepath.Base(path))
			}
		}
		for _, suf := range []string{".part", ".bak", ".undo"} {
			native, err := parser.Native(path + suf)
			if err != nil {
				return err
			}
			if err = absent(native); err != nil {
				return err
			}
		}
	}
	if len(b.items) == 0 {
		return errors.New("没有待补文件")
	}
	root, err := e.scoped(r.Target).RootInfo()
	if err != nil {
		return err
	}
	if !os.SameFile(line.root, root) {
		return errors.New("媒体库根目录已变化，停止修复")
	}
	if e.reserve > 0 {
		free, err := e.scoped(r.Target).AvailableSpace()
		if err != nil {
			return err
		}
		if free < e.reserve+uint64(b.total) {
			return ErrSpace
		}
	}
	if err = ensureDirectory(filepath.Dir(r.Target), guard); err != nil {
		return err
	}
	txn, err := beginFiles(ctx, db, r, database.RepairFiles, lib)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, txn.finish()) }()
	start := time.Now()
	m := &meter{Progress: Progress{Status: database.Transferring, Target: r.Target, Total: b.total}, start: start, last: start, report: report}
	m.emit()
	buf := make([]byte, min(int64(bufferSize), b.total))
	for _, f := range b.items {
		if err = f.copyPart(ctx, buf, m, txn); err != nil {
			return err
		}
	}
	m.Status = database.Verifying
	m.emit()
	// The video is the first receipt and must become visible last.
	for i := len(b.items) - 1; i >= 0; i-- {
		f := b.items[i]
		if err = f.verify(); err != nil {
			return err
		}
		if err = f.publish(ctx, txn); err != nil {
			return err
		}
		ch.After = append(ch.After, database.PublishedFile{Path: line.Paths[i], Size: f.info.Size(), Modified: f.modified})
	}
	txn.committing = true
	if err = db.CommitRepair(ctx, ch); err != nil {
		return err
	}
	txn.log.Committed = true
	return nil
}

// SecondaryRoots identifies the actual media volumes observed by automatic repair.
func (e *Engine) SecondaryRoots() (map[string]os.FileInfo, error) {
	result := map[string]os.FileInfo{}
	for _, root := range e.roots()[1:] {
		info, err := e.scoped(root).RootInfo()
		if err != nil {
			return nil, err
		}
		result[root] = info
	}
	return result, nil
}

// Inspect only registered active paths, never temporary or held versions.
func (e *Engine) MissingRecords(ctx context.Context, db *database.Store) (map[int64][]string, os.FileInfo, error) {
	root, err := e.RootInfo()
	if err != nil {
		return nil, nil, err
	}
	files, _, err := db.AuditFiles(ctx)
	if err != nil {
		return nil, nil, err
	}
	out := map[int64][]string{}
	seen := map[string]bool{}
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if !parser.Within(e.rootFor(f.Path), f.Path) || len(f.Owners) == 0 || seen[f.Path] {
			continue
		}
		seen[f.Path] = true
		lost, err := e.missing(f.Path, nil)
		if err != nil {
			return nil, nil, err
		}
		if lost {
			// Automatic plans process records by ascending ID, irrespective of
			// the order in which the original episodes finished publishing.
			id := slices.Min(f.Owners)
			out[id] = append(out[id], f.Path)
		}
	}
	current, err := e.RootInfo()
	if err != nil {
		return nil, nil, err
	}
	if !os.SameFile(root, current) {
		return nil, nil, errors.New("媒体库根目录已变化")
	}
	for _, paths := range out {
		slices.Sort(paths)
	}
	return out, root, nil
}
