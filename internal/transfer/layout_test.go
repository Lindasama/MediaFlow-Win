package transfer

import (
	"context"
	"path/filepath"
	"testing"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
)

func TestCategorizedPublication(t *testing.T) {
	for _, tc := range []struct {
		source, category, provider, layout, collection string
		tv, animation                                  bool
	}{
		{"BDrip/Title.S01E23.mkv", "", "tmdb", "categorized", "Anime/BDrip", true, false},
		{"Serial/Title.WEBRip.mkv", "ani-rss", "tmdb", "categorized", "Anime/Serial", true, false},
		{"WEBrip/Title.BDRip.mkv", "ani-rss", "tmdb", "categorized", "Anime/BDrip", true, false},
		{"Title.mkv", "ani-rss", "tmdb", "categorized", "Anime/Serial", true, false},
		{"Title.BDRip.mkv", "", "anilist", "categorized", "Anime/BDrip", true, false},
		{"Title.WEB-DL.mkv", "", "tmdb", "categorized", "Anime/WEBrip", true, true},
		{"Title.mkv", "tv", "tmdb", "categorized", "Episodes", true, false},
		{"Title.mkv", "movies", "tmdb", "categorized", "Movies", false, false},
		{"Title.mkv", "", "bangumi", "categorized", "AMovies", false, false},
		{"Title.mkv", "", "tmdb", "categorized", "AMovies", false, true},
		{"Title.mkv", "", "anilist", "merged", "Movies", false, false},
	} {
		t.Run(tc.collection, func(t *testing.T) {
			_, in := fixture(t, tc.tv)
			root := t.TempDir()
			download := filepath.Join(root, "Download")
			in.source = filepath.Join(download, filepath.FromSlash(tc.source))
			put(t, in.source, []byte("new-video"))
			in.meta.Provider = tc.provider
			in.meta.Animation = tc.animation
			in.category = tc.category
			if tc.provider != "tmdb" {
				in.meta.PosterURL, in.meta.FanartURL = "poster", "fanart"
			}
			c := config.Config{TargetType: "local", LocalRoot: root, Layout: tc.layout, SourcePaths: []string{download}}
			e, err := New(c)
			if err != nil {
				t.Fatal(err)
			}
			result, err := e.run(context.Background(), in, 9, nil, nil, 0)
			if err != nil || result.CleanupErr != nil {
				t.Fatal(err, result.CleanupErr)
			}
			want := filepath.Join(root, filepath.FromSlash(tc.collection), "示例：测试 (2024)")
			if result.Library != want {
				t.Fatalf("want %s, got %s", want, result.Library)
			}
			r := database.Record{ID: 1, Source: in.source, Target: result.Target, Title: in.meta.Title, MediaType: in.meta.MediaType, Size: 9, Episode: 1, Status: database.Completed}
			e.layout = "legacy"
			lib, err := e.library(r)
			if err != nil || lib != want {
				t.Fatal("receipt lookup", lib, err)
			}
			for i := range result.manifest {
				result.manifest[i].Owners = []int64{1}
			}
			if err := e.removeBundle(context.Background(), nil, r, lib, result.manifest, func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			missing(t, want)
			if string(read(t, in.source)) != "new-video" {
				t.Fatal("source modified")
			}
		})
	}
}

func TestNoDownloadsInsideOutput(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{".", "Anime", "Anime/BDrip/Show", "Episodes", "Movies", "AMovies", "电影", "剧集"} {
		c := config.Config{TargetType: "local", LocalRoot: root, Layout: "categorized", SourcePaths: []string{filepath.Join(root, filepath.FromSlash(dir))}}
		if _, err := New(c); err == nil {
			t.Fatal("accepted unsafe source", dir)
		}
	}
}
