package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

func TestNotifyToSQLite(t *testing.T) {
	testNotifyPipeline(t, "测试 & Demo (2024).mkv", false)
}

func TestNotifyToManualReview(t *testing.T) {
	// Multi-episode files are ambiguous and must never reach the NAS.
	testNotifyPipeline(t, "剧集.S01E01E02.mkv", true)
}

func testNotifyPipeline(t *testing.T, name string, enabled bool) {
	dir, root := t.TempDir(), t.TempDir()
	source := filepath.Join(root, name)
	native, err := parser.Native(source)
	if err != nil {
		t.Fatal(err)
	}
	const size = 51 << 20
	f, err := os.Create(native)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(size); err != nil {
		t.Error(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	c.Port = listener.Addr().(*net.TCPAddr).Port
	c.SourcePaths = []string{root}
	if enabled {
		c.NASRoot = `\\server\media`
		c.TMDBKey = "test-only"
		c.Proxy = "http://127.0.0.1:1"
	}
	cfg, err := parser.Native(filepath.Join(dir, config.Filename))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(cfg, data, 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serve(ctx, listener, dir, c) }()
	err = notify(dir, []string{"--path", source, "--root", root, "--category", "movies", "--token", c.Token})
	if err == nil && enabled {
		observer, openErr := database.Open(ctx, filepath.Join(dir, "mediaflow.db"))
		if openErr != nil {
			t.Fatal(openErr)
		}
		deadline := time.Now().Add(8 * time.Second)
		for {
			status, readErr := observer.RecordStatus(ctx, 1)
			if readErr != nil {
				t.Error(readErr)
				break
			}
			if status == database.ManualReview {
				break
			}
			if time.Now().After(deadline) {
				t.Errorf("job stalled in %s", status)
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if closeErr := observer.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}
	cancel()
	if serverErr := <-done; serverErr != nil {
		t.Fatal(serverErr)
	}
	if err != nil {
		t.Fatal(err)
	}

	ctx = context.Background()
	db, err := database.Open(ctx, filepath.Join(dir, "mediaflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	if token, err := db.Setting(ctx, "webhook_token"); err != nil || token != c.Token {
		t.Fatal("settings not persisted", err)
	}
	if count, err := db.Discover(ctx, []database.Source{{Path: source, Size: size}}); err != nil || count != 0 {
		t.Fatal("notification not persisted", count, err)
	}
	want := database.Detected
	if enabled {
		want = database.ManualReview
	}
	if got, err := db.RecordStatus(ctx, 1); err != nil || got != want {
		t.Fatal(got, err)
	}
}
