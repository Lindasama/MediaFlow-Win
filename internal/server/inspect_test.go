package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/tmdb"
	"mediaflow/internal/transfer"
)

func TestPreviewParallelProgressAndCancellation(t *testing.T) {
	a := scanFixture(t)
	ctx := context.Background()
	// Five candidates. Leave the first three waiting, then finish just one.
	for _, name := range []string{"Show.S01E03.mkv", "Show.S01E04.mkv", "Show.S01E05.mkv"} {
		path, err := parser.Native(filepath.Join(a.cfg.SourcePaths[0], name))
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = errors.Join(f.Truncate(52<<20), f.Close()); err != nil {
			t.Fatal(err)
		}
	}
	p, err := a.plan(ctx)
	if err != nil || p.Count != 5 {
		t.Fatal(p.Count, err)
	}
	var started atomic.Int32
	release := make(chan struct{}, 1)
	a.inspectFile = func(ctx context.Context, src database.Source) (transfer.Preview, error) {
		tmdb.ReportPreview(ctx, "TMDB · 获取海报")
		started.Add(1)
		select {
		case <-ctx.Done():
			return transfer.Preview{}, ctx.Err()
		case <-release:
			return transfer.Preview{Action: "new", Target: filepath.Base(src.Path), Check: strings.Repeat("a", 64)}, nil
		}
	}
	path := startJob(t, a, scanRequest{Action: "inspect", Version: p.Version, Selected: []int{5, 1, 3, 2, 4}})
	waitFor := func(done int, startedWant int32) {
		t.Helper()
		end := time.Now().Add(3 * time.Second)
		for time.Now().Before(end) {
			var state scanState
			if err := json.Unmarshal([]byte(request(t, a, "GET", path, "", 200)), &state); err != nil {
				t.Fatal(err)
			}
			if started.Load() > startedWant {
				t.Fatal("too many parallel requests")
			}
			if state.Stage == "inspect" && state.Current == done && len(state.Active) == 3 && started.Load() == startedWant {
				ready := true
				for _, activity := range state.Active {
					if activity.Phase != "TMDB · 获取海报" {
						ready = false
					}
					if activity.Name != filepath.Base(p.files[activity.Ref-1].Path) {
						t.Fatal("wrong progress assignment", activity)
					}
				}
				if ready {
					return
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("stuck waiting for preview progress", started.Load())
	}
	waitFor(0, 3)
	release <- struct{}{}
	waitFor(1, 4)
	request(t, a, "DELETE", path, "", 200)
	result := jobResult(t, a, path)
	if result.Plan == nil || result.Current != 1 || !strings.Contains(result.Error, "取消") || len(result.Active) != 0 {
		t.Fatal(result)
	}
	completed := 0
	for _, item := range result.Plan.Items {
		if item.Detail != nil {
			if item.Detail.Target != filepath.Base(item.Path) {
				t.Fatal("wrong result assignment", item)
			}
			completed++
		}
	}
	if completed != 1 {
		t.Fatal("lost partial results", completed)
	}
	if list, e := a.db.Pending(ctx); e != nil || len(list) > 0 {
		t.Fatal(list, e)
	}
}

func TestPreviewTimeoutIsLocalAndConfirmationAtomic(t *testing.T) {
	a := scanFixture(t)
	a.scans.fileTimeout = 120 * time.Millisecond
	ctx := context.Background()
	p, err := a.plan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("b", 64)
	a.inspectFile = func(ctx context.Context, src database.Source) (transfer.Preview, error) {
		if src.Path == p.files[0].Path {
			tmdb.ReportPreview(ctx, "测试来源 · 查询分集")
			<-ctx.Done()
			return transfer.Preview{}, ctx.Err()
		}
		return transfer.Preview{Target: "target.mkv", Check: hash, Action: "new"}, nil
	}
	req := scanRequest{Action: "inspect", Selected: []int{1, 2}, Version: p.Version}
	result := jobResult(t, a, startJob(t, a, req))
	if result.Error != "" || result.Current != 2 || result.Failed != 1 || result.Plan == nil {
		t.Fatal(result)
	}
	for _, item := range result.Plan.Items {
		if item.Ref == 1 && (item.Detail.Action != "error" || item.Detail.Check != "" || !strings.Contains(item.Detail.Message, "查询分集超时")) {
			t.Fatal(item.Detail)
		}
		if item.Ref == 2 && item.Detail.Check != hash {
			t.Fatal(item.Detail)
		}
	}
	req.Action = "submit"
	req.Checks = map[int]string{1: hash, 2: hash}
	result = jobResult(t, a, startJob(t, a, req))
	if !strings.Contains(result.Error, "超时") || result.Detected != 0 {
		t.Fatal(result)
	}
	if list, e := a.db.Pending(ctx); e != nil || len(list) > 0 {
		t.Fatal(list, e)
	}
}
