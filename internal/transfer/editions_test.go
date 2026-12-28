package transfer

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

func (x *mediaFixture) change(id int64, action string, other int64) error {
	a := EditionAction{Action: action, Other: other, Confirm: action == "purge"}
	if action == "purge" || action == "restore" {
		held, err := x.db.HeldEditions(context.Background())
		if err != nil {
			return err
		}
		for _, h := range held {
			if h.Record.ID == id {
				a.SavedAt = &h.SavedAt
			}
		}
	}
	return x.e.ChangeEdition(context.Background(), x.db, id, a, func(lib string) { x.refreshed[lib] = true })
}

func TestVersionChoiceSharedRestoreAndRetention(t *testing.T) {
	ctx := context.Background()
	x := libraryFixture(t)
	old := x.publish(1, 1, "WEB-DL.1080p.HEVC.HDR.v2", true)
	other := x.publish(1, 2, "WEB-DL", true)
	disc := x.publish(1, 1, "BDRip", false)
	x.e.upgrade = true
	groups, err := x.e.Editions(ctx, x.db)
	if err != nil || len(groups) != 1 || len(groups[0].Versions) != 2 {
		t.Fatal(groups, err)
	}
	v := groups[0].Versions[0]
	if groups[0].Suggested != 0 || groups[0].Advice == "" {
		t.Fatal("missing HDR caution", groups)
	}
	if v.Resolution != "1080p" || v.Revision != "v2" || v.Source != "WEB-DL" || v.Codec == "" || v.HDR == "" {
		t.Fatal(v)
	}
	if err = x.change(old.ID, "primary", other.ID); err == nil {
		t.Fatal("accepted wrong episode")
	}
	if err = x.change(disc.ID, "keep", 0); err != nil {
		t.Fatal(err)
	}
	if err = x.maintain(false, 0); err != nil {
		t.Fatal(err)
	}
	read(t, old.Target)
	if err = x.change(old.ID, "auto", 0); err != nil {
		t.Fatal(err)
	}
	if err = x.maintain(false, 0); err != nil {
		t.Fatal(err)
	}
	missing(t, old.Target)
	held, err := x.db.HeldEditions(ctx)
	if err != nil || len(held) != 1 || len(held[0].Stored) != 6 {
		t.Fatal(held, err)
	}
	for _, f := range held[0].Stored {
		read(t, f.Path)
	}
	// The independent snapshot must survive undo of the last other owner.
	if err = x.e.Undo(ctx, x.db, other.ID); err != nil {
		t.Fatal(err)
	}
	if err = x.change(old.ID, "restore", 0); err != nil {
		t.Fatal(err)
	}
	if err = x.maintain(false, 0); err != nil {
		t.Fatal(err)
	}
	read(t, old.Target)
	read(t, disc.Target)
	p, ok := x.e.publication(x.record(old.ID))
	if !ok {
		t.Fatal("missing restored manifest")
	}
	if _, err = x.e.verifyPublication(ctx, x.db, &p); err != nil {
		t.Fatal(err)
	}
	if err = x.change(old.ID, "primary", disc.ID); err != nil {
		t.Fatal(err)
	}
	missing(t, disc.Target)
	read(t, old.Target)
	if err = x.e.ChangeEdition(ctx, x.db, disc.ID, EditionAction{Action: "purge"}, nil); err == nil {
		t.Fatal("purged without confirmation")
	}
	if err = x.change(disc.ID, "purge", 0); err != nil {
		t.Fatal(err)
	}
	if err = x.change(disc.ID, "restore", 0); err == nil {
		t.Fatal("restored after purge")
	}
	read(t, disc.Source)
	read(t, old.Source)
}

func TestVersionAdviceDoesNotUseFileSizeAsQuality(t *testing.T) {
	g := EditionGroup{Versions: []Edition{{ID: 1, Group: "Serial", Resolution: "1080p", Size: 100}, {ID: 2, Group: "BDrip", Resolution: "720p", Size: 500}}}
	g.compare(map[int64]bool{2: true})
	if g.Suggested != 0 || g.Advice == "" {
		t.Fatal(g)
	}
	g.Versions[1].Resolution = "1080p"
	g.compare(map[int64]bool{2: false})
	if g.Suggested != 0 {
		t.Fatal(g)
	}
	g.compare(map[int64]bool{2: true})
	if g.Suggested != 2 {
		t.Fatal(g)
	}
}

func TestVersionConflictPreservesAllCopies(t *testing.T) {
	x := libraryFixture(t)
	old := x.publish(1, 1, "WEB-DL", true)
	disc := x.publish(1, 1, "BDRip", true)
	if err := x.change(disc.ID, "primary", old.ID); err != nil {
		t.Fatal(err)
	}
	held, err := x.db.HeldEditions(context.Background())
	if err != nil || len(held) != 1 {
		t.Fatal(held, err)
	}
	put(t, old.Target, []byte("external copy"))
	if err = x.change(old.ID, "restore", 0); err == nil {
		t.Fatal("overwrote a foreign target")
	}
	for _, f := range held[0].Stored {
		read(t, f.Path)
	}
	put(t, held[0].Stored[0].Path, []byte("changed copy"))
	if err = x.change(old.ID, "purge", 0); err == nil {
		t.Fatal("deleted modified file")
	}
	read(t, old.Target)
	read(t, disc.Target)
	read(t, held[0].Stored[0].Path)
}

func TestRetentionRequiresValidReplacement(t *testing.T) {
	for _, missingDisc := range []bool{true, false} {
		t.Run(fmt.Sprint(missingDisc), func(t *testing.T) {
			ctx := context.Background()
			x := libraryFixture(t)
			old := x.publish(1, 1, "WEB-DL", true)
			disc := x.publish(1, 1, "BDRip", true)
			if err := x.change(disc.ID, "primary", old.ID); err != nil {
				t.Fatal(err)
			}
			held, err := x.db.HeldEditions(ctx)
			if err != nil || len(held) != 1 {
				t.Fatal(err)
			}
			h := held[0]
			h.SavedAt = time.Now().UTC().AddDate(0, 0, -10)
			raw, err := json.Marshal(h)
			if err != nil {
				t.Fatal(err)
			}
			if err = x.db.SaveSettings(ctx, map[string]string{fmt.Sprintf("held:v1:%d", old.ID): string(raw)}); err != nil {
				t.Fatal(err)
			}
			if err = x.maintain(false, 0); err != nil {
				t.Fatal(err)
			}
			read(t, h.Stored[0].Path)
			x.e.retention = 7
			if missingDisc {
				if err = x.e.Undo(ctx, x.db, disc.ID); err != nil {
					t.Fatal(err)
				}
				if err = x.maintain(false, 0); err == nil {
					t.Fatal("purged last version")
				}
				read(t, h.Stored[0].Path)
				if err = x.change(old.ID, "restore", 0); err != nil {
					t.Fatal(err)
				}
				read(t, old.Target)
			} else {
				if err = x.maintain(false, 0); err != nil {
					t.Fatal(err)
				}
				missing(t, h.Stored[0].Path)
				read(t, disc.Target)
			}
			read(t, old.Source)
		})
	}
}

func TestInterruptedStashRecovery(t *testing.T) {
	ctx := context.Background()
	x := libraryFixture(t)
	old := x.publish(1, 1, "WEB-DL", true)
	p, ok := x.e.publication(old)
	if !ok {
		t.Fatal(old)
	}
	guard, err := x.e.verifyPublication(ctx, x.db, &p)
	if err != nil {
		t.Fatal(err)
	}
	txn, err := holdTxn(ctx, x.db, &p, database.StashFiles, p.files)
	if err != nil {
		t.Fatal(err)
	}
	path := holdPath(p.lib, p.r.ID, 0)
	if err = ensureDirectory(filepath.Dir(path), guard); err != nil {
		t.Fatal(err)
	}
	to, err := parser.Native(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = txn.move(ctx, native(t, old.Target), to, p.files[0].Size, p.files[0].Modified); err != nil {
		t.Fatal(err)
	}
	missing(t, old.Target)
	if err = x.e.Recover(ctx, x.db); err != nil {
		t.Fatal(err)
	}
	read(t, old.Target)
	missing(t, path)
}

func TestRestoringWithLiveSharedArtAndStalePurge(t *testing.T) {
	ctx := context.Background()
	x := libraryFixture(t)
	web := x.publish(1, 1, "WEB-DL", true)
	sibling := x.publish(1, 2, "WEB-DL", true)
	x.omitSubtitle = true
	bd := x.publish(1, 1, "BDRip", true)
	if err := x.change(bd.ID, "primary", web.ID); err != nil {
		t.Fatal(err)
	}
	held, err := x.db.HeldEditions(ctx)
	if err != nil || len(held) != 1 {
		t.Fatal(held, err)
	}
	h := held[0]
	h.SavedAt = h.SavedAt.AddDate(0, 0, -2)
	raw, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	if err = x.db.SaveSettings(ctx, map[string]string{fmt.Sprintf("held:v1:%d", web.ID): string(raw)}); err != nil {
		t.Fatal(err)
	}
	x.e.retention = 1
	if err = x.maintain(false, 0); err == nil {
		t.Fatal("purged the only subtitles")
	}
	if err = x.change(web.ID, "restore", 0); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{web.ID, sibling.ID} {
		p, ok := x.e.publication(x.record(id))
		if !ok {
			t.Fatal(id)
		}
		if _, err = x.e.verifyPublication(ctx, x.db, &p); err != nil {
			t.Fatal(err)
		}
	}
	if err = x.change(bd.ID, "primary", web.ID); err != nil {
		t.Fatal(err)
	}
	if err = x.e.ChangeEdition(ctx, x.db, web.ID, EditionAction{Action: "purge", Confirm: true, SavedAt: &h.SavedAt}, func(string) {}); err == nil {
		t.Fatal("accepted stale purge")
	}
	read(t, h.Stored[0].Path)
}
