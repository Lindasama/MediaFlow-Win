package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/library"
	"mediaflow/internal/qbittorrent"
	"mediaflow/internal/tmdb"
)

const feed = `{"items":[
 {"type":"tv","broadcast":"R/2026-12-31T15:30:00Z/P7D","sites":[{"site":"tmdb","id":"tv/100/season/2"},{"site":"aniList","id":"42"},{"site":"bangumi","id":55},{"site":"bilibili","broadcast":"R/2026-12-31T16:00:00Z/P7D"}]},
 {"type":"tv","sites":[{"site":"tmdb","id":"tv/100/season/1/episode/1"},{"site":"bangumi","id":23}]},
 {"type":"tv","sites":[{"site":"tmdb","id":"tv/500"},{"site":"bangumi","id":33}]},
 {"type":"tv","sites":[{"site":"tmdb","id":"tv/500"},{"site":"bangumi","id":34}]}
]}`

type fake struct {
	calls, catalogues     int
	ani, other            tmdb.Broadcast
	failure, otherFailure error
}

func (f *fake) CalendarData(context.Context) ([]byte, error) {
	f.catalogues++
	return []byte(feed), nil
}
func (f *fake) CalendarAniList(context.Context, int, time.Time) (tmdb.Broadcast, error) {
	f.calls++
	return f.ani, f.failure
}
func (f *fake) RecheckBroadcast(context.Context, string, int, int) (tmdb.Broadcast, error) {
	return f.other, f.otherFailure
}

func fixture() library.Season {
	return library.Season{Provider: "anilist", ID: 42, Season: 2, Title: "星旅", Broadcast: "连载中", Expected: 12, Folders: map[string]int{"Serial": 1}, Episodes: []library.SeasonEpisode{{Number: 1, Source: "private.mkv"}}}
}
func exact(n int, t time.Time) tmdb.Airing {
	return tmdb.Airing{Episode: n, At: t.Unix(), Date: localDay(t.Unix())}
}
func testDB(t *testing.T) *database.Store {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "plan.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func TestCatalogueSeparatesSeasonsAndAmbiguousIDs(t *testing.T) {
	idx, err := parseCatalogue([]byte(feed))
	if err != nil {
		t.Fatal(err)
	}
	k := key{Provider: "tmdb", ID: 100, Season: 2}
	linked, l := idx.resolve(k, nil)
	if linked.AniList != 42 || linked.Bangumi != 55 || l.Site != "哔哩哔哩" {
		t.Fatal(linked, l)
	}
	for _, id := range []int{100, 500} {
		k := key{Provider: "tmdb", ID: id, Season: 1}
		if linked, _ := idx.resolve(k, nil); linked != native(k) {
			t.Fatal("ambiguous or episode-level link", linked)
		}
	}
	linked, l = idx.resolve(k, []database.Series{{Provider: "tmdb", MetadataID: 100, Season: 2, IDs: ids{AniList: 99}, Confirmed: true}})
	if linked.AniList != 99 || linked.Bangumi != 0 || l.Site != "" {
		t.Fatal("overrode explicit link", linked, l)
	}
	if _, err = parseCatalogue([]byte(`{"items":[]}`)); err == nil {
		t.Fatal("accepted empty index")
	}
}

func TestCycleIsAnEstimateAndDoesNotShiftDateOnlySlots(t *testing.T) {
	idx, err := parseCatalogue([]byte(feed))
	if err != nil {
		t.Fatal(err)
	}
	_, l := idx.resolve(identify(fixture()), nil)
	e := library.CalendarSlot{Airing: tmdb.Airing{Episode: 2, Date: "2027-01-01"}}
	l.decorate(&e)
	if !e.Estimated || e.At != l.Broadcast.Start.Unix() || e.Date != "2026-12-31" || e.PlatformAt != e.At+1800 {
		t.Fatal(e)
	}
	unmatched := library.CalendarSlot{Airing: tmdb.Airing{Episode: 3, Date: "2027-01-02"}}
	l.decorate(&unmatched)
	if unmatched.At != 0 || unmatched.Estimated {
		t.Fatal(unmatched)
	}
	if t2 := l.Broadcast.after(l.Broadcast.Start.Add(time.Minute)); t2.Sub(l.Broadcast.Start) != 7*24*time.Hour {
		t.Fatal(t2)
	}
	for _, spec := range []string{"R/2026-12-31T15:30:00Z/P0D", "R/2026-12-31T15:30:00Z/P3D", "R/invalid/P7D"} {
		if !parseCycle(spec).after(l.Broadcast.Start.Add(time.Hour)).IsZero() {
			t.Fatal(spec)
		}
	}
}

func TestRefreshCadenceAndCollection(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		offset, want time.Duration
		failed       int
		collected    bool
	}{
		{8 * time.Hour, 6 * time.Hour, 0, false}, {3 * time.Hour, time.Hour, 0, false}, {time.Hour, 30 * time.Minute, 0, false},
		{-time.Hour, 30 * time.Minute, 0, false}, {-time.Hour, 6 * time.Hour, 0, true}, {time.Hour, 5 * time.Minute, 1, false},
		{time.Hour, 30 * time.Minute, 6, false}, {8 * time.Hour, 10 * time.Minute, 2, false},
	} {
		slots := []library.CalendarSlot{{Airing: exact(2, now.Add(tc.offset))}}
		if got := nextCheck(now, slots, map[int]bool{2: tc.collected}, tc.failed).Sub(now); got > tc.want || got < tc.want-time.Second {
			t.Error(tc, got)
		}
	}
}

func TestCacheRecheckChangeOfflineHiatusAndFinish(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	now := time.Now().Truncate(time.Second)
	s := fixture()
	rows := []library.Season{s}
	f := &fake{ani: tmdb.Broadcast{Count: 12, Airing: true, Schedule: []tmdb.Airing{exact(2, now.Add(time.Hour)), exact(3, now.Add(time.Hour))}}}
	p := New(config.Config{}, db, f)
	update := func(at time.Time) {
		t.Helper()
		if err := p.update(ctx, rows, at); err != nil {
			t.Fatal(err)
		}
	}
	update(now)
	if got := p.Calendar(rows); len(got) != 1 || len(got[0].Slots) != 2 || got[0].Slots[0].Source != "AniList" {
		t.Fatal(got)
	}
	p = New(config.Config{}, db, f)
	update(now.Add(time.Minute))
	if f.calls != 1 || f.catalogues != 1 || len(p.Calendar(rows)[0].Slots) != 2 {
		t.Fatal("restart bypassed cache")
	}
	f.ani.Schedule = []tmdb.Airing{exact(2, now.Add(4*time.Hour))}
	update(now.Add(30 * time.Minute))
	slots := p.Calendar(rows)[0].Slots
	if len(slots) != 1 || !slots[0].Changed || slots[0].At != now.Add(4*time.Hour).Unix() {
		t.Fatal(slots)
	}
	rows[0].Episodes = append(rows[0].Episodes, library.SeasonEpisode{Number: 2})
	if !p.Calendar(rows)[0].Slots[0].Collected {
		t.Fatal("failed to use current receipts")
	}
	rows[0] = s
	f.failure = errors.New("offline")
	f.otherFailure = f.failure
	update(now.Add(2 * time.Hour))
	if got := p.Calendar(rows)[0]; !got.Stale || len(got.Slots) != 1 || got.Slots[0].At != slots[0].At {
		t.Fatal(got)
	}
	f.failure = nil
	f.ani = tmdb.Broadcast{Hiatus: true}
	update(now.Add(2*time.Hour + 5*time.Minute))
	if got := p.Calendar(rows)[0]; got.Note != "休播中" || len(got.Slots) != 0 {
		t.Fatal(got)
	}
	f.ani = tmdb.Broadcast{Ended: true}
	update(now.Add(9 * time.Hour))
	calls := f.calls
	update(now.Add(18 * time.Hour))
	if f.calls != calls || len(p.Calendar(rows)) != 0 {
		t.Fatal("ended season still scheduled")
	}
	raw, err := db.Setting(ctx, cacheKey(identify(s)))
	if err != nil || strings.Contains(raw, "private.mkv") {
		t.Fatal(raw, err)
	}
}

func TestSourceConflictAndFallback(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	s := fixture()
	s.Provider = "tmdb"
	s.ID = 100
	f := &fake{ani: tmdb.Broadcast{Count: 24, Airing: true, Schedule: []tmdb.Airing{exact(2, now.Add(time.Hour))}}, other: tmdb.Broadcast{Count: 12, Airing: true, Schedule: []tmdb.Airing{{Episode: 2, Date: localDay(now.Add(time.Hour).Unix())}}}}
	p := New(config.Config{TMDBKey: "test"}, nil, f)
	got := p.query(context.Background(), s, snapshot{}, ids{AniList: 42}, listing{}, now)
	if len(got.Events) != 1 || got.Events[0].At != 0 || got.Events[0].Source != "TMDB" {
		t.Fatal(got)
	}
	f.ani.Count = 12
	f.otherFailure = errors.New("offline")
	got = p.query(context.Background(), s, snapshot{}, ids{AniList: 42}, listing{}, now)
	if got.Stale || len(got.Events) != 1 || got.Events[0].Source != "AniList" {
		t.Fatal(got)
	}
}

func TestDownloadPredictionRequiresRecentSameGroupAndRealTimes(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	k := identify(fixture())
	var events []library.CalendarSlot
	var torrents []qbittorrent.Download
	for i, delay := range []int{140000, 1800, 600, 3600} {
		ep := i + 1
		e := exact(ep, now.Add(-time.Duration(5-ep)*7*24*time.Hour))
		events = append(events, library.CalendarSlot{Airing: e})
		torrents = append(torrents, qbittorrent.Download{Title: "星旅", Path: "test.mkv", Episode: ep, Season: 2, Added: e.At + int64(delay), Group: "Aster", Progress: 1, Ready: true})
	}
	items := matchDownloads([]library.Season{fixture()}, nil, torrents)[k]
	samples := history(nil, items, now.Unix())
	target := library.CalendarSlot{Airing: exact(5, now.Add(time.Hour))}
	predict(&target, samples, events)
	if target.Samples != 3 || target.Group != "Aster" || target.Predicted != target.At+1800 {
		t.Fatal(target)
	}
	target = library.CalendarSlot{Airing: target.Airing}
	samples[0].Group = "other"
	predict(&target, samples, events)
	if target.Predicted != 0 {
		t.Fatal("mixed groups")
	}
	samples[0].Group = "Aster"
	events[1].Estimated = true
	predict(&target, samples, events)
	if target.Predicted != 0 {
		t.Fatal("trained on estimated times")
	}
}

func TestDownloadsUseOffsetsAndNeverLeakPaths(t *testing.T) {
	now := time.Now()
	s := fixture()
	copy := s
	copy.ID = 99
	rows := []library.Season{s, copy}
	torrents := []qbittorrent.Download{
		{Path: "same.mkv", Title: "星旅", Season: 2, Episode: 2, Added: now.Unix()},
		{Path: "incoming.mkv", Title: "Hoshi", Season: 1, Episode: 14, State: "downloading", Progress: 0.75},
	}
	links := []database.Series{{Name: "Hoshi", SourceSeason: 1, Provider: "anilist", MetadataID: 42, Season: 2, Offset: -12, Confirmed: true}}
	found := matchDownloads(rows, links, torrents)
	if len(found) != 1 || found[identify(s)][2].Progress != 0.75 {
		t.Fatal(found)
	}
	p := New(config.Config{QBMode: "webui_preview"}, nil, nil)
	p.current, p.downloadedAt = found, now
	p.states[identify(s)] = snapshot{Checked: now, Events: []library.CalendarSlot{{Airing: exact(2, now)}}}
	got := p.Calendar(rows)
	if got[0].Slots[0].Download != "下载中" {
		t.Fatal(got)
	}
	raw, err := json.Marshal(got)
	if err != nil || strings.Contains(string(raw), ".mkv") {
		t.Fatal(string(raw), err)
	}
	p.downloadedAt = now.Add(-4 * time.Minute)
	if p.Calendar(rows)[0].Slots[0].Download != "" {
		t.Fatal("stale progress")
	}
}

func TestNoExternalQueriesForInactiveSeasons(t *testing.T) {
	f := &fake{}
	p := New(config.Config{}, nil, f)
	a, b := fixture(), fixture()
	a.Folders = map[string]int{"WEBrip": 1}
	b.Broadcast = "已完结"
	if err := p.update(context.Background(), []library.Season{a, b}, time.Now()); err != nil || f.catalogues+f.calls != 0 {
		t.Fatal(err)
	}
}

func TestWithdrawnScheduleAndExpiredEstimates(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	s := fixture()
	f := &fake{ani: tmdb.Broadcast{Count: 12, Airing: true}}
	p := New(config.Config{}, nil, f)
	l := listing{Broadcast: cycle{Start: now.Add(time.Hour), Period: "P7D"}}
	prior := snapshot{Events: []library.CalendarSlot{{Airing: exact(2, now.Add(time.Hour))}}}
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		prior = p.query(ctx, s, prior, ids{}, l, now)
		if prior.Withdrawn != 2 || len(prior.Events) > 0 {
			t.Fatal(prior)
		}
	}
	f.ani.Schedule = []tmdb.Airing{exact(2, now.Add(8*time.Hour))}
	got := p.query(ctx, s, prior, ids{}, l, now)
	if got.Withdrawn != 0 || len(got.Events) != 1 || !got.Events[0].Changed {
		t.Fatal(got)
	}
	f.ani.Schedule = nil
	got = p.query(ctx, s, snapshot{}, ids{}, l, now)
	if len(got.Events) != 1 || !got.Events[0].Estimated {
		t.Fatal(got)
	}
	got = p.query(ctx, s, got, ids{}, l, now.Add(2*time.Hour))
	if len(got.Events) != 1 || got.Events[0].At != l.Broadcast.Start.Unix() {
		t.Fatal("estimate slid to next week", got)
	}
}

func TestArrivalPredictionViaReadOnlyWebUI(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	dir := t.TempDir()
	now := time.Now().Truncate(time.Second)
	s := fixture()
	s.Season = 1
	s.Title = "Show"
	var list []map[string]any
	f := &fake{ani: tmdb.Broadcast{Count: 12, Airing: true}}
	for n := 1; n <= 4; n++ {
		slot := exact(n, now.Add(time.Hour-time.Duration(4-n)*7*24*time.Hour))
		f.ani.Schedule = append(f.ani.Schedule, slot)
		if n == 4 {
			break
		}
		name := fmt.Sprintf("[Aster] Show S01E%02d.mkv", n)
		list = append(list, map[string]any{"name": name, "content_path": filepath.Join(dir, name), "state": "uploading", "progress": 1, "added_on": slot.At + int64(600*n), "completion_on": slot.At + 9000})
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.RequestURI() {
		case "POST /api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "fake", Path: "/"})
			if _, err := w.Write([]byte("Ok.")); err != nil {
				t.Error(err)
			}
		case "GET /api/v2/torrents/info?filter=all":
			if err := json.NewEncoder(w).Encode(list); err != nil {
				t.Error(err)
			}
		default:
			t.Error("unexpected request", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := config.Config{SourcePaths: []string{dir}, QBMode: "webui_auto", QBURL: srv.URL, QBUsername: "test", QBPassword: "fixture", AnimeDownloads: true}
	p := New(cfg, db, f)
	rows := []library.Season{s}
	if err := p.update(ctx, rows, now); err != nil {
		t.Fatal(err)
	}
	if err := p.syncDownloads(ctx); err != nil {
		t.Fatal(err)
	}
	got := p.Calendar(rows)[0]
	if len(got.Slots) != 1 || got.Slots[0].Samples != 3 || got.Slots[0].Predicted != got.Slots[0].At+1200 {
		t.Fatal(got)
	}
	p = New(cfg, db, f)
	if err := p.restore(ctx, identify(s)); err != nil {
		t.Fatal(err)
	}
	saved, _ := p.state(identify(s))
	if len(saved.History) != 3 || saved.History[0].Group != "Aster" {
		t.Fatal(saved.History)
	}
}
