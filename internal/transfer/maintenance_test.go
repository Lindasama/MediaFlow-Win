package transfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mediaflow/internal/database"
	"mediaflow/internal/tmdb"
)

type mediaFixture struct {
	t            *testing.T
	db           *database.Store
	e            *Engine
	in           input
	id           int64
	refreshed    map[string]bool
	omitSubtitle bool
}

func libraryFixture(t *testing.T) *mediaFixture {
	e, in := fixture(t, true)
	e.layout = "categorized"
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return &mediaFixture{t: t, db: db, e: e, in: in, refreshed: map[string]bool{}}
}

func (x *mediaFixture) prepare(season, ep int, tag string, airing bool) (input, database.Identity) {
	t := x.t
	t.Helper()
	ctx := context.Background()
	in := x.in
	in.files = append([]string(nil), in.files...)
	in.files[1] = fmt.Sprintf("示例：测试 - S%02dE%02d.nfo", season, ep)
	in.meta.Provider = "tmdb"
	in.meta.Animation = true
	in.meta.Broadcast = tmdb.Broadcast{Airing: airing}
	in.meta.Episode = &tmdb.Episode{Number: ep, Season: season, Name: "分集"}
	stem := fmt.Sprintf("Show.S%02dE%02d.%s", season, ep, tag)
	in.source = filepath.Join(filepath.Dir(in.source), stem+".mkv")
	put(t, in.source, []byte("new-video"))
	if !x.omitSubtitle {
		put(t, filepath.Join(filepath.Dir(in.source), stem+".zh.srt"), []byte("subtitle"))
	}
	put(t, filepath.Join(in.stage, in.files[1]), []byte("metadata"))
	if n, err := x.db.Discover(ctx, []database.Source{{Path: in.source, Size: 9}}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	x.id++
	id := x.id
	if err := x.db.Transition(ctx, id, database.Detected, database.Scraping, ""); err != nil {
		t.Fatal(err)
	}
	m := database.Identity{Type: "tv", Provider: "tmdb", Title: in.meta.Title, MetadataID: in.meta.ID, Season: season, Episode: ep}
	if err := x.db.SaveIdentity(ctx, id, m); err != nil {
		t.Fatal(err)
	}
	return in, m
}

func (x *mediaFixture) publish(season, ep int, tag string, airing bool) database.Record {
	t := x.t
	t.Helper()
	ctx := context.Background()
	in, m := x.prepare(season, ep, tag, airing)
	id := x.id
	if _, err := x.db.ClaimTransfer(ctx, id, in.source, m); err != nil {
		t.Fatal(err)
	}
	res, err := x.e.run(ctx, in, 9, nil, &claim{db: x.db, record: x.record(id)}, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := 6
	if x.omitSubtitle {
		want--
	}
	if len(res.manifest) != want {
		t.Fatal(res.Files)
	}
	if res.CleanupErr != nil {
		t.Fatal(res.CleanupErr)
	}
	return x.record(id)
}
func (x *mediaFixture) record(id int64) database.Record {
	r, err := x.db.Record(context.Background(), id)
	if err != nil {
		x.t.Fatal(err)
	}
	return r
}
func (x *mediaFixture) maintain(ended bool, count int) error {
	return x.e.Maintain(context.Background(), x.db, database.SeasonKey{}, func(_ context.Context, p string, id, season int) (tmdb.Broadcast, error) {
		if p != "tmdb" || id != 18 || season < 1 {
			x.t.Fatal("wrong key", p, id, season)
		}
		return tmdb.Broadcast{Ended: ended, Count: count}, nil
	}, func(path string) { x.refreshed[path] = true })
}
func groupOf(r database.Record) string {
	return filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(r.Target))))
}

func TestRevisedEditionAfterArchive(t *testing.T) {
	x := libraryFixture(t)
	x.e.archive = true
	old := x.publish(1, 1, "WEB-DL", false)
	if err := x.maintain(true, 1); err != nil {
		t.Fatal(err)
	}
	archived := x.record(old.ID)
	if groupOf(archived) != "WEBrip" {
		t.Fatal(archived)
	}
	in, _ := x.prepare(1, 1, "WEB-DL.v2", false)
	ctx := context.Background()
	if _, err := x.e.publishRecord(ctx, x.db, x.id, in, nil, 0); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), archived.Target) {
		t.Fatal(err)
	}
	if r := x.record(x.id); r.Status != database.ManualReview {
		t.Fatal(r)
	}
	missing(t, old.Target)
	read(t, archived.Target)
	read(t, in.source)
	read(t, old.Source)
	if err := duplicateEditions([]publication{{r: old, group: "Serial"}, {r: archived, group: "WEBrip"}}); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), old.Target) || !strings.Contains(err.Error(), archived.Target) {
		t.Fatal(err)
	}
}

func TestUpgradeKeepsWebWithMissingSubtitle(t *testing.T) {
	x := libraryFixture(t)
	x.e.upgrade = true
	web := x.publish(1, 1, "WEB-DL", true)
	x.omitSubtitle = true
	disc := x.publish(1, 1, "BDRip", false)
	sub := strings.TrimSuffix(web.Target, filepath.Ext(web.Target)) + ".zh.srt"
	if err := x.maintain(true, 1); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), sub) {
		t.Fatal(err)
	}
	read(t, web.Target)
	read(t, disc.Target)
	read(t, sub)
	if !x.record(web.ID).Undo {
		t.Fatal("lost web receipt")
	}
}

func TestMissingManagedSubtitleStopsReplacement(t *testing.T) {
	e, in := fixture(t, true)
	b := planForTest(t, e, in)
	old := strings.TrimSuffix(b.video, filepath.Ext(b.video)) + ".zh.srt"
	put(t, b.video, []byte("previous"))
	put(t, old, []byte("original subtitles"))
	c := managedFixture(t, in, b.video, old)
	if _, err := e.run(context.Background(), in, 0, nil, c, 0); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), old) {
		t.Fatal(err)
	}
	if string(read(t, b.video)) != "previous" || string(read(t, old)) != "original subtitles" {
		t.Fatal("old edition was changed")
	}
}

func TestUntrackedSubtitleConflict(t *testing.T) {
	e, in := fixture(t, true)
	b := planForTest(t, e, in)
	stem := strings.TrimSuffix(b.video, filepath.Ext(b.video))
	old := stem + ".zh.srt"
	put(t, old, []byte("keep"))
	if _, err := e.run(context.Background(), in, 0, nil, nil, 0); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), old) {
		t.Fatal(err)
	}
	missing(t, b.video)
	if string(read(t, old)) != "keep" {
		t.Fatal("changed subtitle")
	}
	read(t, in.source)
}

func TestArchiveProtectsSubtitles(t *testing.T) {
	x := libraryFixture(t)
	x.e.archive = true
	r := x.publish(1, 1, "WEB-DL", false)
	dest := strings.Replace(r.Target, "Serial", "WEBrip", 1)
	stem := strings.TrimSuffix(dest, filepath.Ext(dest))
	orphan := stem + ".en.ass"
	put(t, orphan, []byte("keep"))
	if err := x.maintain(true, 1); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), orphan) {
		t.Fatal(err)
	}
	read(t, orphan)
	read(t, r.Target)
	missing(t, dest)
	if err := os.Remove(native(t, orphan)); err != nil {
		t.Fatal(err)
	}
	put(t, stem+"0.en.ass", []byte("different episode"))
	if err := x.maintain(true, 1); err != nil {
		t.Fatal(err)
	}
	read(t, dest)
	read(t, stem+"0.en.ass")
}

func TestAutoArchive(t *testing.T) {
	ctx := context.Background()
	x := libraryFixture(t)
	first := x.publish(1, 1, "WEB-DL", true)
	special := x.publish(0, 1, "Serial", false)
	if groupOf(first) != "Serial" || groupOf(special) != "Serial" {
		t.Fatal(first, special)
	}
	if err := x.maintain(true, 1); err != nil || x.record(1).Target != first.Target {
		t.Fatal("disabled", err)
	}
	x.e.archive = true
	last := x.publish(1, 3, "WEB-DL", false)
	if err := x.maintain(true, 3); err != nil || x.record(1).Target != first.Target {
		t.Fatal("gap", err)
	}
	x.publish(1, 2, "WEBRip", false)
	if err := x.maintain(false, 3); err != nil || x.record(1).Target != first.Target {
		t.Fatal("still airing", err)
	}
	oldDir := filepath.Dir(filepath.Dir(first.Target))
	unmanaged := filepath.Join(filepath.Dir(first.Target), "local.txt")
	put(t, unmanaged, []byte("keep"))
	if err := x.maintain(true, 3); err != nil {
		t.Fatal(err)
	}
	current := x.record(first.ID)
	newDir := filepath.Dir(filepath.Dir(current.Target))
	if !x.refreshed[oldDir] || !x.refreshed[newDir] || groupOf(current) != "WEBrip" || groupOf(x.record(last.ID)) != "WEBrip" {
		t.Fatal(x.refreshed, current)
	}
	missing(t, first.Target)
	read(t, unmanaged)
	read(t, first.Source)
	read(t, special.Target)
	read(t, filepath.Join(oldDir, "poster.jpg"))
	for _, id := range []int64{1, 3, 4} {
		files, err := x.db.Files(ctx, id)
		if err != nil || len(files) != 6 {
			t.Fatal(files, err)
		}
		for _, f := range files {
			if !strings.HasPrefix(f.Path, newDir) {
				t.Fatal(f)
			}
			read(t, f.Path)
		}
	}
	second := x.publish(2, 1, "WEB-DL", true)
	if err := x.maintain(true, 1); err != nil || groupOf(x.record(second.ID)) != "WEBrip" {
		t.Fatal("season two", err)
	}
	if err := x.e.Undo(ctx, x.db, first.ID); err != nil {
		t.Fatal(err)
	}
	missing(t, current.Target)
	read(t, filepath.Join(newDir, "poster.jpg"))
	read(t, x.record(second.ID).Target)
}

func TestStreamingFinaleRequiresEveryPublishedFile(t *testing.T) {
	x := libraryFixture(t)
	x.e.archive = true
	first := x.publish(1, 1, "WEB-DL", true)
	last := x.publish(1, 3, "WEB-DL", true)
	check := func() error {
		return x.e.Maintain(context.Background(), x.db, database.SeasonKey{}, func(context.Context, string, int, int) (tmdb.Broadcast, error) {
			return tmdb.Broadcast{Airing: true, FinalePending: true, Count: 3}, nil
		}, func(string) {})
	}
	if err := check(); err != nil || x.record(first.ID).Target != first.Target {
		t.Fatal("missing middle episode", err)
	}
	x.publish(1, 2, "WEB-DL", true)
	held := native(t, last.Target+".held")
	if err := os.Rename(native(t, last.Target), held); err != nil {
		t.Fatal(err)
	}
	if err := check(); err == nil || x.record(first.ID).Target != first.Target {
		t.Fatal("missing finale file", err)
	}
	if err := os.Rename(held, native(t, last.Target)); err != nil {
		t.Fatal(err)
	}
	if err := check(); err != nil || groupOf(x.record(last.ID)) != "WEBrip" {
		t.Fatal("verified early finale", err)
	}
}

func TestArchiveAndUpgradeTogether(t *testing.T) {
	x := libraryFixture(t)
	x.e.archive, x.e.upgrade = true, true
	first := x.publish(1, 1, "WEB-DL", true)
	last := x.publish(1, 2, "WEBRip", false)
	bd := x.publish(1, 1, "BDRip", true)
	if err := x.maintain(true, 2); err != nil {
		t.Fatal(err)
	}
	missing(t, first.Target)
	missing(t, last.Target)
	read(t, bd.Target)
	if groupOf(x.record(last.ID)) != "WEBrip" || x.record(first.ID).Undo {
		t.Fatal("mixed season not reconciled")
	}
	if err := x.maintain(true, 2); err != nil {
		t.Fatal(err)
	}
	read(t, x.record(last.ID).Target)
}

func TestArchiveConflictRestoresSeason(t *testing.T) {
	x := libraryFixture(t)
	x.e.archive = true
	r := x.publish(1, 1, "WEBRip", false)
	dest := strings.Replace(r.Target, "Serial", "WEBrip", 1)
	put(t, dest, []byte("unmanaged"))
	if err := x.maintain(true, 1); err == nil {
		t.Fatal("overwrote external file")
	}
	if x.record(r.ID).Target != r.Target || string(read(t, dest)) != "unmanaged" {
		t.Fatal("lost publication")
	}
	files, err := x.db.Files(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		read(t, f.Path)
	}
	if err := os.Remove(native(t, dest)); err != nil {
		t.Fatal(err)
	}
	if err := x.maintain(true, 1); err != nil {
		t.Fatal(err)
	}
	read(t, dest)
}

func TestAutoUpgrade(t *testing.T) {
	for _, mode := range []string{"Serial", "WEBrip", "edited", "missing-bd", "other-season", "other-id"} {
		t.Run(mode, func(t *testing.T) {
			x := libraryFixture(t)
			low := x.publish(1, 1, "WEB-DL", mode == "Serial")
			next := x.publish(1, 2, "WEB-DL", mode == "Serial")
			season := 1
			if mode == "other-season" {
				season = 2
			}
			if mode == "other-id" {
				x.in.meta.ID = 77
			}
			disc := x.publish(season, 1, "BDRip", true)
			if groupOf(disc) != "BDrip" {
				t.Fatal(disc)
			}
			if err := x.maintain(false, 0); err != nil {
				t.Fatal(err)
			}
			read(t, low.Target)
			x.e.upgrade = true
			if mode == "edited" {
				put(t, low.Target, []byte("external change"))
			}
			if mode == "missing-bd" {
				if err := os.Remove(native(t, disc.Target)); err != nil {
					t.Fatal(err)
				}
			}
			err := x.maintain(false, 0)
			if (err != nil) != (mode == "edited" || mode == "missing-bd") {
				t.Fatal(err)
			}
			if mode != "Serial" && mode != "WEBrip" {
				read(t, low.Target)
				if !x.record(low.ID).Undo {
					t.Fatal("receipt removed")
				}
				return
			}
			missing(t, low.Target)
			read(t, disc.Target)
			read(t, next.Target)
			read(t, low.Source)
			r := x.record(low.ID)
			if r.Undo || r.Target != "" || r.Status != database.Completed {
				t.Fatal(r)
			}
			if n, err := x.db.DiscoverScan(context.Background(), []database.Source{{Path: low.Source, Size: 9}}); err != nil || n != 0 {
				t.Fatal("resurrected old edition", n, err)
			}
		})
	}
}
