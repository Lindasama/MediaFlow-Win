package qbittorrent

import (
	"context"
	"os"
	"testing"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/parser"
)

// Optional integration check. It neither opens a queue nor performs transfers.
func TestLiveWebUIPreview(t *testing.T) {
	if os.Getenv("MEDIAFLOW_QB_PREVIEW") != "1" {
		t.Skip("opt-in read-only WebUI preview")
	}
	c := config.Config{QBMode: "webui_preview", AnimeDownloads: true, QBURL: os.Getenv("MEDIAFLOW_QB_ENDPOINT"), QBUsername: os.Getenv("MEDIAFLOW_QB_USER"), QBPassword: os.Getenv("MEDIAFLOW_QB_PASSWORD"), SourcePaths: []string{os.Getenv("MEDIAFLOW_QB_SOURCE")}}
	if _, err := parser.Absolute(c.SourcePaths[0]); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var cache Cache
	result, err := PollCached(ctx, c, nil, &cache, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, src := range result.Files {
		f, err := parser.ParseAnimeFilename(src.Path, nil)
		if err != nil {
			counts["review"]++
			continue
		}
		counts[config.Folder("categorized", src.Path, src.Category, f.MediaType, false)]++
	}
	t.Logf("total=%d eligible=%d failed=%d partial=%d videos=%d preview=%v", result.Total, result.Eligible, result.Failed, result.Partial, len(result.Files), counts)
	if result.Failed > 0 {
		t.Fatalf("%d downloads could not be read", result.Failed)
	}
	// A seeding client may receive new downloads between these two calls.
	// Check accounting without assuming that the two lists are identical.
	repeat, err := PollCached(ctx, c, nil, &cache, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("incremental eligible=%d cached=%d loaded=%d failed=%d partial=%d videos=%d", repeat.Eligible, repeat.Cached, repeat.Loaded, repeat.Failed, repeat.Partial, len(repeat.Files))
	if repeat.Failed != 0 || repeat.Cached+repeat.Loaded != repeat.Eligible {
		t.Fatal("incomplete incremental poll")
	}
}
