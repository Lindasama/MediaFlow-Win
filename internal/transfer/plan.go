// Package transfer publishes a prepared media bundle to local storage or SMB.
package transfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/tmdb"
)

type Engine struct {
	skipExtraArt     bool
	artQuality       string
	replacements     map[string]string
	targets          map[string]string
	rules            []config.Rule
	resume           bool
	reserve          uint64
	archive, upgrade bool
	retention        int
	root             string
	layout           string
	sources          []string
}

func New(cfg config.Config) (*Engine, error) {
	root, err := cfg.LibraryRoot()
	if err != nil {
		return nil, err
	}
	targets, err := cfg.TargetRoots()
	if err != nil {
		return nil, err
	}
	e := &Engine{skipExtraArt: cfg.ExtraArt != nil && !*cfg.ExtraArt, artQuality: cfg.ArtQuality, replacements: cfg.Replacements, targets: targets, rules: cfg.Rules, resume: cfg.Resume, reserve: uint64(cfg.ReserveGB) << 30, root: root, layout: cfg.Layout, archive: cfg.AutoArchive, upgrade: cfg.AutoUpgradeBD, retention: cfg.RetentionDays}
	for _, s := range cfg.SourcePaths {
		p, err := parser.Absolute(s)
		if err != nil {
			return nil, err
		}
		for _, target := range targets {
			if config.SourceConflict(target, p) {
				return nil, errors.New("分类与下载源目录不能重叠")
			}
		}
		if config.SourceConflict(root, p) {
			return nil, errors.New("媒体库与下载源目录不能重叠")
		}
		e.sources = append(e.sources, p)
	}
	return e, nil
}

func overlap(a, b string) bool { return parser.Within(a, b) || parser.Within(b, a) }

type input struct {
	pendingArt                []string
	rule                      config.Rule
	keepSerial                bool
	source, stage, resolution string
	category                  string
	meta                      tmdb.Metadata
	files                     []string
}

type bundle struct {
	reused         []database.PublishedFile
	pendingArt     []string
	preserved      []database.PublishedFile // external sidecars, never published or owned
	superseded     []database.PublishedFile // stale receipts to release only on commit
	reserve        uint64
	library, video string
	items          []*item // video first, published last
	total          int64
}

type item struct {
	resume         bool
	partial        checkpoint
	offset         int64
	modified       int64
	source, target string // validated, native paths
	info           os.FileInfo
	prior          database.PublishedFile
}

// Reserve room for both transaction suffixes and the longest subtitle name.
func (e *Engine) names(in input, longest string) (library, video, episodeNFO string, err error) {
	m := in.meta
	animated := m.Animation || m.Provider == "bangumi" || m.Provider == "anilist"
	for _, genre := range m.Genres {
		if strings.EqualFold(genre, "animation") || genre == "动画" || genre == "動畫" {
			animated = true
		}
	}
	pending := m.Episode != nil && m.Episode.Season > 0 && (e.archive || m.Broadcast.Airing || in.keepSerial)
	collection := config.InitialFolder(e.layout, in.source, in.category, m.MediaType, animated, pending)
	if filepath.Dir(collection) == "Anime" {
		switch in.rule.Action {
		case "BDrip", "Serial", "WEBrip":
			collection = filepath.Join("Anime", in.rule.Action)
		}
	}
	if m.ID <= 0 || m.Year <= 0 || m.Year > 9999 || strings.TrimSpace(m.Title) == "" {
		return "", "", "", errors.New("incomplete TMDB identity")
	}
	ext := strings.ToLower(filepath.Ext(in.source))
	switch ext {
	case ".mkv", ".mp4", ".ts", ".avi", ".mov", ".iso":
	default:
		return "", "", "", errors.New("invalid video extension")
	}
	if len(utf16.Encode([]rune(longest))) < len(ext) {
		longest = ext
	}
	year := fmt.Sprintf(" (%d)", m.Year)
	folder, err := parser.NameWithSuffix(m.Title, year)
	if err != nil {
		return "", "", "", err
	}
	var name string
	switch m.MediaType {
	case "movie":
		if m.Episode != nil {
			return "", "", "", errors.New("movie has episode data")
		}
		res := in.resolution
		if res == "" {
			res = "未知"
		}
		library = filepath.Join(collection, folder)
		name, err = parser.StagedName(m.Title, year+" - ["+parser.SanitizeName(res)+"]"+longest)
		if err != nil {
			return "", "", "", err
		}
		video = filepath.Join(library, strings.TrimSuffix(name, longest)+ext)
	case "tv":
		ep := m.Episode
		if ep == nil || ep.Season < 0 || ep.Number <= 0 || strings.TrimSpace(ep.Name) == "" {
			return "", "", "", errors.New("missing episode identity")
		}
		tag := fmt.Sprintf(" - S%02dE%02d", ep.Season, ep.Number)
		episodeNFO, err = parser.StagedName(m.Title, tag+".nfo")
		if err != nil {
			return "", "", "", err
		}
		library = filepath.Join(collection, folder)
		name, err = parser.EpisodeStem(m.Title, tag, ep.Name, longest)
		if err != nil {
			return "", "", "", err
		}
		video = filepath.Join(library, fmt.Sprintf("Season %02d", ep.Season), name+ext)
	default:
		return "", "", "", errors.New("invalid media type")
	}
	return library, video, episodeNFO, nil
}

func (e *Engine) plan(ctx context.Context, in input) (*bundle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := parser.Absolute(e.route(in))
	if err != nil {
		return nil, err
	}
	source, err := parser.Absolute(in.source)
	if err != nil {
		return nil, err
	}
	stage, err := parser.Absolute(in.stage)
	if err != nil {
		return nil, err
	}
	if config.SourceConflict(root, filepath.Dir(source)) || overlap(root, stage) || overlap(stage, filepath.Dir(source)) {
		return nil, errors.New("overlapping input and output directories")
	}
	allowed := len(e.sources) == 0
	for _, dir := range e.sources {
		if parser.Within(dir, source) {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, errors.New("source outside configured directories")
	}
	subs, err := subtitles(ctx, source)
	if err != nil {
		return nil, err
	}
	var longest string
	for _, s := range subs {
		if len(utf16.Encode([]rune(s.suffix))) > len(utf16.Encode([]rune(longest))) {
			longest = s.suffix
		}
	}
	if slices.Contains(in.files, "episode-thumb.jpg") && len(utf16.Encode([]rune(longest))) < len("-thumb.jpg") {
		longest = "-thumb.jpg"
	}
	library, video, episodeNFO, err := e.names(in, longest)
	if err != nil {
		return nil, err
	}
	b := &bundle{pendingArt: in.pendingArt, reserve: e.reserve, library: filepath.Join(root, library), video: filepath.Join(root, video)}
	if err = b.add(source, b.video); err != nil {
		return nil, err
	}
	b.items[0].resume = e.resume
	expected := map[string]string{"poster.jpg": b.library, "fanart.jpg": b.library}
	if in.meta.Provider == "bangumi" || in.meta.Provider == "anilist" {
		if in.meta.PosterURL == "" {
			delete(expected, "poster.jpg")
		}
		if in.meta.FanartURL == "" {
			delete(expected, "fanart.jpg")
		}
	}
	for _, name := range in.pendingArt {
		if name == "poster.jpg" || name == "fanart.jpg" {
			delete(expected, name)
		}
	}
	if episodeNFO == "" {
		expected["movie.nfo"] = b.library
	} else {
		expected["tvshow.nfo"] = b.library
		expected[episodeNFO] = filepath.Dir(b.video)
	}
	stem := strings.TrimSuffix(b.video, filepath.Ext(b.video))
	if slices.Contains(in.files, "logo.png") {
		expected["logo.png"] = b.library
	}
	if episodeNFO != "" {
		season := tmdb.SeasonPosterName(in.meta.Episode.Season)
		if slices.Contains(in.files, season) {
			expected[season] = b.library
		}
		if slices.Contains(in.files, "episode-thumb.jpg") {
			expected["episode-thumb.jpg"] = filepath.Dir(b.video)
		}
	}
	for _, file := range in.files {
		dir, ok := expected[file]
		if !ok {
			return nil, fmt.Errorf("unexpected metadata file %q", file)
		}
		delete(expected, file)
		dest := filepath.Join(dir, file)
		if file == "episode-thumb.jpg" {
			dest = stem + "-thumb.jpg"
		}
		if err = b.add(filepath.Join(stage, file), dest); err != nil {
			return nil, err
		}
	}
	if len(expected) != 0 {
		return nil, errors.New("incomplete metadata bundle")
	}
	for _, s := range subs {
		if err = b.add(s.source, stem+s.suffix); err != nil {
			return nil, err
		}
	}
	return b, nil
}

func (b *bundle) add(src, dst string) error {
	source, err := parser.ReadPath(src)
	if err != nil {
		return err
	}
	info, err := os.Stat(source)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 {
		return fmt.Errorf("empty or irregular input: %s", src)
	}
	if !parser.Within(b.library, dst) {
		return errors.New("target escaped media directory")
	}
	target, err := parser.Native(dst)
	if err != nil {
		return err
	}
	if _, err = parser.Native(dst + ".part"); err != nil {
		return err
	}
	if info.Size() > (1<<63-1)-b.total {
		return errors.New("bundle too large")
	}
	b.total += info.Size()
	b.items = append(b.items, &item{source: source, target: target, info: info})
	return nil
}
