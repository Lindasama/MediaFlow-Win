package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/scheduler"
)

func TestRemoteDiscovery(t *testing.T) {
	a := testApp(t)
	root := t.TempDir()
	source := filepath.Join(root, "WEBrip", "Show.S01E12.mkv")
	native, err := parser.Native(source)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(native), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(native, []byte("video"), 0600); err != nil {
		t.Fatal(err)
	}
	// Directory scans must never pick up this unselected file in WebUI mode.
	unselected, err := parser.Native(filepath.Join(root, "other.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(unselected)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(51 << 20); err != nil {
		t.Error(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("a", 40)
	var offline atomic.Bool
	var logins, queries atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" && r.Method == "POST" && r.FormValue("username") == "demo" && r.FormValue("password") == "secret" {
			logins.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "demo", Path: "/"})
			w.WriteHeader(204)
			return
		}
		cookie, e := r.Cookie("SID")
		if r.Method != "GET" || e != nil || cookie.Value != "demo" {
			t.Error("unexpected method or missing session")
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/api/v2/torrents/info":
			if offline.Load() {
				w.WriteHeader(503)
				return
			}
			if r.URL.Query().Get("filter") != "completed" {
				t.Error("wrong filter")
			}
			task := func(path, state, category string, progress float64) map[string]any {
				return map[string]any{"hash": hash, "name": "sample", "state": state, "progress": progress, "category": category, "content_path": path}
			}
			if err := json.NewEncoder(w).Encode([]any{
				task("/data/WEBrip/Show.S01E12.mkv", "queuedUP", "ani-rss", 1),
				task("/data/WEBrip", "stoppedUP", "", 1),
				task("/data/WEBrip", "checkingUP", "", 1),
				task("/data/WEBrip", "stalledUP", "games", 1),
				task("/data/WEBrip", "uploading", "", 0.95),
				task("/data/../unsafe", "stalledUP", "", 1),
				task("/data2/bad", "stalledUP", "", 1),
			}); err != nil {
				t.Error(err)
			}
		case "/api/v2/torrents/files":
			queries.Add(1)
			if r.URL.Query().Get("hash") != hash {
				t.Error("wrong torrent")
			}
			if _, err := w.Write([]byte(`[{"name":"Show.S01E12.mkv","size":5,"priority":1,"progress":1},{"name":"unselected.mkv","size":6,"priority":0,"progress":1},{"name":"partial.mkv","priority":1,"progress":0.5}]`)); err != nil {
				t.Error(err)
			}
		default:
			t.Error("unexpected API call")
			w.WriteHeader(404)
		}
	}))
	defer remote.Close()
	c := a.cfg
	c.QBURL, c.QBUsername, c.QBPassword = remote.URL, "demo", "secret"
	c.SourcePaths = []string{root}
	c.QBMode, c.QBRemoteRoot = "webui_preview", "/data"
	if err := c.Validate(a.dir); err != nil {
		t.Fatal(err)
	}
	q, err := scheduler.New(c, a.db)
	if err != nil {
		t.Fatal(err)
	}
	a.cfg, a.queue = c, q
	ctx := context.Background()
	var p scanPlan
	if err := json.Unmarshal([]byte(request(t, a, "GET", "/api/scan/preview", "", 200)), &p); err != nil {
		t.Fatal(err)
	}
	if p.Count != 1 || p.QB == nil || p.QB.Total != 7 || p.QB.Eligible != 4 || p.QB.Failed != 2 || p.Items[0].Folder != filepath.Join("Anime", "WEBrip") || queries.Load() != 2 || logins.Load() != 1 {
		t.Fatal(p, p.QB, queries.Load(), logins.Load())
	}
	if rows, err := a.db.Pending(ctx); err != nil || len(rows) != 0 {
		t.Fatal("preview enqueued", err)
	}
	offline.Store(true)
	if _, err := q.Scan(ctx); err == nil || q.PollStatus().Error == "" {
		t.Fatal("unavailable WebUI should fail")
	}
	if rows, err := a.db.Pending(ctx); err != nil || len(rows) != 0 {
		t.Fatal("fallback scan ran", err)
	}
	offline.Store(false)
	c.QBMode = "webui_auto"
	q, err = scheduler.New(c, a.db)
	if err != nil {
		t.Fatal(err)
	}
	work, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- q.Run(work) }()
	defer func() {
		stop()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		rows, err := a.db.Pending(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) > 0 {
			if len(rows) != 1 || rows[0].Path != source || rows[0].Category != "ani-rss" {
				t.Fatal(rows)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("automatic poll missing")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n, err := q.Scan(ctx); err != nil || n != 0 {
		t.Fatal("duplicate", n, err)
	}
	if err := a.db.Transition(ctx, 1, database.Detected, database.Failed, "manual"); err != nil {
		t.Fatal(err)
	}
	if err := a.db.Dismiss(ctx, []int64{1}); err != nil {
		t.Fatal(err)
	}
	if n, err := q.Scan(ctx); err != nil || n != 0 {
		t.Fatal("dismissed file requeued", n, err)
	}
}
