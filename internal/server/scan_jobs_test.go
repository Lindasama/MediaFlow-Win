package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/transfer"
)

func scanFixture(t *testing.T) *App {
	t.Helper()
	a := testApp(t)
	t.Cleanup(a.CloseScans)
	root := t.TempDir()
	a.cfg.SourcePaths = []string{root}
	a.cfg.TargetType = "local"
	a.cfg.LocalRoot = filepath.Join(t.TempDir(), "library")
	var err error
	a.engine, err = transfer.New(a.cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Show.S01E01.mkv", "Show.S01E02.mkv", "sample.mkv"} {
		path, err := parser.Native(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(f.Truncate(52<<20), f.Close()); err != nil {
			t.Fatal(err)
		}
	}
	return a
}

func startJob(t *testing.T, a *App, req scanRequest) string {
	t.Helper()
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var state scanState
	if err = json.Unmarshal([]byte(request(t, a, "POST", "/api/scan/jobs", string(b), 202)), &state); err != nil || state.ID == "" {
		t.Fatal(state, err)
	}
	return "/api/scan/jobs/" + state.ID
}

func jobResult(t *testing.T, a *App, path string) scanState {
	t.Helper()
	end := time.Now().Add(5 * time.Second)
	for time.Now().Before(end) {
		var state scanState
		if err := json.Unmarshal([]byte(request(t, a, "GET", path, "", 200)), &state); err != nil {
			t.Fatal(err)
		}
		if state.Done {
			return state
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("background job did not complete")
	return scanState{}
}

func TestSelectiveScanJob(t *testing.T) {
	a := scanFixture(t)
	ctx := context.Background()
	run := func(r scanRequest) scanState { return jobResult(t, a, startJob(t, a, r)) }
	p := run(scanRequest{Action: "scan"}).Plan
	if p == nil || p.Count != 2 || len(p.Items) != 3 {
		t.Fatal(p)
	}
	var second scanItem
	for _, i := range p.Items {
		if strings.HasSuffix(i.Path, "S01E02.mkv") {
			second = i
		}
		if i.Reason != "" && i.Ref != 0 {
			t.Fatal("skipped item is selectable")
		}
	}
	if second.Ref == 0 {
		t.Fatal(p)
	}
	req := scanRequest{Action: "submit", Version: p.Version}
	for _, ids := range [][]int{{0}, {99}, {1, 1}, {-1}} {
		req.Selected = ids
		if s := run(req); s.Error == "" || s.Detected != 0 {
			t.Fatal(s)
		}
	}
	request(t, a, "POST", "/api/scan/jobs", `{"action":"submit","selected":[]}`, 400)
	request(t, a, "POST", "/api/scan/jobs", `{"action":"submit","path":"arbitrary"}`, 400)
	const hash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	a.inspectFile = func(ctx context.Context, f database.Source) (transfer.Preview, error) {
		return transfer.Preview{Target: "same.mkv", Action: "new", Check: hash}, nil
	}
	req.Action = "inspect"
	req.Selected = []int{1, 2}
	if s := run(req); s.Error != "" || s.Plan == nil || s.Current != 2 || s.Plan.Items[0].Detail.Check != hash {
		t.Fatal(s)
	} else if runtime.GOOS == "windows" && (s.Plan.Available == nil || *s.Plan.Available == 0) {
		t.Fatal("missing free space reading", s.Plan.SpaceError)
	}
	req.Action = "submit"
	req.Checks = map[int]string{1: hash, 2: hash}
	if s := run(req); !strings.Contains(s.Error, "重复") {
		t.Fatal(s)
	}
	req.Selected = []int{second.Ref}
	req.Checks = map[int]string{second.Ref: strings.Repeat("0", 64)}
	if s := run(req); !strings.Contains(s.Error, "变化") {
		t.Fatal(s)
	}
	if tasks, err := a.db.Pending(ctx); err != nil || len(tasks) != 0 {
		t.Fatal(tasks, err)
	}
	req.Checks[second.Ref] = hash
	if s := run(req); s.Detected != 1 || s.Error != "" {
		t.Fatal(s)
	}
	if tasks, err := a.db.Pending(ctx); err != nil || len(tasks) != 1 || tasks[0].Path != second.Path {
		t.Fatal(tasks, err)
	}
	if s := run(req); s.Error == "" || s.Detected != 0 {
		t.Fatal(s)
	}
}

func TestCancelInspectionAndStop(t *testing.T) {
	a := scanFixture(t)
	p, err := a.plan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{}, 2)
	a.inspectFile = func(ctx context.Context, f database.Source) (transfer.Preview, error) {
		entered <- struct{}{}
		<-ctx.Done()
		return transfer.Preview{}, ctx.Err()
	}
	begin := func() string {
		path := startJob(t, a, scanRequest{Action: "inspect", Version: p.Version, Selected: []int{1}})
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("worker never entered")
		}
		return path
	}
	path := begin()
	request(t, a, "POST", "/api/scan/jobs", `{"action":"scan"}`, 409)
	request(t, a, "DELETE", path, "", 200)
	if s := jobResult(t, a, path); !strings.Contains(s.Error, "取消") {
		t.Fatal(s)
	}
	begin()
	a.CloseScans()
	request(t, a, "POST", "/api/scan/jobs", `{"action":"scan"}`, 409)
	if list, err := a.db.Pending(context.Background()); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
}

func TestSelectionRaceRollsBack(t *testing.T) {
	a := scanFixture(t)
	ctx := context.Background()
	p, err := a.plan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := a.db.DiscoverScan(ctx, p.files[1:]); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if n, err := a.db.DiscoverSelection(ctx, p.files); !errors.Is(err, database.ErrSelectionChanged) || n != 0 {
		t.Fatal(n, err)
	}
	if tasks, err := a.db.Pending(ctx); err != nil || len(tasks) != 1 || tasks[0].Path != p.files[1].Path {
		t.Fatal(tasks, err)
	}
}

func TestSeasonRequestValidation(t *testing.T) {
	a := testApp(t)
	if body := request(t, a, "GET", "/api/seasons?calendar=1", "", 200); strings.TrimSpace(body) != `{"items":[]}` {
		t.Fatal(body)
	}
	if body := request(t, a, "GET", "/api/seasons", "", 200); !strings.Contains(body, `"items":[]`) {
		t.Fatal(body)
	}
	for _, body := range []string{`{"provider":"unknown","id":1,"season":1}`, `{"provider":"tmdb","id":1,"season":0}`, `{"provider":"tmdb","id":-1,"season":1}`} {
		request(t, a, "POST", "/api/seasons/recheck", body, 400)
	}
	request(t, a, "POST", "/api/seasons/recheck", `{"provider":"tmdb","id":1,"season":1}`, 409)
}
