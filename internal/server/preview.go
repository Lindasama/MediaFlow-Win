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
	RestoreID string            `json:"restore_id,omitempty"`
	Kind      string            `json:"kind,omitempty"`
	Ref       int               `json:"ref,omitempty"`
	Path      string            `json:"path"`
	Size      int64             `json:"size"`
	Reason    string            `json:"reason"`
	Match     string            `json:"match"`
	Folder    string            `json:"folder,omitempty"`
	Detail    *transfer.Preview `json:"detail,omitempty"`
}

type scanPlan struct {
	Restore    []string            `json:"restore,omitempty"`
	Spaces     map[string]*uint64  `json:"spaces,omitempty"`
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
	return a.planProgress(ctx, nil, true, nil)
}

func (a *App) planProgress(ctx context.Context, progress func(int, int, string), full bool, restore []string) (scanPlan, error) {
	p := scanPlan{Items: []scanItem{}}
	wanted := make(map[string]bool, len(restore))
	for _, id := range restore {
		wanted[id] = true
	}
	seen := make(map[string]bool)
	visited := 0
	visit := func(src database.Source, reason string) error {
		key := strings.ToLower(src.Path)
		if seen[key] {
			return nil
		}
		seen[key] = true
		visited++
		if progress != nil && !a.cfg.WebUI() {
			progress(visited, 0, src.Path)
		}
		x, err := a.db.ScanExclusion(ctx, src)
		if err != nil {
			return err
		}
		item := scanItem{Path: src.Path, Size: src.Size, Reason: x.Reason, Kind: x.Kind, RestoreID: x.ID}
		if src.Size <= 0 {
			item.Reason, item.Kind, item.RestoreID = "空文件", "", ""
		} else if x.Reason == "" && reason != "" {
			item.Reason, item.Kind, item.RestoreID = reason, "rule", src.RestoreID("rule")
		}
		if len(restore) > 0 {
			if !wanted[item.RestoreID] {
				return nil
			}
			delete(wanted, item.RestoreID)
			p.Restore = append(p.Restore, item.RestoreID)
			item.Reason = ""
			item.RestoreID = ""
		}
		if item.Reason == "" || reason == "" {
			f, err := parser.ParseAnimeFilename(src.Path, a.cfg.Replacements)
			switch {
			case errors.Is(err, parser.ErrAmbiguous):
				item.Match = f.Special + " 需人工确认"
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
		rule := a.cfg.MatchRule(src.Path, src.Category, src.Size)
		if rule.Action != "" {
			item.Match += " · 规则 " + rule.Name
			if rule.Action == "ignore" && item.Reason == "" {
				item.Reason = "自定义规则忽略"
				item.RestoreID = ""
			}
		}
		if item.Reason == "" {
			p.files = append(p.files, src)
			item.Ref = len(p.files)
		}
		p.Items = append(p.Items, item)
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
		for _, file := range result.Filtered {
			if err := visit(file, qbittorrent.ExtraReason(file.Path)); err != nil {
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
	if len(restore) != len(p.Restore) {
		return p, errors.New("部分文件已变化、已有任务或不在当前下载清单中，本批未入队，请刷新核对")
	}
	p.Count = len(p.files)
	data, err := json.Marshal([]any{a.cfg.Layout, a.cfg.AutoArchive, a.cfg.AutoUpgradeBD, a.cfg.Destination(), a.cfg.Targets, a.cfg.Rules, a.cfg.AllowMissingArt, a.cfg.GlobalSeries, a.cfg.TitleProvider, a.cfg.ArtProvider, a.cfg.ArtQuality, a.cfg.ExtraArt, a.cfg.PlotProvider, a.cfg.Aliases, a.cfg.ReserveGB, a.cfg.Resume, a.cfg.QBMode, a.cfg.MetadataOrder(), a.cfg.SeriesMemory, a.cfg.BangumiAliases, a.cfg.Replacements, p.Restore, p.files})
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
