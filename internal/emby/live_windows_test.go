package emby

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/parser"
)

// Explicit opt-in only. Use an already indexed show and verify its episode
// IDs after a single debounced notification. No media files are created.
func TestLiveEmbyRefresh(t *testing.T) {
	if os.Getenv("MEDIAFLOW_EMBY_REFRESH") != "1" {
		t.Skip("opt-in Emby refresh of an existing series")
	}
	cfg := config.Config{
		EmbyURL: os.Getenv("MEDIAFLOW_EMBY_URL"), EmbyKey: os.Getenv("MEDIAFLOW_EMBY_KEY"),
		TargetType: "nas", NASRoot: os.Getenv("MEDIAFLOW_EMBY_ROOT"), Layout: "categorized",
	}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 85*time.Second)
	defer cancel()
	rows, err := c.Diagnose(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var root string
	for _, row := range rows {
		t.Logf("%s matched=%t readable=%t", row.Category, row.Root != "", row.Problem == "")
		if row.Category == "Serial" && row.Problem == "" {
			root = row.Path
		}
	}
	if root == "" {
		t.Fatal("Serial is unavailable, skipping submission")
	}
	show, err := parser.Absolute(os.Getenv("MEDIAFLOW_EMBY_SHOW"))
	if err != nil || !strings.EqualFold(filepath.Dir(show), root) {
		t.Fatal("expected an existing direct child of Serial")
	}
	series := os.Getenv("MEDIAFLOW_EMBY_SERIES")
	if series == "" || len(series) > 20 || strings.Trim(series, "0123456789") != "" {
		t.Fatal("invalid series ID")
	}
	episodes := func() map[string]string {
		var r struct {
			Items            []struct{ Id, Path string }
			TotalRecordCount int
		}
		_, err := c.read(ctx, "/Items?ParentId="+series+"&Recursive=true&IncludeItemTypes=Episode&Fields=Path&EnableImages=false&Limit=2000", &r)
		if err != nil || r.TotalRecordCount != len(r.Items) || len(r.Items) == 0 {
			t.Fatal("incomplete episode list", err)
		}
		out := map[string]string{}
		for _, item := range r.Items {
			path, err := parser.Absolute(item.Path)
			if err != nil || item.Id == "" || !parser.Within(show, path) {
				t.Fatal("episode outside verified series")
			}
			native, err := parser.ReadPath(path)
			if err != nil {
				t.Fatal(err)
			}
			st, err := os.Stat(native)
			if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
				t.Fatal("episode unavailable", err)
			}
			out[item.Id] = path
		}
		return out
	}
	before := episodes()
	sent := make(chan error, 1)
	c.OnBatch = func(n int, e error) {
		if n != 1 {
			e = errors.New("expected exactly one series")
		}
		sent <- e
	}
	start := time.Now()
	for range 2 {
		if err := c.Enqueue(show); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 1)
	run, stop := context.WithCancel(ctx)
	defer stop()
	go func() { done <- c.Run(run) }()
	select {
	case err := <-sent:
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("Emby accepted one refresh for two events after %v", time.Since(start))
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Second)
	after := episodes()
	for id, path := range before {
		if after[id] != path {
			t.Fatal("indexed episode changed")
		}
	}
	t.Logf("verified %d episode IDs and paths before and after refresh", len(before))
}
