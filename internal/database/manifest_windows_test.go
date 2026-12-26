package database

import (
	"context"
	"path/filepath"
	"testing"
)

func TestPublicationOwnership(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := Open(ctx, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	inputs := []Source{{Path: filepath.Join(dir, "a.mkv"), Size: 123}, {Path: filepath.Join(dir, "b.mkv"), Size: 123}, {Path: filepath.Join(dir, "upgrade.mkv"), Size: 123}}
	if n, err := db.Discover(ctx, inputs); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	const first = `\\nas\media\show\a.mkv`
	const second = `\\nas\media\show\b.mkv`
	const poster = `\\nas\media\show\poster.jpg`
	for i, target := range []string{first, second, first} {
		id := int64(i + 1)
		prev := Detected
		for _, status := range []Status{Scraping, Transferring, Verifying} {
			if err := db.Transition(ctx, id, prev, status, ""); err != nil {
				t.Fatal(err)
			}
			prev = status
		}
		if err := db.CompleteTransfer(ctx, id, target, PublishedFile{Path: target, Size: 123, Modified: id}, PublishedFile{Path: poster, Size: 55, Modified: id}); err != nil {
			t.Fatal(err)
		}
	}
	old, err := db.Record(ctx, 1)
	if err != nil || old.Undo {
		t.Fatal("superseded video can be removed", old, err)
	}
	files, err := db.Files(ctx, 2)
	if err != nil || len(files) != 2 || len(files[1].Owners) != 2 || files[1].Modified != 3 {
		t.Fatal(files, err)
	}
	if err := db.Forget(ctx, 2, first); err == nil {
		t.Fatal("accepted changed target")
	}
	if err := db.Forget(ctx, 2, second); err != nil {
		t.Fatal(err)
	}
	files, err = db.Files(ctx, 3)
	if err != nil || len(files) != 2 || len(files[1].Owners) != 1 || files[1].Owners[0] != 3 {
		t.Fatal(files, err)
	}
	stats, err := db.Stats(ctx)
	if err != nil || stats.Today != 2 || stats.Bytes != 246 {
		t.Fatal(stats, err)
	}
	if n, err := db.DiscoverScan(ctx, inputs); err != nil || n != 0 {
		t.Fatal("scan resurrected undo", n, err)
	}
	if n, err := db.Discover(ctx, inputs); err != nil || n != 1 {
		t.Fatal("explicit webhook ignored", n, err)
	}
}
