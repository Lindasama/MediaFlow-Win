package server

import (
	"context"
	"encoding/json"
	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/scheduler"
	"mediaflow/internal/storage"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func newHybrid(t *testing.T, share, mode string) *App {
	t.Helper()
	dir := t.TempDir()
	ctx := context.Background()
	c, err := storage.Initialize(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	c.SourcePaths = []string{t.TempDir()}
	c.ShareMode, c.SharePath = mode, share
	c, err = c.Commit(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(ctx, config.DatabasePath(dir, true))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if e := db.Close(); e != nil {
			t.Error(e)
		}
	})
	q, err := scheduler.New(c, db)
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(dir, c, db, q)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
func encodeData(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
func packSample() database.SeriesPack {
	m := database.Series{Name: "测试", Title: "测试系列", Aliases: "測試別名", Season: 1, SourceSeason: 1, Provider: "bangumi", MetadataID: 121, IDs: database.ProviderIDs{TMDB: 445}}
	return database.SeriesPack{Schema: 1, Kind: "series", Items: []database.SeriesItem{{Root: "download_01", Relative: ".", Series: m}}}
}
func planData(t *testing.T, a *App, endpoint string, v dataRequest) dataRequest {
	t.Helper()
	raw := request(t, a, "POST", "/api/data/"+endpoint, encodeData(t, v), 200)
	var p struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal([]byte(raw), &p); err != nil || p.Version == "" {
		t.Fatal(err, raw)
	}
	v.Confirm, v.Version = true, p.Version
	return v
}
func TestSeriesExchange(t *testing.T) {
	ctx := context.Background()
	share := t.TempDir()
	a := newHybrid(t, share, "publisher")
	if err := a.syncMirror(ctx); err != nil {
		t.Fatal(err)
	}
	sample := packSample()
	req := planData(t, a, "import", dataRequest{Source: "upload", Data: encodeData(t, sample)})
	if list, err := a.db.SeriesList(ctx); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	request(t, a, "POST", "/api/data/import", encodeData(t, req), 200)
	request(t, a, "POST", "/api/data/import", encodeData(t, req), 409)
	for _, kind := range []string{"history", "csv", "series", "rules"} {
		body := request(t, a, "GET", "/api/data/export?kind="+kind, "", 200)
		if strings.Contains(body, a.cfg.Token) || strings.Contains(body, "webhook_token") || strings.Contains(body, "Users") || body == "" {
			t.Fatalf("unsafe or empty %s", kind)
		}
	}
	request(t, a, "POST", "/api/data/check", "{}", 200)
	req = planData(t, a, "share", dataRequest{})
	request(t, a, "POST", "/api/data/share", encodeData(t, req), 200)
	b := newHybrid(t, share, "subscriber")
	req = planData(t, b, "import", dataRequest{Source: "share"})
	request(t, b, "POST", "/api/data/import", encodeData(t, req), 200)
	got, err := b.db.SeriesList(ctx)
	if err != nil || len(got) != 1 || got[0].Directory != b.cfg.SourcePaths[0] || got[0].IDs.TMDB != 445 || got[0].IDs.Bangumi != 121 {
		t.Fatal(got, err)
	}
	key, err := database.SeriesFor(filepath.Join(b.cfg.SourcePaths[0], "test.mkv"), parser.Filename{MediaType: "tv", Title: "测试别名", Episode: 1, Season: 1})
	if err != nil {
		t.Fatal(err)
	}
	if v, ok, e := b.db.SeriesMatch(ctx, key.Key); e != nil || !ok || v.MetadataID != 121 {
		t.Fatal(v, e)
	}
	req = planData(t, b, "import", dataRequest{Source: "share"})
	if raw := request(t, b, "POST", "/api/data/import", encodeData(t, req), 200); !strings.Contains(raw, `"same":1`) {
		t.Fatal(raw)
	}
	req.Replace = true
	request(t, b, "POST", "/api/data/import", encodeData(t, req), 409)
	sample.Items[0].Title = "外部标题"
	raw := encodeData(t, sample)
	if err = parser.StateWrite(b.mirrorPath(), []byte(raw)); err != nil {
		t.Fatal(err)
	}
	b.mirrored = 0
	if err = b.syncMirror(ctx); err != nil {
		t.Fatal(err)
	}
	if data, e := parser.StateRead(b.mirrorPath(), maxPack); e != nil || raw != string(data) {
		t.Fatal("external edits lost", e)
	}
	if v := request(t, b, "GET", "/api/data/status", "", 200); !strings.Contains(v, `"external":true`) {
		t.Fatal(v)
	}
	req = planData(t, b, "import", dataRequest{Source: "mirror", Replace: true})
	request(t, b, "POST", "/api/data/import", encodeData(t, req), 200)
	if list, e := b.db.SeriesList(ctx); e != nil || list[0].Title != "外部标题" {
		t.Fatal(list, e)
	}
	sample.Items[0].Relative = "../private"
	request(t, b, "POST", "/api/data/import", encodeData(t, dataRequest{Source: "upload", Data: encodeData(t, sample)}), 409)
}
func TestRelocateDownloadHistory(t *testing.T) {
	a := newHybrid(t, "", "")
	ctx := context.Background()
	src := a.cfg.SourcePaths[0]
	dest := t.TempDir()
	file := filepath.Join(dest, "test.mkv")
	if err := os.WriteFile(file, []byte("example"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Discover(ctx, []database.Source{{Path: filepath.Join(src, "test.mkv"), Size: 7}}); err != nil {
		t.Fatal(err)
	}
	req := planData(t, a, "import", dataRequest{Source: "upload", Data: encodeData(t, packSample())})
	request(t, a, "POST", "/api/data/import", encodeData(t, req), 200)
	a.queue.Pause(true)
	req = planData(t, a, "relocate", dataRequest{Root: "download_01", To: dest})
	if r, e := a.db.Record(ctx, 1); e != nil || r.Source == file {
		t.Fatal("preview changed record", e)
	}
	request(t, a, "POST", "/api/data/relocate", encodeData(t, req), 202)
	if err := a.ApplyRestore(ctx, nil); err != nil {
		t.Fatal(err)
	}
	c := a.cfg
	if ok, e := a.db.FinishRestore(ctx, a.dir, &c); !ok || e != nil || c.SourcePaths[0] != dest {
		t.Fatal(ok, e)
	}
	if r, e := a.db.Record(ctx, 1); e != nil || r.Source != file {
		t.Fatal(r, e)
	}
	if n, e := a.db.Discover(ctx, []database.Source{{Path: file, Size: 7}}); e != nil || n != 0 {
		t.Fatal("duplicate after rebind", n, e)
	}
	if list, e := a.db.SeriesList(ctx); e != nil || len(list) != 1 || list[0].Directory != dest {
		t.Fatal(list, e)
	}
	if data, e := os.ReadFile(file); e != nil || string(data) != "example" {
		t.Fatal("source modified", e)
	}
}

func TestProtectedConflictAndNoChanges(t *testing.T) {
	a := newHybrid(t, "", "")
	p := packSample()
	p.Items[0].Locked = true
	req := planData(t, a, "import", dataRequest{Source: "upload", Data: encodeData(t, p)})
	request(t, a, "POST", "/api/data/import", encodeData(t, req), 200)
	p.Items[0].MetadataID = 999
	req = planData(t, a, "import", dataRequest{Source: "upload", Data: encodeData(t, p), Replace: true})
	result := request(t, a, "POST", "/api/data/import", encodeData(t, req), 200)
	if !strings.Contains(result, "已锁定") {
		t.Fatal(result)
	}
	if count := strings.Count(request(t, a, "GET", "/api/backups", "", 200), ".mfb"); count != 1 {
		t.Fatalf("created %d backups", count)
	}
	list, err := a.db.SeriesList(context.Background())
	if err != nil || len(list) != 1 || list[0].MetadataID != 121 {
		t.Fatal(list, err)
	}
}
func TestRulesAndAutomaticBackup(t *testing.T) {
	ctx := context.Background()
	a := newHybrid(t, "", "")
	a.cfg.BackupHours = 1
	if err := a.autoBackup(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.autoBackup(ctx); err != nil {
		t.Fatal(err)
	}
	list := request(t, a, "GET", "/api/backups", "", 200)
	if strings.Count(list, ".mfb") != 1 {
		t.Fatal(list)
	}
	p := rules(a.cfg)
	p.Aliases = []config.Alias{{Canonical: "学生会", Names: []string{"學會"}, Enabled: true}}
	req := planData(t, a, "import", dataRequest{Source: "upload", Data: encodeData(t, p)})
	request(t, a, "POST", "/api/data/import", encodeData(t, req), 202)
	next, err := config.Load(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	index, err := next.AliasIndex()
	if err != nil || config.Canonical(index, "学会") != "学生会" || next.Token != a.cfg.Token {
		t.Fatal(index, err)
	}
}
func TestProtectedProfileAndSnapshot(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows DPAPI")
	}
	a := newHybrid(t, "", "")
	a.cfg.Protect = true
	c, err := a.cfg.Commit(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	a.cfg = c
	info, err := a.createBackup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{filepath.Join(a.dir, "MediaFlow.Backups", info.ID), filepath.Join(a.dir, "data", "profiles", c.Revision, "credentials.json")} {
		data, e := parser.StateRead(f, maxBackupSize)
		if e != nil || strings.Contains(string(data), c.Token) {
			t.Fatal("unprotected data", e)
		}
	}
	if _, err = a.readBackup(info.ID); err != nil {
		t.Fatal(err)
	}
}
