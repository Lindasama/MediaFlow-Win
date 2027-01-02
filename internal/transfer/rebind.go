package transfer

import (
	"context"
	"errors"
	"fmt"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/tmdb"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func (e *Engine) RebindItem(ctx context.Context, db *database.Store, line LibraryItem, req LibraryRequest, prepare PrepareRepair, apply bool, refresh func(string)) (target string, err error) {
	old := line.Record
	if req.Action != Rebind || req.Validate() != nil || old.Status != database.Completed || !old.Undo || old.MediaType != "tv" || old.Season != *req.Season || old.Provider != req.Provider || old.MetadataID != req.ID {
		return "", database.ErrOwnership
	}
	if !slices.ContainsFunc(e.sources, func(root string) bool { return parser.Within(root, old.Source) }) {
		return "", errors.New("源文件不在当前下载目录内")
	}
	ep := old.Episode + req.Offset
	if ep < 1 || ep > 9999 {
		return "", errors.New("集数偏移越界")
	}
	p, err := prepare(ctx, old.Source, &tmdb.Binding{Provider: req.NextProvider, ID: req.NextID, Season: req.NextSeason, Episode: ep, MediaType: "tv"})
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, p.Cleanup()) }()
	if len(p.PendingArt) > 0 {
		return "", errors.New("重新整理前请确保配图完整")
	}
	p.SourceCategory = old.Category
	in, err := prepared(p)
	if err != nil {
		return "", err
	}
	return e.rebindInput(ctx, db, line, req, in, apply, refresh)
}

func (e *Engine) rebindInput(ctx context.Context, db *database.Store, line LibraryItem, req LibraryRequest, in input, apply bool, refresh func(string)) (target string, err error) {
	old := line.Record
	ep := old.Episode + req.Offset
	if in.meta.Provider != req.NextProvider || in.meta.ID != req.NextID || in.meta.Episode == nil || in.meta.Episode.Number != ep || in.meta.Episode.Season != req.NextSeason {
		return "", errors.New("新分集身份不符")
	}
	if err = e.setRule(&in); err != nil {
		return "", err
	}
	if _, err = e.chooseLibrary(ctx, db, &in); err != nil {
		return "", err
	}
	b, err := e.plan(ctx, in)
	if err != nil {
		return "", err
	}
	target = b.video
	if b.items[0].info.Size() != old.Size || apply && line.NextTarget != target {
		return "", errors.New("源大小或目标已变化")
	}
	lib, err := e.library(old)
	if err != nil {
		return "", err
	}
	next := old
	next.Title = in.meta.Title
	next.Target = target
	next.MetadataID = req.NextID
	next.Provider = req.NextProvider
	next.Season = req.NextSeason
	next.Episode = ep
	if _, err = e.library(next); err != nil {
		return "", err
	}
	pub := publication{lib: lib, r: old}
	unlock, err := e.lockLibraries(ctx, []publication{pub, {lib: b.library, r: next}})
	if err != nil {
		return "", err
	}
	defer unlock()
	guard, err := e.verifyPublication(ctx, db, &pub)
	if err != nil {
		return "", err
	}
	if guard == nil {
		return "", errors.New("下载源不可用")
	}
	if other, ok := e.animeEdition(next); ok {
		if err = e.checkEdition(ctx, db, other); err != nil {
			return "", err
		}
	}
	exists, err := inspectDirectory(filepath.Dir(target), guard)
	if err != nil {
		return "", err
	}
	if err = b.checkFiles(ctx, &claim{db: db, record: next}, exists, false); err != nil {
		return "", err
	}
	video := b.items[0]
	if video.prior.Path != "" && !strings.EqualFold(old.Target, target) {
		return "", database.ErrOwnership
	}
	if e.reserve > 0 {
		size := b.total
		if video.prior.Path != "" {
			size -= old.Size
		}
		free, spaceErr := e.scoped(target).AvailableSpace()
		if spaceErr != nil {
			return "", spaceErr
		}
		if free < e.reserve+uint64(size) {
			return "", ErrSpace
		}
	}
	if !apply {
		return target, nil
	}
	if err = ensureDirectory(filepath.Dir(target), guard); err != nil {
		return "", err
	}
	t := &fileTxn{db: db, log: database.FileJournal{Kind: database.RebindFiles, Record: old, Replacement: &next, Libraries: []string{lib, b.library}}}
	if err = db.BeginFiles(ctx, &t.log); err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, t.finish()) }()
	ch := database.PublicationChange{Record: old, Before: pub.files, After: make([]database.PublishedFile, len(b.items))}
	planned := map[string]bool{}
	buf := make([]byte, bufferSize)
	for i, item := range b.items {
		path, e := parser.Absolute(item.target)
		if e != nil {
			return "", e
		}
		planned[strings.ToLower(path)] = true
		if i == 0 && item.prior.Path != "" {
			ch.After[i] = item.prior
			continue
		}
		item.resume = false
		if e = item.copyPart(ctx, buf, &meter{Progress: Progress{Total: b.total}}, t); e != nil {
			return "", e
		}
		if e = item.verify(); e != nil {
			return "", e
		}
		if i == 0 {
			if e = equalContent(ctx, item.source, item.target+".part", old.Size); e != nil {
				return "", e
			}
		}
		ch.After[i] = database.PublishedFile{Path: path, Size: item.info.Size(), Modified: item.modified}
	}
	for _, f := range b.reused {
		if _, err = checkStamp(f, guard); err != nil {
			return "", err
		}
		planned[strings.ToLower(f.Path)] = true
		ch.After = append(ch.After, f)
	}
	for i := len(b.items) - 1; i >= 0; i-- {
		item := b.items[i]
		if i == 0 && item.prior.Path != "" {
			continue
		}
		if err = item.backup(ctx, t); err != nil {
			return "", err
		}
		if err = item.publish(ctx, t); err != nil {
			return "", err
		}
	}
	for _, f := range pub.files {
		if planned[strings.ToLower(f.Path)] || len(f.Owners) > 1 {
			continue
		}
		if !strings.EqualFold(f.Path, old.Target) && !needsScrape(f.Path) {
			found := false
			stem := strings.TrimSuffix(old.Target, filepath.Ext(old.Target))
			suffix, ok := subtitleSuffix(filepath.Base(stem), filepath.Base(f.Path))
			if ok {
				found = planned[strings.ToLower(strings.TrimSuffix(target, filepath.Ext(target))+suffix)]
			}
			if !found {
				return "", fmt.Errorf("新来源缺少原字幕 %s", filepath.Base(f.Path))
			}
		}
		from, e := checkStamp(f, guard)
		if e != nil {
			return "", e
		}
		if _, e = parser.Native(f.Path + ".undo"); e != nil {
			return "", e
		}
		if e = t.move(ctx, from, from+".undo", f.Size, f.Modified); e != nil {
			return "", e
		}
	}
	var entry *database.Series
	if f, eParse := parser.ParseAnimeFilename(old.Source, e.replacements); eParse == nil && f.MediaType == "tv" {
		v, eSeries := database.SeriesFor(old.Source, f)
		if eSeries != nil {
			return "", eSeries
		}
		v.Title, v.Provider, v.MetadataID, v.Season, v.Offset, v.Confirmed = next.Title, next.Provider, next.MetadataID, next.Season, next.Episode-f.Episode, true
		entry = &v
	} else if eParse != nil && !errors.Is(eParse, parser.ErrAmbiguous) {
		return "", eParse
	}
	if st, e := os.Lstat(video.source); e != nil || !video.unchanged(st) {
		return "", errors.Join(e, errors.New("源文件已变化"))
	}
	t.committing = true
	if err = db.RebindPublication(ctx, ch, next, entry); err != nil {
		return "", err
	}
	t.log.Committed = true
	refresh(lib)
	refresh(b.library)
	return target, nil
}
