package tmdb

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Airing keeps provider dates separate from exact Unix timestamps. A date
// without a time must never be interpreted as a midnight broadcast.
type Airing struct {
	Episode int    `json:"episode"`
	Date    string `json:"date"`
	At      int64  `json:"at,omitempty"`
}

// Count is the expected number of regular episodes for one season. Neither
// an episode count nor the last known air date alone proves the season ended.
type Broadcast struct {
	Aired         int
	Next          int
	NextDate      string
	Schedule      []Airing `json:",omitempty"`
	Airing, Ended bool
	Hiatus        bool `json:",omitempty"`
	Count         int
	// A stream may release the confirmed finale before its TV air date.
	// The library must still verify every episode, including that finale.
	FinalePending bool
}

func (b *Broadcast) observe(n int, date string) {
	if _, err := time.Parse(time.DateOnly, date); err != nil || n <= 0 || n > 9999 {
		return
	}
	current := today()
	if date >= current {
		b.Schedule = append(b.Schedule, Airing{Episode: n, Date: date})
	}
	if date <= current {
		b.Aired = max(b.Aired, n)
	} else if b.Next == 0 || n < b.Next {
		b.Next = n
		b.NextDate = date
	}
}
func (ep Episode) isFinale() bool {
	return ep.Finale == "season" || ep.Finale == "series" || ep.EpisodeType == "finale"
}

func today() string { return time.Now().Format(time.DateOnly) }

type seasonDetails struct {
	Poster    string `json:"poster_path"`
	Number    int    `json:"season_number"`
	Episodes  []Episode
	Broadcast Broadcast `json:"-"`
}

func (c *Client) season(ctx context.Context, d details, n int) (seasonDetails, error) {
	var s seasonDetails
	if err := c.request(ctx, fmt.Sprintf("/tv/%d/season/%d", d.ID, n), nil, &s); err != nil {
		return s, reviewMissing(err)
	}
	if s.Number != n {
		return s, errors.New("TMDB season mismatch")
	}
	if n == 0 {
		return s, nil
	}
	end := d.Status == "Ended" || d.LastEpisode != nil && d.LastEpisode.Season > n
	date := today()
	count := len(s.Episodes)
	declared := false
	contradiction := false
	for _, season := range d.Seasons {
		if season.Number == n && season.Count > 0 {
			if declared && count != season.Count {
				contradiction = true
			}
			count = season.Count
			declared = true
		}
		if season.Number > n && season.AirDate != "" && season.AirDate <= date {
			if _, err := time.Parse(time.DateOnly, season.AirDate); err == nil {
				end = true
			}
		}
	}
	if last := d.LastEpisode; last != nil && last.Season == n && last.Number == count && last.isFinale() {
		end = true
	}
	b := Broadcast{Count: count, Ended: end, Airing: !end && (d.Status == "Returning Series" || d.Status == "In Production" || d.Status == "Planned")}
	if next := d.NextEpisode; next != nil && next.Season == n {
		b.Airing, b.Ended = true, false
	}
	valid := len(s.Episodes) == count && count > 0
	seen := map[int]bool{}
	var final Episode
	for _, ep := range s.Episodes {
		if ep.Season != n || ep.ID <= 0 || ep.Number < 1 || ep.Number > count || seen[ep.Number] {
			valid = false
		}
		seen[ep.Number] = true
		if last := d.LastEpisode; last != nil && last.Season == n && ep.Number == last.Number {
			if last.ID > 0 && ep.ID != last.ID || last.AirDate != "" && ep.AirDate != "" && last.AirDate != ep.AirDate {
				contradiction = true
			}
		}
		if ep.Number == count {
			final = ep
		}
		if ep.AirDate != "" {
			if _, err := time.Parse(time.DateOnly, ep.AirDate); err != nil {
				valid = false
			} else if ep.AirDate > date {
				b.Ended, b.Airing = false, true
				if ep.Number != count {
					valid = false
				}
			}
		}
	}
	if last := d.LastEpisode; last != nil && last.Season == n {
		if last.Number < 1 || last.Number > count || b.Ended && last.Number != count {
			contradiction = true
		}
	}
	if contradiction {
		b.Count = 0
		valid = false
	}
	if !valid {
		b.Ended = false
		query := detailQuery()
		query.Set("language", "zh-CN")
		c.cache.retrySoon(fmt.Sprintf("/tv/%d?%s", d.ID, query.Encode()), fmt.Sprintf("/tv/%d/season/%d?language=zh-CN", d.ID, n))
	} else if declared && final.isFinale() && final.AirDate != "" {
		last, next := d.LastEpisode, d.NextEpisode
		// A generic "next episode" or a mid-season break is insufficient.
		// Require both API responses to identify the same final episode.
		if next != nil && next.Season == n && next.Number == count && next.ID == final.ID && next.isFinale() && next.AirDate == final.AirDate &&
			last != nil && last.Season == n && last.Number == count-1 && last.Number > 0 {
			b.FinalePending = true
		} else if (next == nil || next.Season > n) && final.AirDate <= date && last != nil && last.ID == final.ID && last.Season == n && last.Number == count {
			b.Ended, b.Airing = true, false
		}
	}
	if b.Airing && !contradiction {
		if last := d.LastEpisode; last != nil && last.Season == n && last.Number > 0 && last.Number <= count {
			b.Aired = last.Number
		}
		for _, ep := range s.Episodes {
			if ep.Season == n && ep.Number > 0 && ep.Number <= count {
				b.observe(ep.Number, ep.AirDate)
			}
		}
		if next := d.NextEpisode; next != nil && next.Season == n && next.Number > 0 && next.Number <= count && next.AirDate > date {
			b.observe(next.Number, next.AirDate)
		}
	}
	s.Broadcast = b
	return s, nil
}

func (s subject) broadcast() Broadcast {
	b := Broadcast{Count: s.TotalEpisodes}
	var end string
	for _, field := range s.Infobox {
		value, ok := field.Value.(string)
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(field.Key) {
		case "话数", "話數", "集数", "集數":
			if n, err := strconv.Atoi(value); err == nil && n > 0 {
				b.Count = n
			}
		case "放送结束", "放送結束", "播放结束", "播放結束", "放送終了":
			end = value
		}
	}
	if b.Count <= 0 {
		b.Count = s.Eps
	}
	for _, layout := range []string{time.DateOnly, "2006年1月2日", "2006-1-2", "2006/1/2"} {
		if date, err := time.Parse(layout, end); err == nil {
			b.Ended = date.Format(time.DateOnly) <= today()
			b.Airing = !b.Ended
			return b
		}
	}
	// Bangumi often has no end date yet on a currently airing series.
	b.Airing = s.Platform == "TV" && s.Date != ""
	return b
}

// RecheckBroadcast bypasses completed cache entries for this request only.
// Concurrent scrapes still share any in-flight request and its fresh result.
func (c *Client) RecheckBroadcast(ctx context.Context, provider string, id, n int) (Broadcast, error) {
	return c.SeasonBroadcast(context.WithValue(ctx, refreshBroadcastKey{}, true), provider, id, n)
}

func (p tmdbCatalog) Broadcast(ctx context.Context, id, n int) (Broadcast, error) {
	c := p.client
	if c.key == "" {
		return Broadcast{}, errors.New("请配置 TMDB API Key")
	}
	var d details
	if err := c.request(ctx, fmt.Sprintf("/tv/%d", id), detailQuery(), &d); err != nil {
		return Broadcast{}, err
	}
	if d.ID != id {
		return Broadcast{}, errors.New("TMDB detail ID mismatch")
	}
	s, err := c.season(ctx, d, n)
	return s.Broadcast, err
}
func (p animeCatalog) Broadcast(ctx context.Context, id, _ int) (Broadcast, error) {
	provider, c := p.name, p.client
	items, err := p.items(ctx, "tv", "", id)
	if err != nil {
		return Broadcast{}, err
	}
	if len(items) != 1 || items[0].ID != id {
		return Broadcast{}, errors.New("未找到匹配的动画条目")
	}
	b := items[0].Broadcast
	if provider == "bangumi" && !b.Ended {
		var page struct {
			Data []struct {
				Ep, Sort float64
				Airdate  string
			}
		}
		path := fmt.Sprintf("%s/episodes?subject_id=%d&type=0&limit=100&offset=0", c.bangumi, id)
		if err := c.animeJSON(ctx, "bangumi", path, nil, &page); err == nil {
			for _, ep := range page.Data {
				n := ep.Ep
				if n <= 0 {
					n = ep.Sort
				}
				if n == float64(int(n)) {
					b.observe(int(n), ep.Airdate)
				}
			}
		} else if ctx.Err() != nil {
			return Broadcast{}, ctx.Err()
		}
	}
	return b, nil
}
