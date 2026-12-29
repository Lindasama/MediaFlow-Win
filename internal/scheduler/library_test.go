package scheduler

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

func TestAutoRepairRequiresStableLoss(t *testing.T) {
	ctx := context.Background()
	require := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	path := func(p string) string {
		t.Helper()
		n, err := parser.Native(p)
		require(err)
		return n
	}
	dir := t.TempDir()
	c, err := config.LoadOrCreate(dir)
	require(err)
	c.SourcePaths = []string{t.TempDir()}
	c.TargetType, c.LocalRoot = "local", t.TempDir()
	db, err := database.Open(ctx, filepath.Join(dir, "test.db"))
	require(err)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	source := filepath.Join(c.SourcePaths[0], "示例 S01E01.mkv")
	target := filepath.Join(c.LocalRoot, "Anime", "WEBrip", "示例 (2024)", "Season 01", "示例 - S01E01.mkv")
	const video = "new-video"
	require(os.WriteFile(path(source), []byte(video), 0600))
	_, err = db.Discover(ctx, []database.Source{{Path: source, Size: int64(len(video))}})
	require(err)
	require(db.Transition(ctx, 1, database.Detected, database.Scraping, ""))
	m := database.Identity{Type: "tv", Provider: "tmdb", MetadataID: 18, Title: "示例", Season: 1, Episode: 1}
	require(db.SaveIdentity(ctx, 1, m))
	_, err = db.ClaimTransfer(ctx, 1, source, m)
	require(err)
	require(db.Transition(ctx, 1, database.Transferring, database.Verifying, ""))
	require(db.CompleteTransfer(ctx, 1, target, database.PublishedFile{Path: target, Size: int64(len(video)), Modified: 1}))
	s, err := New(c, db)
	require(err)
	t.Cleanup(s.CloseLibraryJobs)
	s.stable = time.Millisecond
	if s.autoRepair(ctx, lossSnapshot{}).root != nil {
		t.Fatal("ran without opt-in")
	}
	s.cfg.AutoRepair = true
	one := s.autoRepair(ctx, lossSnapshot{})
	if len(one.files[1]) != 1 || s.LibraryStatus().ID != "" {
		t.Fatal("expected first observation", one)
	}
	s.Pause(true)
	if s.autoRepair(ctx, one).root != nil {
		t.Fatal("pause did not reset verification")
	}
	s.Pause(false)
	one = s.autoRepair(ctx, one)
	if one.root == nil || s.LibraryStatus().ID != "" {
		t.Fatal("pause between rounds did not reset the previous observation")
	}
	// A different volume under the same name requires a fresh pair of observations.
	other, err := os.Stat(path(t.TempDir()))
	require(err)
	one.root = other
	two := s.autoRepair(ctx, one)
	if two.root == nil || s.LibraryStatus().ID != "" {
		t.Fatal("acted after root changed")
	}
	s.autoRepair(ctx, two)
	deadline := time.Now().Add(10 * time.Second)
	for s.LibraryStatus().Running && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	status := s.LibraryStatus()
	if status.Running || !status.Auto || status.Current != 1 || status.Failed != 0 || status.Problem != "" {
		t.Fatalf("%+v", status)
	}
	for _, p := range []string{source, target} {
		b, err := os.ReadFile(path(p))
		require(err)
		if string(b) != video {
			t.Fatal("wrong content", p)
		}
	}
	if len(s.autoRepair(ctx, lossSnapshot{}).files) != 0 {
		t.Fatal("still missing after repair")
	}
	if list, err := db.Exclusions(ctx); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
}
