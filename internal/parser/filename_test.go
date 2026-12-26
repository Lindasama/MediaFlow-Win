package parser

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestParseFilename(t *testing.T) {
	tests := map[string]Filename{
		"剧名S01E02.mkv": {Title: "剧名", MediaType: "tv", Season: 1, Episode: 2},
		"剧名特典01.mkv":   {Title: "剧名", MediaType: "tv", Season: 0, Episode: 1},
		`D:\Downloads\The.Film.2022.2160p.WEB-DL.DV.HDR10+.H.265-GROUP.mkv`: {Title: "The Film", Year: 2022, MediaType: "movie", Resolution: "2160p", DynamicRange: "DV+HDR", Codec: "H265", Group: "GROUP"},
		`[字幕组] 剧名.S02E03.1080p.WEB-DL.x264.mp4`:                             {Title: "剧名", MediaType: "tv", Season: 2, Episode: 3, Group: "字幕组", Resolution: "1080p", Codec: "X264"},
		"Show.2021.S00E04.4K.DoVi.HEVC-Team.mkv":                            {Title: "Show", MediaType: "tv", Season: 0, Episode: 4, Year: 2021, Group: "Team", Resolution: "2160p", DynamicRange: "DV", Codec: "HEVC"},
		"剧名 第2季 第13集 720p.ts":                                               {Title: "剧名", MediaType: "tv", Season: 2, Episode: 13, Resolution: "720p"},
		"剧名.OVA02.1080p.HDR.iso":                                            {Title: "剧名", MediaType: "tv", Episode: 2, Resolution: "1080p", DynamicRange: "HDR"},
		"1917.2019.1080p.mkv":                                               {Title: "1917", MediaType: "movie", Year: 2019, Resolution: "1080p"},
		"Film.2049.2017.1080p.mkv":                                          {Title: "Film 2049", MediaType: "movie", Year: 2017, Resolution: "1080p"},
		"名称_2x03_标题.avi":                                                    {Title: "名称", MediaType: "tv", Season: 2, Episode: 3},
		"旧名.2024.BluRay.mov":                                                {Title: "新名", MediaType: "movie", Year: 2024},
	}
	for name, want := range tests {
		got, err := ParseFilename(name, map[string]string{"旧名": "新名"})
		if err != nil || got != want {
			t.Errorf("%s: got %+v, %v want %+v", name, got, err, want)
		}
	}
	for _, bad := range []string{"Movie.S01E02E03.mkv", "Movie.S02E02-04.mkv", "Movie.S01.mkv", "S01E03.mp4", "Movie.S01E00.mkv", "1080p.mp4", ""} {
		if _, err := ParseFilename(bad, nil); !errors.Is(err, ErrAmbiguous) {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, err := ParseFilename("film.mkv", map[string]string{"[": "x"}); err == nil {
		t.Fatal("invalid expression accepted")
	}
}

func TestSafeLongName(t *testing.T) {
	suffix := " - S00E12.nfo"
	s, err := NameWithSuffix("测试:<a>?"+strings.Repeat("📺", 200), suffix)
	if err != nil || len(utf16.Encode([]rune(s))) > 255 || !strings.HasSuffix(s, suffix) || strings.ContainsAny(s, ":<>?") {
		t.Fatal(s, err)
	}
	if _, err = NameWithSuffix("film", "/escape"); err == nil {
		t.Fatal("unsafe suffix accepted")
	}
}
