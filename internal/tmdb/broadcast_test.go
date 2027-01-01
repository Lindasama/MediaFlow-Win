package tmdb

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"mediaflow/internal/config"
)

func TestSeasonBroadcast(t *testing.T) {
	const ended = `"status":"Ended"`
	const running = `"status":"Returning Series"`
	const first = `{"id":1,"season_number":1,"episode_number":1,"air_date":"2021-01-01"}`
	const second = `{"id":2,"season_number":1,"episode_number":2}`
	const pair = first + "," + second
	const finale = `{"id":2,"season_number":1,"episode_number":2,"episode_type":"finale","air_date":"2999-01-02"}`
	const scheduled = running + `,"seasons":[{"season_number":1,"episode_count":2}],"last_episode_to_air":` + first + `,"next_episode_to_air":`
	for _, tc := range []struct {
		name, summary, episodes string
		want                    Broadcast
	}{
		{"finished", ended, pair, Broadcast{Count: 2, Ended: true}},
		{"truncated season", ended + `,"last_episode_to_air":{"season_number":1,"episode_number":12}`, first, Broadcast{}},
		{"last below count", ended + `,"last_episode_to_air":` + first, pair, Broadcast{}},
		{"different finale ID", ended + `,"last_episode_to_air":{"id":4,"season_number":1,"episode_number":2}`, pair, Broadcast{}},
		{"contradictory totals", ended + `,"seasons":[{"season_number":1,"episode_count":12},{"season_number":1,"episode_count":2}]`, pair, Broadcast{}},
		{"ongoing", running, pair, Broadcast{Count: 2, Airing: true}},
		{"streaming before TV finale", scheduled + finale, first + "," + finale, Broadcast{Count: 2, Airing: true, FinalePending: true}},
		{"unconfirmed last episode", scheduled + second, first + "," + finale, Broadcast{Count: 2, Airing: true}},
		{"inconsistent season list", scheduled + finale, pair, Broadcast{Count: 2, Airing: true}},
		{"incomplete finale listing", scheduled + finale, finale, Broadcast{Count: 2, Airing: true}},
		{"later season", running + `,"last_episode_to_air":{"season_number":2,"episode_number":1}`, pair, Broadcast{Count: 2, Ended: true}},
		{"finale", running + `,"last_episode_to_air":{"season_number":1,"episode_number":2,"episode_type":"finale"}`, pair, Broadcast{Count: 2, Ended: true}},
		{"incomplete metadata", ended + `,"seasons":[{"season_number":1,"episode_count":3}]`, pair, Broadcast{Count: 3}},
		{"scheduled", ended + `,"next_episode_to_air":{"season_number":1,"episode_number":3}`, pair, Broadcast{Count: 2, Airing: true}},
		{"duplicate number", ended, first + "," + first, Broadcast{Count: 2}},
		{"future", ended, `{"id":1,"season_number":1,"episode_number":1,"air_date":"2999-02-03"}`, Broadcast{Count: 1, Airing: true}},
		{"unconfirmed", `"status":""`, pair, Broadcast{Count: 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body string
				switch r.URL.Path {
				case "/tv/5":
					body = `{"id":5,` + tc.summary + `}`
				case "/tv/5/season/1":
					body = `{"season_number":1,"episodes":[` + tc.episodes + `]}`
				default:
					t.Error("unexpected request", r.URL.Path)
				}
				if _, err := io.WriteString(w, body); err != nil {
					t.Error(err)
				}
			}))
			defer srv.Close()
			c, err := NewClient(config.Config{TMDBKey: "test"})
			if err != nil {
				t.Fatal(err)
			}
			c.api = srv.URL
			got, err := c.SeasonBroadcast(context.Background(), "tmdb", 5, 1)
			if tc.name == "streaming before TV finale" && (got.Aired != 1 || got.Next != 2 || got.NextDate != "2999-01-02") {
				t.Fatal("missing release calendar", got)
			}
			got.Aired, got.Next, got.NextDate, got.Schedule = 0, 0, "", nil
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatal(got, err)
			}
			if tc.name == "truncated season" {
				if len(c.cache.entries) != 2 {
					t.Fatal("expected series and season responses")
				}
				for key, e := range c.cache.entries {
					if time.Until(e.expires) > time.Minute {
						t.Fatalf("inconsistent response cached too long: %s", key)
					}
				}
			}
		})
	}
}

func TestBangumiEndDate(t *testing.T) {
	s := subject{Eps: 6, Platform: "TV", Date: "2021-01-01", TotalEpisodes: 12}
	if b := s.broadcast(); b.Ended || !b.Airing || b.Count != 12 {
		t.Fatal(b)
	}
	s.Infobox = append(s.Infobox, struct {
		Key   string
		Value any
	}{"放送结束", "2021年3月27日"})
	if b := s.broadcast(); !b.Ended || b.Airing || b.Count != 12 {
		t.Fatal(b)
	}
	s.Infobox[0].Value = "2999-01-01"
	if b := s.broadcast(); b.Ended || !b.Airing {
		t.Fatal(b)
	}
}
