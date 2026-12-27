package tmdb

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mediaflow/internal/parser"
)

type Match struct {
	Via      string `json:"via,omitempty"`
	Provider string `json:"provider"`
	ID       int    `json:"id"`
	Title    string `json:"title"`
	Original string `json:"original"`
	Date     string `json:"date"`
	Overview string `json:"overview"`
	Poster   string `json:"poster"`
	Type     string `json:"media_type"`
}

// Search both spellings when they differ. Keep distinct IDs so that
// automatic matching can still reject ambiguous titles.
func searchTitles[T any](title string, search func(string) ([]T, error), id func(T) int) ([]T, error) {
	items, err := search(title)
	if err != nil {
		return nil, err
	}
	simple := parser.SimplifiedTitle(title)
	if simple == title {
		return items, nil
	}
	more, err := search(simple)
	if err != nil {
		return nil, err
	}
	seen := make(map[int]bool, len(items))
	for _, item := range items {
		seen[id(item)] = true
	}
	for _, item := range more {
		if key := id(item); !seen[key] {
			items = append(items, item)
			seen[key] = true
		}
	}
	return items, nil
}

func (c *Client) searchTMDB(ctx context.Context, kind, title string, year int) ([]details, error) {
	return searchTitles(title, func(term string) ([]details, error) {
		query := url.Values{"query": {term}}
		if year > 0 {
			field := "year"
			if kind == "tv" {
				field = "first_air_date_year"
			}
			query.Set(field, strconv.Itoa(year))
		}
		var page struct {
			Results []details `json:"results"`
		}
		if err := c.request(ctx, "/search/"+kind, query, &page); err != nil {
			return nil, err
		}
		if page.Results == nil {
			return nil, errors.New("invalid TMDB search response")
		}
		return page.Results, nil
	}, func(d details) int { return d.ID })
}

func (c *Client) Search(ctx context.Context, kind, query string, byID bool) ([]Match, error) {
	query = strings.TrimSpace(query)
	if (kind != "movie" && kind != "tv") || query == "" || len(query) > 512 {
		return nil, errors.New("请输入有效的片名或 TMDB ID")
	}
	var results []details
	if byID {
		id, err := strconv.ParseInt(query, 10, 32)
		if err != nil || id <= 0 {
			return nil, errors.New("TMDB ID 必须是正整数")
		}
		var d details
		if err = c.request(ctx, fmt.Sprintf("/%s/%d", kind, id), nil, &d); err != nil {
			return nil, err
		}
		if d.ID != int(id) {
			return nil, errors.New("TMDB ID 不一致")
		}
		results = []details{d}
	} else {
		var err error
		results, err = c.searchTMDB(ctx, kind, query, 0)
		if err != nil {
			return nil, err
		}
	}
	out := []Match{}
	for _, d := range results {
		name, original, date := d.fields(kind)
		if d.ID <= 0 || name == "" {
			continue
		}
		m := Match{ID: d.ID, Type: kind, Title: name, Original: original, Overview: d.Overview}
		if parsed, err := time.Parse(time.DateOnly, date); err == nil {
			m.Date = parsed.Format("2006")
		}
		if imagePath.MatchString(d.Poster) {
			m.Poster = c.images + "/w185" + d.Poster
		}
		out = append(out, m)
	}
	return out, nil
}
