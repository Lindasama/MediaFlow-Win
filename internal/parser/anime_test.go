package parser

import (
	"errors"
	"testing"
)

func TestSimplifiedTitle(t *testing.T) {
	for in, want := range map[string]string{
		"學生會也有洞！":          "学生会也有洞！",
		"學生会也有洞！":          "学生会也有洞！",
		"進擊的巨人 第2季":        "进击的巨人 第2季",
		"進撃の巨人":            "進撃の巨人",
		"學生カイ":             "學生カイ",
		"Highspeed Etoile": "Highspeed Etoile",
	} {
		if got := SimplifiedTitle(in); got != want || SimplifiedTitle(got) != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
	file := `学生会也有洞！ [tmdbid=283938]\Season 1\[ANi] 學生會也有洞！ - 11 [1080P][Baha][WEB-DL][AAC AVC][CHT].mp4`
	f, err := ParseAnimeFilename(file, nil)
	if err != nil || f.Title != "學生會也有洞！" || f.TMDBHint != 283938 || f.Season != 1 || f.Episode != 11 {
		t.Fatal(f, err)
	}
}

func TestEpisodeConflictsAndLongSeries(t *testing.T) {
	for _, name := range []string{"星旅 OVA01 [02].mkv", "星旅 第二季 S01E02.mkv", "星旅 第2季 第3话 第1季 第3话.mkv"} {
		if _, err := ParseAnimeFilename(name, nil); !errors.Is(err, ErrAmbiguous) {
			t.Errorf("%s should be ambiguous, got %v", name, err)
		}
	}
	for name, number := range map[string]int{"星旅 2026 - 01 [1080p].mkv": 1, "[星旅][1102][1080p].mkv": 1102} {
		if f, err := ParseAnimeFilename(name, nil); err != nil || f.Title != "星旅" || f.Episode != number {
			t.Errorf("%s: %+v %v", name, f, err)
		}
	}
	for _, name := range []string{"星旅 第2季 第03话 第04话.mkv", "星旅 S01E02 [03].mkv", "星旅 第一季 第1话 第2话.mkv", "星旅 第02集 EP03.mkv", "星旅 - 1101-1102.mkv", "星旅 E1101.5.mp4"} {
		if f, err := ParseAnimeFilename(name, nil); !errors.Is(err, ErrAmbiguous) {
			t.Errorf("expected review for %s: %+v %v", name, f, err)
		}
	}
	for name, number := range map[string]int{"名侦探柯南 - 1101 [1080p].mp4": 1101, "柯南 [1101][1920x1080].mkv": 1101, "柯南 E1080.mkv": 1080, "柯南 EP2026.mp4": 2026, "柯南 - 1023v2 [1080p].mkv": 1023, "星旅 S01E02 [02].mkv": 2, "星旅 [2026] [02] [1080p].mkv": 2} {
		f, err := ParseAnimeFilename(name, nil)
		if err != nil || f.MediaType != "tv" || f.Episode != number {
			t.Errorf("%s: %+v %v", name, f, err)
		}
	}
	for _, name := range []string{"星旅 - 2026 [1080p].mkv", "星旅 [2026][1080p].mp4", "星旅 [2160].mp4", "星旅 1080p.mkv"} {
		if f, err := ParseAnimeFilename(name, nil); err != nil || f.MediaType != "movie" {
			t.Errorf("%s: %+v %v", name, f, err)
		}
	}
}

func TestAnimeDirectoryHints(t *testing.T) {
	file := `[ANi] 星旅 第二季 - S02E12 [1080p].mp4`
	for dir, id := range map[string]int{
		`星旅 第二季 [tmdbid=200777]\Season 2`: 200777,
		`星旅 第二季 [tmdbid=]\Season 2`:       0,
		`星旅 第二季 [tmdbid=19]\Season 3`:     0,
		`其他 [tmdbid=19]\Season 2`:         0,
	} {
		f, err := ParseAnimeFilename(dir+`\`+file, nil)
		if err != nil || f.Title != "星旅" || f.TMDBHint != id || f.Season != 2 || f.Episode != 12 {
			t.Fatal(f, err)
		}
	}
	f, err := ParseAnimeFilename(`[字幕组][永远的大和号 REBEL3199 第七章 虹色的轮回][2026][Movie]\永远的大和号 REBEL3199.Star.Blazers.Space.Battleship.Yamato.3199.2026.E23.1080p.BDRip.x265.FLAC-CoolFansSub.mkv`, nil)
	if err != nil || f.Title != "永远的大和号 REBEL3199" || f.Alternate != "Star Blazers Space Battleship Yamato 3199" || f.Year != 0 || f.Episode != 23 || f.MediaType != "tv" {
		t.Fatal(f, err)
	}
}

func TestAnimeReleaseNames(t *testing.T) {
	for _, tc := range []struct {
		name, title, alternate, group, res string
		season, ep                         int
	}{
		{"[ANi] 星旅 [Journey] [01v2] [1080p][CHS].mkv", "星旅", "Journey", "ANi", "1080p", 1, 1},
		{"【字幕组】【星旅】【Journey】【第二季】【第十二話】【1920x1080】【HEVC】.mkv", "星旅", "Journey", "字幕组", "1080p", 2, 12},
		{"[Group] 星旅 ／ Journey S02 - 03 END [720p].mp4", "星旅", "Journey", "Group", "720p", 2, 3},
		{"Highspeed Etoile S01E01-[1080p][BDRIP][AV1.OPUS].mkv", "Highspeed Etoile", "", "", "1080p", 1, 1},
		{"[组] [星旅][1080p][SP02][CHT].mkv", "星旅", "", "组", "1080p", 0, 2},
		{"星旅.OVA.03.BluRay.mkv", "星旅", "", "", "", 0, 3},
		{"星旅 番外篇 第七话.mp4", "星旅", "", "", "", 0, 7},
		{"星旅 [OAD 01].mkv", "星旅", "", "", "", 0, 1},
		{"Show.2020.S01E02.1080p.mkv", "Show", "", "", "1080p", 1, 2},
		{"[Group] Title - １２v2 (END) [1080p].mkv", "Title", "", "Group", "1080p", 1, 12},
		{"[组] Show 2nd Season [05].mkv", "Show", "", "组", "", 2, 5},
		{"[组] Show [S02][03].mkv", "Show", "", "组", "", 2, 3},
		{"[组] Show [BDRip] [06] [1280x720].mkv", "Show", "", "组", "720p", 1, 6},
	} {
		f, err := ParseAnimeFilename(tc.name, nil)
		if err != nil || f.Title != tc.title || f.MediaType != "tv" || f.Alternate != tc.alternate || f.Season != tc.season || f.Episode != tc.ep || f.Group != tc.group || f.Resolution != tc.res {
			t.Errorf("%s: %+v %v", tc.name, f, err)
		}
	}
	for _, name := range []string{"Show - 12.5.mkv", "Show [01-12].mkv", "Show [01][02].mkv", "Show NCOP01.mp4", "Show - SP.mkv", "Show S01E02E03.mkv", "Show 第1-3话.mkv", "Show [01~12 合集].mkv", "Show PV02.mp4", "Show S01E00.mkv", "Show SP01-03.mkv", "Show 01-12.mp4", "Show 第1集至第3集.mkv", "Show [OVA01][OVA02].mkv", "Show [01v2-12].mkv"} {
		if f, err := ParseAnimeFilename(name, nil); !errors.Is(err, ErrAmbiguous) {
			t.Errorf("accepted %s %+v", name, f)
		}
	}
}
