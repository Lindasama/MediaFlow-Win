package tmdb

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"mediaflow/internal/config"
)

func TestBangumiAliasToTMDB(t *testing.T) {
	const show = `{"id":537738,"type":2,"platform":"TV","name":"とある暗部の少女共棲","name_cn":"某暗部的少女共栖","date":"2026-10-09","infobox":[{"key":"别名","value":[{"v":"暗部共生少女"},{"v":"Toaru Anbu no Item"},"暗部少女共栖"]},{"key":"导演","value":"无关名字"}]}`
	const match = `{"id":284580,"name":"某暗部的少女共栖","original_name":"とある暗部の少女共棲","first_air_date":"2026-10-09","poster_path":"/p.jpg","backdrop_path":"/b.jpg"}`
	for _, mode := range []string{"normal", "details", "no-direct-results", "wrong-year", "two-subjects", "two-tmdb-ids", "disabled", "bound", "direct", "alternate", "missing-episode", "unrelated"} {
		t.Run(mode, func(t *testing.T) {
			var searches, original, localized atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/bgm/") && r.URL.Query().Has("api_key") {
					t.Error("TMDB key forwarded")
				}
				var body string
				switch r.URL.Path {
				case "/bgm/search/subjects":
					searches.Add(1)
					s := show
					switch mode {
					case "details":
						s = `{"id":537738,"type":2,"platform":"TV","name":"とある暗部の少女共棲","date":"2026-10-09"}`
					case "two-subjects":
						s += "," + strings.Replace(show, "537738", "537739", 1)
					case "wrong-year":
						s = strings.Replace(show, "2026-10-09", "2022-10-09", 1)
					}
					body = `{"data":[` + s + `]}`
				case "/bgm/subjects/537738":
					body = show
				case "/search/tv":
					item := match
					switch r.URL.Query().Get("query") {
					case "とある暗部の少女共棲":
						original.Add(1)
					case "某暗部的少女共栖":
						localized.Add(1)
						if mode == "two-tmdb-ids" {
							item = strings.Replace(match, "284580", "284581", 1)
						}
					case "暗部共生少女", "无关名字":
						if mode == "no-direct-results" {
							item = ""
						}
					default:
						t.Error("unexpected search term")
					}
					body = `{"results":[` + item + `]}`
				case "/tv/284580":
					body = match
				case "/tv/284580/season/1":
					body = `{"season_number":1,"episodes":[{"id":9,"season_number":1,"episode_number":11,"name":"Test"}]}`
				default:
					t.Error("unexpected request", r.URL.Path)
					http.NotFound(w, r)
					return
				}
				if _, err := io.WriteString(w, body); err != nil {
					t.Error(err)
				}
			}))
			defer srv.Close()
			c, err := NewClient(config.Config{TMDBKey: "secret", BangumiAliases: mode != "disabled"})
			if err != nil {
				t.Fatal(err)
			}
			c.api, c.bangumi = srv.URL, srv.URL+"/bgm"
			ctx := context.Background()
			file := "[ANi] 暗部共生少女 - 11 [1080P][Baha][WEB-DL][AAC AVC][CHT].mp4"
			var bound *Binding
			switch mode {
			case "bound":
				bound = &Binding{Provider: "tmdb", MediaType: "tv", ID: 284580, Season: 1, Episode: 11}
			case "direct":
				file = "某暗部的少女共栖 S01E11.mkv"
			case "alternate":
				file = "[ANi] 暗部共生少女 ／ とある暗部の少女共棲 - 11 [1080p].mp4"
			case "unrelated":
				file = "无关名字 S01E11.mkv"
			case "missing-episode":
				file = "暗部共生少女 S01E12.mkv"
			}
			f, m, err := c.resolve(ctx, file, bound)
			switch mode {
			case "disabled", "two-subjects", "two-tmdb-ids", "wrong-year", "missing-episode", "unrelated":
				if !errors.Is(err, ErrManualReview) {
					t.Fatal("unsafe alias match", m.ID, err)
				}
			default:
				if err != nil || m.Provider != "tmdb" || m.ID != 284580 || m.Episode == nil || m.Episode.Number != 11 || f.Season != 1 {
					t.Fatal(m, err)
				}
			}
			switch mode {
			case "bound", "direct", "alternate", "disabled":
				if searches.Load() != 0 {
					t.Fatal("unnecessary Bangumi lookup")
				}
			case "normal", "details", "no-direct-results":
				results, err := c.SearchProvider(ctx, "tmdb", "tv", "暗部共生少女", false)
				if err != nil || len(results) != 1 || results[0].ID != 284580 || results[0].Via == "" {
					t.Fatal(results, err)
				}
				if searches.Load() != 1 || localized.Load() != 1 || original.Load() != 1 {
					t.Fatal("cache miss", searches.Load(), localized.Load(), original.Load())
				}
			}
		})
	}
}
