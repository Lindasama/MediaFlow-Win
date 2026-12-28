package qbittorrent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
)

func TestIncrementalSyncAndMappings(t *testing.T) {
	ctx := context.Background()
	a, b := t.TempDir(), t.TempDir()
	file := filepath.Join(b, "Pack", "Show.S01E01.mkv")
	fixture(t, file, 10)
	var requests, revision atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var result any
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test", Path: "/"})
			w.WriteHeader(204)
			return
		case "/api/v2/torrents/info":
			result = []torrent{{Hash: strings.Repeat("a", 40), Name: "Pack", Category: "tv", Progress: 1, Content: "/data/tv/Pack", State: "stoppedUP", Finished: int64(revision.Load())}}
		case "/api/v2/torrents/files":
			requests.Add(1)
			size, priority := int64(10), 1
			result = []torrentFile{{Name: "Pack/Show.S01E01.mkv", Size: &size, Priority: &priority, Progress: 1}}
		default:
			t.Error(r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if err := json.NewEncoder(w).Encode(result); err != nil {
			t.Error(err)
		}
	}))
	defer remote.Close()
	cfg := config.Config{QBMode: "webui_auto", QBURL: remote.URL, QBUsername: "test", QBPassword: "sample", Categories: []string{"tv"}, SourcePaths: []string{a, b}, QBMappings: []config.Mapping{{Remote: "/data", Local: a}, {Remote: "/data/tv", Local: b}}}
	if err := cfg.ValidateMappings(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"/data2/show", "/data/tv/../escape", "/DATA/TV/episode"} {
		if _, _, err := cfg.ResolveDownload(bad); err == nil {
			t.Fatal(bad)
		}
	}
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "queue.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	cache := new(Cache)
	check := func(full bool, verify *database.Store, want int32) {
		t.Helper()
		res, err := PollCached(ctx, cfg, nil, cache, full, verify)
		if err != nil || requests.Load() != want || len(res.Files) != 1 || res.Files[0].Path != file || res.Mappings["/data/tv"] != 1 {
			t.Fatal(res, err, requests.Load(), want)
		}
	}
	check(false, nil, 1)
	check(false, nil, 1)
	check(false, db, 2)
	if _, err = db.DiscoverScan(ctx, []database.Source{{Path: file, Size: 10}}); err != nil {
		t.Fatal(err)
	}
	check(false, db, 2)
	check(true, nil, 3)
	revision.Store(1)
	check(false, nil, 4)
	fixture(t, file, 11)
	res, err := PollCached(ctx, cfg, nil, cache, false, nil)
	if err != nil || res.Failed != 1 || len(res.Files) != 0 || requests.Load() != 5 {
		t.Fatal(res, err)
	}
	cfg.QBMappings = append(cfg.QBMappings, config.Mapping{Remote: "/data/tv/", Local: a})
	if err = cfg.ValidateMappings(); err == nil {
		t.Fatal("duplicate mapping")
	}
	cfg.QBMappings = []config.Mapping{{Remote: "/data", Local: t.TempDir()}}
	if err = cfg.ValidateMappings(); err == nil {
		t.Fatal("mapping outside roots")
	}
}
