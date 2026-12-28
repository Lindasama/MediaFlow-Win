package transfer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestReadOnlyHealthFindings(t *testing.T) {
	ctx := context.Background()
	x := libraryFixture(t)
	first := x.publish(1, 1, "WEB-DL", true)
	second := x.publish(1, 2, "WEB-DL", true)
	if h, err := x.e.CheckLibrary(ctx, x.db, nil); err != nil || h.Managed < 6 || h.Scanned != h.Managed || h.Issues != h.Counts["空间不足"]+h.Counts["空间未知"] {
		t.Fatal(h, err)
	}
	put(t, first.Target, []byte("external"))
	if err := os.Remove(native(t, second.Target)); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(first.Target)
	x.e.sources = append(x.e.sources, filepath.Join(x.e.root, "Downloads"))
	put(t, filepath.Join(x.e.root, "Downloads", "skip.mkv"), []byte("not in library"))
	for _, name := range []string{"other.mkv", "other.zh.srt", "unknown.ass", "stale.part", "stale.undo", "stale.bak"} {
		put(t, filepath.Join(dir, name), []byte("manual"))
	}
	h, err := x.e.CheckLibrary(ctx, x.db, nil)
	if err != nil || h.Counts["待核临时文件"] != 3 || h.Counts["文件缺失"] != 1 || h.Counts["文件改动"] != 1 || h.Counts["未登记视频"] != 1 || h.Counts["疑似孤立字幕"] < 1 {
		t.Fatal(h, err)
	}
	if string(read(t, first.Target)) != "external" || string(read(t, filepath.Join(dir, "stale.undo"))) != "manual" {
		t.Fatal("scan modified files")
	}
	missing(t, second.Target)
	read(t, second.Source)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = x.e.CheckLibrary(cancelled, x.db, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
