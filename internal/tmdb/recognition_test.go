package tmdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
)

func TestPreviewDoesNotLearnAndRecheckBypassesCache(t *testing.T) {
	c, api, root := mockClient(t)
	c.seriesMemory = true
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "preview.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	p, err := c.PreparePreview(ctx, db, filepath.Join(root, "Show.2020.S01E01.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Metadata.ID != 4 || p.Metadata.Episode == nil || p.Metadata.Episode.Number != 1 || len(p.Files()) != 4 {
		t.Error(p.Metadata, p.Files())
	}
	if err = p.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if list, err := db.SeriesList(ctx); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	if rows, err := db.Pending(ctx); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	for _, lookup := range []func(context.Context, string, int, int) (Broadcast, error){c.SeasonBroadcast, c.RecheckBroadcast, c.SeasonBroadcast} {
		if b, err := lookup(ctx, "tmdb", 4, 1); err != nil || b.Count != 2 {
			t.Fatal(b, err)
		}
	}
	for _, path := range []string{"/3/tv/4", "/3/tv/4/season/1"} {
		if hits := api.count(path); hits != 2 {
			t.Fatal(path, hits)
		}
	}
}

func TestSeriesAcrossRestart(t *testing.T) {
	c, api, dir := mockClient(t)
	c.seriesMemory = true
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "queue.db")
	open := func() *database.Store {
		db, err := database.Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open()
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	for i, name := range []string{"[组] Alias [13] [1080p].mkv", "[Other] Alias - 14 [720p].mkv", "Alias [01].mkv"} {
		id := int64(i + 1)
		if _, err := db.Discover(ctx, []database.Source{{Path: filepath.Join(dir, name), Size: 100}}); err != nil {
			t.Fatal(err)
		}
		if err := db.Transition(ctx, id, database.Detected, database.Scraping, ""); err != nil {
			t.Fatal(err)
		}
		var bound *Binding
		if i == 0 {
			bound = &Binding{Provider: "tmdb", MediaType: "tv", ID: 4, Season: 1, Episode: 1}
		}
		p, err := c.ScrapeRecord(ctx, db, id, bound)
		if i == 2 {
			if !errors.Is(err, ErrManualReview) || p != nil {
				t.Fatal("invalid offset did not stop", err)
			}
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if p.Metadata.ID != 4 || p.Parsed.Episode != i+1 {
			t.Error("wrong remembered identity", p.Parsed)
		}
		if err = p.Cleanup(); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if err = db.Close(); err != nil {
				t.Fatal(err)
			}
			db = open()
			c.provider = "bangumi"
			c.bangumi = "http://127.0.0.1:1"
		}
	}
	entries, err := db.SeriesList(ctx)
	if err != nil || len(entries) != 1 || entries[0].Offset != -12 || !entries[0].Confirmed || api.count("/3/search/tv") != 0 {
		t.Fatal(entries, err)
	}
	if err = db.ForgetSeries(ctx, entries[0].Key); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := db.SeriesMatch(ctx, entries[0].Key); err != nil || ok {
		t.Fatal("forget", err)
	}
}

func TestProviderFallback(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("api_key") {
			t.Error("cross-provider credential leak")
		}
		calls.Add(1)
		if r.URL.Path == "/search/subjects" {
			var q struct{ Keyword string }
			if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
				t.Error(err)
			}
			if q.Keyword == "Busy" {
				http.Error(w, "busy", 429)
				return
			}
		}
		if _, err := io.WriteString(w, `{"data":[]}`); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	c, api, dir := mockClient(t)
	c.bangumi = srv.URL
	c.provider = "bangumi"
	c.fallbacks = []string{"tmdb"}
	ctx := context.Background()
	p, err := c.Prepare(ctx, filepath.Join(dir, "[组] 星旅 ／ Show (2020) [01].mkv"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Metadata.Provider != "tmdb" || p.Parsed.Episode != 1 || calls.Load() != 2 || api.count("/3/search/tv") != 2 {
		t.Errorf("wrong fallback %v, calls %d", p.Metadata, calls.Load())
	}
	if err = p.Cleanup(); err != nil {
		t.Fatal(err)
	}
	before := calls.Load()
	if _, _, err := c.resolve(ctx, "Show [01-12].mkv", nil); !errors.Is(err, ErrManualReview) || calls.Load() != before {
		t.Fatal("range searched", err)
	}
	if _, _, err := c.resolve(ctx, "Show.mkv", &Binding{Provider: "tmdb", ID: 404, MediaType: "movie"}); !errors.Is(err, ErrManualReview) || calls.Load() != before {
		t.Fatal("manual fallback", err)
	}
	_, _, err = c.resolve(ctx, "[组] No.Match.mkv", nil)
	if !errors.Is(err, ErrManualReview) {
		t.Fatal("all misses must be reviewed", err)
	}
	_, _, err = c.resolve(ctx, "[组] Busy ／ No.Match.mkv", nil)
	var upstream *HTTPError
	if !errors.As(err, &upstream) || upstream.Status != 429 || errors.Is(err, ErrManualReview) {
		t.Fatal("lost retryable error", err)
	}
}

func TestArtworkFailureAndAutomaticSeries(t *testing.T) {
	ctx := context.Background()
	c, api, dir := mockClient(t)
	c.seriesMemory = true
	c.fallbacks = []string{"bangumi"}
	var searches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const item = `{"id":45,"type":2,"platform":"TV","name":"Show","date":"2020-01-01"}`
		var body string
		switch r.URL.Path {
		case "/search/subjects":
			searches.Add(1)
			body = `{"data":[` + item + `]}`
		case "/subjects/45":
			body = item
		case "/episodes":
			body = `{"total":2,"data":[{"id":7,"sort":1,"name":"One"},{"id":8,"sort":2,"name":"Two"}]}`
		default:
			t.Error("unexpected API", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	c.bangumi = srv.URL
	c.images = srv.URL + "/empty"
	c.clients["tmdb"].Transport = &failArtwork{base: http.DefaultTransport}
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	for i := 1; i <= 2; i++ {
		src := filepath.Join(dir, fmt.Sprintf("Show.2020.S01E%02d.mkv", i))
		if _, err := db.Discover(ctx, []database.Source{{Path: src, Size: 44}}); err != nil {
			t.Fatal(err)
		}
		if err := db.Transition(ctx, int64(i), database.Detected, database.Scraping, ""); err != nil {
			t.Fatal(err)
		}
		p, err := c.ScrapeRecord(ctx, db, int64(i), nil)
		if err != nil {
			t.Fatal(err)
		}
		if p.Metadata.Provider != "bangumi" || p.Metadata.Episode.Number != i || len(p.Files()) != 2 {
			t.Error(p.Metadata, p.Files())
		}
		if err = p.Cleanup(); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			c.cache = responseCache{}
		}
	}
	if api.count("/3/search/tv") != 1 || searches.Load() != 1 {
		t.Fatal("memory did not bypass searches")
	}
	entries, err := db.SeriesList(ctx)
	if err != nil || len(entries) != 1 || entries[0].Confirmed {
		t.Fatal(entries, err)
	}
}

type failArtwork struct{ base http.RoundTripper }

func (r *failArtwork) RoundTrip(req *http.Request) (*http.Response, error) {
	if strings.HasPrefix(req.URL.Path, "/empty/") {
		return nil, errors.New("artwork unavailable")
	}
	return r.base.RoundTrip(req)
}

func TestThreeSourceOrder(t *testing.T) {
	c, tmdbAPI, dir := mockClient(t)
	c.fallbacks = []string{"bangumi", "anilist"}
	var step atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("api_key") || r.Header.Get("Authorization") != "" {
			t.Error("credentials crossed providers")
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(string(raw), c.key) {
			t.Error("TMDB key in POST body")
		}
		switch r.URL.Path {
		case "/search/subjects":
			if step.Add(1) != 1 || tmdbAPI.count("/3/search/tv") != 1 {
				t.Error("incorrect provider order")
			}
			http.Error(w, "temporary outage", 503)
		case "/graphql":
			n := step.Add(1)
			if n != 2 && n != 3 {
				t.Error("unexpected request order", n)
			}
			if _, err = io.WriteString(w, `{"data":{"Page":{"media":[{"id":7,"format":"TV","title":{"native":"星旅"},"startDate":{"year":2024},"episodes":12}]}}}`); err != nil {
				t.Error(err)
			}
		default:
			t.Error("unexpected endpoint", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c.bangumi, c.anilist = srv.URL, srv.URL+"/graphql"
	p, err := c.Prepare(context.Background(), filepath.Join(dir, "[组] 星旅 [03].mkv"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := p.Cleanup(); err != nil {
			t.Error(err)
		}
	}()
	doc := readNFO(t, p, "tvshow.nfo")
	if step.Load() != 3 || doc.Unique == nil || doc.Unique.Type != "anilist" || doc.Unique.Value != 7 || p.Parsed.Episode != 3 {
		t.Fatal("third provider failed", doc, step.Load())
	}
}

func TestAnimeSeasonSelection(t *testing.T) {
	c, err := NewClient(config.Config{Provider: "bangumi"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.WriteString(w, `{"data":[{"id":2,"type":2,"name":"Very Very Long Show Title 第3季","platform":"TV","date":"2021-01-01"}]}`); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	c.bangumi = srv.URL
	if _, _, err := c.resolve(context.Background(), "Very Very Long Show Title S02E01.mkv", nil); !errors.Is(err, ErrManualReview) {
		t.Fatal("mixed seasons", err)
	}
}
