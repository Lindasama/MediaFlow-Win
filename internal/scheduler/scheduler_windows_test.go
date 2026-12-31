package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/tmdb"
	"mediaflow/internal/transfer"
)

func fixture(t *testing.T) (*database.Store, config.Config) {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "queue.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db, config.Config{TMDBKey: "test-key", NASRoot: `\\server\media`, SourcePaths: []string{t.TempDir()}, ScanMinutes: 30}
}

func file(t *testing.T, root, name string) database.Source {
	t.Helper()
	path := filepath.Join(root, name)
	native, err := parser.Native(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(native)
	if err != nil {
		t.Fatal(err)
	}
	const size = 51 << 20
	if err = errors.Join(f.Truncate(size), f.Close()); err != nil {
		t.Fatal(err)
	}
	return database.Source{Path: path, Size: size}
}

func TestWriterAndStableWindow(t *testing.T) {
	src := file(t, t.TempDir(), "演示.mkv")
	native, err := parser.Native(src.Path)
	if err != nil {
		t.Fatal(err)
	}
	writer, err := os.OpenFile(native, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	err = ready(ctx, src, time.Millisecond)
	if closeErr := writer.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if !errors.Is(err, errWriting) {
		t.Fatal("open writer passed", err)
	}
	start := time.Now()
	if err = ready(ctx, src, stableWindow); err != nil || time.Since(start) < 3*time.Second {
		t.Fatal("unstable", err)
	}
	src.Size++
	if err = ready(ctx, src, time.Millisecond); !errors.Is(err, errChanged) {
		t.Fatal("wrong size accepted", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err = ready(cancelled, src, stableWindow); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestArchiveRecheckWithoutNewDownloads(t *testing.T) {
	db, cfg := fixture(t)
	cfg.AutoArchive = true
	cfg.Layout = "merged"
	cfg.QBMode = "webui_preview"
	cfg.TargetType = "local"
	cfg.LocalRoot = t.TempDir()
	s, err := New(cfg, db)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	src := database.Source{Path: filepath.Join(cfg.SourcePaths[0], "Show.WEB-DL.mkv"), Size: 5}
	if n, err := db.Discover(ctx, []database.Source{src}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if err = db.Transition(ctx, 1, database.Detected, database.Scraping, ""); err != nil {
		t.Fatal(err)
	}
	m := database.Identity{Provider: "tmdb", MetadataID: 12, Type: "tv", Title: "Show", Season: 1, Episode: 1}
	if err = db.SaveIdentity(ctx, 1, m); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ClaimTransfer(ctx, 1, src.Path, m); err != nil {
		t.Fatal(err)
	}
	if err = db.Transition(ctx, 1, database.Transferring, database.Verifying, ""); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg.LocalRoot, "Anime", "Serial", "Show (2025)", "Season 01", "Show - S01E01 - Pilot.mkv")
	native, err := parser.Native(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(native), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(native, []byte("video"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(native)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.CompleteTransfer(ctx, 1, path, database.PublishedFile{Path: path, Size: 5, Modified: info.ModTime().UnixNano()}); err != nil {
		t.Fatal(err)
	}
	s.interval = 20 * time.Millisecond
	var checks atomic.Int32
	s.broadcast = func(context.Context, string, int, int) (tmdb.Broadcast, error) {
		return tmdb.Broadcast{Count: 1, Ended: checks.Add(1) > 1}, nil
	}
	done := make(chan struct{})
	go func() { defer close(done); s.maintenanceLoop(ctx) }()
	defer func() { cancel(); <-done }()
	for {
		r, err := db.Record(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if r.Target != path {
			if checks.Load() < 2 || filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(r.Target)))) != "WEBrip" {
				t.Fatal(r)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestPeriodicScanAndDedup(t *testing.T) {
	db, cfg := fixture(t)
	cfg.TMDBKey = ""
	file(t, cfg.SourcePaths[0], "Fallback.mp4")
	s, err := New(cfg, db)
	if err != nil || s.interval != 30*time.Minute {
		t.Fatal(err)
	}
	s.interval = 15 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		pending, err := db.Pending(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(pending) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timer did not find video")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if n, err := s.Scan(context.Background()); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

func scrapeOK(ctx context.Context, db *database.Store, id int64, _ *tmdb.Binding) (*tmdb.Prepared, error) {
	m := database.Identity{Type: "movie", Title: "测试", TMDBID: 33}
	if err := db.SaveIdentity(ctx, id, m); err != nil {
		return nil, err
	}
	return &tmdb.Prepared{Metadata: tmdb.Metadata{MediaType: m.Type, ID: m.TMDBID, Title: m.Title}}, nil
}

func TestQueueRetryReviewAndRefresh(t *testing.T) {
	db, cfg := fixture(t)
	var calls, refresh, pushes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/emby/Library/VirtualFolders":
			if err := json.NewEncoder(w).Encode([]map[string][]string{{"Locations": {cfg.NASRoot}}}); err != nil {
				t.Error(err)
			}
			return
		case "/emby/Environment/DirectoryContents":
			if r.URL.Query().Get("Path") != cfg.NASRoot {
				t.Error("incorrect Emby library")
			}
			if err := json.NewEncoder(w).Encode([]string{}); err != nil {
				t.Error(err)
			}
			return
		}
		if r.URL.Path != "/emby/Library/Media/Updated" || r.Header.Get("X-Emby-Token") != "test" {
			t.Error("incorrect Emby endpoint")
		}
		refresh.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	cfg.EmbyURL, cfg.EmbyKey = srv.URL, "test"
	s, err := New(cfg, db)
	if err != nil {
		t.Fatal(err)
	}
	s.base, s.stable = 10*time.Millisecond, time.Millisecond
	reviewed := make(chan struct{})
	completed := make(chan struct{})
	s.scrape = func(ctx context.Context, db *database.Store, id int64, b *tmdb.Binding) (*tmdb.Prepared, error) {
		if id == 2 {
			err := db.Transition(ctx, id, database.Scraping, database.ManualReview, "ambiguous")
			close(reviewed)
			return nil, errors.Join(tmdb.ErrManualReview, err)
		}
		if calls.Add(1) == 1 {
			err := db.Transition(ctx, id, database.Scraping, database.Failed, "busy")
			return nil, errors.Join(&tmdb.HTTPError{Status: 429}, err)
		}
		return scrapeOK(ctx, db, id, b)
	}
	s.push = func(ctx context.Context, db *database.Store, id int64, p *tmdb.Prepared, report func(transfer.Progress)) (transfer.Result, error) {
		pushes.Add(1)
		if err := db.Transition(ctx, id, database.Scraping, database.Transferring, ""); err != nil {
			return transfer.Result{}, err
		}
		report(transfer.Progress{Status: database.Transferring, Percent: 40})
		if s.Progress()[id].Percent != 40 {
			t.Error("lost progress")
		}
		if err := db.Transition(ctx, id, database.Transferring, database.Verifying, ""); err != nil {
			return transfer.Result{}, err
		}
		result := transfer.Result{Target: `\\server\media\电影\测试 (2024)\video.mkv`, Library: `\\server\media\电影\测试 (2024)`}
		if err := db.CompleteTransfer(ctx, id, result.Target); err != nil {
			return transfer.Result{}, err
		}
		close(completed)
		return result, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	files := []database.Source{file(t, cfg.SourcePaths[0], "film.mkv"), file(t, cfg.SourcePaths[0], "review.mkv")}
	if n, err := s.Discover(ctx, files); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	for i := 0; i < 8; i++ {
		s.Wake()
	}
	for _, signal := range []chan struct{}{reviewed, completed} {
		select {
		case <-signal:
		case <-time.After(3 * time.Second):
			t.Fatal("worker stalled")
		}
	}
	if n, err := s.Discover(ctx, files); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	cancel()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || refresh.Load() != 1 || pushes.Load() != 1 {
		t.Fatal(calls.Load(), refresh.Load(), pushes.Load())
	}
	if err = db.Transition(context.Background(), 2, database.ManualReview, database.Scraping, ""); err != nil {
		t.Fatal(err)
	}
}

func TestRetryLimitsAndBusyDelay(t *testing.T) {
	db, cfg := fixture(t)
	s, err := New(cfg, db)
	if err != nil {
		t.Fatal(err)
	}
	s.stable = time.Millisecond
	ctx := context.Background()
	files := []database.Source{file(t, cfg.SourcePaths[0], "retry.mkv"), file(t, cfg.SourcePaths[0], "busy.mkv")}
	if _, err = s.Discover(ctx, files); err != nil {
		t.Fatal(err)
	}
	tasks, err := db.Pending(ctx)
	if err != nil || len(tasks) != 2 {
		t.Fatal(tasks, err)
	}
	s.scrape = func(context.Context, *database.Store, int64, *tmdb.Binding) (*tmdb.Prepared, error) {
		return nil, &tmdb.HTTPError{Status: 503}
	}
	j := &job{task: tasks[0]}
	for n := 0; n < maxRetries; n++ {
		start := time.Now()
		due := s.attempt(ctx, j)
		delay := s.base << n
		if due.Before(start.Add(delay)) || due.After(time.Now().Add(delay)) {
			t.Fatal(n, due)
		}
	}
	if !s.attempt(ctx, j).IsZero() {
		t.Fatal("unbounded retries")
	}
	if err = db.Transition(ctx, 1, database.Failed, database.Detected, ""); err != nil {
		t.Fatal(err)
	}
	s.scrape = scrapeOK
	s.push = func(ctx context.Context, db *database.Store, id int64, _ *tmdb.Prepared, _ func(transfer.Progress)) (transfer.Result, error) {
		if err := db.Transition(ctx, id, database.Scraping, database.Transferring, ""); err != nil {
			return transfer.Result{}, err
		}
		return transfer.Result{}, transfer.ErrBusy
	}
	start := time.Now()
	due := s.attempt(ctx, &job{task: tasks[1]})
	if due.Before(start.Add(10*time.Minute)) || due.After(time.Now().Add(10*time.Minute)) {
		t.Fatal("wrong lock retry", due)
	}
}
