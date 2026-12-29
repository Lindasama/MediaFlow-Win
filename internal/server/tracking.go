package server

import (
	"context"
	"errors"
	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/qbittorrent"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

func (a *App) downloads(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
	defer cancel()
	rows, err := qbittorrent.Tracking(ctx, a.cfg)
	if err != nil {
		fail(w, 409, err)
		return
	}
	records, err := a.db.Tracking(ctx)
	if err != nil {
		fail(w, 500, err)
		return
	}
	idx := map[string]int{}
	for i, v := range rows {
		idx[strings.ToLower(v.Path)] = i
	}
	absent := []string{}
	for _, rec := range records {
		found := false
		for p := strings.ToLower(rec.Source); ; p = filepath.Dir(p) {
			if i, ok := idx[p]; ok {
				found = true
				if rows[i].Status == "" {
					rows[i].Status = string(rec.Status)
					if strings.EqualFold(rec.Source, rows[i].Path) && rec.MetadataID > 0 {
						rows[i].ID, rows[i].Provider, rows[i].Season, rows[i].Episode = rec.MetadataID, rec.Provider, rec.Season, rec.Episode
					}
					if rec.Title != "" {
						rows[i].Title = rec.Title
					}
				}
				break
			}
			if filepath.Dir(p) == p {
				break
			}
		}
		if !found && rec.Status == database.Completed && rec.Undo {
			absent = append(absent, filepath.Base(rec.Source))
		}
	}
	if a.cfg.SeriesMemory {
		for i, r := range rows {
			if r.ID != 0 || r.Episode == 0 || r.Status == string(database.Completed) {
				continue
			}
			f, e := parser.ParseAnimeFilename(r.Path, a.cfg.Replacements)
			if e != nil || f.MediaType != "tv" {
				continue
			}
			key, e := database.SeriesFor(r.Path, f)
			if e != nil {
				fail(w, 409, e)
				return
			}
			prior, ok, e := a.db.SeriesMatch(ctx, key.Key)
			if errors.Is(e, database.ErrSeriesConflict) {
				continue
			}
			if e != nil {
				fail(w, 500, e)
				return
			}
			if ok && f.Episode+prior.Offset > 0 && f.Episode+prior.Offset <= 9999 {
				rows[i].ID, rows[i].Provider, rows[i].Season, rows[i].Episode = prior.MetadataID, prior.Provider, prior.Season, f.Episode+prior.Offset
			}
		}
	}
	link := ""
	if u, err := url.Parse(a.cfg.QBURL); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		u.User = nil
		u.RawQuery = ""
		u.Fragment = ""
		link = u.String()
	}
	respond(w, 200, object{"items": rows, "absent": absent, "at": time.Now(), "url": link})
}
func (a *App) testRules(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Rules          []config.Rule
		Name, Category string
		Size           int64
	}
	if !decode(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Name) == "" || req.Size < 0 {
		fail(w, 400, errors.New("请提供文件名和非负文件大小"))
		return
	}
	c := config.Config{Rules: req.Rules}
	if err := c.ValidateRules(); err != nil {
		fail(w, 400, err)
		return
	}
	rule := c.MatchRule(req.Name, req.Category, req.Size)
	respond(w, 200, object{"rule": rule, "wait": rule.WaitUntil(time.Now())})
}
