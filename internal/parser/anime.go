package parser

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	animePunctuation = strings.NewReplacer("【", "[", "】", "]", "［", "[", "］", "]", "（", "(", "）", ")", "／", " / ", "｜", " / ", "–", "-", "—", "-", "～", "~", "　", " ")
	episodeBracket   = regexp.MustCompile(`(?i)^\[\s*(?:ep?\s*)?\d{1,4}(?:v\d+)?\s*\]`)
	episodeNumber    = regexp.MustCompile(`(?i)^(?:ep?\s*)?\d{1,3}(?:v\d+)?$`)
	releaseTag       = regexp.MustCompile(`(?i)^(?:\d{3,4}x\d{3,4}|[a-f0-9]{8}|简体|繁体|简繁|繁简|簡繁|繁簡|简中|繁中|双语|雙語|字幕|内嵌|內嵌|CH[ST]|GB|BIG5|SUBS?|MULTI|AAC|FLAC|OPUS|BDRIP|WEB[- ]?RIP|END|完结|完結)(?:\b|$|[\p{Han}])`)
	animeBrackets    = regexp.MustCompile(`\[[^\[\]]+\]`)
	dimensions       = regexp.MustCompile(`(?i)\b(?:3840x2160|1920x1080|1280x720)\b`)
	cnCount          = regexp.MustCompile(`第[零〇一二两兩三四五六七八九十百]+[季期集话話]`)
	seasonMarker     = regexp.MustCompile(`(?i)(?:\b(?:season|s)[ .-]*(\d{1,3})\b|第(\d{1,3})[季期]|\b(\d{1,3})(?:st|nd|rd|th) +season\b)`)
	specialMarker    = regexp.MustCompile(`(?i)(?:\b(ova|oad|specials?|sp|ex)\b|\b(ova|oad|specials?|sp|ex)(\d{1,4})\b|(特典|番外篇?|特别篇|特別篇))`)
	specialNumber    = regexp.MustCompile(`(?i)^[\s.\[\]#-]*(?:ep?|第)?\s*(\d{1,3})(?:v\d+)?(?:$|[^0-9a-z])`)
	animeEpisode     = regexp.MustCompile(`(?i)(?:\[\s*(?:ep?[. ]*)?|\s+-\s*|\bep(?:isode)?[. -]*|\be[. ]*|#)(\d{1,4})(?:v[1-9]\d*)?(?:$|[\s\].(]|end\b)`)
	bareEpisode      = regexp.MustCompile(`(?i)\s+(\d{2,3})(?:v[1-9]\d*)?\s*(?:\[\s*(?:\d{3,4}p|[a-z0-9]{8}|END|CH[ST]|BD|WEB)|$)`)
	nonEpisode       = regexp.MustCompile(`(?i)(?:\b(?:NCOP|NCED|PV|CM|TRAILER|CREDITLESS|MENU|OP|ED)\d*\b|先行片|预告片|映像特典|总集篇|總集篇|合集|全\s*\d+\s*[集话話])`)
	ambiguousEpisode = regexp.MustCompile(`(?i)(?:(?:\[|第|\be(?:p)?|\s+-\s*|\bs\d{1,3}e|\b(?:ova|oad|sp|specials?)|#)\s*\d{1,4}|\s\d{1,3})(?:\.\d{1,2}(?:[^a-z0-9]|$)|\s*[-+~&至]\s*(?:s\d+e|ep?|第)?\d{1,4}(?:[^0-9p]|$))`)
	dualEpisode      = regexp.MustCompile(`(?i)(?:(?:第|\[)\d{1,3}(?:集|话|話|\])\s*(?:[-+~&至]|\[)\s*(?:第|\[)?\d{1,3}(?:[集话話\]]|$)|\d{1,3}v\d+\s*[-+~&]\s*\d{1,3})`)
	titleSep         = regexp.MustCompile(`(?:\]\s*\[|\s*/\s*|\s+\|\s+|\s+\[|\s+\()`)
	translatedTitle  = regexp.MustCompile(`^([^.]*[\p{Han}\p{Hiragana}\p{Katakana}][^.]*)\.([A-Za-z][a-zA-Z0-9'-]*(?:\.[A-Za-z0-9'-]+){2,})$`)
	seasonSuffix     = regexp.MustCompile(`(?:\s+|^)(第(\d{1,3})[季期])$`)
	seasonFolder     = regexp.MustCompile(`(?i)^season\s+(\d{1,3})$`)
	tmdbFolder       = regexp.MustCompile(`(?i)^(.+?)\s*\[tmdbid=([1-9]\d{0,8})\]$`)
	chapterFolder    = regexp.MustCompile(`第[零〇一二三四五六七八九十百0-9]+章`)
)

// Only trust an ani-rss directory hint when both the series name and the
// explicit season agree with the filename. Empty placeholders are common.
func animeDirectory(path string, out *Filename) {
	if out.MediaType != "tv" || out.Season == 0 {
		return
	}
	dir := filepath.Dir(filepath.FromSlash(strings.ReplaceAll(path, "\\", "/")))
	parent := filepath.Base(dir)
	if strings.Contains(strings.ToLower(parent), "[movie]") && chapterFolder.MatchString(parent) && strings.Contains(parent, "["+out.Title+" ") {
		// Chapter releases can span years. The disc date is not a series premiere.
		out.Year = 0
	}
	season := seasonFolder.FindStringSubmatch(parent)
	if season == nil || strings.TrimLeft(season[1], "0") != strconv.Itoa(out.Season) {
		return
	}
	m := tmdbFolder.FindStringSubmatch(filepath.Base(filepath.Dir(dir)))
	if m == nil {
		return
	}
	name := cnCount.ReplaceAllStringFunc(m[1], normalizeCount)
	if !strings.EqualFold(SimplifiedTitle(stripSeason(name, out.Season)), SimplifiedTitle(out.Title)) {
		return
	}
	if id, err := strconv.Atoi(m[2]); err == nil {
		out.TMDBHint = id
	}
}

func stripSeason(title string, season int) string {
	if m := seasonSuffix.FindStringSubmatch(title); m != nil && m[2] == strconv.Itoa(season) {
		if base := strings.TrimSpace(strings.TrimSuffix(title, m[1])); base != "" {
			return base
		}
	}
	return title
}

func normalizeCount(s string) string {
	runes := []rune(s)
	n, ok := chineseNumber(string(runes[1 : len(runes)-1]))
	if !ok {
		return s
	}
	return fmt.Sprintf("第%d%c", n, runes[len(runes)-1])
}

// A release tag can precede the episode marker. Keep its technical fields
// for the normal parser but move it out of the title.
func isReleaseTag(s string) bool {
	return startsWithTag(s) && !yearTag.MatchString(s) && !seasonTag.MatchString(s) || releaseTag.MatchString(s)
}

func chineseNumber(s string) (int, bool) {
	total, unit, digit := 0, 1000, 0
	for _, r := range s {
		if r == '十' || r == '百' {
			u := 10
			if r == '百' {
				u = 100
			}
			if u >= unit {
				return 0, false
			}
			if digit == 0 {
				digit = 1
			}
			total += digit * u
			unit, digit = u, 0
			continue
		}
		if r == '〇' {
			r = '零'
		}
		if r == '两' || r == '兩' {
			r = '二'
		}
		n := slices.Index([]rune("零一二三四五六七八九"), r)
		if n < 0 {
			return 0, false
		}
		digit = digit*10 + n
		if digit > 999 {
			return 0, false
		}
	}
	return total + digit, total+digit <= 999
}

// A four-digit release year or unlabelled resolution is not an episode.
// Explicit E/EP/# markers can still name episodes 1080 and 2026.
func episodeMarkers(stem string) [][]int {
	var matches [][]int
	for _, m := range animeEpisode.FindAllStringSubmatchIndex(stem, -1) {
		n := stem[m[2]:m[3]]
		prefix := strings.ToLower(stem[m[0]:m[2]])
		if len(n) == 4 && !strings.ContainsAny(prefix, "e#") && (yearTag.MatchString(n) || n == "1080" || n == "2160" || n == "4320" || n == "1920" || n == "3840") {
			continue
		}
		matches = append(matches, m)
	}
	return matches
}

// Compare independent episode markers before returning the first one.
// S01E02 and 第2话 may agree, but S01E02 [03] requires review.
func conflictingEpisodes(stem string, markers [][]int) bool {
	number := ""
	compare := func(raw string) bool {
		n := strings.TrimLeft(raw, "0")
		if n == "" || number != "" && number != n {
			return true
		}
		number = n
		return false
	}
	season := ""
	conflictingSeason := func(raw string) bool {
		if raw == "" {
			return false
		}
		normalized := "S" + strings.TrimLeft(raw, "0")
		if season != "" && normalized != season {
			return true
		}
		season = normalized
		return false
	}
	for _, m := range seasonMarker.FindAllStringSubmatch(stem, -1) {
		if conflictingSeason(m[1] + m[2] + m[3]) {
			return true
		}
	}
	for _, m := range seasonTag.FindAllStringSubmatch(stem, -1) {
		if conflictingSeason(m[1]+m[3]) || compare(m[2]+m[4]) {
			return true
		}
	}
	for _, m := range chineseTag.FindAllStringSubmatch(stem, -1) {
		if conflictingSeason(m[1]) || compare(m[2]) {
			return true
		}
	}
	for _, m := range extraTag.FindAllStringSubmatch(stem, -1) {
		if compare(m[1]) {
			return true
		}
	}
	for _, m := range markers {
		if compare(stem[m[2]:m[3]]) {
			return true
		}
	}
	return false
}

func animeStem(stem string, out *Filename) (string, error) {
	stem = strings.Map(func(r rune) rune {
		if r >= '０' && r <= '９' {
			return '0' + r - '０'
		}
		return r
	}, stem)
	stem = cnCount.ReplaceAllStringFunc(stem, normalizeCount)
	if special := SpecialCase(stem); special != "" {
		out.Special = special
		return "", fmt.Errorf("%w: %s，请核对实际条目和季集", ErrAmbiguous, special)
	}
	if cnCount.MatchString(stem) || nonEpisode.MatchString(stem) || ambiguousEpisode.MatchString(stem) || dualEpisode.MatchString(stem) {
		return "", fmt.Errorf("%w: 合集、分数集或附加内容需要人工确认", ErrAmbiguous)
	}
	stem = dimensions.ReplaceAllStringFunc(stem, func(s string) string { return s[5:] + "p" })
	var tags []string
	stem = animeBrackets.ReplaceAllStringFunc(stem, func(s string) string {
		v := strings.TrimSpace(s[1 : len(s)-1])
		if isReleaseTag(v) {
			tags = append(tags, s)
			return " "
		}
		return s
	})
	suffix := " " + strings.Join(tags, " ")
	matches := episodeMarkers(stem)
	if conflictingEpisodes(stem, matches) {
		return "", fmt.Errorf("%w: 文件名包含冲突集号", ErrAmbiguous)
	}
	if seasonTag.MatchString(stem) {
		if len(seasonTag.FindAllStringIndex(stem, 2)) > 1 {
			return "", ErrAmbiguous
		}
		return stem + suffix, nil
	}
	season, cut := 1, len(stem)
	if m := seasonMarker.FindStringSubmatchIndex(stem); m != nil {
		cut = m[0]
		for i := 2; i < len(m); i += 2 {
			if m[i] >= 0 {
				n, err := strconv.Atoi(stem[m[i]:m[i+1]])
				if err != nil {
					return "", err
				}
				season = n
				break
			}
		}
	}
	if m := specialMarker.FindStringSubmatchIndex(stem); m != nil {
		if len(specialMarker.FindAllStringIndex(stem, 2)) > 1 {
			return "", ErrAmbiguous
		}
		kind := strings.ToUpper(stem[m[0]:m[1]])
		num := ""
		if m[6] >= 0 {
			kind = strings.ToUpper(stem[m[4]:m[5]])
			num = stem[m[6]:m[7]]
		} else if next := specialNumber.FindStringSubmatch(stem[m[1]:]); next != nil {
			num = next[1]
		}
		if num == "" {
			return "", fmt.Errorf("%w: 特典缺少明确集号", ErrAmbiguous)
		}
		out.Special = kind
		if cut < m[0] {
			out.Special = fmt.Sprintf("S%d %s", season, kind)
		}
		return stem[:min(cut, m[0])] + " S00E" + num + " " + stem[m[1]:] + suffix, nil
	}
	if m := chineseTag.FindStringSubmatchIndex(stem); m != nil {
		if m[2] >= 0 || cut == len(stem) {
			return stem + suffix, nil
		}
		return stem[:cut] + fmt.Sprintf(" S%02dE%s ", season, stem[m[4]:m[5]]) + stem[m[1]:] + suffix, nil
	}
	if len(matches) == 0 && (out.Group != "" || cut < len(stem) || len(tags) > 0) {
		matches = bareEpisode.FindAllStringSubmatchIndex(stem, 2)
	}
	if len(matches) > 1 {
		return "", ErrAmbiguous
	}
	if len(matches) == 1 {
		m := matches[0]
		if !hasTitle(stem[:min(m[0], cut)]) || moreEpisodes.MatchString(stem[m[3]:]) {
			return "", ErrAmbiguous
		}
		return stem[:min(m[0], cut)] + fmt.Sprintf(" S%02dE%s ", season, stem[m[2]:m[3]]) + stem[m[3]:] + suffix, nil
	}
	if cut < len(stem) {
		return "", ErrAmbiguous
	}
	return stem + suffix, nil
}

func animeTitles(s string) (string, string) {
	if m := translatedTitle.FindStringSubmatch(s); m != nil {
		return strings.TrimSpace(m[1]), strings.ReplaceAll(m[2], ".", " ")
	}
	var names []string
	for _, part := range titleSep.Split(s, -1) {
		name := strings.Trim(part, " ._-[]()")
		if !hasTitle(name) || isReleaseTag(name) || episodeNumber.MatchString(name) {
			continue
		}
		name = strings.Join(strings.Fields(strings.ReplaceAll(name, ".", " ")), " ")
		if len(names) == 0 || !strings.EqualFold(name, names[0]) {
			names = append(names, name)
		}
		if len(names) == 2 {
			break
		}
	}
	if len(names) == 2 {
		return names[0], names[1]
	}
	if len(names) == 1 {
		return names[0], ""
	}
	return s, ""
}
