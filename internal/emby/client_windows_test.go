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
