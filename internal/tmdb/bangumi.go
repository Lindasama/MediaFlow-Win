package tmdb

import (
	"context"
	"fmt"
	"mediaflow/internal/matcher"
	"strconv"
	"strings"
	"time"
)

type subject struct {
	Rating struct {
		Score float64
		Total int
	}
	TotalEpisodes                 int `json:"total_episodes"`
	ID, Type, Eps                 int
	Name, Platform, Date, Summary string
	Chinese                       string `json:"name_cn"`
	Images                        struct{ Large, Common, Medium string }
	Tags                          []struct{ Name string }
	Infobox                       []struct {
		Key   string
		Value any
	}
}

func (s subject) aliases() []string {
	var names []string
	seen := map[string]bool{matcher.Normalize(s.Chinese): true, matcher.Normalize(s.Name): true}
	add := func(v any) {
		if pair, ok := v.(map[string]any); ok {
			v = pair["v"]
		}
		text, ok := v.(string)
		if !ok || len(text) > 512 {
			return
		}
		text = strings.TrimSpace(text)
		key := matcher.Normalize(text)
		if key != "" && !seen[key] {
			seen[key] = true
			names = append(names, text)
		}
	}
	for _, field := range s.Infobox {
		switch strings.TrimSpace(field.Key) {
		case "别名", "別名", "又名", "中文名", "英文名":
			if list, ok := field.Value.([]any); ok {
				for _, v := range list {
					add(v)
				}
			} else {
				add(field.Value)
			}
		}
	}
	return names
}

func (c *Client) bgmItems(ctx context.Context, kind, query string, id int) ([]anime, error) {
	var page struct{ Data []subject }
	if id > 0 {
		var item subject
		if err := c.animeJSON(ctx, "bangumi", c.bangumi+"/subjects/"+strconv.Itoa(id), nil, &item); err != nil {
			return nil, err
		}
		page.Data = []subject{item}
	} else {
		body := map[string]any{"keyword": query, "sort": "match", "filter": map[string]any{"type": []int{2}}}
		if err := c.animeJSON(ctx, "bangumi", c.bangumi+"/search/subjects?limit=25", body, &page); err != nil {
			return nil, err
		}
	}
	var results []anime
	for _, s := range page.Data {
		title := first(s.Chinese, s.Name)
		if s.Type != 2 || s.ID <= 0 || id > 0 && s.ID != id || title == "" {
			continue
		}
		movie := s.Platform == "剧场版" || s.Platform == "劇場版" || s.Platform == "电影" || s.Platform == "Movie"
		if s.Platform != "" && movie != (kind == "movie") {
			continue
		}
		m := Metadata{Rating: s.Rating.Score, Votes: s.Rating.Total, Provider: "bangumi", ID: s.ID, Title: title, OriginalTitle: s.Name, MediaType: kind, Overview: s.Summary, PosterURL: artURL("bangumi", first(s.Images.Large, s.Images.Common, s.Images.Medium))}
		m.Broadcast = s.broadcast()
		if d, err := time.Parse(time.DateOnly, s.Date); err == nil {
			m.Premiere = s.Date
			m.Year = d.Year()
		}
		for _, tag := range s.Tags {
			if tag.Name != "" {
				m.Genres = append(m.Genres, tag.Name)
			}
			if len(m.Genres) >= 8 {
				break
			}
		}
		results = append(results, anime{Metadata: m, format: s.Platform, count: s.Eps, aliases: s.aliases(), hasInfo: s.Infobox != nil})
	}
	return results, nil
}

func (c *Client) bgmEpisode(ctx context.Context, id int, ep *Episode, platform string, b *Broadcast) error {
	kind := 0
	if ep.Season == 0 && platform != "OVA" && platform != "OAD" {
		kind = 1
	}
	for offset := 0; offset < 10000; {
		var page struct {
			Total int
			Data  []struct {
				ID                  int
				Sort, Ep            float64
				Name, Desc, Airdate string
				Chinese             string `json:"name_cn"`
			}
		}
		path := fmt.Sprintf("%s/episodes?subject_id=%d&type=%d&limit=100&offset=%d", c.bangumi, id, kind, offset)
		if err := c.animeJSON(ctx, "bangumi", path, nil, &page); err != nil {
			return fmt.Errorf("Bangumi 分集信息: %w", err)
		}
		for _, e := range page.Data {
			number := e.Sort
			if e.Ep > 0 {
				number = e.Ep
			}
			if ep.Season > 0 && b.Airing && number == float64(int(number)) {
				b.observe(int(number), e.Airdate)
			}
			if number != float64(ep.Number) || e.ID <= 0 || ep.ID != 0 {
				continue
			}
			ep.ID, ep.Name, ep.Overview = e.ID, first(e.Chinese, e.Name), e.Desc
			if _, err := time.Parse(time.DateOnly, e.Airdate); err == nil {
				ep.AirDate = e.Airdate
			}
		}
		if ep.ID != 0 {
			return nil
		}
		offset += len(page.Data)
		if len(page.Data) == 0 || offset >= page.Total {
			break
		}
	}
	return fmt.Errorf("%w: Bangumi 中未找到 S%02dE%02d，请核对条目和集号", ErrManualReview, ep.Season, ep.Number)
}
