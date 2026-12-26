package database

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func TestTransferState(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "transfer.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	path := filepath.Join(t.TempDir(), "video.mkv")
	if n, err := db.Discover(ctx, []Source{{Path: path, Size: 12345}}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if err = db.Transition(ctx, 1, Detected, Scraping, ""); err != nil {
		t.Fatal(err)
	}
	m := Identity{Type: "tv", Title: "示例", TMDBID: 12, Season: 0, Episode: 1}
	if err = db.SaveIdentity(ctx, 1, m); err != nil {
		t.Fatal(err)
	}
	wrong := m
	wrong.Episode = 2
	if _, err = db.ClaimTransfer(ctx, 1, path, wrong); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("mismatched episode", err)
	}
	if n, err := db.ClaimTransfer(ctx, 1, path, m); err != nil || n != 12345 {
		t.Fatal(n, err)
	}
	if _, err = db.ClaimTransfer(ctx, 1, path, m); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("duplicate claim", err)
	}
	target := `\\server\media\剧集\示例 (2024)\Season 00\示例 - S00E01 - 特典.mkv`
	if err = db.CompleteTransfer(ctx, 1, target); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("skipped verification", err)
	}
	if err = db.Transition(ctx, 1, Transferring, Verifying, ""); err != nil {
		t.Fatal(err)
	}
	if err = db.CompleteTransfer(ctx, 1, target); err != nil {
		t.Fatal(err)
	}
	var status Status
	var got string
	if err = db.db.QueryRow("SELECT status,target_path FROM media_records WHERE id=1").Scan(&status, &got); err != nil || status != Completed || got != target {
		t.Fatal(status, got, err)
	}
}
