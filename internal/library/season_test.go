package library

import (
	"errors"
	"testing"

	"mediaflow/internal/database"
	"mediaflow/internal/tmdb"
)

func TestCollectionProgress(t *testing.T) {
	k := database.SeasonKey{Provider: "tmdb", ID: 41, Season: 1}
	entries := []Entry{{Record: database.Record{ID: 8, Episode: 1}, Folder: "Serial"}, {Record: database.Record{ID: 9, Episode: 2}, Folder: "Serial"}}
	c := Check{Broadcast: tmdb.Broadcast{Count: 3, Airing: true, Aired: 2}}
	s := Describe(k, entries, c, true, false, nil)
	if !s.CaughtUp || len(s.Missing) != 0 || len(s.Pending) != 1 || s.Pending[0] != 3 || s.State != "waiting" {
		t.Fatal(s)
	}
	s = Describe(k, entries, c, true, false, errors.New("duplicate"))
	if s.State != "issue" || s.CaughtUp {
		t.Fatal(s)
	}
	c.Broadcast = tmdb.Broadcast{Count: 2, Ended: true}
	if s = Describe(k, entries, c, true, false, nil); s.State != "ready" {
		t.Fatal(s)
	}
	c.Losses = map[int64]bool{8: true}
	if s = Describe(k, entries, c, true, false, nil); s.State != "missing" || len(s.RepairIDs) != 1 || s.Missing[0] != 1 || s.PosterID != 9 {
		t.Fatal(s)
	}
}
