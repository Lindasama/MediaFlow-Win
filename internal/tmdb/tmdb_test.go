package tmdb

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

func TestProxyAndCredentials(t *testing.T) {
	for _, proxy := range []string{"http://127.0.0.1:1080", "socks5://127.0.0.1:1080"} {
		c, err := NewClient(config.Config{TMDBKey: "key", Proxy: proxy})
		if err != nil {
			t.Fatal(err)
		}
		for _, endpoint := range []string{c.api, c.images} {
			req, err := http.NewRequest(http.MethodGet, endpoint, nil)
			if err != nil {
				t.Fatal(err)
			}
			u, err := c.clients["tmdb"].Transport.(*http.Transport).Proxy(req)
			if err != nil || u == nil || u.String() != proxy {
				t.Fatal("wrong proxy", u, err)
			}
		}
	}
	for _, cfg := range []config.Config{{}, {TMDBKey: "key", Proxy: "file:///x"}} {
		if _, err := NewClient(cfg); err == nil {
			t.Fatal("invalid client configuration accepted")
		}
	}
}

func TestCacheExpiryAndCancellation(t *testing.T) {
	var cache responseCache
	ctx := context.Background()
	loads := 0
	load := func() ([]byte, error) { loads++; return []byte("ok"), nil }
	if _, err := cache.get(ctx, "season", load); err != nil {
		t.Fatal(err)
	}
	cache.entries["season"].expires = time.Now().Add(-time.Second)
	if _, err := cache.get(ctx, "season", load); err != nil || loads != 2 {
		t.Fatal(loads, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := cache.get(cancelled, "season", load); !errors.Is(err, context.Canceled) || loads != 2 {
		t.Fatal(loads, err)
	}
}

type mockAPI struct {
	t    *testing.T
	mu   sync.Mutex
	hits map[string]int
}

func (m *mockAPI) count(path string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hits[path]
}

func (m *mockAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	m.mu.Lock()
	m.hits[path]++
	m.mu.Unlock()
	q := r.URL.Query()
	if strings.HasPrefix(path, "/img/") {
		if r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" {
			m.t.Error("credential sent to image host")
		}
		rect := image.Rect(0, 0, 32, 18)
		if path == "/img/w500/poster.jpg" {
			// A valid portrait that used to fail every episode sharing it.
			rect = image.Rect(0, 0, 500, 708)
		}
		if strings.HasSuffix(path, "/bad.jpg") {
			if _, err := w.Write([]byte("not a JPEG")); err != nil {
				m.t.Error(err)
			}
			return
		}
		if err := jpeg.Encode(w, image.NewGray(rect), nil); err != nil {
			m.t.Error(err)
		}
		return
	}
	if q.Get("language") != "zh-CN" || q.Get("api_key") != "test-secret" {
		m.t.Error("incorrect TMDB request")
	}
	var response string
	switch path {
	case "/3/search/movie":
		switch q.Get("query") {
		case "No Match", "Busy":
			response = `{"results":[]}`
		case "Mismatch":
			response = `{"results":[{"id":2,"title":"完全不同"}]}`
		case "Twins":
			response = `{"results":[{"id":1,"title":"Twins"},{"id":2,"title":"Twins"}]}`
		case "Retry":
			http.Error(w, "test-secret", 429)
			return
		default:
			if q.Get("query") != "Film" || q.Get("year") != "2021" {
				m.t.Error("movie query")
			}
			response = `{"results":[{"id":3,"original_title":"Film","release_date":"1997-01-01"},{"id":7,"original_title":"Film","release_date":"2021-02-03"}]}`
		}
	case "/3/movie/7", "/3/movie/8":
		if q.Get("append_to_response") != "credits,images" || q.Get("include_image_language") != "zh,ja,en,null" {
			m.t.Error("credits not requested")
		}
		response = `{"id":7,"title":"影片 & 中文","original_title":"Film","overview":"<故事> & 更多","release_date":"2021-02-03","poster_path":"/poster.jpg","backdrop_path":"/fan.jpg","genres":[{"name":"剧情"}],"credits":{"cast":[{"name":"演员","character":"主角","profile_path":"/actor.jpg"}],"crew":[{"name":"导演","job":"Director"},{"name":"作者","job":"Writer"}]}}`
		if path == "/3/movie/8" {
			response = strings.Replace(strings.Replace(response, ":7,", ":8,", 1), "fan.jpg", "bad.jpg", 1)
		}
	case "/3/search/tv":
		if q.Get("query") == "星旅" {
			response = `{"results":[]}`
			break
		}
		if q.Get("query") != "Show" || q.Get("first_air_date_year") != "2020" {
			m.t.Error("series query")
		}
		response = `{"results":[{"id":4,"original_name":"Show","first_air_date":"2020-02-01"}]}`
	case "/3/tv/4":
		response = `{"id":4,"name":"剧名:测试?","original_name":"Show","first_air_date":"2020-02-01","poster_path":"/poster.jpg","backdrop_path":"/fan.jpg","overview":"全剧"}`
	case "/3/tv/4/season/1":
		response = `{"season_number":1,"episodes":[{"id":200,"name":"第一集","season_number":1,"episode_number":1},{"id":201,"name":"第二集","season_number":1,"episode_number":2}]}`
	case "/3/tv/4/season/0":
		response = `{"season_number":0,"episodes":[{"id":301,"name":"特典 & 访谈","season_number":0,"episode_number":1,"overview":"花絮","air_date":"2021-01-02","guest_stars":[{"name":"嘉宾"}],"crew":[{"name":"编剧","job":"Screenplay"}]}]}`
	default:
		http.NotFound(w, r)
		return
	}
	if _, err := w.Write([]byte(response)); err != nil {
		m.t.Error(err)
	}
}

func mockClient(t *testing.T) (*Client, *mockAPI, string) {
	t.Helper()
	m := &mockAPI{t: t, hits: map[string]int{}}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	source := t.TempDir()
	c, err := NewClient(config.Config{TMDBKey: "test-secret", ArtQuality: "standard", SourcePaths: []string{source}})
	if err != nil {
		t.Fatal(err)
	}
	c.api, c.images, c.tempDir = srv.URL+"/3", srv.URL+"/img", t.TempDir()
	return c, m, source
}

func readFile(t *testing.T, dir, name string) []byte {
	t.Helper()
	path, err := parser.ReadPath(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func readNFO(t *testing.T, p *Prepared, name string) nfo {
	t.Helper()
	var doc nfo
	if err := xml.Unmarshal(readFile(t, p.Directory(), name), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestAniRSSDirectoryLookup(t *testing.T) {
	c, api, dir := mockClient(t)
	episode := func(name string) string {
		return filepath.Join(dir, name, "Season 1", "[ANi] Show.2020.S01E02 [1080p].mkv")
	}
	_, m, err := c.resolve(context.Background(), episode("Show [tmdbid=4]"), nil)
	if err != nil || m.ID != 4 || api.count("/3/search/tv") != 0 || m.Episode == nil || m.Episode.Number != 2 {
		t.Fatal("valid hint", m, err)
	}
	_, m, err = c.resolve(context.Background(), episode("Show [tmdbid=999]"), nil)
	if err != nil || m.ID != 4 || api.count("/3/tv/999") != 1 || api.count("/3/search/tv") != 1 {
		t.Fatal("stale hint", m, err)
	}
	_, _, err = c.resolve(context.Background(), filepath.Join(dir, "星旅 [tmdbid=4]", "Season 1", "星旅 S01E02.mkv"), nil)
	if !errors.Is(err, ErrManualReview) {
		t.Fatal("wrong show accepted", err)
	}
}

func TestMovie(t *testing.T) {
	c, _, dir := mockClient(t)
	source := filepath.Join(dir, "Film.2021.1080p.mkv")
	native, err := parser.Native(source)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(native, []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := c.Prepare(context.Background(), source, nil)
	if err != nil {
		t.Fatal(err)
	}
	doc := readNFO(t, p, "movie.nfo")
	if p.Source() != source {
		t.Fatal("scrape result lost its source path")
	}
	if doc.XMLName.Local != "movie" || doc.TMDBID != 7 || doc.Unique.Value != 7 || doc.Unique.Type != "tmdb" || doc.Title != "影片 & 中文" || doc.Original != "Film" || doc.Year != 2021 || doc.Plot != "<故事> & 更多" || len(doc.Actors) != 1 || doc.Actors[0].Role != "主角" || len(doc.Writers) != 1 || len(doc.Directors) != 1 || len(doc.Genres) != 1 {
		t.Fatalf("%+v", doc)
	}
	if len(p.Files()) != 3 {
		t.Fatal(p.Files())
	}
	for _, name := range []string{"poster.jpg", "fanart.jpg"} {
		img, err := jpeg.Decode(bytes.NewReader(readFile(t, p.Directory(), name)))
		if err != nil {
			t.Fatal(err)
		}
		if name == "poster.jpg" && img.Bounds().Size() != image.Pt(500, 708) {
			t.Fatal("poster dimensions changed", img.Bounds())
		}
	}
	stage := p.Directory()
	if err = p.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if _, err = parser.ReadPath(stage); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("staging left behind", err)
	}
	if string(readFile(t, dir, filepath.Base(source))) != "source" {
		t.Fatal("source modified")
	}
}

func TestPosterFormats(t *testing.T) {
	for _, size := range []image.Point{{500, 750}, {500, 749}, {500, 707}, {500, 708}, {500, 800}, {500, 500}, {501, 747}} {
		t.Run(fmt.Sprintf("%dx%d", size.X, size.Y), func(t *testing.T) {
			src := image.NewGray(image.Rectangle{Max: size})
			draw.Draw(src, src.Bounds(), image.White, image.Point{}, draw.Src)
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, src, nil); err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, err := w.Write(buf.Bytes()); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			c, err := NewClient(config.Config{TMDBKey: "test"})
			if err != nil {
				t.Fatal(err)
			}
			data, err := c.artwork(context.Background(), server.URL, true, "tmdb")
			if err != nil {
				t.Fatal(err)
			}
			img, err := jpeg.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			out := img.Bounds().Size()
			if out != size || !bytes.Equal(data, buf.Bytes()) {
				t.Fatalf("expected unmodified %v JPEG, got %v", size, out)
			}
			if _, err := c.artwork(context.Background(), server.URL, false, "tmdb"); err == nil {
				t.Fatal("poster incorrectly reused for backdrop")
			}
		})
	}
}

func TestPosterSkipsPaddedCache(t *testing.T) {
	c, err := NewClient(config.Config{AppDir: t.TempDir(), Hybrid: true, TMDBKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 50, 71)), nil); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := w.Write(buf.Bytes()); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	c.cache.disk.Put("art:tmdb:true:"+srv.URL, []byte("old padded poster"), time.Now().Add(time.Hour))
	check := func() {
		t.Helper()
		data, err := c.artwork(context.Background(), srv.URL, true, "tmdb")
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(data, buf.Bytes()) {
			t.Fatal("expected the original JPEG instead of a padded cache entry")
		}
	}
	check()
	srv.Close()
	c.cache = responseCache{disk: c.cache.disk}
	check()
}

func TestConcurrentSeries(t *testing.T) {
	c, m, dir := mockClient(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			p, err := c.Prepare(ctx, filepath.Join(dir, fmt.Sprintf("Show.2020.S01E%02d.mkv", n)), nil)
			if err != nil {
				t.Error(err)
				return
			}
			if p.Metadata.Episode.Number != n {
				t.Error("wrong cached episode")
			}
			if err = p.Cleanup(); err != nil {
				t.Error(err)
			}
		}(1 + i%2)
	}
	wg.Wait()
	for _, path := range []string{"/3/search/tv", "/3/tv/4", "/3/tv/4/season/1", "/img/w500/poster.jpg", "/img/w1280/fan.jpg"} {
		if n := m.count(path); n != 1 {
			t.Errorf("%s fetched %d times", path, n)
		}
	}
	p, err := c.Prepare(ctx, filepath.Join(dir, "Show.2020.S00E01.mkv"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := p.Cleanup(); err != nil {
			t.Error(err)
		}
	}()
	show := readNFO(t, p, "tvshow.nfo")
	ep := readNFO(t, p, "剧名：测试？ - S00E01.nfo")
	if show.XMLName.Local != "tvshow" || show.TMDBID != 4 || ep.XMLName.Local != "episodedetails" || ep.TMDBID != 301 || ep.Season == nil || *ep.Season != 0 || ep.Episode != 1 || ep.Title != "特典 & 访谈" || ep.Aired != "2021-01-02" || len(ep.Actors) != 1 || len(ep.Writers) != 1 {
		t.Fatal(show, ep)
	}
	if m.count("/3/tv/4/season/0") != 1 {
		t.Fatal("season cache collision")
	}
}

func TestReviewAndRebind(t *testing.T) {
	c, m, dir := mockClient(t)
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	for i, name := range []string{"No.Match", "Twins", "Mismatch", "Show.2020.S01E19", "Show.S01E02E03"} {
		id := int64(i + 1)
		if _, err = db.Discover(ctx, []database.Source{{Path: filepath.Join(dir, name+".mkv"), Size: 123}}); err != nil {
			t.Fatal(err)
		}
		if err = db.Transition(ctx, id, database.Detected, database.Scraping, ""); err != nil {
			t.Fatal(err)
		}
		if p, err := c.ScrapeRecord(ctx, db, id, nil); !errors.Is(err, ErrManualReview) || p != nil {
			t.Fatal(name, p, err)
		}
		if err = db.Transition(ctx, id, database.ManualReview, database.Scraping, ""); err != nil {
			t.Fatal(err)
		}
	}
	if m.count("/img/w500/poster.jpg") != 0 {
		t.Fatal("downloaded before identification")
	}
	p, err := c.ScrapeRecord(ctx, db, 1, &Binding{MediaType: "movie", ID: 7})
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if err = db.Transition(ctx, 1, database.Scraping, database.Transferring, ""); err != nil {
		t.Fatal(err)
	}
}

func TestFailures(t *testing.T) {
	c, m, dir := mockClient(t)
	ctx := context.Background()
	path := filepath.Join(dir, "Retry.mkv")
	for i := 0; i < 2; i++ {
		_, err := c.Prepare(ctx, path, nil)
		var failure *HTTPError
		if !errors.As(err, &failure) || failure.Status != 429 || strings.Contains(err.Error(), c.key) {
			t.Fatal(err)
		}
	}
	if m.count("/3/search/movie") != 2 {
		t.Fatal("cached error")
	}
	if p, err := c.Prepare(ctx, path, &Binding{MediaType: "movie", ID: 8}); err == nil || p != nil {
		t.Fatal("corrupt image accepted")
	}
	native, err := parser.ReadPath(c.tempDir)
	if err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(native); err != nil || len(files) != 0 {
		t.Fatal("partial output", files, err)
	}
	c.tempDir = dir
	if _, err = c.Prepare(ctx, path, &Binding{MediaType: "movie", ID: 7}); err == nil || m.count("/3/movie/7") != 0 {
		t.Fatal("unsafe temporary path")
	}
}
