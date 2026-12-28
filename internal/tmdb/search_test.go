package tmdb

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"mediaflow/internal/config"
	"mediaflow/internal/parser"
)

func TestPartialSpellingSearch(t *testing.T) {
	for _, failed := range []string{"學生會", "学生会", "both"} {
		t.Run(failed, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if failed == "both" || r.URL.Query().Get("query") == failed {
					http.Error(w, "unavailable", 503)
					return
				}
				if _, err := io.WriteString(w, `{"results":[{"id":81,"name":"学生会"}]}`); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			c, err := NewClient(config.Config{TMDBKey: "test"})
			if err != nil {
				t.Fatal(err)
			}
			c.api = server.URL
			ctx := context.Background()
			items, err := c.SearchProvider(ctx, "tmdb", "tv", "學生會", false)
			if failed == "both" {
				if len(items) != 0 || err == nil {
					t.Fatal(items, err)
				}
			} else if err != nil || len(items) != 1 || items[0].Warning == "" || items[0].ID != 81 {
				t.Fatal(items, err)
			}
			if id, err := c.match(ctx, parser.Filename{Title: "學生會", MediaType: "tv"}, false); err == nil || id != 0 {
				t.Fatal("partial auto match", id, err)
			}
		})
	}
}

func TestManualSearch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("language") != "zh-CN" || q.Get("api_key") != "test" {
			t.Error("bad parameters")
		}
		var data string
		switch r.URL.Path {
		case "/search/movie":
			if q.Get("query") != "测试" {
				t.Error("wrong search query")
			}
			data = `{"results":[{"id":18,"title":"测试","release_date":"2020-01-01","poster_path":"/a.jpg"},{"id":0}]}`
		case "/tv/42":
			data = `{"id":42,"name":"剧名","first_air_date":"2024-12-25","poster_path":"https://example.invalid"}`
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if _, err := io.WriteString(w, data); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	c, err := NewClient(config.Config{TMDBKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	c.api = server.URL
	ctx := context.Background()
	m, err := c.Search(ctx, "movie", "测试", false)
	if err != nil || len(m) != 1 || m[0].Date != "2020" || m[0].Poster != c.images+"/w185/a.jpg" {
		t.Fatal(m, err)
	}
	m, err = c.Search(ctx, "tv", "42", true)
	if err != nil || len(m) != 1 || m[0].Title != "剧名" || m[0].Date != "2024" || m[0].Poster != "" {
		t.Fatal(m, err)
	}
	if _, err := c.Search(ctx, "tv", "../42", true); err == nil {
		t.Fatal("bad ID accepted")
	}
}
