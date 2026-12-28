package transfer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mediaflow/internal/database"
)

// Leave real moves and SQLite writes in place without running the in-process
// defer. Reopen SQLite at each possible boundary, as a new service would.
func TestPublicationRecovery(t *testing.T) {
	for _, stop := range []string{"backup", "partial", "replaced-part", "published", "committed", "edited-backup"} {
		t.Run(stop, func(t *testing.T) {
			ctx := context.Background()
			e, in := fixture(t, false)
			b := planForTest(t, e, in)
			put(t, b.video, []byte("old-version"))
			dbPath := filepath.Join(t.TempDir(), "reopen.db")
			db, err := database.Open(ctx, dbPath)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if db != nil {
					if err := db.Close(); err != nil {
						t.Error(err)
					}
				}
			}()
			old := in
			old.source = filepath.Join(t.TempDir(), filepath.Base(in.source))
			put(t, old.source, read(t, b.video))
			claimFixture(t, db, old, 1)
			info, err := os.Stat(native(t, b.video))
			if err != nil {
				t.Fatal(err)
			}
			if err = db.Transition(ctx, 1, database.Transferring, database.Verifying, ""); err != nil {
				t.Fatal(err)
			}
			if err = db.CompleteTransfer(ctx, 1, b.video, database.PublishedFile{Path: b.video, Size: info.Size(), Modified: info.ModTime().UnixNano()}); err != nil {
				t.Fatal(err)
			}
			c := claimFixture(t, db, in, 2)
			c.record.Target = b.video
			if err = b.preflight(ctx, c); err != nil {
				t.Fatal(err)
			}
			txn, err := beginFiles(ctx, db, c.record, database.PublishFiles, b.library)
			if err != nil {
				t.Fatal(err)
			}
			video := b.items[0]
			if err = video.backup(ctx, txn); err != nil {
				t.Fatal(err)
			}
			if stop == "partial" || stop == "replaced-part" {
				f, err := os.OpenFile(video.target+".part", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				if err = txn.stage(ctx, f); err != nil {
					t.Fatal(errors.Join(err, f.Close()))
				}
				_, err = f.Write([]byte("new"))
				if err = errors.Join(err, f.Close()); err != nil {
					t.Fatal(err)
				}
				if stop == "replaced-part" {
					if err = renameNew(video.target+".part", video.target+".keep"); err != nil {
						t.Fatal(err)
					}
					put(t, b.video+".part", []byte("external"))
				}
			}
			if stop == "committed" || stop == "published" || stop == "edited-backup" {
				if err = video.copyPart(ctx, make([]byte, 128), &meter{Progress: Progress{Total: 9}}, txn); err != nil {
					t.Fatal(err)
				}
				if err = db.Transition(ctx, 2, database.Transferring, database.Verifying, ""); err != nil {
					t.Fatal(err)
				}
				if err = video.verify(); err != nil {
					t.Fatal(err)
				}
				if err = video.publish(ctx, txn); err != nil {
					t.Fatal(err)
				}
				if stop != "published" {
					if err = db.CompleteTransfer(ctx, 2, b.video, database.PublishedFile{Path: b.video, Size: 9, Modified: video.modified}); err != nil {
						t.Fatal(err)
					}
				}
				if stop == "edited-backup" {
					put(t, b.video+".bak", []byte("manual"))
				}
			}
			if err = db.Close(); err != nil {
				t.Fatal(err)
			}
			if stop == "published" {
				if err = db.CompleteTransfer(ctx, 2, b.video); err == nil {
					t.Fatal("closed DB accepted commit")
				}
			}
			db, err = database.Open(ctx, dbPath)
			if err != nil {
				t.Fatal(err)
			}
			err = e.Recover(ctx, db)
			if stop == "replaced-part" || stop == "edited-backup" {
				if err == nil {
					t.Fatal("unverified file not protected")
				}
				if stop == "replaced-part" && string(read(t, b.video+".part")) != "external" {
					t.Fatal("lost user file")
				}
				if stop == "edited-backup" && string(read(t, b.video+".bak")) != "manual" {
					t.Fatal("lost user backup")
				}
				if err = db.RecoverQueue(ctx); err != nil {
					t.Fatal(err)
				}
				if stop == "replaced-part" {
					if r, err := db.Record(ctx, 2); err != nil || r.Status != database.Failed {
						t.Fatal(r, err)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = e.Recover(ctx, db); err != nil {
				t.Fatal("second recovery", err)
			}
			if err = db.RecoverQueue(ctx); err != nil {
				t.Fatal(err)
			}
			if ops, err := db.FileJournals(ctx); err != nil || len(ops) != 0 {
				t.Fatal(ops, err)
			}
			r, err := db.Record(ctx, 2)
			if err != nil {
				t.Fatal(err)
			}
			if stop == "committed" {
				if r.Status != database.Completed || !r.Undo || r.Target != b.video || string(read(t, b.video)) != "new-video" {
					t.Fatal(r)
				}
			} else {
				if r.Status != database.Detected || r.Undo || r.Target != "" || string(read(t, b.video)) != "old-version" {
					t.Fatal(r)
				}
				if prev, err := db.Record(ctx, 1); err != nil || !prev.Undo {
					t.Fatal(prev, err)
				}
			}
			missing(t, b.video+".part")
			missing(t, b.video+".bak")
			if string(read(t, in.source)) != "new-video" {
				t.Fatal("source was touched")
			}
		})
	}
}

func TestMaintenanceRecovery(t *testing.T) {
	for _, stop := range []string{"archive", "undo", "undo-committed"} {
		t.Run(stop, func(t *testing.T) {
			ctx := context.Background()
			x := libraryFixture(t)
			r := x.publish(1, 1, "WEB-DL", true)
			lib, err := x.e.library(r)
			if err != nil {
				t.Fatal(err)
			}
			files, err := x.db.Files(ctx, r.ID)
			if err != nil {
				t.Fatal(err)
			}
			kind, libs := database.RemoveFiles, []string{lib}
			if stop == "archive" {
				kind = database.ArchiveFiles
				libs = append(libs, x.e.webLibrary(publication{lib: lib}))
			}
			txn, err := beginFiles(ctx, x.db, r, kind, libs...)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range files {
				dst := f.Path + ".undo"
				if stop == "archive" {
					dst = strings.Replace(f.Path, lib, libs[1], 1)
					if err = ensureDirectory(filepath.Dir(dst), nil); err != nil {
						t.Fatal(err)
					}
				}
				if err = txn.move(ctx, native(t, f.Path), native(t, dst), f.Size, f.Modified); err != nil {
					t.Fatal(err)
				}
			}
			if stop == "undo-committed" {
				if err = x.db.Forget(ctx, r.ID, r.Target); err != nil {
					t.Fatal(err)
				}
			}
			if err = x.e.Recover(ctx, x.db); err != nil {
				t.Fatal(err)
			}
			for _, f := range files {
				missing(t, f.Path+".undo")
				if stop == "undo-committed" {
					missing(t, f.Path)
				} else {
					read(t, f.Path)
				}
			}
			read(t, r.Source)
		})
	}
}

func TestFailedCommitRestoresManagedBundle(t *testing.T) {
	ctx := context.Background()
	e, in := fixture(t, false)
	b := planForTest(t, e, in)
	poster := filepath.Join(b.library, "poster.jpg")
	put(t, b.video, []byte("previous"))
	put(t, poster, []byte("old-poster"))
	c := managedFixture(t, in, b.video, poster)
	result, err := e.run(ctx, in, 0, func(p Progress) {
		if p.Status == database.Verifying {
			if err := c.db.Transition(ctx, 2, database.Verifying, database.Failed, "force rejected commit"); err != nil {
				t.Fatal(err)
			}
		}
	}, c, 0)
	if err == nil || result.Target != "" {
		t.Fatal("published without a receipt", result)
	}
	if string(read(t, b.video)) != "previous" || string(read(t, poster)) != "old-poster" {
		t.Fatal("lost original")
	}
	if ops, err := c.db.FileJournals(ctx); err != nil || len(ops) != 0 {
		t.Fatal(ops, err)
	}
	if old, err := c.db.Record(ctx, 1); err != nil || !old.Undo {
		t.Fatal(old, err)
	}
	for _, i := range b.items {
		missing(t, i.target+".part")
		missing(t, i.target+".bak")
	}
}
