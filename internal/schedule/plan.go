package schedule

import (
	"context"
	"sort"
	"time"

	"mediaflow/internal/library"
	"mediaflow/internal/tmdb"
)

type source interface {
	CalendarData(context.Context) ([]byte, error)
	CalendarAniList(context.Context, int, time.Time) (tmdb.Broadcast, error)
	RecheckBroadcast(context.Context, string, int, int) (tmdb.Broadcast, error)
}

// A snapshot contains no paths or metadata credentials. Its contents are
// exclusively for display and never become a library maintenance decision.
type snapshot struct {
	Listing               listing
	Checked, Due          time.Time
	Failures              int
	Stale                 bool
	Airing, Ended, Hiatus bool
	Withdrawn             int
	Events                []library.CalendarSlot
	History               []sample
}

func localDay(at int64) string { return time.Unix(at, 0).In(tmdb.Beijing).Format(time.DateOnly) }

func nextCheck(now time.Time, events []library.CalendarSlot, owned map[int]bool, failures int) time.Time {
	wait := 6 * time.Hour
	if failures > 0 {
		wait = min(wait, 5*time.Minute<<min(failures-1, 7))
	}
	for _, event := range events {
		if event.At <= 0 || owned[event.Episode] {
			continue
		}
		remaining := time.Unix(event.At, 0).Sub(now)
		switch {
		case remaining > 2*time.Hour:
			wait = min(wait, remaining-2*time.Hour)
		case remaining >= -24*time.Hour:
			wait = min(wait, 30*time.Minute)
		}
	}
	return now.Add(max(time.Minute, wait))
}

func collected(s library.Season) map[int]bool {
	owned := map[int]bool{}
	for _, ep := range s.Episodes {
		if !ep.Lost {
			owned[ep.Number] = true
		}
	}
	return owned
}

func (l listing) withinEnd(t time.Time) bool {
	return !t.IsZero() && (l.End.IsZero() || !t.After(l.End))
}

func (l listing) decorate(e *library.CalendarSlot) {
	if e.At == 0 {
		date, err := time.ParseInLocation(time.DateOnly, e.Date, tmdb.Beijing)
		if err != nil {
			return
		}
		t := l.Broadcast.after(date.Add(-time.Hour))
		// A Japanese date at 00:xx may still be the previous evening in China.
		if !l.withinEnd(t) || !t.Before(date.Add(24*time.Hour)) {
			return
		}
		e.At, e.Date, e.Estimated, e.Source = t.Unix(), localDay(t.Unix()), true, "Bangumi Data"
	}
	t := time.Unix(e.At, 0)
	if x := l.Stream.after(t.Add(-2 * time.Hour)); l.Site != "" && !x.IsZero() && !x.After(t.Add(24*time.Hour)) {
		e.Platform, e.PlatformAt = l.Site, x.Unix()
	}
}

func valid(e tmdb.Airing, count int) bool {
	if e.Episode < 1 || e.Episode > 9999 || count > 0 && e.Episode > count || e.At < 0 {
		return false
	}
	_, err := time.Parse(time.DateOnly, e.Date)
	return err == nil
}

func (p *Planner) query(ctx context.Context, s library.Season, old snapshot, links ids, l listing, now time.Time) snapshot {
	out := snapshot{Listing: l, History: old.History}
	events := map[int]library.CalendarSlot{}
	count, latest := s.Expected, s.Aired
	for _, ep := range s.Episodes {
		latest = max(latest, ep.Number)
	}
	var ok, failed, future, precise bool
	add := func(b tmdb.Broadcast, name string, primary bool) {
		if !primary && b.Count > 0 && ((count > 0 && count != b.Count) || latest > b.Count) {
			return
		}
		if b.Count > 0 && (primary || count == 0) {
			count = b.Count
		}
		ok = true
		out.Airing = out.Airing || b.Airing
		if primary {
			out.Ended = b.Ended && !b.Airing
		}
		if name == "AniList" {
			out.Hiatus = b.Hiatus
		}
		latest = max(latest, b.Aired)
		for _, e := range b.Schedule {
			if !valid(e, count) {
				continue
			}
			if e.At > 0 {
				e.Date = localDay(e.At)
				if e.At > now.Unix() {
					precise = true
				}
			}
			if prev, exists := events[e.Episode]; exists && prev.At > 0 {
				continue
			}
			events[e.Episode] = library.CalendarSlot{Airing: e, Source: name}
			if e.At > now.Unix() || e.At == 0 && e.Date >= localDay(now.Unix()) {
				future = true
			}
		}
	}
	// Check the season binding first. Only merge dates from compatible seasons.
	check := func(provider string, id, n int) {
		if id == 0 || provider == "tmdb" && p.cfg.TMDBKey == "" {
			return
		}
		var b tmdb.Broadcast
		var err error
		request, cancel := context.WithTimeout(ctx, 18*time.Second)
		defer cancel()
		if provider == "anilist" {
			b, err = p.client.CalendarAniList(request, id, now)
		} else {
			b, err = p.client.RecheckBroadcast(request, provider, id, n)
		}
		if err != nil {
			failed = true
			return
		}
		names := map[string]string{"tmdb": "TMDB", "anilist": "AniList", "bangumi": "Bangumi"}
		add(b, names[provider], provider == s.Provider)
	}
	check(s.Provider, s.ID, s.Season)
	if !out.Ended && s.Provider != "anilist" {
		check("anilist", links.AniList, s.Season)
	}
	if !out.Ended && !out.Hiatus && !future && s.Provider != "bangumi" {
		check("bangumi", links.Bangumi, s.Season)
	}
	if !out.Ended && !out.Hiatus && !future && s.Provider != "tmdb" && l.Season > 0 {
		check("tmdb", links.TMDB, l.Season)
	}
	if out.Ended {
		out.Checked = now
		return out
	}
	if !ok || failed {
		out.Failures = min(8, old.Failures+1)
	}
	if !ok || failed && !precise && !out.Hiatus {
		out.Stale = true
		out.Checked = old.Checked
		out.Airing = out.Airing || old.Airing
		if !ok {
			out.Hiatus = old.Hiatus
		}
		for _, e := range old.Events {
			if other, exists := events[e.Episode]; !exists || other.At == 0 && e.At > 0 && e.Date == other.Date {
				events[e.Episode] = e
			}
		}
		if len(events) == 0 {
			for _, show := range library.Following([]library.Season{s}) {
				for _, e := range show.Slots {
					e.Collected = false
					events[e.Episode] = e
				}
			}
		}
	} else {
		out.Checked = now
	}
	if out.Hiatus {
		out.Due = now.Add(6 * time.Hour)
		return out
	}

	prev := map[int]library.CalendarSlot{}
	out.Withdrawn = old.Withdrawn
	for _, e := range old.Events {
		prev[e.Episode] = e
		// Do not turn a retracted listing into a new weekly prediction.
		if other := events[e.Episode]; other.At == 0 && !out.Stale && !e.Estimated && e.Episode > latest && e.At > now.Unix() {
			if out.Withdrawn == 0 || e.Episode < out.Withdrawn {
				out.Withdrawn = e.Episode
			}
		}
	}
	if e, exists := events[out.Withdrawn]; out.Withdrawn <= latest || exists && e.At > 0 {
		out.Withdrawn = 0
	}
	// Keep an elapsed estimate pending until a real date or a new receipt
	// arrives. Never slide the same episode to next week on each refresh.
	if !future && !out.Stale && out.Withdrawn == 0 && latest > 0 && latest < 9999 && (count == 0 || latest < count) && out.Airing {
		n := latest + 1
		if v, ok := prev[n]; ok && v.Estimated && v.At <= now.Unix() {
			events[n] = v
		} else if t := l.Broadcast.after(now); l.withinEnd(t) && t.Sub(now) <= 8*24*time.Hour {
			events[n] = library.CalendarSlot{Airing: tmdb.Airing{Episode: n, At: t.Unix(), Date: localDay(t.Unix())}, Estimated: true, Source: "Bangumi Data"}
		}
	}
	for _, e := range events {
		if out.Withdrawn == 0 || e.Episode < out.Withdrawn || e.At > 0 {
			l.decorate(&e)
		}
		if e.Episode == old.Withdrawn && e.At > 0 {
			e.Changed = true
		}
		if v, exists := prev[e.Episode]; exists {
			changed := v.Date != e.Date || v.At > 0 && e.At > 0 && v.At != e.At
			e.Changed = e.Changed || v.Changed || changed && !v.Estimated && !e.Estimated
		}
		out.Events = append(out.Events, e)
	}
	sort.Slice(out.Events, func(i, j int) bool { return out.Events[i].Episode < out.Events[j].Episode })
	out.Due = nextCheck(now, out.Events, collected(s), out.Failures)
	return out
}
