package transfer

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"mediaflow/internal/database"
	"mediaflow/internal/tmdb"
)

func TestPreviewTargetAndStamp(t *testing.T) {
	ctx := context.Background()
	x := libraryFixture(t)
	x.e.archive = true
	in, _ := x.prepare(1, 2, "WEB-DL", false)
	first, err := x.e.preview(ctx, x.db, in, 9)
	if err != nil || first.Provider != "tmdb" || first.MetadataID != 18 || first.Subtitles != 1 || first.Bytes < 18 || first.Action != "new" || len(first.Check) != 64 || first.Episode != 2 || !strings.Contains(first.Target, filepath.Join("Anime", "Serial")) {
		t.Fatal(first, err)
	}
	missing(t, filepath.Join(x.e.root, "Anime"))
	if r := x.record(1); r.Status != database.Scraping || r.Target != "" {
		t.Fatal(r)
	}
	repeat, err := x.e.preview(ctx, x.db, in, 9)
	if err != nil || repeat.Check != first.Check {
		t.Fatal(repeat, err)
	}
	put(t, strings.TrimSuffix(in.source, ".mkv")+".en.srt", []byte("english"))
	changed, err := x.e.preview(ctx, x.db, in, 9)
	if err != nil || changed.Check == first.Check || changed.Subtitles != 2 {
		t.Fatal(changed, err)
	}
	res, err := x.e.publishRecord(ctx, x.db, 1, in, nil, 0)
	if err != nil || res.Target != first.Target {
		t.Fatal(res, err)
	}
	again, err := x.e.preview(ctx, x.db, in, 9)
	if err != nil || again.Action != "replace" || len(again.Replaces) != 7 || again.Replaces[0] != res.Target {
		t.Fatal(again, err)
	}
	put(t, first.Target, []byte("changed by user"))
	conflict, err := x.e.preview(ctx, x.db, in, 9)
	if !errors.Is(err, ErrConflict) || conflict.Check != "" || string(read(t, first.Target)) != "changed by user" {
		t.Fatal(conflict, err)
	}
	read(t, in.source)
}

func TestPreviewSeesArchiveAndSerial(t *testing.T) {
	x := libraryFixture(t)
	x.publish(1, 1, "WEB-DL", true)
	in, _ := x.prepare(1, 2, "WEB-DL", false)
	d, err := x.e.preview(context.Background(), x.db, in, 9)
	if err != nil || !strings.Contains(d.Target, filepath.Join("Anime", "Serial")) {
		t.Fatal(d, err)
	}
	x.e.archive = true
	if err = x.maintain(true, 1); err != nil {
		t.Fatal(err)
	}
	in, _ = x.prepare(1, 1, "WEB-DL.v2", false)
	if _, err = x.e.preview(context.Background(), x.db, in, 9); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

func TestSeasonTrackingOnlyRechecksSelected(t *testing.T) {
	ctx := context.Background()
	x := libraryFixture(t)
	x.e.archive = true
	first := x.publish(1, 1, "WEB-DL", true)
	x.publish(1, 3, "WEB-DL", true)
	other := x.publish(2, 1, "WEB-DL", true)
	k := database.SeasonKey{Provider: "tmdb", ID: 18, Season: 1}
	calls := 0
	lookup := func(_ context.Context, p string, id, season int) (tmdb.Broadcast, error) {
		calls++
		if p != k.Provider || id != k.ID || season != k.Season {
			t.Fatal("unexpected lookup", p, id, season)
		}
		return tmdb.Broadcast{Count: 3, Ended: true}, nil
	}
	refresh := func(dir string) { x.refreshed[dir] = true }
	check := func(paused bool) {
		t.Helper()
		if err := x.e.Recheck(ctx, x.db, k, lookup, refresh, func() bool { return paused }); err != nil {
			t.Fatal(err)
		}
	}
	report := func() Season {
		t.Helper()
		rows, err := x.e.Seasons(ctx, x.db, false)
		if err != nil || len(rows) != 2 || rows[1].CheckedAt != nil || rows[1].Season != 2 {
			t.Fatal(rows, err)
		}
		return rows[0]
	}
	if r := report(); r.Expected != 0 || r.CheckedAt != nil || len(r.Missing) != 1 || r.Missing[0] != 2 || calls != 0 {
		t.Fatal(r)
	}
	check(false)
	if r := report(); r.Expected != 3 || r.Collected != 2 || r.State != "missing" || r.CheckedAt == nil || calls != 1 {
		t.Fatal(r, calls)
	}
	x.publish(1, 2, "WEB-DL", true)
	check(true)
	if x.record(first.ID).Target != first.Target || len(x.refreshed) != 0 {
		t.Fatal("moved while paused")
	}
	x.e.archive = false
	check(false)
	if r := report(); r.State != "disabled" || x.record(first.ID).Target != first.Target {
		t.Fatal(r)
	}
	x.e.archive = true
	check(false)
	if r := report(); r.Folders["WEBrip"] != 3 || len(r.Missing) > 0 || r.State != "archived" || r.Collected != 3 {
		t.Fatal(r)
	}
	if x.record(other.ID).Target != other.Target || calls != 4 {
		t.Fatal("unrelated season changed", calls)
	}
	read(t, other.Target)
	if err := x.e.Recheck(ctx, x.db, database.SeasonKey{Provider: "tmdb", ID: 90, Season: 1}, lookup, refresh, func() bool { return false }); err == nil || calls != 4 {
		t.Fatal(err, calls)
	}
	x.e.layout = "legacy"
	if err := x.e.Recheck(ctx, x.db, k, lookup, refresh, func() bool { return false }); err == nil || calls != 4 {
		t.Fatal(err, calls)
	}
	if rows, err := x.e.Seasons(ctx, x.db, false); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

func TestSeasonTracksMultipleVersionsAndDamage(t *testing.T) {
	x := libraryFixture(t)
	ctx := context.Background()
	web := x.publish(1, 1, "WEB-DL", true)
	bd := x.publish(1, 1, "BDRip", false)
	k := database.SeasonKey{Provider: "tmdb", ID: 18, Season: 1}
	check := func() error {
		return x.e.Recheck(ctx, x.db, k, func(context.Context, string, int, int) (tmdb.Broadcast, error) {
			return tmdb.Broadcast{Airing: true, Count: 2}, nil
		}, func(string) { t.Error("unexpected move") }, func() bool { return false })
	}
	if err := check(); err != nil {
		t.Fatal(err)
	}
	rows, err := x.e.Seasons(ctx, x.db, false)
	if err != nil || len(rows) != 1 || len(rows[0].Duplicates) != 1 || rows[0].Collected != 1 || rows[0].Expected != 2 || rows[0].Broadcast != "连载中" {
		t.Fatal(rows, err)
	}
	put(t, web.Target, []byte("modified file"))
	if err = check(); err == nil {
		t.Fatal("damaged publication not reported")
	}
	rows, err = x.e.Seasons(ctx, x.db, false)
	if err != nil || rows[0].State != "issue" || !strings.Contains(rows[0].Issue, "E01") {
		t.Fatal(rows, err)
	}
	read(t, bd.Target)
	read(t, web.Source)
}
