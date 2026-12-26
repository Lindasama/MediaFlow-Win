package tmdb

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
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

func (c *Client) Search(ctx context.Context, kind, query string, byID bool) ([]Match, error) {
	query = strings.TrimSpace(query)
	if (kind != "movie" && kind != "tv") || query == "" || len(query) > 512 {
		return nil, errors.New("请输入有效的片名或 TMDB ID")
	}
	var page struct {
		Results []details `json:"results"`
	}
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
		page.Results = []details{d}
	} else if err := c.request(ctx, "/search/"+kind, url.Values{"query": {query}}, &page); err != nil {
		return nil, err
	}
	out := []Match{}
	for _, d := range page.Results {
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
