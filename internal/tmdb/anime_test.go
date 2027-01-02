package tmdb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
)

func TestAnimeSources(t *testing.T) {
	const subject = `{"id":42,"type":2,"platform":"TV","name_cn":"星旅","name":"星の旅","date":"2021-03-01","summary":"动画简介"}`
	const media = `{"id":42,"format":"TV","status":"RELEASING","nextAiringEpisode":{"episode":6,"airingAt":4102444800},"episodes":12,"title":{"native":"星の旅","english":"Journey"},"startDate":{"year":2021,"month":3,"day":1},"description":"Hello<br>world","bannerImage":"https://untrusted.invalid/cover"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("api_key") || r.Header.Get("Authorization") != "" || !strings.HasPrefix(r.UserAgent(), "RinSort/") {
			t.Error("unexpected headers or credentials")
		}
		var body string
		switch r.URL.Path {
		case "/search/subjects":
			var req struct {
				Keyword string
				Filter  struct{ Type []int }
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Keyword != "星旅" || len(req.Filter.Type) != 1 || req.Filter.Type[0] != 2 {
				t.Error("bad subject search", err)
			}
			body = `{"data":[` + subject + `]}`
		case "/subjects/42":
			body = subject
		case "/episodes":
			if r.URL.Query().Get("subject_id") != "42" || r.URL.Query().Get("type") != "0" {
				t.Error("wrong episode request")
			}
			body = `{"total":2,"data":[{"id":88,"sort":1,"ep":1,"name_cn":"起点","airdate":"2021-03-01"},{"id":89,"ep":2,"airdate":"2999-01-01"}]}`
		case "/graphql":
			var req struct {
				Query     string
				Variables struct {
					ID     int
					Search string
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !strings.Contains(req.Query, "ANIME") || req.Variables.ID != 42 && req.Variables.Search != "Journey" {
				t.Error("wrong graphql query", err)
			}
			body = `{"data":{"Page":{"media":[` + media + `]}}}`
		case "/cover":
			if err := png.Encode(w, image.NewRGBA(image.Rect(0, 0, 48, 60))); err != nil {
				t.Error(err)
			}
			return
		default:
			t.Error("unexpected request", r.URL)
			http.NotFound(w, r)
			return
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	c, err := NewClient(config.Config{Provider: "bangumi"})
	if err != nil {
		t.Fatal(err)
	}
	c.bangumi, c.anilist = srv.URL, srv.URL+"/graphql"
	ctx := context.Background()
	source := filepath.Join(t.TempDir(), "[小组] 星旅 [01] [1080p].mkv")
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	if _, err := db.Discover(ctx, []database.Source{{Path: source, Size: 100}}); err != nil {
		t.Fatal(err)
	}
	if err := db.Transition(ctx, 1, database.Detected, database.Scraping, ""); err != nil {
		t.Fatal(err)
	}
	p, err := c.ScrapeRecord(ctx, db, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := p.Cleanup(); err != nil {
			t.Error(err)
		}
	}()
	show := readNFO(t, p, "tvshow.nfo")
	if b := p.Metadata.Broadcast; len(b.Schedule) != 1 || b.Schedule[0].Episode != 2 || b.NextDate != "2999-01-01" {
		t.Fatal("missing schedule from the already fetched Bangumi episode page", b)
	}
	ep := readNFO(t, p, "星旅 - S01E01.nfo")
	if show.TMDBID != 0 || show.Unique == nil || show.Unique.Type != "bangumi" || show.Unique.Value != 42 || ep.Title != "起点" || ep.Unique == nil || ep.Unique.Value != 88 {
		t.Fatal(show, ep)
	}
	m := database.Identity{Provider: "anilist", Type: "tv", Title: "星旅", MetadataID: 42, Season: 1, Episode: 1}
	if _, err := db.ClaimTransfer(ctx, 1, source, m); err == nil {
		t.Fatal("cross-provider claim accepted")
	}
	m.Provider = "bangumi"
	if _, err := db.ClaimTransfer(ctx, 1, source, m); err != nil {
		t.Fatal(err)
	}
	matches, err := c.SearchProvider(ctx, "anilist", "tv", "42", true)
	if err != nil || len(matches) != 1 || matches[0].Provider != "anilist" || matches[0].Poster != "" {
		t.Fatal(matches, err)
	}
	q, err := c.Prepare(ctx, source, &Binding{Provider: "anilist", MediaType: "tv", ID: 42, Season: 2, Episode: 5})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := q.Cleanup(); err != nil {
			t.Error(err)
		}
	}()
	show = readNFO(t, q, "tvshow.nfo")
	if b := q.Metadata.Broadcast; len(b.Schedule) != 1 || b.Schedule[0].At != 4102444800 || b.Schedule[0].Episode != 6 {
		t.Fatal("missing AniList timestamp", b)
	}
	ep = readNFO(t, q, "星の旅 - S02E05.nfo")
	if show.Unique == nil || show.Unique.Type != "anilist" || show.TMDBID != 0 || ep.Unique != nil || ep.Title != "第 5 集" || q.Metadata.FanartURL != "" {
		t.Fatal(show, ep)
	}
	c.provider = "anilist"
	_, auto, err := c.resolve(ctx, "Journey - 03.mkv", nil)
	if err != nil || auto.ID != 42 || auto.Episode == nil || auto.Episode.Number != 3 {
		t.Fatal(auto, err)
	}
	if _, _, err = c.resolve(ctx, source, &Binding{Provider: "anilist", MediaType: "tv", ID: 42, Season: 1, Episode: 13}); !errors.Is(err, ErrManualReview) {
		t.Fatal(err)
	}
	data, err := c.artwork(ctx, srv.URL+"/cover", true, "anilist")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != 48 || cfg.Height != 60 {
		t.Fatalf("expected original PNG dimensions after JPEG conversion, got %dx%d: %v", cfg.Width, cfg.Height, err)
	}
}
