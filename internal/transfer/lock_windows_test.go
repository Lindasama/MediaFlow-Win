package transfer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"mediaflow/internal/config"
)

func TestWindowsSharingViolation(t *testing.T) {
	e, in := fixture(t, false)
	b := planForTest(t, e, in)
	put(t, b.video, []byte("playing"))
	path, err := syscall.UTF16PtrFromString(native(t, b.video))
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(path, syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	locked := true
	defer func() {
		if locked {
			if err := syscall.CloseHandle(h); err != nil {
				t.Error(err)
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	retries := 0
	result, err := e.run(ctx, in, 0, func(p Progress) {
		if p.RetryAt.IsZero() {
			return
		}
		retries++
		missing(t, b.video+".part")
		missing(t, b.video+".bak")
		if string(read(t, b.video)) != "playing" {
			t.Fatal("playing video changed")
		}
		if err := syscall.CloseHandle(h); err != nil {
			t.Fatal(err)
		}
		locked = false
	}, nil, 20*time.Millisecond)
	if err != nil || retries != 1 || result.Target == "" {
		t.Fatal(err, retries, result)
	}
	if string(read(t, b.video)) != "new-video" {
		t.Fatal("retry not published")
	}
	if _, err := os.Stat(native(t, b.video+".bak")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestNASConfiguration(t *testing.T) {
	_, in := fixture(t, true)
	e, err := New(config.Config{NASRoot: `\\server\library`})
	if err != nil {
		t.Fatal(err)
	}
	b := planForTest(t, e, in)
	if !strings.HasPrefix(b.items[0].target, `\\?\UNC\server\library\剧集\`) || filepath.Ext(b.video) != ".mp4" {
		t.Fatal(b.items[0].target)
	}
	if _, err := New(config.Config{NASRoot: `\\server\library`, SourcePaths: []string{`D:\Downloads`}}); err != nil {
		t.Fatal(err)
	}
	if _, err := New(config.Config{NASRoot: `\\nas\share\library`, SourcePaths: []string{`\\NAS\share`}}); err == nil {
		t.Fatal("share overlaps source")
	}
}
