package tmdb

import (
	"bytes"
	"context"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/parser"
)

// This check only looks up public titles and a single episode. Never touch
// the deployment database, downloads or library.
func TestLiveBangumiAlias(t *testing.T) {
	if os.Getenv("MEDIAFLOW_LIVE_ALIAS") != "1" {
		t.Skip("opt-in Bangumi to TMDB check")
	}
	dir, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	c, err := NewClient(config.Config{Provider: "tmdb", Proxy: cfg.Proxy, TMDBKey: cfg.TMDBKey, BangumiAliases: true, SourcePaths: []string{source}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c.tempDir = t.TempDir()
	p, err := c.Prepare(ctx, filepath.Join(source, "[ANi] 暗部共生少女 - 11 [1080P][Baha][WEB-DL][AAC AVC][CHT].mp4"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := p.Cleanup(); err != nil {
			t.Error(err)
		}
	}()
	f, m := p.Parsed, p.Metadata
	doc := readNFO(t, p, "tvshow.nfo")
	if doc.TMDBID != 284580 || len(p.Files()) != 4 {
		t.Fatal("incorrect NFO or sidecars", doc.TMDBID, p.Files())
	}
	t.Log(p.Files())
	if m.Provider != "tmdb" || m.ID != 284580 || m.Episode == nil || m.Episode.Number != 11 || f.Season != 1 {
		t.Fatal("wrong episode", m.ID, f)
	}
	t.Logf("%s #%d %s S%02dE%02d", m.Provider, m.ID, m.Title, f.Season, f.Episode)
}

// Opt in with a sample basename. Only the application's TMDB settings are
// used for the lookup. No queue or real media library is opened.
func TestConfiguredTMDBPoster(t *testing.T) {
	name := os.Getenv("MEDIAFLOW_LIVE_TMDB_SAMPLE")
	if name == "" {
		t.Skip("opt-in TMDB check")
	}
	if name != filepath.Base(name) || parser.SanitizeName(name) != name {
		t.Fatal("expected sample basename")
	}
	dir, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	source, stage := t.TempDir(), t.TempDir()
	c, err := NewClient(config.Config{TMDBKey: cfg.TMDBKey, Proxy: cfg.Proxy, SourcePaths: []string{source}})
	if err != nil {
		t.Fatal(err)
	}
	c.tempDir = stage
	ctx, cancel := context.WithTimeout(context.Background(), 65*time.Second)
	defer cancel()
	p, err := c.Prepare(ctx, filepath.Join(source, name), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := p.Cleanup(); err != nil {
			t.Error(err)
		}
	}()
	img, err := jpeg.DecodeConfig(bytes.NewReader(readFile(t, p.Directory(), "poster.jpg")))
	if err != nil || img.Width*3 != img.Height*2 {
		t.Fatal(img.Width, img.Height, err)
	}
	t.Logf("verified %d×%d JPEG and %d sidecars", img.Width, img.Height, len(p.Files()))
}

// Run explicitly to verify public API and artwork interoperability.
// Only fixed example titles and IDs are sent. Configured proxy is opt-in.
func TestPublicAnimeMetadata(t *testing.T) {
	if os.Getenv("MEDIAFLOW_LIVE_ANIME") != "1" {
		t.Skip("opt-in network test")
	}
	var proxy string
	if os.Getenv("MEDIAFLOW_LIVE_PROXY") == "1" {
		dir, err := filepath.Abs("../..")
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := config.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		proxy = cfg.Proxy
	}
	t.Run("automatic", func(t *testing.T) {
		c, err := NewClient(config.Config{Provider: "bangumi", Fallbacks: []string{"anilist"}, Proxy: proxy})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 105*time.Second)
		defer cancel()
		p, err := c.Prepare(ctx, filepath.Join(t.TempDir(), "[组] 星际牛仔 ／ Cowboy Bebop - 01 [1080p].mkv"), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := p.Cleanup(); err != nil {
				t.Error(err)
			}
		}()
		doc := readNFO(t, p, "tvshow.nfo")
		want := map[string]int{"bangumi": 253, "anilist": 1}
		if doc.Unique == nil || doc.Unique.Value <= 0 || want[doc.Unique.Type] != doc.Unique.Value || p.Parsed.Episode != 1 {
			t.Fatal("unexpected automatic match", p.Metadata.Title)
		}
		t.Logf("automatic recognition: %s #%d, %d sidecars", doc.Unique.Type, doc.Unique.Value, len(p.Files()))
	})
	for _, tc := range []struct {
		source, title string
		id            int
	}{{"bangumi", "星际牛仔", 253}, {"anilist", "Cowboy Bebop", 1}} {
		t.Run(tc.source, func(t *testing.T) {
			c, err := NewClient(config.Config{Provider: tc.source, Proxy: proxy})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 65*time.Second)
			defer cancel()
			matches, err := c.SearchProvider(ctx, tc.source, "tv", tc.title, false)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, item := range matches {
				if item.ID == tc.id {
					found = true
				}
			}
			if !found {
				t.Fatal("expected example not in search results")
			}
			p, err := c.Prepare(ctx, filepath.Join(t.TempDir(), tc.title+" - 01.mkv"), &Binding{Provider: tc.source, MediaType: "tv", ID: tc.id, Season: 1, Episode: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := p.Cleanup(); err != nil {
					t.Error(err)
				}
			}()
			doc := readNFO(t, p, "tvshow.nfo")
			if doc.Unique == nil || doc.Unique.Type != tc.source || doc.Unique.Value != tc.id || p.Metadata.PosterURL == "" || len(p.Files()) < 3 {
				t.Fatal("incomplete public metadata")
			}
			t.Logf("%s metadata and %d sidecars verified", tc.source, len(p.Files()))
		})
	}
}
