// Package schedule keeps broadcast and download estimates isolated from file
// operations, matching decisions and the authority to archive a season.
package schedule

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/tmdb"
)

type key = database.SeasonKey
type ids = database.ProviderIDs

type cycle struct {
	Start  time.Time
	Period string
}

func parseCycle(s string) cycle {
	p := strings.Split(s, "/")
	if len(p) != 3 || p[0] != "R" {
		return cycle{}
	}
	switch p[2] {
	case "P0D", "P1D", "P7D", "P1M":
	default:
		return cycle{}
	}
	t, err := time.Parse(time.RFC3339, p[1])
	if err != nil || t.Year() < 1960 || t.Year() > 2100 {
		return cycle{}
	}
	return cycle{t.In(tmdb.Beijing), p[2]}
}

// Use only a declared recurrence. A premiere alone is not a weekly rule.
func (c cycle) after(t time.Time) time.Time {
	if c.Start.IsZero() {
		return time.Time{}
	}
	if !c.Start.Before(t) {
		return c.Start
	}
	switch c.Period {
	case "P1D", "P7D":
		step := 24 * time.Hour
		if c.Period == "P7D" {
			step *= 7
		}
		delta := t.Sub(c.Start)
		return c.Start.Add((delta + step - 1) / step * step)
	case "P1M":
		t = t.In(tmdb.Beijing)
		n := (t.Year()-c.Start.Year())*12 + int(t.Month()-c.Start.Month())
		for i := n; i < n+3; i++ {
			x := c.Start.AddDate(0, i, 0)
			if x.Day() == c.Start.Day() && !x.Before(t) {
				return x
			}
		}
	}
	return time.Time{}
}

type listing struct {
	IDs       ids
	Season    int
	Broadcast cycle
	End       time.Time
	Site      string
	Stream    cycle
}
type catalogue map[key]*listing

func siteKey(provider, id string) key {
	k := key{Provider: strings.ToLower(provider)}
	if k.Provider == "tmdb" {
		parts := strings.Split(id, "/")
		if (len(parts) != 2 && len(parts) != 4) || parts[0] != "tv" {
			return key{}
		}
		id = parts[1]
		k.Season = 1
		if len(parts) == 4 {
			if parts[2] != "season" {
				return key{}
			}
			n, err := strconv.Atoi(parts[3])
			if err != nil || n < 1 || n > 999 {
				return key{}
			}
			k.Season = n
		}
	} else if k.Provider != "anilist" && k.Provider != "bangumi" {
		return key{}
	}
	n, err := strconv.ParseInt(id, 10, 32)
	if err != nil || n < 1 {
		return key{}
	}
	k.ID = int(n)
	return k
}

func parseCatalogue(raw []byte) (catalogue, error) {
	var feed struct {
		Items []struct {
			Type, Broadcast, End string
			Sites                []struct {
				Site, Broadcast string
				ID              json.RawMessage
			}
		}
	}
	if err := json.Unmarshal(raw, &feed); err != nil {
		return nil, err
	}
	idx := catalogue{}
	platforms := map[string]string{"bilibili": "哔哩哔哩", "gamer": "巴哈姆特", "iqiyi": "爱奇艺", "youku": "优酷", "qq": "腾讯视频", "bilibili_hk_mo_tw": "哔哩哔哩港澳台"}
	for _, item := range feed.Items {
		if item.Type != "tv" && item.Type != "web" {
			continue
		}
		entry := &listing{Broadcast: parseCycle(item.Broadcast)}
		if item.End != "" {
			if end, err := time.Parse(time.RFC3339, item.End); err == nil {
				entry.End = end
			}
		}
		var keys []key
		seen := map[string]key{}
		conflict := false
		for _, s := range item.Sites {
			if name := platforms[s.Site]; name != "" && entry.Site == "" {
				if stream := parseCycle(s.Broadcast); !stream.Start.IsZero() {
					entry.Site, entry.Stream = name, stream
				}
			}
			k := siteKey(s.Site, strings.Trim(string(s.ID), "\""))
			if k.ID == 0 {
				continue
			}
			if old, ok := seen[k.Provider]; ok && old != k {
				conflict = true
				break
			}
			seen[k.Provider] = k
			switch k.Provider {
			case "tmdb":
				entry.IDs.TMDB, entry.Season = k.ID, k.Season
			case "bangumi":
				entry.IDs.Bangumi = k.ID
			case "anilist":
				entry.IDs.AniList = k.ID
			}
			keys = append(keys, k)
		}
		if conflict {
			continue
		}
		for _, k := range keys {
			if previous, ok := idx[k]; ok && previous != entry {
				idx[k] = nil
			} else {
				idx[k] = entry
			}
		}
	}
	if len(idx) == 0 {
		return nil, errors.New("Bangumi Data 中没有可用的分季标识")
	}
	return idx, nil
}

func native(k key) ids {
	switch k.Provider {
	case "tmdb":
		return ids{TMDB: k.ID}
	case "anilist":
		return ids{AniList: k.ID}
	case "bangumi":
		return ids{Bangumi: k.ID}
	}
	return ids{}
}

func mergeIDs(a, b ids) (ids, bool) {
	conflict := func(x, y int) bool { return x > 0 && y > 0 && x != y }
	if conflict(a.TMDB, b.TMDB) || conflict(a.Bangumi, b.Bangumi) || conflict(a.AniList, b.AniList) {
		return a, false
	}
	return ids{TMDB: max(a.TMDB, b.TMDB), Bangumi: max(a.Bangumi, b.Bangumi), AniList: max(a.AniList, b.AniList)}, true
}

// Never equate a TMDB series ID alone to sequels or episode-level entries.
// An explicitly linked season takes precedence over a public cross-reference.
func (idx catalogue) resolve(k key, links []database.Series) (ids, listing) {
	base := native(k)
	for _, m := range links {
		if m.Provider != k.Provider || m.MetadataID != k.ID || m.Season != k.Season || m.Special != "" || (!m.Confirmed && !m.Locked) {
			continue
		}
		next, ok := mergeIDs(base, m.IDs)
		if !ok {
			return native(k), listing{}
		}
		base = next
	}
	lookup := k
	if k.Provider != "tmdb" {
		lookup.Season = 0
	}
	entry := idx[lookup]
	if entry == nil {
		return base, listing{}
	}
	combined, ok := mergeIDs(base, entry.IDs)
	if !ok {
		return base, listing{}
	}
	return combined, *entry
}
