package tmdb

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mediaflow/internal/config"
	"mediaflow/internal/parser"
)

func TestStageBesideApplication(t *testing.T) {
	mock, _, source := mockClient(t)
	app := t.TempDir()
	cfg := config.Config{}
	if os.Getenv("MEDIAFLOW_TEST_LOCAL_STAGE") == "1" {
		root, err := filepath.Abs("../..")
		if err != nil {
			t.Fatal(err)
		}
		local, err := config.Load(root)
		if err != nil {
			t.Fatal(err)
		}
		app = root
		cfg.TargetType, cfg.LocalRoot, cfg.NASRoot = local.TargetType, local.LocalRoot, local.NASRoot
		cfg.SourcePaths = local.SourcePaths
	}
	cfg.AppDir, cfg.TMDBKey = app, "test-secret"
	cfg.SourcePaths = append(cfg.SourcePaths, source)
	c, err := NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c.api, c.images = mock.api, mock.images
	c.tempDir = filepath.Join(t.TempDir(), "unavailable")
	input := filepath.Join(source, "Film.2021.1080p.mkv")
	p, err := c.Prepare(context.Background(), input, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e := p.Cleanup(); e != nil {
			t.Error(e)
		}
	}()
	dir, err := parser.Absolute(p.Directory())
	if err != nil || filepath.Dir(dir) != app || !strings.HasPrefix(filepath.Base(dir), "MediaFlow-") {
		t.Fatal(dir, err)
	}
	if len(p.Files()) != 3 {
		t.Fatal(p.Files())
	}
	if err = p.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if _, err = parser.ReadPath(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("staging left behind", err)
	}
	if _, err = c.Prepare(context.Background(), input, &Binding{ID: 8, MediaType: "movie"}); err == nil {
		t.Fatal("expected corrupt artwork")
	}
	for _, root := range []string{app, source} {
		path, err := parser.ReadPath(root)
		if err != nil {
			t.Fatal(err)
		}
		files, err := os.ReadDir(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if root == source || strings.HasPrefix(f.Name(), "MediaFlow-") {
				t.Fatal("unexpected file after cleanup", root, f.Name())
			}
		}
	}
	t.Log("verified temporary file creation and cleanup in", app)
}

func TestStageFallbackAndBoundaries(t *testing.T) {
	c, _, source := mockClient(t)
	app := t.TempDir()
	c.appDir = app
	input := filepath.Join(source, "Show.S01E01.mkv")
	var calls []string
	dir, err := c.createStage(input, func(root, prefix string) (string, error) {
		clean, e := parser.Absolute(root)
		if e != nil {
			return "", e
		}
		calls = append(calls, clean)
		if clean == app {
			return "", &os.PathError{Op: "mkdir", Path: root, Err: os.ErrPermission}
		}
		return os.MkdirTemp(root, prefix)
	})
	if err != nil {
		t.Fatal(err)
	}
	p := &Prepared{directory: dir}
	if err = p.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0] != app || calls[1] != c.tempDir {
		t.Fatal(calls)
	}
	denied := func(root, prefix string) (string, error) { return "", os.ErrPermission }
	if _, err = c.createStage(input, denied); !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), app) || !strings.Contains(err.Error(), c.tempDir) {
		t.Fatal(err)
	}
	c.destination = t.TempDir()
	c.tempDir = source
	for _, unsafe := range []string{source, filepath.Join(source, "nested"), c.destination, `\\nas\share`, "relative"} {
		c.appDir = unsafe
		if _, err := c.createStage(input, func(string, string) (string, error) {
			t.Fatal("attempted unsafe creation", unsafe)
			return "", os.ErrPermission
		}); err == nil {
			t.Fatal("accepted unsafe roots", unsafe)
		}
	}
}
