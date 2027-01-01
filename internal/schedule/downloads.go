package schedule

import (
	"sort"
	"strings"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/library"
	"mediaflow/internal/matcher"
	"mediaflow/internal/qbittorrent"
)

type episode struct {
	key
	Number int
}
type sample struct {
	Number int
	Group  string
	Added  int64
}
type download struct {
	sample
	Stage    string
	Progress float64
}
type downloads map[key]map[int]download

const awaitingImport = "已下载，待整理"

func identify(s library.Season) key { return key{Provider: s.Provider, ID: s.ID, Season: s.Season} }

// No guessing from a directory prefix or a multi-episode torrent. Prefer an
// exact receipt, then a known source binding (including episode offset), then
// an unambiguous exact title in the same season.
func matchDownloads(rows []library.Season, links []database.Series, torrents []qbittorrent.Download) downloads {
	type hint struct {
		title  string
		season int
	}
	type binding struct {
		k      key
		offset int
	}
	aliases := map[hint]binding{}
	series := map[string]binding{}
	paths := map[string]episode{}
	active := map[key]bool{}
	add := func(name string, n int, b binding) {
		h := hint{matcher.Normalize(name), n}
		if h.title == "" || n <= 0 {
			return
		}
		if old, ok := aliases[h]; ok && old != b {
			aliases[h] = binding{}
			return
		}
		aliases[h] = b
	}
	for _, s := range rows {
		k := identify(s)
		active[k] = true
		add(s.Title, s.Season, binding{k, 0})
		for _, ep := range s.Episodes {
			if ep.Source != "" {
				path := strings.ToLower(ep.Source)
				entry := episode{k, ep.Number}
				if prior, exists := paths[path]; exists && prior != entry {
					entry = episode{}
				}
				paths[path] = entry
			}
		}
	}
	for _, l := range links {
		k := key{Provider: l.Provider, ID: l.MetadataID, Season: l.Season}
		if !active[k] || l.Special != "" {
			continue
		}
		if l.Key != "" {
			series[l.Key] = binding{k, l.Offset}
		}
		if !l.Confirmed && !l.Locked {
			continue
		}
		for _, name := range append(strings.Split(l.Aliases, "\n"), l.Name) {
			add(name, l.SourceSeason, binding{k, l.Offset})
		}
	}
	result := downloads{}
	for _, t := range torrents {
		ep, ok := paths[strings.ToLower(t.Path)]
		if !ok {
			if !t.SingleVideo() {
				continue
			}
			b, matched := series[t.SeriesKey]
			if !matched {
				b = aliases[hint{matcher.Normalize(t.Title), t.Season}]
			}
			if b.k.ID <= 0 {
				continue
			}
			ep = episode{b.k, t.Episode + b.offset}
		}
		if ep.Number <= 0 || ep.Number > 9999 {
			continue
		}
		stage := "下载中"
		switch {
		case t.Ready:
			stage = awaitingImport
		case t.State == "error" || t.State == "missingFiles":
			stage = "下载异常"
		case strings.HasPrefix(t.State, "paused") || strings.HasPrefix(t.State, "stopped"):
			stage = "下载暂停"
		case t.Progress >= 1:
			stage = "等待校验"
		case t.Progress == 0:
			stage = "已添加，等待下载"
		}
		group := strings.TrimSpace(t.Group)
		if len(group) > 160 {
			group = ""
		}
		d := download{sample{ep.Number, group, t.Added}, stage, t.Progress}
		if result[ep.key] == nil {
			result[ep.key] = map[int]download{}
		}
		old, ok := result[ep.key][ep.Number]
		if !ok || old.Progress < d.Progress || old.Progress == d.Progress && d.Added < old.Added {
			result[ep.key][ep.Number] = d
		}
	}
	return result
}

// Persist only the first observed arrival of each episode, not torrent names,
// local paths, tracker URLs or credentials. Completion time is not a release.
func history(prev []sample, current map[int]download, now int64) []sample {
	best := map[int]sample{}
	add := func(s sample) {
		if s.Group == "" || s.Added < now-120*86400 || s.Added > now || s.Number <= 0 {
			return
		}
		if x, ok := best[s.Number]; !ok || s.Added < x.Added {
			best[s.Number] = s
		}
	}
	for _, s := range prev {
		add(s)
	}
	for _, d := range current {
		add(d.sample)
	}
	out := make([]sample, 0, len(best))
	for _, s := range best {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Number > out[j].Number })
	return out[:min(24, len(out))]
}

// Require three different episodes from the most recent release group and
// a reliable timestamp. Late batch imports and re-downloads are not training data.
func predict(target *library.CalendarSlot, samples []sample, events []library.CalendarSlot) {
	if target.At <= 0 || target.Collected || target.Download != "" {
		return
	}
	starts := map[int]int64{}
	for _, event := range events {
		if event.At > 0 && !event.Estimated {
			starts[event.Episode] = event.At
		}
	}
	var group string
	var delays []int64
	for _, s := range samples {
		if s.Number >= target.Episode {
			continue
		}
		at := starts[s.Number]
		if at == 0 || s.Added < at || s.Added-at > 36*3600 {
			continue
		}
		if group == "" {
			group = s.Group
		}
		if !strings.EqualFold(group, s.Group) {
			continue
		}
		delays = append(delays, s.Added-at)
		if len(delays) == 6 {
			break
		}
	}
	if len(delays) < 3 {
		return
	}
	sort.Slice(delays, func(i, j int) bool { return delays[i] < delays[j] })
	mid := len(delays) / 2
	delay := (delays[mid] + delays[(len(delays)-1)/2]) / 2
	target.Group, target.Samples, target.Predicted = group, len(delays), target.At+delay
}

func addDownload(slot *library.CalendarSlot, items map[int]download, at time.Time, now time.Time) {
	if d, ok := items[slot.Episode]; ok && !slot.Collected && now.Sub(at) < 3*time.Minute {
		slot.Download, slot.Progress = d.Stage, d.Progress
	}
}
