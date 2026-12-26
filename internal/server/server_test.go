package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/scheduler"
)

func testApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	c, err := config.LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(context.Background(), filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	q, err := scheduler.New(c, db)
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(dir, c, db, q)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func request(t *testing.T, a *App, method, path, body string, status int) string {
	t.Helper()
	r := httptest.NewRequest(method, "http://127.0.0.1:8080"+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:45001"
	r.Header.Set("X-MediaFlow", "console")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
	}
	return w.Body.String()
}

func TestConsoleSettings(t *testing.T) {
	a := testApp(t)
	for _, path := range []string{"/", "/style.css", "/app.js", "/tailwind.css", "/vue.js"} {
		if request(t, a, "GET", path, "", 200) == "" {
			t.Fatal("empty asset", path)
		}
	}
	for _, origin := range []string{"", "https://example.org"} {
		r := httptest.NewRequest("GET", "http://localhost/api/settings", nil)
		r.RemoteAddr = "127.0.0.1:45001"
		if origin != "" {
			r.Header.Set("X-MediaFlow", "console")
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != 403 || strings.Contains(w.Body.String(), a.cfg.Token) {
			t.Fatal("unexpected credential access")
		}
	}
	cmd := request(t, a, "GET", "/api/qb/command", "", 200)
	for _, part := range []string{"notify", "%F", "%R", "%N", "%I", "%L", a.cfg.Token} {
		if !strings.Contains(cmd, part) {
			t.Fatal("missing command argument")
		}
	}
	request(t, a, "PUT", "/api/settings", "{}", 400)
	var cfg config.Config
	if err := json.Unmarshal([]byte(request(t, a, "GET", "/api/settings", "", 200)), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.ScanMinutes++
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	request(t, a, "PUT", "/api/settings", string(data), 200)
	select {
	case <-a.Changed:
	default:
		t.Fatal("no reload")
	}
	saved, err := config.LoadOrCreate(a.dir)
	if err != nil || saved.ScanMinutes != cfg.ScanMinutes || a.NextConfig.Token != cfg.Token {
		t.Fatal("settings did not persist", err)
	}
	request(t, a, "PUT", "/api/settings", string(data), 409)
}

func TestLocalAnimeSettings(t *testing.T) {
	a := testApp(t)
	c := a.cfg
	c.SourcePaths = []string{t.TempDir()}
	c.TargetType = "local"
	c.Provider = "bangumi"
	c.LocalRoot = filepath.Join(c.SourcePaths[0], "Media")
	save := func(status int) {
		data, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		request(t, a, "PUT", "/api/settings", string(data), status)
	}
	save(400)
	c.LocalRoot = t.TempDir()
	c.Provider = "unknown"
	save(400)
	c.Provider = "anilist"
	save(200)
	loaded, err := config.Load(a.dir)
	if err != nil || loaded.Destination() != c.LocalRoot || loaded.Provider != "anilist" || loaded.TMDBKey != "" {
		t.Fatal("invalid settings", err)
	}
	queue, err := scheduler.New(loaded, a.db)
	if err != nil {
		t.Fatal(err)
	}
	app, err := New(a.dir, loaded, a.db, queue)
	if err != nil {
		t.Fatal(err)
	}
	result := request(t, app, "GET", "/api/dashboard", "", 200)
	if !strings.Contains(result, `"configured":true`) || !strings.Contains(result, `"target_type":"local"`) || !strings.Contains(result, `"provider":"anilist"`) {
		t.Fatal(result)
	}
	request(t, app, "GET", "/api/metadata/search?provider=bangumi&type=tv&by_id=true&q=bad", "", 422)
	request(t, app, "GET", "/api/tmdb/search?type=tv&q=any", "", 409)
}

func TestSeriesAPI(t *testing.T) {
	a := testApp(t)
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "Show.S01E03.mkv")
	if _, err := a.db.Discover(ctx, []database.Source{{Path: src, Size: 444}}); err != nil {
		t.Fatal(err)
	}
	if err := a.db.Transition(ctx, 1, database.Detected, database.Scraping, ""); err != nil {
		t.Fatal(err)
	}
	f, err := parser.ParseAnimeFilename(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	series, err := database.SeriesFor(src, f)
	if err != nil {
		t.Fatal(err)
	}
	series.Title, series.Provider, series.MetadataID, series.Season = "Show", "anilist", 123, 1
	if err = a.db.SaveMatch(ctx, 1, database.Identity{Type: "tv", Title: "Show", Provider: "anilist", MetadataID: 123, Season: 1, Episode: 3}, &series); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(request(t, a, "GET", "/api/series", "", 200), series.Key) {
		t.Fatal("series missing")
	}
	request(t, a, "DELETE", "/api/series/webhook_token", "", 409)
	request(t, a, "DELETE", "/api/series/"+series.Key, "", 200)
	if strings.TrimSpace(request(t, a, "GET", "/api/series", "", 200)) != "[]" {
		t.Fatal("forget failed")
	}
	if r, err := a.db.Record(ctx, 1); err != nil || r.MetadataID != 123 {
		t.Fatal("forget affected existing task", r, err)
	}
}

func TestRecognizeAgain(t *testing.T) {
	a := testApp(t)
	ctx := context.Background()
	root := t.TempDir()
	if _, err := a.db.Discover(ctx, []database.Source{{Path: filepath.Join(root, "Show.E01.mp4"), Size: 41}, {Path: filepath.Join(root, "Show.E02.mp4"), Size: 45}}); err != nil {
		t.Fatal(err)
	}
	if err := a.db.Transition(ctx, 1, database.Detected, database.Scraping, ""); err != nil {
		t.Fatal(err)
	}
	if err := a.db.Transition(ctx, 1, database.Scraping, database.ManualReview, "low score"); err != nil {
		t.Fatal(err)
	}
	const path = "/api/review/recognize"
	request(t, a, "POST", path, `{"ids":[1,2]}`, 409)
	request(t, a, "POST", path, `{"ids":[1,1]}`, 409)
	if err := a.db.Transition(ctx, 2, database.Detected, database.Failed, "offline"); err != nil {
		t.Fatal(err)
	}
	request(t, a, "POST", "/api/review/bind", `{"ids":[2],"media_type":"tv","tmdb_id":123,"season":1,"start_episode":2}`, 200)
	if err := a.db.Transition(ctx, 2, database.Detected, database.Failed, "offline"); err != nil {
		t.Fatal(err)
	}
	request(t, a, "POST", path, `{"ids":[1,2]}`, 409)
	request(t, a, "POST", path, `{"ids":[1]}`, 200)
	if item, err := a.db.Record(ctx, 1); err != nil || item.Status != database.Detected || item.Error != "" {
		t.Fatal(item, err)
	}
	if item, err := a.db.Record(ctx, 2); err != nil || item.TMDBID != 123 || item.Status != database.Failed {
		t.Fatal(item, err)
	}
}

func TestQueueAndManualBinding(t *testing.T) {
	a := testApp(t)
	ctx := context.Background()
	src := t.TempDir()
	if n, err := a.db.Discover(ctx, []database.Source{{Path: filepath.Join(src, "a.mkv"), Size: 101}, {Path: filepath.Join(src, "b.mkv"), Size: 102}, {Path: filepath.Join(src, "c.mkv"), Size: 103}}); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	for _, id := range []int64{1, 2} {
		if err := a.db.Transition(ctx, id, database.Detected, database.Scraping, ""); err != nil {
			t.Fatal(err)
		}
		if err := a.db.Transition(ctx, id, database.Scraping, database.ManualReview, "low confidence"); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.db.Transition(ctx, 3, database.Detected, database.Failed, "offline"); err != nil {
		t.Fatal(err)
	}
	request(t, a, "POST", "/api/queue", `{"paused":true}`, 200)
	request(t, a, "POST", "/api/records/3/retry", "", 200)
	request(t, a, "POST", "/api/records/3/retry", "", 409)
	request(t, a, "POST", "/api/records/1/undo", "", 409)
	request(t, a, "GET", "/api/records?view=history&page=0", "", 400)
	dashboard := request(t, a, "GET", "/api/dashboard", "", 200)
	if !strings.Contains(dashboard, `"review":2`) || !strings.Contains(dashboard, `"paused":true`) {
		t.Fatal(dashboard)
	}
	list := request(t, a, "GET", "/api/records?view=review&q=b.mkv", "", 200)
	if !strings.Contains(list, `"total":1`) || !strings.Contains(list, `"id":2`) {
		t.Fatal(list)
	}
	bind := `{"ids":[2,1],"media_type":"tv","tmdb_id":123,"season":0,"start_episode":3,"episode_offset":-1}`
	request(t, a, "POST", "/api/review/bind", strings.Replace(bind, "2,1", "2,3", 1), 409)
	if r, err := a.db.Record(ctx, 2); err != nil || r.Status != database.ManualReview || r.TMDBID != 0 {
		t.Fatal("partial bind", r, err)
	}
	request(t, a, "POST", "/api/review/bind", bind, 200)
	tasks, err := a.db.Pending(ctx)
	if err != nil || len(tasks) != 3 || tasks[0].Episode != 3 || tasks[1].Episode != 2 || tasks[0].TMDBID != 123 || tasks[1].Type != "tv" {
		t.Fatal(tasks, err)
	}
	request(t, a, "POST", "/api/queue", `{"paused":false}`, 200)
	if a.queue.Paused() {
		t.Fatal("still paused")
	}
}
