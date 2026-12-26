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
	result, err := Poll(ctx, c)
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
	t.Logf("total=%d eligible=%d failed=%d videos=%d preview=%v", result.Total, result.Eligible, result.Failed, len(result.Files), counts)
	if result.Failed > 0 {
		t.Errorf("first warning: %s", result.Warnings[0])
	}
}
