package transfer

import (
	"context"
	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"path/filepath"
	"testing"
)

func TestLocalPublicationAndUndo(t *testing.T) {
	ctx := context.Background()
	_, in := fixture(t, true)
	in.meta.Provider = "bangumi"
	in.files = in.files[:2]
	sub := filepath.Join(filepath.Dir(in.source), "Show.S00E01.zh.srt")
	put(t, sub, []byte("subtitle"))
	cfg := config.Config{TargetType: "local", LocalRoot: filepath.Join(t.TempDir(), "本地媒体库"), SourcePaths: []string{filepath.Dir(in.source)}, NASRoot: `\\nas\share`}
	e, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	if _, err = db.Discover(ctx, []database.Source{{Path: in.source, Size: 9}}); err != nil {
		t.Fatal(err)
	}
	if err = db.Transition(ctx, 1, database.Detected, database.Scraping, ""); err != nil {
		t.Fatal(err)
	}
	m := database.Identity{Type: "tv", Title: in.meta.Title, Episode: 1, Provider: "bangumi", MetadataID: in.meta.ID}
	if err = db.SaveIdentity(ctx, 1, m); err != nil {
		t.Fatal(err)
	}
	size, err := db.ClaimTransfer(ctx, 1, in.source, m)
	if err != nil {
		t.Fatal(err)
	}
	result, err := e.run(ctx, in, size, nil, func() error { return db.Transition(ctx, 1, database.Transferring, database.Verifying, "") }, 0)
	if err != nil || result.CleanupErr != nil {
		t.Fatal(err, result.CleanupErr)
	}
	if len(result.Files) != 4 || result.Library != filepath.Join(cfg.LocalRoot, "剧集", "示例：测试 (2024)") || string(read(t, result.Target)) != "new-video" {
		t.Fatal(result)
	}
	if err = db.CompleteTransfer(ctx, 1, result.Target, result.manifest...); err != nil {
		t.Fatal(err)
	}
	r, err := db.Record(ctx, 1)
	if err != nil || r.Provider != "bangumi" || r.MetadataID != m.MetadataID || r.TMDBID != 0 || !r.Undo {
		t.Fatal(r, err)
	}
	if err = e.Undo(ctx, db, 1); err != nil {
		t.Fatal(err)
	}
	missing(t, result.Library)
	if string(read(t, in.source)) != "new-video" || string(read(t, sub)) != "subtitle" {
		t.Fatal("source changed")
	}
	for _, path := range []string{filepath.Dir(in.source), filepath.Join(filepath.Dir(in.source), "nested"), "relative", `\\host\share`} {
		cfg.LocalRoot = path
		if _, err := New(cfg); err == nil {
			t.Fatal("unsafe path", path)
		}
	}
}
