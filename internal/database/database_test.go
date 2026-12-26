package database

import (
	"context"
	"mediaflow/internal/parser"
	"os"
	"path/filepath"
	"testing"
)

func TestPersistentDiscovery(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "数据库 & #1.db")
	ctx := context.Background()
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	native, err := parser.Native(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(native); err != nil {
		t.Fatal(err)
	}
	file := Source{Path: filepath.Join(dir, "test.mkv"), Size: 123}
	if _, err = db.Discover(ctx, []Source{file, {Path: "relative", Size: -1}}); err == nil {
		t.Fatal("bad batch accepted")
	}
	if n, err := db.Discover(ctx, []Source{file, file}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if err = db.Transition(ctx, 1, Detected, Completed, ""); err == nil {
		t.Fatal("skipped pipeline")
	}
	old := Detected
	for _, status := range []Status{Scraping, ManualReview, Scraping, Transferring, Verifying, Completed} {
		if err = db.Transition(ctx, 1, old, status, "review"); err != nil {
			t.Fatal(err)
		}
		old = status
	}
	if err = db.SaveSettings(ctx, map[string]string{"port": "8080"}); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	db = reopened
	if v, err := db.Setting(ctx, "port"); err != nil || v != "8080" {
		t.Fatal(v, err)
	}
	if n, err := db.Discover(ctx, []Source{file, {Path: file.Path, Size: 124}}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	var status, fp string
	if err = db.db.QueryRow("SELECT status,fingerprint FROM media_records WHERE id=1").Scan(&status, &fp); err != nil || status != "COMPLETED" || fp != file.Path+"_123" {
		t.Fatal(status, fp, err)
	}
}
