package tmdb

import (
	"context"
	"fmt"
	"mediaflow/internal/database"
	"mediaflow/internal/matcher"
	"mediaflow/internal/parser"
	"strings"
)

// Reuse only mappings an operator has verified. Conflicting mappings never vote by popularity.
func globalMatch(items []database.Series, f parser.Filename) (database.Series, bool, error) {
	var match database.Series
	for _, m := range items {
		if (!m.Confirmed && !m.Locked) || m.SourceSeason != f.Season || m.Special != f.Special || f.Year > 0 && m.Year > 0 && m.Year != f.Year {
			continue
		}
		hit := false
		for _, name := range append([]string{m.Name, m.Title}, strings.Split(m.Aliases, "\n")...) {
			n := matcher.Normalize(name)
			if n != "" && (n == matcher.Normalize(f.Title) || n == matcher.Normalize(f.Alternate)) {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		if f.TMDBHint > 0 && (m.Provider == "tmdb" && m.MetadataID != f.TMDBHint || m.IDs.TMDB > 0 && m.IDs.TMDB != f.TMDBHint) {
			return match, false, database.ErrSeriesConflict
		}
		if match.Key != "" && (match.Provider != m.Provider || match.MetadataID != m.MetadataID || match.Offset != m.Offset || match.Season != m.Season || match.IDs != m.IDs) {
			return match, false, database.ErrSeriesConflict
		}
		match = m
	}
	return match, match.Key != "", nil
}

type recognitionKey struct{}
type recognition struct {
	artOnly  bool
	score    int
	evidence []string
	ids      database.ProviderIDs
}

func note(ctx context.Context, score int, s string) {
	if r, _ := ctx.Value(recognitionKey{}).(*recognition); r != nil {
		r.evidence = append(r.evidence, s)
		if score > 0 {
			r.score = score
		}
	}
}
func (c *Client) enrich(ctx context.Context, f parser.Filename, m *Metadata) {
	trace, _ := ctx.Value(recognitionKey{}).(*recognition)
	if trace == nil || m.MediaType != "tv" {
		return
	}
	for _, provider := range []string{"tmdb", "bangumi", "anilist"} {
		if provider == m.Provider || provider != c.artProvider && provider != c.plotProvider && provider != c.titleProvider {
			continue
		}
		id := map[string]int{"tmdb": trace.ids.TMDB, "bangumi": trace.ids.Bangumi, "anilist": trace.ids.AniList}[provider]
		if id <= 0 {
			note(ctx, 0, provider+" 未关联，沿用主来源")
			continue
		}
		b := &Binding{Provider: provider, ID: id, MediaType: "tv", Season: f.Season, Episode: f.Episode}
		_, extra, err := c.lookup(ctx, provider, f, b)
		if err != nil || extra.ID != id || extra.Episode == nil || extra.Episode.Number != f.Episode || extra.Episode.Season != f.Season {
			note(ctx, 0, provider+" 分集未核实，沿用主来源")
			continue
		}
		if c.titleProvider == provider && strings.TrimSpace(extra.Title) != "" {
			m.Title = extra.Title
			note(ctx, 0, provider+" 标题")
		}
		if c.plotProvider == provider && extra.Overview != "" {
			m.Overview = extra.Overview
			note(ctx, 0, provider+" 简介")
		}
		if c.artProvider == provider {
			if extra.LogoURL != "" {
				m.LogoURL = extra.LogoURL
			}
			if extra.SeasonURL != "" {
				m.SeasonURL = extra.SeasonURL
			}
			if extra.StillURL != "" {
				m.StillURL = extra.StillURL
			}
			if extra.PosterURL != "" {
				m.PosterURL = extra.PosterURL
				m.posterFrom = provider
			}
			if extra.FanartURL != "" {
				m.FanartURL = extra.FanartURL
				m.fanartFrom = provider
			}
			if m.posterFrom != "" || m.fanartFrom != "" {
				note(ctx, 0, fmt.Sprintf("%s #%d 图片", provider, id))
			}
		}
		if extra.Broadcast.Count > 0 && m.Broadcast.Count > 0 && extra.Broadcast.Count != m.Broadcast.Count {
			note(ctx, 0, "跨来源集数冲突，保留主来源数据")
		}
	}
}
