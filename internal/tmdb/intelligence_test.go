package tmdb

import (
	"context"
	"errors"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"path/filepath"
	"slices"
	"testing"
)

func TestGlobalVerifiedSeries(t *testing.T) {
	f := parser.Filename{Title: "Show", Season: 1}
	a := database.Series{Key: "a", Name: "示例", Aliases: "Show", SourceSeason: 1, Provider: "tmdb", MetadataID: 7, Season: 2, Offset: 2}
	if _, ok, _ := globalMatch([]database.Series{a}, f); ok {
		t.Fatal("unverified")
	}
	a.Confirmed = true
	if v, ok, err := globalMatch([]database.Series{a}, f); !ok || err != nil || v.Offset != 2 {
		t.Fatal(v, err)
	}
	b := a
	b.MetadataID = 9
	if _, ok, err := globalMatch([]database.Series{a, b}, f); ok || !errors.Is(err, database.ErrSeriesConflict) {
		t.Fatal(ok, err)
	}
}
func TestOptionalArtKeepsNFOAndBinding(t *testing.T) {
	c, _, dir := mockClient(t)
	c.allowMissingArt = true
	p, err := c.Prepare(context.Background(), filepath.Join(dir, "Film.2021.mkv"), &Binding{Provider: "tmdb", ID: 8, MediaType: "movie"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := p.Cleanup(); err != nil {
			t.Error(err)
		}
	}()
	if p.Metadata.ID != 8 || !slices.Contains(p.Files(), "movie.nfo") || !slices.Contains(p.Files(), "poster.jpg") || !slices.Equal(p.PendingArt, []string{"fanart.jpg"}) {
		t.Fatal(p.Files(), p.PendingArt)
	}
}
