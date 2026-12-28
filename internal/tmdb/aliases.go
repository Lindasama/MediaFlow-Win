package tmdb

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"mediaflow/internal/parser"
)

func hasTitleMatch(items []Match, query string) bool {
	name := normalized(query)
	for _, m := range items {
		if max(similarity(name, normalized(m.Title)), similarity(name, normalized(m.Original))) >= minimumConfidence {
			return true
		}
	}
	return false
}

func (a anime) named(name string) bool {
	if name == "" {
		return false
	}
	if normalized(a.Title) == name || normalized(a.OriginalTitle) == name {
		return true
	}
	for _, alias := range a.aliases {
		if normalized(alias) == name {
			return true
		}
	}
	return false
}

// Only a unique, exact Bangumi name or alias may supply alternative search
// terms. Do not infer identity from search rank, or treat a Bangumi ID as TMDB.
func (c *Client) aliasSubject(ctx context.Context, f parser.Filename) (anime, error) {
	name := normalized(f.Title)
	if name == "" || len(f.Title) > 512 {
		return anime{}, nil
	}
	items, err := c.animeItems(ctx, "bangumi", f.MediaType, f.Title, 0)
	if err != nil {
		return anime{}, err
	}
	var match anime
	for i, item := range items {
		if f.Year > 0 && item.Year > 0 && f.Year != item.Year {
			continue
		}
		// Some search responses omit infobox entries. Limit detail lookups
		// to the first three candidates and reuse the shared response cache.
		if i < 3 && ((!item.hasInfo && !item.named(name)) || item.Year == 0) {
			details, err := c.bgmItems(ctx, f.MediaType, "", item.ID)
			if errors.Is(err, ErrManualReview) {
				continue
			}
			if err != nil {
				return anime{}, err
			}
			if len(details) != 1 {
				continue
			}
			item = details[0]
		}
		if item.Year == 0 || f.Year > 0 && f.Year != item.Year || !item.named(name) {
			continue
		}
		if match.ID != 0 && match.ID != item.ID {
			return anime{}, nil
		}
		match = item
	}
	return match, nil
}

// Re-query TMDB using the original and localized names, keeping all
// conflicting IDs for manual review. Metadata and episode numbers stay TMDB's.
func (c *Client) aliasMatches(ctx context.Context, f parser.Filename) ([]Match, error) {
	item, err := c.aliasSubject(ctx, f)
	if err != nil {
		return nil, fmt.Errorf("Bangumi 别名查询: %w", err)
	}
	if item.ID == 0 {
		return nil, nil
	}
	year := fmt.Sprint(item.Year)
	names := []string{item.OriginalTitle, item.Title}
	original, title := normalized(item.OriginalTitle), normalized(item.Title)
	seenName := map[string]bool{normalized(f.Title): true}
	seenID := map[int]bool{}
	var matches []Match
	var warning string
	for _, query := range names {
		key := normalized(query)
		if key == "" || seenName[key] || len(query) > 512 {
			continue
		}
		seenName[key] = true
		results, err := c.Search(ctx, f.MediaType, query, false)
		if err != nil {
			return nil, err
		}
		for _, m := range results {
			if m.Warning != "" {
				warning = m.Warning
			}
			if seenID[m.ID] || m.Date != year {
				continue
			}
			local, raw := normalized(m.Title), normalized(m.Original)
			originalMatch := original != "" && (original == raw || original == local)
			titleMatch := title != "" && (title == local || title == raw)
			if !originalMatch && !titleMatch {
				continue
			}
			m.Via = "Bangumi 别名辅助 · " + strings.TrimSpace(query)
			seenID[m.ID] = true
			matches = append(matches, m)
		}
	}
	if warning != "" {
		for i := range matches {
			matches[i].Warning = warning
		}
	}
	return matches, nil
}
