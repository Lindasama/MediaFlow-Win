package config

import (
	"slices"
	"testing"
)

func TestMetadataOrder(t *testing.T) {
	dir := t.TempDir()
	c, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !c.SeriesMemory || !slices.Equal(c.MetadataOrder(), []string{"bangumi", "anilist"}) {
		t.Fatal(c.MetadataOrder())
	}
	c.Provider = "anilist"
	c.TMDBKey = "test"
	c.Fallbacks = []string{"tmdb", "bangumi"}
	if !slices.Equal(c.MetadataOrder(), []string{"anilist", "tmdb", "bangumi"}) {
		t.Fatal(c.MetadataOrder())
	}
	for _, v := range [][]string{{"unknown"}, {"tmdb", "tmdb"}} {
		c.Fallbacks = v
		if c.Validate(dir) == nil {
			t.Fatal("bad order", v)
		}
	}
	c.Fallbacks = []string{}
	c.SeriesMemory = false
	if err = c.Save(dir); err != nil {
		t.Fatal(err)
	}
	c, err = Load(dir)
	if err != nil || c.SeriesMemory || !slices.Equal(c.MetadataOrder(), []string{"anilist"}) {
		t.Fatal("preferences lost", err)
	}
}
