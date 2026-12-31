package emby

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mediaflow/internal/config"
)

func serveLibrary(t *testing.T, w http.ResponseWriter, r *http.Request, root string) bool {
	t.Helper()
	switch r.URL.Path {
	case "/emby/Library/VirtualFolders":
		if err := json.NewEncoder(w).Encode([]map[string][]string{{"Locations": {root}}}); err != nil {
			t.Error(err)
		}
	case "/emby/Environment/DirectoryContents":
		if !strings.EqualFold(r.URL.Query().Get("Path"), root) {
			t.Error("wrong library root")
		}
		if err := json.NewEncoder(w).Encode([]string{}); err != nil {
			t.Error(err)
		}
	default:
		return false
	}
	if r.Method != "GET" || r.Header.Get("X-Emby-Token") == "" {
		t.Error("unauthorized directory check")
	}
	return true
}

func TestLocalLibraryMapping(t *testing.T) {
	cfg := config.Config{TargetType: "local", LocalRoot: `C:\Media`, EmbyKey: "test", EmbyURL: "http://127.0.0.1:8096"}
	for _, prefix := range []string{"", `\\server\library`, `C:\Mapped`} {
		cfg.EmbyPathPrefix = prefix
		c, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err = c.Enqueue(`C:\Media\剧集\Show`); err != nil {
			t.Fatal(err)
		}
		if prefix == "" {
			prefix = cfg.LocalRoot
		}
		want := prefix + `\剧集\Show`
		if c.pending[strings.ToLower(want)] != want {
			t.Fatal(c.pending)
		}
		if err = c.Enqueue(`C:\Other\Show`); err == nil {
			t.Fatal("outside library accepted")
		}
	}
}

func TestContinuousDownloadsFlush(t *testing.T) {
	received := make(chan batch, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveLibrary(t, w, r, `C:\Media`) {
			return
		}
		var b batch
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			t.Error(err)
		}
		received <- b
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c, err := New(config.Config{TargetType: "local", LocalRoot: `C:\Media`, EmbyKey: "demo", EmbyURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	c.window = 100 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	for _, dir := range []string{`C:\Media\A`, `C:\Media\B`} {
		if err := c.Enqueue(dir); err != nil {
			t.Fatal(err)
		}
	}
	repeat := time.NewTicker(c.window / 4)
	defer repeat.Stop()
	timeout := time.After(6 * c.window)
	for {
		select {
		case <-repeat.C:
			if err := c.Enqueue(`C:\Media\B`); err != nil {
				t.Fatal(err)
			}
		case b := <-received:
			if len(b.Updates) != 2 || b.Updates[0].Path != `C:\Media\A` {
				t.Fatal(b)
			}
			return
		case <-timeout:
			t.Fatal("continuous activity postponed the first refresh")
		}
	}
}

func TestBatch(t *testing.T) {
	received := make(chan batch, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveLibrary(t, w, r, `\\emby\映射`) {
			return
		}
		if r.Method != "POST" || r.URL.Path != "/emby/Library/Media/Updated" || r.Header.Get("X-Emby-Token") != "secret" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("unexpected Emby request")
		}
		var b batch
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			t.Error(err)
		}
		received <- b
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c, err := New(config.Config{NASRoot: `\\server\media`, EmbyPathPrefix: `\\emby\映射`, EmbyKey: "secret", EmbyURL: srv.URL + "/emby/"})
	if err != nil {
		t.Fatal(err)
	}
	if c.window != 8*time.Second {
		t.Fatal("wrong debounce window")
	}
	c.window = 120 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	for _, path := range []string{`\\server\media`, `\\server\media2\other`, `Z:\movies`, `\\server\media\..\other`} {
		if err = c.Enqueue(path); err == nil {
			t.Fatal("unsafe mapping", path)
		}
	}
	if err = c.Enqueue(`\\?\UNC\server\media\剧集\Show`); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	for _, path := range []string{`\\SERVER\media\剧集\show`, `\\server\media\电影\Movie`} {
		if err = c.Enqueue(path); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-received:
		t.Fatal("debounce timer did not restart")
	case <-time.After(80 * time.Millisecond):
	}
	select {
	case b := <-received:
		if len(b.Updates) != 2 {
			t.Fatal(b)
		}
		for _, u := range b.Updates {
			if u.UpdateType != "Created" || !strings.HasPrefix(u.Path, `\\emby\映射\`) {
				t.Fatal(u)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("refresh missing")
	}
	if err = c.Enqueue(`\\server\media\剧集\Next`); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if len(received) != 1 {
		t.Fatal("shutdown did not flush pending requests")
	}
	if err = c.Enqueue(`\\server\media\剧集\Late`); err == nil {
		t.Fatal("enqueue after close")
	}
}

func TestRetryAndRedirect(t *testing.T) {
	var count atomic.Int32
	ok := make(chan struct{}, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveLibrary(t, w, r, `\\server\media`) {
			return
		}
		switch count.Add(1) {
		case 1:
			http.Error(w, "try later", 503)
		case 2:
			w.WriteHeader(204)
			ok <- struct{}{}
		default:
			http.Redirect(w, r, "/wrong", 302)
		}
	}))
	defer srv.Close()
	c, err := New(config.Config{NASRoot: `\\server\media`, EmbyKey: "secret", EmbyURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	c.window = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	if err = c.Enqueue(`\\server\media\电影\Film`); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ok:
	case <-time.After(3 * time.Second):
		t.Fatal("no retry")
	}
	cancel()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	retry, err := c.send(context.Background(), []string{`\\server\media\电影\Film`})
	if retry || err == nil || count.Load() != 3 || strings.Contains(err.Error(), "secret") {
		t.Fatal(retry, err, count.Load())
	}
}

func TestOnlyReachableEmbyRootsAreRefreshed(t *testing.T) {
	const home = `\\nas\library`
	const serial = home + `\Anime\Serial`
	const other = `\\nas\extra\Anime\BDrip`
	var posts, checks atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != "private" || strings.Contains(r.URL.String(), "private") {
			t.Error("bad token handling")
		}
		switch r.URL.Path {
		case "/emby/Library/VirtualFolders":
			if err := json.NewEncoder(w).Encode([]map[string][]string{{"Locations": {serial, other}}}); err != nil {
				t.Error(err)
			}
		case "/emby/Environment/DirectoryContents":
			checks.Add(1)
			switch r.URL.Query().Get("Path") {
			case other:
				http.Error(w, "private details", 500)
			case serial:
				if err := json.NewEncoder(w).Encode([]string{}); err != nil {
					t.Error(err)
				}
			default:
				t.Error("unmapped folder read")
			}
		case "/emby/Library/Media/Updated":
			posts.Add(1)
			var b batch
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil || len(b.Updates) != 2 || b.Updates[0].Path != serial+`\A` || b.Updates[1].Path != serial+`\B` {
				t.Error("unexpected updates", err, b)
			}
			w.WriteHeader(204)
		default:
			t.Error("unexpected route", r.URL.Path)
		}
	}))
	defer srv.Close()
	c, err := New(config.Config{EmbyKey: "private", EmbyURL: srv.URL, TargetType: "local", LocalRoot: `C:\Library`, EmbyPathPrefix: home, Targets: map[string]string{"BDrip": `\\nas\extra`}})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := c.Diagnose(context.Background())
	byCategory := map[string]Location{}
	for _, row := range rows {
		byCategory[row.Category] = row
	}
	a, b, d := byCategory["Serial"], byCategory["BDrip"], byCategory["WEBrip"]
	if err != nil || len(byCategory) != 6 || a.Path != serial || a.Problem != "" || b.Root != other || b.Problem == "" || d.Root != "" || d.Problem == "" || posts.Load() != 0 || checks.Load() != 2 {
		t.Fatal(rows, err)
	}
	retry, err := c.send(context.Background(), []string{other + `\Offline`})
	if !retry || err == nil || !strings.Contains(err.Error(), "500") || strings.Contains(err.Error(), "private") || posts.Load() != 0 {
		t.Fatal("offline guard", retry, err)
	}
	retry, err = c.send(context.Background(), []string{serial + `\A`, serial + `\B`, other + `\C`, serial + `2\D`, serial})
	if retry || err == nil || posts.Load() != 1 || checks.Load() != 5 {
		t.Fatal("mixed batch", retry, err, posts.Load(), checks.Load())
	}
}
