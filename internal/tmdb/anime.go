package tmdb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mediaflow/internal/matcher"
	"mediaflow/internal/parser"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// One budget for AniList requests from both workers and the console.
var aniGate requestGate

type requestGate struct {
	mu   sync.Mutex
	next time.Time
}

func (g *requestGate) wait(ctx context.Context) error {
	for {
		g.mu.Lock()
		delay := time.Until(g.next)
		if delay <= 0 {
			g.next = time.Now().Add(2100 * time.Millisecond)
			g.mu.Unlock()
			return nil
		}
		g.mu.Unlock()
		if delay > 10*time.Second {
			return &HTTPError{Status: 429, Service: "anilist"}
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
func (g *requestGate) backoff(header string) {
	n, err := strconv.ParseInt(header, 10, 32)
	if err != nil || n < 1 {
		n = 60
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if until := time.Now().Add(time.Duration(n) * time.Second); until.After(g.next) {
		g.next = until
	}
}

func (c *Client) animeJSON(ctx context.Context, provider, endpoint string, payload, dest any) error {
	var body []byte
	var err error
	method := http.MethodGet
	if payload != nil {
		method = http.MethodPost
		body, err = json.Marshal(payload)
		if err != nil {
			return err
		}
	}
	ReportPreview(ctx, provider+" · 查询动画资料")
	raw, err := c.cache.get(ctx, endpoint+"\n"+string(body), func() ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		b, err := c.fetch(req, provider, provider, 8<<20)
		if err != nil {
			return nil, err
		}
		var check struct {
			Errors []struct {
				Message string
				Status  int
			}
		}
		if err = json.Unmarshal(b, &check); err != nil {
			return nil, err
		}
		if len(check.Errors) > 0 {
			e := check.Errors[0]
			if e.Status == 429 {
				aniGate.backoff("")
			}
			if e.Status > 0 {
				return nil, &HTTPError{Status: e.Status, Service: provider}
			}
			return nil, fmt.Errorf("%s: %s", provider, e.Message)
		}
		return b, nil
	})
	if err != nil {
		var api *HTTPError
		if errors.As(err, &api) && api.Status == 404 {
			return fmt.Errorf("%w: %s 条目不存在", ErrManualReview, provider)
		}
		return err
	}
	return json.Unmarshal(raw, dest)
}
func first(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}
func artURL(provider, raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Path == "" {
		return ""
	}
	switch u.Host {
	case "lain.bgm.tv", "lain.bangumi.tv":
		if provider == "bangumi" {
			return u.String()
		}
	case "s4.anilist.co", "s.anilist.co":
		if provider == "anilist" {
			return u.String()
		}
	}
	return ""
}

type anime struct {
	Metadata
	format  string
	aliases []string
	hasInfo bool
	count   int
}

func (c *Client) animeItems(ctx context.Context, provider, kind, query string, id int) ([]anime, error) {

	p, err := c.catalog(provider)
	if err != nil {
		return nil, err
	}
	ac, ok := p.(animeCatalog)
	if !ok {
		return nil, errors.New("该来源不支持动画条目查询")
	}
	return ac.items(ctx, kind, query, id)
}
func (p animeCatalog) items(ctx context.Context, kind, query string, id int) ([]anime, error) {
	fetch := p.fetch
	if id > 0 {
		return fetch(ctx, kind, "", id)
	}
	return searchTitles(query, func(term string) ([]anime, error) {
		return fetch(ctx, kind, term, 0)
	}, func(item anime) int { return item.ID })
}
func (p tmdbCatalog) Search(ctx context.Context, kind, query string, byID bool) ([]Match, error) {
	c := p.client
	if c.key == "" {
		return nil, errors.New("请先配置 TMDB API Key")
	}
	out, err := c.Search(ctx, kind, query, byID)
	if err == nil && c.bangumiAliases && !byID && (len(out) == 0 || out[0].Warning == "") && !hasTitleMatch(out, query) {
		extra, aliasErr := c.aliasMatches(ctx, parser.Filename{Title: strings.TrimSpace(query), MediaType: kind})
		if aliasErr != nil && len(out) == 0 {
			return nil, aliasErr
		}
		if len(extra) > 0 {
			seen := map[int]bool{}
			for _, m := range extra {
				seen[m.ID] = true
			}
			for _, m := range out {
				if !seen[m.ID] {
					extra = append(extra, m)
				}
			}
			out = extra
		}
	}
	for i := range out {
		out[i].Provider = "tmdb"
	}
	return out, err
}
func (p animeCatalog) Search(ctx context.Context, kind, query string, byID bool) ([]Match, error) {
	provider := p.name
	query = strings.TrimSpace(query)
	if query == "" || len(query) > 512 || (kind != "movie" && kind != "tv") {
		return nil, errors.New("请输入有效的片名或条目编号")
	}
	id := 0
	if byID {
		v, err := strconv.ParseInt(query, 10, 32)
		if err != nil || v <= 0 {
			return nil, errors.New("条目编号必须为正整数")
		}
		id = int(v)
	}
	items, err := p.items(ctx, kind, query, id)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	out := []Match{}
	for _, m := range items {
		year := ""
		if m.Year > 0 {
			year = strconv.Itoa(m.Year)
		}
		out = append(out, Match{Provider: provider, Type: kind, ID: m.ID, Title: m.Title, Original: m.OriginalTitle, Overview: m.Overview, Poster: m.PosterURL, Date: year})
	}
	return manualResults(out, err)
}
func (p animeCatalog) Resolve(ctx context.Context, f parser.Filename, id int) (parser.Filename, Metadata, error) {
	provider, c := p.name, p.client
	var m Metadata
	auto := id == 0
	if auto {
		query := f.Title
		if f.Season > 1 {
			if provider == "bangumi" {
				query += fmt.Sprintf(" 第%d季", f.Season)
			} else {
				query += fmt.Sprintf(" Season %d", f.Season)
			}
		}
		items, err := p.items(ctx, f.MediaType, query, 0)
		if err != nil {
			return f, m, err
		}
		var ranking matcher.Ranking
		title := matcher.Normalize(query)
		for _, item := range items {
			if provider == "anilist" && f.MediaType == "tv" && f.Season == 0 && item.format != "SPECIAL" && item.format != "OVA" && item.format != "TV_SPECIAL" {
				continue
			}
			if f.Year > 0 && item.Year != f.Year {
				continue
			}
			score := max(matcher.Similarity(title, matcher.Normalize(item.Title)), matcher.Similarity(title, matcher.Normalize(item.OriginalTitle)))
			for _, name := range item.aliases {
				score = max(score, matcher.Similarity(title, matcher.Normalize(name)))
			}
			// Anime catalogues usually give each season its own ID. A fuzzy
			// match can differ by just one digit and point to the wrong season.
			if f.Season > 1 && score != 1 {
				continue
			}
			ranking.Consider(item.ID, score)
		}
		if ranking.Unique() {
			id = ranking.ID
			note(ctx, int(ranking.Best*100+0.5), provider+" 标题或别名唯一匹配")
		}
		if !ranking.Unique() {
			return f, m, fmt.Errorf("%w: %s 中未找到唯一匹配的动画", ErrManualReview, provider)
		}
	}
	details, err := p.items(ctx, f.MediaType, "", id)
	if err != nil {
		return f, m, err
	}
	if len(details) != 1 || details[0].Year <= 0 || auto && f.Year > 0 && details[0].Year != f.Year {
		return f, m, fmt.Errorf("%w: 请核对条目类型、标题或年份", ErrManualReview)
	}
	item := details[0]
	m = item.Metadata
	if f.MediaType == "tv" {
		ep := &Episode{Number: f.Episode, Season: f.Season}
		if provider == "bangumi" {
			if err = c.bgmEpisode(ctx, id, ep, item.format, &m.Broadcast); err != nil {
				return f, m, err
			}
		} else if item.count > 0 && f.Episode > item.count {
			return f, m, fmt.Errorf("%w: 集号超过条目总集数", ErrManualReview)
		}
		if ep.Name == "" {
			ep.Name = fmt.Sprintf("第 %d 集", ep.Number)
		}
		m.Episode = ep
	}
	return f, m, nil
}
