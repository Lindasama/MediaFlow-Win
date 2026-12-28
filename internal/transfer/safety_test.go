package transfer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"mediaflow/internal/database"
)

func testStore(t *testing.T) *database.Store {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func claimFixture(t *testing.T, db *database.Store, in input, id int64) *claim {
	t.Helper()
	ctx := context.Background()
	info, err := os.Stat(native(t, in.source))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := db.Discover(ctx, []database.Source{{Path: in.source, Size: info.Size()}}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if err := db.Transition(ctx, id, database.Detected, database.Scraping, ""); err != nil {
		t.Fatal(err)
	}
	m := database.Identity{Provider: "tmdb", MetadataID: in.meta.ID, Type: in.meta.MediaType, Title: in.meta.Title}
	if ep := in.meta.Episode; ep != nil {
		m.Season, m.Episode = ep.Season, ep.Number
	}
	if err := db.SaveIdentity(ctx, id, m); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ClaimTransfer(ctx, id, in.source, m); err != nil {
		t.Fatal(err)
	}
	r, err := db.Record(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return &claim{db: db, record: r}
}

// Seed real publication receipts for older editions in replacement tests.
func managedFixture(t *testing.T, in input, targets ...string) *claim {
	t.Helper()
	db := testStore(t)
	ctx := context.Background()
	old := in
	old.source = filepath.Join(t.TempDir(), filepath.Base(in.source))
	put(t, old.source, read(t, targets[0]))
	claimFixture(t, db, old, 1)
	if err := db.Transition(ctx, 1, database.Transferring, database.Verifying, ""); err != nil {
		t.Fatal(err)
	}
	var files []database.PublishedFile
	for _, p := range targets {
		info, err := os.Stat(native(t, p))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, database.PublishedFile{Path: p, Size: info.Size(), Modified: info.ModTime().UnixNano()})
	}
	if err := db.CompleteTransfer(ctx, 1, targets[0], files...); err != nil {
		t.Fatal(err)
	}
	return claimFixture(t, db, in, 2)
}

func TestProtectedPublication(t *testing.T) {
	for _, scenario := range []string{"unmanaged video", "unmanaged poster", "edited poster", "other ID", "other provider", "other edition", "no database"} {
		t.Run(scenario, func(t *testing.T) {
			e, in := fixture(t, false)
			b := planForTest(t, e, in)
			poster := filepath.Join(b.library, "poster.jpg")
			put(t, b.video, []byte("original"))
			put(t, poster, []byte("manual artwork"))
			var c *claim
			switch scenario {
			case "unmanaged video":
				c = claimFixture(t, testStore(t), in, 1)
			case "unmanaged poster":
				c = managedFixture(t, in, b.video)
			case "edited poster":
				c = managedFixture(t, in, b.video, poster)
				put(t, poster, []byte("revised manual artwork"))
			case "other ID":
				c = managedFixture(t, in, b.video, poster)
				c.record.MetadataID++
			case "other provider":
				c = managedFixture(t, in, b.video, poster)
				c.record.Provider = "anilist"
			case "other edition":
				c = managedFixture(t, in, b.video, poster)
				c.record.Source = filepath.Join(filepath.Dir(in.source), "Other.WEB-DL.mkv")
			}
			original := string(read(t, poster))
			_, err := e.run(context.Background(), in, 0, nil, c, 0)
			if !errors.Is(err, ErrConflict) {
				t.Fatal(err)
			}
			if string(read(t, b.video)) != "original" || string(read(t, poster)) != original {
				t.Fatal("changed existing library")
			}
			missing(t, b.video+".bak")
			missing(t, b.video+".part")
			missing(t, filepath.Join(b.library, "movie.nfo"))
		})
	}
}
func TestUncertainDiscKeepsOldEdition(t *testing.T) {
	x := libraryFixture(t)
	x.e.upgrade = true
	old := x.publish(1, 1, "WEB-DL", true)
	disc := x.publish(1, 1, "BD.WEB-DL", false)
	if err := x.maintain(false, 0); err != nil {
		t.Fatal(err)
	}
	if !x.record(old.ID).Undo || groupOf(disc) != "BDrip" {
		t.Fatal("unsafe upgrade")
	}
	read(t, old.Target)
	read(t, disc.Target)
}

func TestConflictingRecordGoesToReview(t *testing.T) {
	ctx := context.Background()
	db := testStore(t)
	e, in := fixture(t, false)
	in.meta.Provider = "tmdb"
	b := planForTest(t, e, in)
	put(t, b.video, []byte("user movie"))
	if n, err := db.Discover(ctx, []database.Source{{Path: in.source, Size: 9}}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if err := db.Transition(ctx, 1, database.Detected, database.Scraping, ""); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveIdentity(ctx, 1, database.Identity{Provider: in.meta.Provider, MetadataID: in.meta.ID, Title: in.meta.Title, Type: in.meta.MediaType}); err != nil {
		t.Fatal(err)
	}
	result, err := e.publishRecord(ctx, db, 1, in, nil, 0)
	if !errors.Is(err, ErrConflict) || result.Target != "" {
		t.Fatal(result, err)
	}
	r, err := db.Record(ctx, 1)
	if err != nil || r.Status != database.ManualReview || r.Error == "" || r.Undo || r.Target != "" {
		t.Fatal(r, err)
	}
	if string(read(t, b.video)) != "user movie" {
		t.Fatal("overwrote unmanaged video")
	}
	if err = db.Bind(ctx, database.Binding{IDs: []int64{1}, Type: "movie", TMDB: 73}); err != nil {
		t.Fatal(err)
	}
}
