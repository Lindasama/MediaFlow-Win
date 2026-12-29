package qbittorrent

import (
	"context"
	"encoding/json"
	"errors"
	"mediaflow/internal/config"
	"mediaflow/internal/parser"
	"net/http"
	"strings"
)

type Download struct {
	Provider string  `json:"provider,omitempty"`
	ID       int     `json:"id,omitempty"`
	Name     string  `json:"name"`
	Path     string  `json:"-"`
	State    string  `json:"state"`
	Progress float64 `json:"progress"`
	ETA      int64   `json:"eta"`
	Ready    bool    `json:"ready"`
	Episode  int     `json:"episode,omitempty"`
	Season   int     `json:"season,omitempty"`
	Title    string  `json:"title,omitempty"`
	Status   string  `json:"status,omitempty"`
}

func Tracking(ctx context.Context, c config.Config) ([]Download, error) {
	if !c.WebUI() {
		return nil, errors.New("请先启用 qBittorrent WebUI")
	}
	s, err := login(ctx, c)
	if err != nil {
		return nil, err
	}
	raw, err := s.fetch(ctx, http.MethodGet, "/api/v2/torrents/info?filter=all", nil, 32<<20)
	if err != nil {
		return nil, err
	}
	var items []torrent
	if err = json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	out := []Download{}
	for _, t := range items {
		if !accepted(c, t.Category) || t.Name == "" {
			continue
		}
		path, _, err := c.ResolveDownload(t.Content)
		if err != nil {
			continue
		}
		ok := false
		for _, root := range c.SourcePaths {
			if parser.Within(root, path) && !strings.EqualFold(root, path) {
				ok = true
				break
			}
		}
		if !ok {
			continue
		}
		row := Download{Name: t.Name, State: t.State, Path: path, Progress: t.Progress, ETA: t.ETA, Ready: t.ready()}
		if f, err := parser.ParseAnimeFilename(path, c.Replacements); err == nil {
			row.Title, row.Episode, row.Season = f.Title, f.Episode, f.Season
		}
		out = append(out, row)
	}
	return out, nil
}
