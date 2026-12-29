package transfer

import (
	"context"
	"errors"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/tmdb"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestMultiRootArchiveAndUndo(t *testing.T) {
	x := libraryFixture(t)
	x.e.targets = map[string]string{"Serial": t.TempDir(), "WEBrip": t.TempDir()}
	x.e.archive = true
	old := x.publish(1, 1, "WEB-DL", true)
	x.publish(1, 2, "WEB-DL", true)
	if !parser.Within(x.e.targets["Serial"], old.Target) {
		t.Fatal(old.Target)
	}
	if err := x.maintain(true, 2); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{1, 2} {
		r := x.record(id)
		if !parser.Within(x.e.targets["WEBrip"], r.Target) || string(read(t, r.Target)) != "new-video" {
			t.Fatal(r)
		}
		if err := x.e.Undo(context.Background(), x.db, id); err != nil {
			t.Fatal(err)
		}
		missing(t, r.Target)
		read(t, r.Source)
	}
	missing(t, old.Target)
}
func TestRebindPublishedSeason(t *testing.T) {
	x := libraryFixture(t)
	ctx := context.Background()
	old := x.publish(1, 1, "WEB-DL", true)
	season := 1
	line := LibraryItem{Record: old}
	req := LibraryRequest{Action: Rebind, Provider: "tmdb", ID: 18, Season: &season, NextProvider: "tmdb", NextID: 25, NextSeason: 2, Offset: 2}
	in := x.in
	in.source = old.Source
	in.meta.ID = 25
	in.meta.Title = "更正"
	in.meta.Provider = "tmdb"
	in.meta.Animation = true
	in.meta.Episode = &tmdb.Episode{Number: 3, Season: 2, Name: "分集"}
	in.files[1] = "更正 - S02E03.nfo"
	put(t, filepath.Join(in.stage, in.files[1]), []byte("new-nfo"))
	path, err := x.e.rebindInput(ctx, x.db, line, req, in, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	missing(t, path)
	read(t, old.Target)
	line.NextTarget = path
	if _, err = x.e.rebindInput(ctx, x.db, line, req, in, true, func(string) {}); err != nil {
		t.Fatal(err)
	}
	r := x.record(old.ID)
	if r.Episode != 3 || r.MetadataID != 25 || r.Target != path || r.Season != 2 {
		t.Fatal(r)
	}
	missing(t, old.Target)
	read(t, path)
	read(t, old.Source)
	if err = x.e.Undo(ctx, x.db, r.ID); err != nil {
		t.Fatal(err)
	}
	missing(t, path)
	read(t, old.Source)
}

func TestMissingArtJobJoinsSharedPoster(t *testing.T) {
	x := libraryFixture(t)
	ctx := context.Background()
	in, m := x.prepare(1, 1, "WEB-DL", true)
	in.pendingArt = []string{"poster.jpg"}
	in.files = slices.Delete(in.files, 2, 3)
	if _, err := x.db.ClaimTransfer(ctx, 1, in.source, m); err != nil {
		t.Fatal(err)
	}
	if _, err := x.e.run(ctx, in, 9, nil, &claim{db: x.db, record: x.record(1)}, 0); err != nil {
		t.Fatal(err)
	}
	pending, err := x.db.PendingArt(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatal(pending, err)
	}
	second := x.publish(1, 2, "WEB-DL", true)
	prepare := func(context.Context, string, *tmdb.Binding) (*tmdb.Prepared, error) {
		return &tmdb.Prepared{Metadata: in.meta}, nil
	}
	if err = x.e.FillArt(ctx, x.db, pending[0], prepare, func(string) {}); err != nil {
		t.Fatal(err)
	}
	if jobs, e := x.db.PendingArt(ctx); e != nil || len(jobs) != 0 {
		t.Fatal(jobs, e)
	}
	if err = x.e.Undo(ctx, x.db, second.ID); err != nil {
		t.Fatal(err)
	}
	read(t, filepath.Join(filepath.Dir(filepath.Dir(second.Target)), "poster.jpg"))
}
func TestUpcomingEpisodesAreNotMissing(t *testing.T) {
	x := libraryFixture(t)
	p := publication{r: database.Record{ID: 1, Episode: 1}, group: "Serial"}
	check := seasonCheck{Broadcast: tmdb.Broadcast{Count: 12, Airing: true, Aired: 2, Next: 3, NextDate: "2027-01-01"}}
	s := x.e.describe(database.SeasonKey{}, []publication{p}, check, false)
	if !slices.Equal(s.Missing, []int{2}) || len(s.Pending) != 10 || s.Next != 3 || s.CaughtUp {
		t.Fatal(s)
	}
}
func TestReserveStopsBeforeCopy(t *testing.T) {
	x := libraryFixture(t)
	x.e.reserve = 1 << 60
	b := planForTest(t, x.e, x.in)
	if _, err := b.attempt(context.Background(), nil, nil); !errors.Is(err, ErrSpace) {
		t.Fatal(err)
	}
	if _, err := os.Stat(native(t, b.video+".part")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
