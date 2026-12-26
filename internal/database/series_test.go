package database

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"mediaflow/internal/parser"
)

func TestSeriesIsolationAndConflicts(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	entry := func(dir, name string) Series {
		f, err := parser.ParseAnimeFilename(name, nil)
		if err != nil {
			t.Fatal(name, err)
		}
		m, err := SeriesFor(filepath.Join(dir, name), f)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := entry(root, "[组] Show 2024 S01E01 [1080p].mkv")
	if entry(root, "show.2024.S01E02.720p.mp4").Key != m.Key {
		t.Fatal("same series did not match")
	}
	for _, other := range []Series{entry(root, "Show.2024.S02E02.mkv"), entry(root, "Show.2020.S01E02.mkv"), entry(root, "Show.2024.SP02.mkv"), entry(t.TempDir(), "Show.2024.S01E01.mkv")} {
		if other.Key == m.Key {
			t.Fatal("unexpected shared mapping", other)
		}
	}
	if entry(root, "Show.SP02.mkv").Key == entry(root, "Show.OVA01.mkv").Key {
		t.Fatal("special type collision")
	}
	if _, err := db.Discover(ctx, []Source{{Path: filepath.Join(root, "Show 2024 S01E01.mkv"), Size: 10}}); err != nil {
		t.Fatal(err)
	}
	if err := db.Transition(ctx, 1, Detected, Scraping, ""); err != nil {
		t.Fatal(err)
	}
	m.MetadataID, m.Provider, m.Title, m.Season = 42, "bangumi", "Show", 1
	ident := Identity{Provider: m.Provider, MetadataID: m.MetadataID, Title: "Show", Type: "tv", Season: 1, Episode: 1}
	if err := db.SaveMatch(ctx, 1, ident, &m); err != nil {
		t.Fatal(err)
	}
	m.Provider, ident.Provider = "anilist", "anilist"
	if err := db.SaveMatch(ctx, 1, ident, &m); !errors.Is(err, ErrSeriesConflict) {
		t.Fatal(err)
	}
	if r, err := db.Record(ctx, 1); err != nil || r.Provider != "bangumi" {
		t.Fatal("failed write changed record", r, err)
	}
	m.Confirmed = true
	if err := db.SaveMatch(ctx, 1, ident, &m); err != nil {
		t.Fatal(err)
	}
	if saved, ok, err := db.SeriesMatch(ctx, m.Key); err != nil || !ok || saved != m {
		t.Fatal(saved, err)
	}
	if err := db.ForgetSeries(ctx, "../webhook_token"); err == nil {
		t.Fatal("invalid key accepted")
	}
}
