package database

import (
	"context"
	"path/filepath"
	"testing"
)

func TestRecoverQueue(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, err := Open(ctx, filepath.Join(root, "queue.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	for i, status := range []Status{Scraping, Transferring, Verifying, ManualReview, Completed, Failed} {
		if _, err = db.Discover(ctx, []Source{{Path: filepath.Join(root, string(status)+".mkv"), Size: int64(i + 1)}}); err != nil {
			t.Fatal(err)
		}
		if _, err = db.db.Exec("UPDATE media_records SET status=? WHERE id=?", status, i+1); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.RecoverQueue(ctx); err != nil {
		t.Fatal(err)
	}
	pending, err := db.Pending(ctx)
	if err != nil || len(pending) != 2 || pending[0].ID != 1 || pending[1].ID != 2 {
		t.Fatal(pending, err)
	}
	for i, want := range []Status{Detected, Detected, Failed, ManualReview, Completed, Failed} {
		var got Status
		if err = db.db.QueryRow("SELECT status FROM media_records WHERE id=?", i+1).Scan(&got); err != nil || got != want {
			t.Fatal(i, want, got, err)
		}
	}
}
