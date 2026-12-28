package database

import (
	"context"
	"database/sql"
	"errors"
	"mediaflow/internal/parser"
	"path/filepath"
	"strings"
	"testing"
)

func TestLegacyTitleAliases(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	path := filepath.Join(root, "memory.db")
	makeSeries := func(title string) Series {
		m, err := SeriesFor(filepath.Join(root, "episode.mkv"), parser.Filename{MediaType: "tv", Title: title, Season: 1, Episode: 2})
		if err != nil {
			t.Fatal(err)
		}
		m.Provider, m.MetadataID, m.Offset, m.Season, m.Confirmed = "tmdb", 42, 5, 2, true
		return m
	}
	legacy, current := makeSeries("學生會也有洞！"), makeSeries("学生会也有洞！")
	if legacy.Key != current.Key {
		t.Fatal("different keys")
	}
	legacy.Key = legacy.keyFor(legacy.Name)
	if legacy.Key == current.Key {
		t.Fatal("not a legacy key")
	}
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.transaction(ctx, func(tx *sql.Tx) error { return setJSON(ctx, tx, seriesPrefix+legacy.Key, legacy) }); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	if got, ok, err := db.SeriesMatch(ctx, current.Key); err != nil || !ok || got != legacy {
		t.Fatal(got, err)
	}
	current.Offset = 2
	if err = db.transaction(ctx, func(tx *sql.Tx) error { return setJSON(ctx, tx, seriesPrefix+current.Key, current) }); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := db.SeriesMatch(ctx, current.Key); ok || !errors.Is(err, ErrSeriesConflict) {
		t.Fatal(ok, err)
	}
	current.Confirmed = false
	save := func(tx *sql.Tx) error { return db.rememberSeries(ctx, tx, current) }
	if err = db.transaction(ctx, save); !errors.Is(err, ErrSeriesConflict) {
		t.Fatal(err)
	}
	current.Confirmed = true
	if err = db.transaction(ctx, save); err != nil {
		t.Fatal(err)
	}
	if list, err := db.SeriesList(ctx); err != nil || len(list) != 1 || list[0] != current {
		t.Fatal(list, err)
	}
}

func TestDiscoveryCaseAndExclusions(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, err := Open(ctx, filepath.Join(root, "case.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	f := Source{Path: filepath.Join(root, "SÉRIE.E01.MKV"), Size: 17}
	lower := Source{Path: strings.ToLower(f.Path), Size: f.Size}
	if n, err := db.Discover(ctx, []Source{f, lower}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if r, err := db.Record(ctx, 1); err != nil || r.Source != f.Path {
		t.Fatal(r, err)
	}
	if err := db.Transition(ctx, 1, Detected, Scraping, ""); err != nil {
		t.Fatal(err)
	}
	if err := db.Transition(ctx, 1, Scraping, ManualReview, "missing"); err != nil {
		t.Fatal(err)
	}
	if err := db.Dismiss(ctx, []int64{1}); err != nil {
		t.Fatal(err)
	}
	if n, err := db.Discover(ctx, []Source{lower}); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if reason, err := db.ScanReason(ctx, lower); err != nil || reason != "已删除的待确认任务" {
		t.Fatal(reason, err)
	}
	lower.Size++
	f.Size++
	if err := db.SaveSettings(ctx, map[string]string{"undone:" + f.fingerprint(): "1"}); err != nil {
		t.Fatal(err)
	}
	if reason, err := db.ScanReason(ctx, lower); err != nil || reason != "已回滚" {
		t.Fatal(reason, err)
	}
	if n, err := db.DiscoverScan(ctx, []Source{lower}); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if n, err := db.Discover(ctx, []Source{lower}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if _, err := db.db.ExecContext(ctx, `INSERT INTO media_records(fingerprint,source_path,file_size,status) VALUES(?,?,?,?)`, f.fingerprint(), f.Path, f.Size, Completed); err != nil {
		t.Fatal(err)
	}
	if err := db.RecoverQueue(ctx); err != nil {
		t.Fatal(err)
	}
	var status Status
	for fp, want := range map[string]Status{lower.fingerprint(): ManualReview, f.fingerprint(): Completed} {
		if err := db.db.QueryRowContext(ctx, "SELECT status FROM media_records WHERE fingerprint=?", fp).Scan(&status); err != nil || status != want {
			t.Fatal(fp, status, err)
		}
	}
}
