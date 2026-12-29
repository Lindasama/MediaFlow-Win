package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/scheduler"
	"mediaflow/internal/transfer"
)

func exclusionList(t *testing.T, a *App) []database.Exclusion {
	t.Helper()
	var body struct{ Items []database.Exclusion }
	if err := json.Unmarshal([]byte(request(t, a, "GET", "/api/exclusions", "", 200)), &body); err != nil {
		t.Fatal(err)
	}
	return body.Items
}

func TestRestoreExclusionsAndRepreview(t *testing.T) {
	a := scanFixture(t)
	ctx := context.Background()
	p, err := a.plan(ctx)
	if err != nil || p.Count != 2 {
		t.Fatal(p, err)
	}
	first, second := p.files[0], p.files[1]
	if n, err := a.db.Discover(ctx, []database.Source{first}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if err := a.db.Transition(ctx, 1, database.Detected, database.Failed, "unidentified"); err != nil {
		t.Fatal(err)
	}
	request(t, a, "POST", "/api/review/dismiss", `{"ids":[1]}`, 200)
	// Older databases can contain two markers for the same Windows path.
	if err := a.db.SaveSettings(ctx, map[string]string{
		fmt.Sprintf("undone:%s_%d", strings.ToUpper(first.Path), first.Size):   "1",
		fmt.Sprintf("undone:%s_%d", strings.ToUpper(second.Path), second.Size): "1",
	}); err != nil {
		t.Fatal(err)
	}
	list := exclusionList(t, a)
	if len(list) != 2 || list[0].Kind != "dismissed" || list[1].Kind != "undone" {
		t.Fatal(list)
	}
	one, two := list[0].ID, list[1].ID
	p, err = a.plan(ctx)
	if err != nil || p.Count != 0 {
		t.Fatal(p, err)
	}
	for _, item := range p.Items {
		if item.Path == first.Path && item.RestoreID != one || item.Path == second.Path && item.RestoreID != two {
			t.Fatal(item)
		}
	}
	const endpoint = "/api/exclusions/restore"
	request(t, a, "POST", endpoint, `{"ids":[]}`, 400)
	request(t, a, "POST", endpoint, `{"path":"arbitrary"}`, 400)
	request(t, a, "POST", endpoint, fmt.Sprintf(`{"ids":["%s","%s"]}`, one, one), 400)
	request(t, a, "POST", endpoint, fmt.Sprintf(`{"ids":["%s","%s"]}`, one, strings.Repeat("0", 64)), 409)
	request(t, a, "POST", "/api/scan/jobs", fmt.Sprintf(`{"action":"submit","restore":["%s","%s"]}`, one, one), 400)
	if len(exclusionList(t, a)) != 2 {
		t.Fatal("partial clear")
	}
	a.inspectFile = func(ctx context.Context, src database.Source) (transfer.Preview, error) {
		return transfer.Preview{Action: "new", Check: src.RestoreID("checked"), Target: filepath.Base(src.Path)}, nil
	}
	run := func(req scanRequest) scanState { return jobResult(t, a, startJob(t, a, req)) }
	inspect := run(scanRequest{Action: "inspect", Restore: []string{two, one}})
	plan := inspect.Plan
	if inspect.Error != "" || plan == nil || plan.Count != 2 || len(plan.Items) != 2 || len(plan.Restore) != 2 || inspect.Current != 2 {
		t.Fatal(inspect)
	}
	if len(exclusionList(t, a)) != 2 {
		t.Fatal("preview changed exclusions")
	}
	if n, err := a.db.DiscoverScan(ctx, []database.Source{first, second}); err != nil || n != 0 {
		t.Fatal("automatic discovery raced preview", n, err)
	}
	var chosen scanItem
	for _, item := range plan.Items {
		if item.Detail == nil || item.Detail.Action != "new" || item.Reason != "" || item.RestoreID != "" {
			t.Fatal(item)
		}
		if item.Path == first.Path {
			chosen = item
		}
	}
	if chosen.Ref == 0 || plan.Restore[chosen.Ref-1] != one {
		t.Fatal("restored reference mismatch")
	}
	req := scanRequest{Action: "submit", Restore: plan.Restore, Version: plan.Version, Selected: []int{chosen.Ref}, Checks: map[int]string{chosen.Ref: strings.Repeat("c", 64)}}
	if s := run(req); s.Error == "" || s.Detected != 0 || len(exclusionList(t, a)) != 2 {
		t.Fatal("stale recheck accepted", s)
	}
	req.Checks[chosen.Ref] = chosen.Detail.Check
	if s := run(req); s.Error != "" || s.Detected != 1 {
		t.Fatal(s)
	}
	if got := exclusionList(t, a); len(got) != 1 || got[0].ID != two {
		t.Fatal(got)
	}
	if s := run(req); s.Error == "" || s.Detected != 0 {
		t.Fatal("stale repeat", s)
	}
	request(t, a, "POST", endpoint, fmt.Sprintf(`{"ids":["%s"]}`, two), 200)
	if len(exclusionList(t, a)) != 0 {
		t.Fatal("not cleared")
	}
	if rows, err := a.db.Pending(ctx); err != nil || len(rows) != 1 || rows[0].Path != first.Path {
		t.Fatal(rows, err)
	}
	if p, err := a.plan(ctx); err != nil || p.Count != 1 || p.files[0].Path != second.Path {
		t.Fatal(p, err)
	}
}

func TestRestoreRulesAndQueueAtomicity(t *testing.T) {
	a := scanFixture(t)
	ctx := context.Background()
	p, err := a.plan(ctx)
	if err != nil || p.Count != 2 {
		t.Fatal(p, err)
	}
	first, second := p.files[0], p.files[1]
	if err := a.db.SaveSettings(ctx, map[string]string{fmt.Sprintf("undone:%s_%d", first.Path, first.Size): "1"}); err != nil {
		t.Fatal(err)
	}
	id := first.RestoreID("undone")
	if n, err := a.db.Discover(ctx, []database.Source{second}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if n, err := a.db.RestoreSelection(ctx, []database.Source{first, second}, []string{id}); n != 0 || !errors.Is(err, database.ErrSelectionChanged) {
		t.Fatal(n, err)
	}
	if len(exclusionList(t, a)) != 1 {
		t.Fatal("failed batch erased exclusion")
	}
	root := a.cfg.SourcePaths[0]
	for name, data := range map[string]string{"Show.OVA01.mkv": "short", "Empty.mp4": ""} {
		file, err := parser.Native(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	p, err = a.plan(ctx)
	if err != nil || p.Count != 0 {
		t.Fatal(p, err)
	}
	var rules []string
	for _, item := range p.Items {
		if item.Kind == "rule" && item.RestoreID != "" {
			rules = append(rules, item.RestoreID)
		}
		if (item.Size == 0 || item.Path == second.Path) && item.RestoreID != "" {
			t.Fatal("blocked row recoverable", item)
		}
	}
	if len(rules) != 2 {
		t.Fatal(p)
	}
	run := func(ids []string) scanState {
		return jobResult(t, a, startJob(t, a, scanRequest{Action: "submit", Restore: ids}))
	}
	if s := run([]string{id, strings.Repeat("0", 64)}); s.Error == "" || s.Detected != 0 || len(exclusionList(t, a)) != 1 {
		t.Fatal(s)
	}
	if s := run(append(rules, id)); s.Error != "" || s.Detected != 3 {
		t.Fatal(s)
	}
	if len(exclusionList(t, a)) != 0 {
		t.Fatal("direct submit left marker")
	}
	if s := run(rules); s.Error == "" || s.Detected != 0 {
		t.Fatal("replayed exception", s)
	}
	if rows, err := a.db.Pending(ctx); err != nil || len(rows) != 4 {
		t.Fatal(rows, err)
	}
}

func TestWebUIFilteredRestoreRechecksSelection(t *testing.T) {
	a := testApp(t)
	defer a.CloseScans()
	root := t.TempDir()
	path := filepath.Join(root, "Pack", "Show.NCOP01.mp4")
	native, err := parser.Native(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Dir(native), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(native, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	var omit atomic.Bool
	qb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test", Path: "/"})
			w.WriteHeader(204)
		case "/api/v2/torrents/info":
			if _, err := fmt.Fprint(w, `[{"hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","name":"Pack","category":"ani-rss","state":"stoppedUP","progress":1,"content_path":"/data/Pack"}]`); err != nil {
				t.Error(err)
			}
		case "/api/v2/torrents/files":
			priority := 1
			if omit.Load() {
				priority = 0
			}
			if _, err := fmt.Fprintf(w, `[{"name":"Pack/Show.NCOP01.mp4","size":4,"progress":1,"priority":%d}]`, priority); err != nil {
				t.Error(err)
			}
		default:
			t.Error(r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer qb.Close()
	a.cfg.QBMode, a.cfg.QBURL, a.cfg.QBRemoteRoot = "webui_auto", qb.URL, "/data"
	a.cfg.QBUsername, a.cfg.QBPassword, a.cfg.SourcePaths = "test", "secret", []string{root}
	a.queue, err = scheduler.New(a.cfg, a.db)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := a.queue.Scan(context.Background()); err != nil || n != 0 {
		t.Fatal("extra auto-enqueued", n, err)
	}
	p, err := a.plan(context.Background())
	if err != nil || len(p.Items) != 1 || p.Items[0].Kind != "rule" || p.Count != 0 {
		t.Fatal(p, err)
	}
	req := scanRequest{Action: "submit", Restore: []string{p.Items[0].RestoreID}}
	omit.Store(true)
	if s := jobResult(t, a, startJob(t, a, req)); s.Error == "" || s.Detected != 0 {
		t.Fatal("unselected file enqueued", s)
	}
	omit.Store(false)
	if s := jobResult(t, a, startJob(t, a, req)); s.Error != "" || s.Detected != 1 {
		t.Fatal(s)
	}
	if r, err := a.db.Record(context.Background(), 1); err != nil || r.Source != path || r.Category != "ani-rss" {
		t.Fatal(r, err)
	}
}
