package tmdb

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"mediaflow/internal/database"
)

func TestArtworkTiers(t *testing.T) {
	c, _, _ := mockClient(t)
	d := details{Poster: "/cover.jpg", Backdrop: "/sky.jpg"}
	d.Images.Logos = []remoteImage{{Path: "/logo.png", Width: 800, Height: 200}}
	for _, v := range []struct{ tier, poster, fan string }{
		{"compact", "w342", "w780"}, {"standard", "w500", "w1280"}, {"hd", "w780", "w1280"}, {"original", "original", "original"}, {"", "original", "original"},
	} {
		c.artQuality = v.tier
		c.extraArt = false
		m := Metadata{Episode: &Episode{Still: "/frame.jpg"}, seasonPoster: "/season.jpg"}
		c.selectArtwork(d, &m)
		if m.PosterURL != c.images+"/"+v.poster+"/cover.jpg" || m.FanartURL != c.images+"/"+v.fan+"/sky.jpg" || m.LogoURL != "" || m.StillURL != "" || m.SeasonURL != "" {
			t.Fatal(v, m)
		}
	}
	if c.imageURL("/../outside.jpg", 0) != "" || selectImage([]remoteImage{{Path: "https://example.org/logo.png", Width: 5, Height: 1}}, "logo", "") != "" || SeasonPosterName(0) != "season-specials-poster.jpg" {
		t.Fatal("unsafe path or wrong special name")
	}
}

func TestArtworkSelectionStagingAndRecovery(t *testing.T) {
	c, _, dir := mockClient(t)
	c.artQuality = "original"
	var logo bytes.Buffer
	if err := png.Encode(&logo, image.NewNRGBA(image.Rect(0, 0, 100, 25))); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var err error
		switch r.URL.Path {
		case "/3/movie/5":
			_, err = io.WriteString(w, `{"id":5,"title":"Film","release_date":"2020-02-01","poster_path":"/zh.jpg"}`)
		case "/3/tv/4":
			_, err = io.WriteString(w, `{"id":4,"name":"Show","first_air_date":"2020-02-01","vote_average":8.4,"vote_count":73,"production_companies":[{"name":"动画社"}],"origin_country":["JP"],"images":{
   "posters":[{"file_path":"/jp.jpg","iso_639_1":"ja","width":2000,"height":3000},{"file_path":"/zh.jpg","iso_639_1":"zh","width":1200,"height":1800},{"file_path":"/small.jpg","iso_639_1":"zh","width":300,"height":450}],
   "backdrops":[{"file_path":"/words.jpg","iso_639_1":"zh","width":3840,"height":2160},{"file_path":"/bg.jpg","iso_639_1":null,"width":1920,"height":1080}],
   "logos":[{"file_path":"/mark.png","iso_639_1":"zh","width":100,"height":25}]}}`)
		case "/3/tv/4/season/1":
			_, err = io.WriteString(w, `{"season_number":1,"poster_path":"/season.jpg","episodes":[{"id":41,"name":"第一集","season_number":1,"episode_number":1,"still_path":"/frame.jpg","vote_average":7.8,"vote_count":12}]}`)
		case "/img/original/mark.png":
			_, err = w.Write(logo.Bytes())
		case "/img/original/season.jpg":
			http.NotFound(w, r)
		case "/img/original/zh.jpg", "/img/w780/season.jpg":
			err = jpeg.Encode(w, image.NewGray(image.Rect(0, 0, 240, 360)), nil)
		case "/img/original/bg.jpg", "/img/original/frame.jpg":
			err = jpeg.Encode(w, image.NewGray(image.Rect(0, 0, 320, 180)), nil)
		default:
			t.Errorf("unexpected lookup %s", r.URL.Path)
			http.NotFound(w, r)
		}
		if err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	c.api, c.images = srv.URL+"/3", srv.URL+"/img"
	ctx := context.Background()
	source := filepath.Join(dir, "Show.2020.S01E01.mkv")
	p, err := c.Prepare(ctx, source, &Binding{Provider: "tmdb", MediaType: "tv", ID: 4, Season: 1, Episode: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := p.Cleanup(); err != nil {
			t.Error(err)
		}
	}()
	if len(p.Files()) != 7 || !bytes.Equal(readFile(t, p.Directory(), "logo.png"), logo.Bytes()) {
		t.Fatal(p.Files())
	}
	for _, name := range []string{"season01-poster.jpg", "episode-thumb.jpg", "poster.jpg", "fanart.jpg"} {
		if _, err := jpeg.Decode(bytes.NewReader(readFile(t, p.Directory(), name))); err != nil {
			t.Fatal(name, err)
		}
	}
	show := readNFO(t, p, "tvshow.nfo")
	if show.Rating != 8.4 || show.Votes != 73 || strings.Join(show.Studios, ",") != "动画社" || strings.Join(show.Countries, ",") != "JP" {
		t.Fatal(show)
	}
	for _, name := range p.Files() {
		if strings.HasSuffix(name, ".nfo") && name != "tvshow.nfo" {
			ep := readNFO(t, p, name)
			if ep.Rating != 7.8 || ep.Votes != 12 || ep.TMDBID != 41 {
				t.Fatal(ep)
			}
		}
	}
	r := database.Record{Source: source, MediaType: "tv", MetadataID: 4, Provider: "tmdb", Season: 1, Episode: 1}
	only, err := c.BoundArtwork(ctx, nil, database.Record{Provider: "tmdb", MediaType: "movie", MetadataID: 5}, []string{"poster.jpg"})
	if err != nil || len(only["poster.jpg"]) == 0 {
		t.Fatal("a missing backdrop blocked the requested poster", err)
	}
	fetched, err := c.BoundArtwork(ctx, nil, r, []string{"poster.jpg"})
	if err != nil || len(fetched) != 1 || !bytes.Equal(fetched["poster.jpg"], readFile(t, p.Directory(), "poster.jpg")) {
		t.Fatal("bound lookup", err)
	}
	if _, err = c.BoundArtwork(ctx, nil, r, []string{"../outside.jpg"}); err == nil {
		t.Fatal("unexpected file accepted")
	}
}
