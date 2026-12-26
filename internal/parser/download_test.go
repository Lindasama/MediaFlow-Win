package parser

import (
	"path/filepath"
	"testing"
)

func TestRemoteDownloadMapping(t *testing.T) {
	root := t.TempDir()
	for source, remote := range map[string]string{
		`D:\Downloads\Anime\Show.mkv`: `d:\Downloads`,
		`\\host\share\Anime\Show.mkv`: `\\host\share`,
		"/downloads/Anime/Show.mkv":   "/downloads/",
	} {
		got, err := MapDownload(source, remote, root)
		if err != nil || got != filepath.Join(root, "Anime", "Show.mkv") {
			t.Fatal(source, got, err)
		}
	}
	for _, source := range []string{"/downloads-other/show.mkv", "/Downloads/show.mkv", "/downloads/a/../../bad", "/downloads/C:/file", "/downloads//server/share", "/downloads/NUL", "/downloads/./file"} {
		if _, err := MapDownload(source, "/downloads", root); err == nil {
			t.Fatal("unsafe path accepted", source)
		}
	}
}
