package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

func TestBackupRoundTripWithSafetyCopy(t *testing.T) {
	a := testApp(t)
	ctx := context.Background()
	dir := t.TempDir()
	source := database.Source{Path: filepath.Join(dir, "测试.S01E01.mkv"), Size: 42, Category: "anime"}
	if _, err := a.db.Discover(ctx, []database.Source{source}); err != nil {
		t.Fatal(err)
	}
	if err := a.db.Transition(ctx, 1, database.Detected, database.Failed, "sample failure"); err != nil {
		t.Fatal(err)
	}
	if err := a.db.SaveSettings(ctx, map[string]string{"custom": "original"}); err != nil {
		t.Fatal(err)
	}
	const confirm = `{"confirm":true}`
	request(t, a, "POST", "/api/backups", `{}`, 400)
	raw := request(t, a, "POST", "/api/backups", confirm, 201)
	var info backupInfo
	if err := json.Unmarshal([]byte(raw), &info); err != nil {
		t.Fatal(err)
	}
	if body := request(t, a, "GET", "/api/backups", "", 200); strings.Contains(body, a.cfg.Token) || !strings.Contains(body, info.ID) {
		t.Fatal("bad list")
	}
	endpoint := "/api/backups/" + info.ID + "/restore"
	request(t, a, "POST", endpoint, confirm, 409)
	a.queue.Pause(true)
	request(t, a, "POST", "/api/backups/invalid/restore", confirm, 409)
	if err := a.db.SaveSettings(ctx, map[string]string{"custom": "new"}); err != nil {
		t.Fatal(err)
	}
	if err := a.db.Retry(ctx, 1); err != nil {
		t.Fatal(err)
	}
	a.cfg.RetentionDays = 19
	a.cfg.Token = "token-kept"
	a.cfg.DataAllowlist = []string{"192.168.50.21"}
	request(t, a, "POST", endpoint, confirm, 202)
	if err := a.ApplyRestore(ctx, nil); err != nil {
		t.Fatal(err)
	}
	next := a.cfg
	ok, err := a.db.FinishRestore(ctx, a.dir, &next)
	if err != nil || !ok || next.RetentionDays != 0 || next.Token != "token-kept" || strings.Join(next.DataAllowlist, ",") != "192.168.50.21" {
		t.Fatal(ok, err)
	}
	if v, err := a.db.Setting(ctx, "custom"); err != nil || v != "original" {
		t.Fatal(v, err)
	}
	if r, err := a.db.Record(ctx, 1); err != nil || r.Source != source.Path || r.Status != database.Failed || r.Category != "anime" {
		t.Fatal(r, err)
	}
	events, err := a.db.Events(ctx)
	if err != nil || len(events) < 2 || !events[1].Retry {
		t.Fatal(events, err)
	}
	root, err := backupFolder(a.dir, a.cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 2 {
		t.Fatal(entries, err)
	}
	for _, item := range entries {
		if item.Name() == info.ID {
			continue
		}
		snap, err := a.readBackup(item.Name())
		if err != nil || snap.Config.RetentionDays != 19 || !strings.Contains(string(snap.Settings), `"new"`) {
			t.Fatal("safety snapshot", err)
		}
	}
	path, err := parser.AppFile(filepath.Join(root, info.ID))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("invalid backup"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = a.readBackup(info.ID); err == nil {
		t.Fatal("accepted corrupt backup")
	}
	if _, err = backupFolder(a.dir, config.Config{SourcePaths: []string{filepath.Join(a.dir, "MediaFlow.Backups")}}, true); err == nil {
		t.Fatal("allowed backup under source")
	}
}

func TestNotificationRetryAndRead(t *testing.T) {
	a := testApp(t)
	ctx := context.Background()
	dir := t.TempDir()
	for i := int64(1); i <= 2; i++ {
		if _, err := a.db.Discover(ctx, []database.Source{{Path: filepath.Join(dir, fmt.Sprintf("E%d.mkv", i)), Size: 10}}); err != nil {
			t.Fatal(err)
		}
		if err := a.db.Transition(ctx, i, database.Detected, database.Failed, "test"); err != nil {
			t.Fatal(err)
		}
	}
	if body := request(t, a, "GET", "/api/notifications", "", 200); !strings.Contains(body, `"retry":true`) {
		t.Fatal(body)
	}
	request(t, a, "POST", "/api/notifications/read", `{"ids":[1]}`, 200)
	if n, _, err := a.db.Unread(ctx); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	request(t, a, "POST", "/api/notifications/retry", `{"ids":[1,999]}`, 409)
	if r, err := a.db.Record(ctx, 1); err != nil || r.Status != database.Failed {
		t.Fatal(r, err)
	}
	request(t, a, "POST", "/api/notifications/retry", `{"ids":[1,2]}`, 200)
	request(t, a, "POST", "/api/notifications/retry", `{"ids":[1,2]}`, 409)
	if list, err := a.db.Pending(ctx); err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	if n, _, err := a.db.Unread(ctx); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

func TestMappingPreview(t *testing.T) {
	a := testApp(t)
	local := t.TempDir()
	input := object{"sources": []string{local}, "mappings": []config.Mapping{{Remote: "/tv", Local: local}}, "path": "/tv/Show.mkv"}
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]string
	if err = json.Unmarshal([]byte(request(t, a, "POST", "/api/qb/map", string(body), 200)), &out); err != nil || out["path"] != filepath.Join(local, "Show.mkv") {
		t.Fatal(out, err)
	}
	request(t, a, "POST", "/api/qb/map", strings.Replace(string(body), "/tv/Show", "/tvseries/Show", 1), 400)
}
