package config

import (
	"path/filepath"
	"testing"
)

func TestConfirmedDisc(t *testing.T) {
	for _, tc := range []struct {
		file, category string
		ok             bool
	}{
		{"Show.S01E01.BDRip.mkv", "", true},
		{"Show.S01E01.Blu-Ray.1080p.mkv", "anime", true},
		{"Show.S01E01.BDRemux.mkv", "bdrip", true},
		{"Show.S01E01.BD.WEB-DL.mkv", "", false},
		{"[WEB] Show [BD].mkv", "", false},
		{"BDrip/Show.S01E01.mkv", "", false},
		{"WEBrip/Show.BDRip.S01E01.mkv", "", false},
		{"Show.S01E01.mkv", "bdrip", false},
		{"Show.BDRip.mkv", "WEBrip", false},
		{"Show.DVDRip.BD.mkv", "", false},
	} {
		if got := ConfirmedDisc(filepath.FromSlash(tc.file), tc.category); got != tc.ok {
			t.Errorf("%s / %s: %v", tc.file, tc.category, got)
		}
	}
}
