package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/qbittorrent"
	"mediaflow/internal/transfer"
)

type scanItem struct {
	Ref    int               `json:"ref,omitempty"`
	Path   string            `json:"path"`
	Size   int64             `json:"size"`
	Reason string            `json:"reason"`
	Match  string            `json:"match"`
	Folder string            `json:"folder,omitempty"`
	Detail *transfer.Preview `json:"detail,omitempty"`
}

type scanPlan struct {
	Available  *uint64             `json:"available,omitempty"`
	SpaceError string              `json:"space_error,omitempty"`
	Items      []scanItem          `json:"items"`
	Count      int                 `json:"count"`
	Version    string              `json:"version"`
	QB         *qbittorrent.Report `json:"qb,omitempty"`
	files      []database.Source
}

// Recreate the plan at confirmation time. A client cannot submit arbitrary
// source paths, and a new download cannot silently join an earlier preview.
func (a *App) plan(ctx context.Context) (scanPlan, error) {
	return a.planProgress(ctx, nil, true)
}

func (a *App) planProgress(ctx context.Context, progress func(int, int, string), full bool) (scanPlan, error) {
	p := scanPlan{Items: []scanItem{}}
	seen := make(map[string]bool)
	visit := func(src database.Source, reason string) error {
		key := strings.ToLower(src.Path)
		if seen[key] {
			return nil
		}
		seen[key] = true
		item := scanItem{Path: src.Path, Size: src.Size, Reason: reason}
		if reason == "" {
			var err error
			item.Reason, err = a.db.ScanReason(ctx, src)
			if err != nil {
				return err
			}
			f, err := parser.ParseAnimeFilename(src.Path, a.cfg.Replacements)
			switch {
			case errors.Is(err, parser.ErrAmbiguous):
				item.Match = "需人工确认"
			case err != nil:
				return err
			case f.MediaType == "tv":
				item.Match = fmt.Sprintf("%s · S%02dE%02d", f.Title, f.Season, f.Episode)
				if f.TMDBHint > 0 {
					item.Match += fmt.Sprintf(" · 目录提示 TMDB #%d", f.TMDBHint)
				}
			default:
				item.Match = f.Title + " · 电影"
			}
			if err == nil {
				item.Folder = config.InitialFolder(a.cfg.Layout, src.Path, src.Category, f.MediaType, false, a.cfg.AutoArchive && f.Season > 0)
			}
		}
		if item.Reason == "" {
			p.files = append(p.files, src)
			item.Ref = len(p.files)
		}
		p.Items = append(p.Items, item)
		if progress != nil && !a.cfg.WebUI() {
			progress(len(p.Items), 0, src.Path)
		}
		return nil
	}
	if a.cfg.WebUI() {
		result, err := a.queue.Sync(ctx, progress, full, false)
		if err != nil {
			return p, err
		}
		p.QB = &result.Report
		for _, file := range result.Files {
			if err := visit(file, ""); err != nil {
				return p, err
			}
		}
	} else {
		for _, root := range a.cfg.SourcePaths {
			if err := qbittorrent.Inspect(ctx, root, visit); err != nil {
				return p, err
			}
		}
	}
	p.Count = len(p.files)
	data, err := json.Marshal([]any{a.cfg.Layout, a.cfg.AutoArchive, a.cfg.AutoUpgradeBD, a.cfg.Destination(), a.cfg.QBMode, a.cfg.MetadataOrder(), a.cfg.SeriesMemory, a.cfg.BangumiAliases, a.cfg.Replacements, p.files})
	if err != nil {
		return p, err
	}
	p.Version = fmt.Sprintf("%x", sha256.Sum256(data))
	return p, nil
}

func (a *App) preview(w http.ResponseWriter, r *http.Request) {
	if len(a.cfg.SourcePaths) == 0 {
		fail(w, 409, errors.New("请先在系统设置中添加源目录"))
		return
	}
	p, err := a.plan(r.Context())
	if err != nil {
		fail(w, 422, err)
		return
	}
	respond(w, 200, p)
}
