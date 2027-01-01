package library

import (
	"errors"
	"testing"

	"mediaflow/internal/database"
	"mediaflow/internal/tmdb"
)

func TestCalendarOnlyFollowsCurrentSerialReceipts(t *testing.T) {
	key := database.SeasonKey{Provider: "anilist", ID: 21, Season: 2}
	entries := []Entry{{Record: database.Record{ID: 17, Episode: 3}, Folder: "Serial"}}
	check := Check{Broadcast: tmdb.Broadcast{Airing: true, Count: 12, Schedule: []tmdb.Airing{
		{Episode: 3, Date: "2027-01-01", At: 1798761600},
		{Episode: 3, Date: "2027-01-01"},
		{Episode: 4, Date: "2027-01-02"},
		{Episode: 5, Date: "2027-02-30"},
	}}}
	active := Describe(key, entries, check, false, true, nil)
	ended := active
	ended.Broadcast = "已完结"
	archived := active
	archived.Folders = map[string]int{"WEBrip": 1, "BDrip": 1}
	lost := check
	lost.Losses = map[int64]bool{17: true}
	old := active
	old.ID = 23
	old.Schedule = nil
	old.Next, old.NextDate = 4, "2027-01-03"
	shows := Following([]Season{active, ended, archived, Describe(key, entries, lost, false, false, nil), old})
	if len(shows) != 2 || shows[0].PosterID != 17 || len(shows[0].Slots) != 2 || len(shows[1].Slots) != 1 ||
		!shows[0].Slots[0].Collected || shows[0].Slots[0].At != 1798761600 || shows[0].Slots[1].Collected ||
		shows[1].Slots[0].Episode != 4 || shows[1].Slots[0].Date != "2027-01-03" {
		t.Fatal(shows)
	}
}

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
