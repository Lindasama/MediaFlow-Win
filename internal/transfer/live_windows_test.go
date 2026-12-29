package transfer

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

// Opt in only on a disposable SMB test share. Never reuse a directory, load
// deployment settings, or recursively delete anything on the share.
func TestLiveSMBTransfer(t *testing.T) {
	path := os.Getenv("MEDIAFLOW_SMB_TEST_ROOT")
	if path == "" {
		t.Skip("opt-in Windows SMB publication test")
	}
	parent, err := parser.Absolute(path)
	if err != nil || parser.UNC(parent) != nil || !strings.EqualFold(filepath.Base(parent), "test") {
		t.Fatal("expected an existing UNC folder named test")
	}
	if _, err := parser.ReadPath(parent); err != nil {
		t.Fatal(err)
	}
	var nonce [12]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(parent, parser.SanitizeName("MediaFlow-"+hex.EncodeToString(nonce[:])))
	if err := os.Mkdir(native(t, root), 0700); err != nil {
		t.Fatal(err)
	}
	t.Log("isolated folder", filepath.Base(root))
	t.Cleanup(func() {
		for _, dir := range []string{filepath.Join(root, "剧集"), root} {
			p, err := parser.ReadPath(dir)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				t.Error(err)
				continue
			}
			if err := os.Remove(p); err != nil {
				t.Error(err)
			}
		}
	})
	_, old := fixture(t, true)
	old.meta.Provider = "tmdb"
	next := old
	next.source = filepath.Join(t.TempDir(), filepath.Base(old.source))
	e, err := New(config.Config{TargetType: "nas", NASRoot: root, Layout: "legacy", SourcePaths: []string{filepath.Dir(old.source), filepath.Dir(next.source)}})
	if err != nil {
		t.Fatal(err)
	}
	if space, err := e.AvailableSpace(); err != nil || space < 128<<20 {
		t.Fatal("SMB free space check", space, err)
	}
	// Non-compressible bytes span four full transfer buffers and a short tail.
	data := make([]byte, (64<<20)+71)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	put(t, next.source, data)
	sub := strings.TrimSuffix(next.source, ".mp4") + ".zh.srt"
	put(t, sub, []byte("字幕测试"))
	db := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	first, err := e.run(ctx, old, 9, nil, claimFixture(t, db, old, 1), 0)
	if err != nil || first.CleanupErr != nil {
		t.Fatal("initial publication", err, first.CleanupErr)
	}
	video := first.Target
	if !parser.Within(root, video) {
		t.Fatal("unexpected library path")
	}
	t.Cleanup(func() {
		// Remove only a verified publication owned by this temporary database.
		for _, id := range []int64{2, 1} {
			r, err := db.Record(context.Background(), id)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				t.Error("cleanup lookup", err)
				return
			}
			if r.Status == database.Completed && r.Undo && r.Target == video {
				if err := e.Undo(context.Background(), db, id); err != nil {
					t.Error("cleanup", err)
				}
				break
			}
		}
	})
	plan, err := e.preview(ctx, db, next, int64(len(data)))
	if err != nil || plan.Action != "replace" || plan.Target != video || plan.Subtitles != 1 {
		t.Fatal("replacement preview", plan, err)
	}
	c := claimFixture(t, db, next, 2)
	intact := func() {
		t.Helper()
		if string(read(t, video)) != "new-video" {
			t.Fatal("prior edition changed")
		}
		missing(t, video+".part")
		missing(t, video+".bak")
	}
	name, err := syscall.UTF16PtrFromString(native(t, video))
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, lockedErr := e.run(ctx, next, int64(len(data)), nil, c, 0)
	if err := syscall.CloseHandle(h); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(lockedErr, ErrBusy) {
		t.Fatal("expected sharing violation", lockedErr)
	}
	intact()
	t.Log("SMB file lock preserved the existing video")

	interrupted, stop := context.WithCancel(ctx)
	defer stop()
	var partial int64
	_, err = e.run(interrupted, next, int64(len(data)), func(p Progress) {
		if p.Bytes > 0 {
			partial = p.Bytes
			stop()
		}
	}, c, 0)
	if !errors.Is(err, context.Canceled) || partial != 16<<20 {
		t.Fatal("canceled transfer", partial, err)
	}
	intact()
	t.Log("canceled after 16 MiB; restored old video and removed partial file")

	started := time.Now()
	var last Progress
	var verified bool
	result, err := e.run(ctx, next, int64(len(data)), func(p Progress) {
		if p.Bytes < last.Bytes || p.Percent < last.Percent {
			t.Error("transfer progress moved backwards")
		}
		if p.Status == database.Verifying {
			verified = true
			missing(t, video)
			if string(read(t, video+".bak")) != "new-video" {
				t.Error("backup missing")
			}
			if info, err := os.Stat(native(t, video+".part")); err != nil || info.Size() != int64(len(data)) {
				t.Error("invalid partial video", err)
			}
		}
		last = p
	}, c, 0)
	elapsed := time.Since(started)
	if err != nil || result.CleanupErr != nil || !verified || last.Percent != 100 || last.Bytes != plan.Bytes || last.Status != database.Completed || result.Target != video || len(result.Files) != 6 {
		t.Fatal("replacement failed", last, err, result.CleanupErr)
	}
	t.Logf("published %d bytes including sidecars in %v (%.2f MiB/s end to end)", last.Bytes, elapsed, float64(last.Bytes)/(1<<20)/elapsed.Seconds())
	for _, file := range result.Files {
		missing(t, file+".part")
		missing(t, file+".bak")
	}
	if !bytes.Equal(read(t, video), data) || string(read(t, strings.TrimSuffix(video, ".mp4")+".zh.srt")) != "字幕测试" {
		t.Fatal("published video or subtitle differs")
	}
	if err := e.Undo(ctx, db, 2); err != nil {
		t.Fatal(err)
	}
	missing(t, result.Library)
	if !bytes.Equal(read(t, next.source), data) || string(read(t, old.source)) != "new-video" || string(read(t, sub)) != "字幕测试" {
		t.Fatal("input modified")
	}
	t.Log("byte comparison, subtitle, undo and input checks passed")
}
