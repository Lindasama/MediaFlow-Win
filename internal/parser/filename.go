package parser

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Filename struct {
	Alternate, Special                     string
	Title, MediaType                       string
	Year, Season, Episode                  int
	TMDBHint                               int
	Resolution, DynamicRange, Codec, Group string
}

var ErrAmbiguous = errors.New("cannot identify a single title or episode")

var (
	extension    = regexp.MustCompile(`(?i)\.(mkv|mp4|ts|avi|mov|iso)$`)
	yearTag      = regexp.MustCompile(`(?:18[89]|19[0-9]|20[0-9])[0-9]`)
	seasonTag    = regexp.MustCompile(`(?i)\b(?:s(?:eason)?[ ._-]*([0-9]{1,3})[ ._-]*e(?:p(?:isode)?)?[ ._-]*([0-9]{1,4})|([0-9]{1,2})x([0-9]{1,3}))(?:$|[^0-9])`)
	chineseTag   = regexp.MustCompile(`(?:第([0-9]{1,3})季[ ._-]*)?第([0-9]{1,4})[集话話]`)
	extraTag     = regexp.MustCompile(`(?i)(?:\b(?:ova|oad|specials?|sp)|特典)[ ._-]*(?:e)?([0-9]{1,4})(?:$|[^0-9])`)
	incomplete   = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:s(?:eason)?[ ._-]*\d+|e(?:p)?\d+|ova|specials?|特典|第\d+季)(?:$|[^a-z0-9])`)
	moreEpisodes = regexp.MustCompile(`(?i)^(?:[ ._+-]*e\d+|[ ]*[-+~][ ]*(?:s\d+e)?\d{1,3}(?:$|[^0-9p])|[ ._-]*s\d+e\d+|[ ._-]*第\d+集)`)
	resTag       = regexp.MustCompile(`(?i)\b(?:4320p|2160p|1080[pi]|720p|480p|4k|8k|uhd)\b`)
	hdrTag       = regexp.MustCompile(`(?i)\b(?:hdr(?:10)?|dv|dovi|dolby[ .-]*vision)\b`)
	codecTag     = regexp.MustCompile(`(?i)\b(?:[hx][ .-]?26[45]|hevc|avc|av1|vp9|xvid)\b`)
	sourceTag    = regexp.MustCompile(`(?i)\b(?:web[ .-]?(?:dl|rip)|blu[ .-]?ray|b[dr]rip|remux|hdtv|dvd(?:rip)?|dts|ddp?|aac|atmos|truehd|10bit|12bit|imax)\b`)
	prefixGroup  = regexp.MustCompile(`^\[([^\[\]]+)\][ ._-]*`)
	suffixGroup  = regexp.MustCompile(`-([[:alnum:]\p{Han}][[:alnum:]\p{Han}_]{0,39})$`)
)

// ParseFilename applies user substitutions in a stable order to a basename only.
// Match offsets always refer to the normalized stem, never to a filesystem path.
func ParseFilename(path string, replacements map[string]string) (Filename, error) {
	return parseFilename(path, replacements, false)
}

func ParseAnimeFilename(path string, replacements map[string]string) (Filename, error) {
	return parseFilename(path, replacements, true)
}

func parseFilename(path string, replacements map[string]string, anime bool) (Filename, error) {
	var out Filename
	stem := extension.ReplaceAllString(filepath.Base(strings.ReplaceAll(path, "\\", "/")), "")
	if !utf8.ValidString(stem) || len(stem) > 4096 {
		return out, ErrAmbiguous
	}
	patterns := make([]string, 0, len(replacements))
	for p := range replacements {
		patterns = append(patterns, p)
	}
	sort.Strings(patterns)
	for _, p := range patterns {
		re, err := regexp.Compile(p)
		if err != nil {
			return out, fmt.Errorf("regex_replacements: %w", err)
		}
		if len(replacements[p]) > 4096 {
			return out, errors.New("replacement too long")
		}
		stem = re.ReplaceAllString(stem, replacements[p])
		if len(stem) > 4096 {
			return out, ErrAmbiguous
		}
	}
	stem = strings.TrimSpace(stem)
	if anime {
		stem = animePunctuation.Replace(stem)
	}
	if m := prefixGroup.FindStringSubmatch(stem); m != nil {
		rest := stem[len(m[0]):]
		if rest != "" && !startsWithTag(rest) && !(anime && (episodeBracket.MatchString(rest) || episodeNumber.MatchString(m[1]) || startsWithTag(m[1]))) {
			out.Group = m[1]
			stem = rest
		}
	}
	stem = strings.ReplaceAll(stem, "_", " ")
	if anime {
		var err error
		stem, err = animeStem(stem, &out)
		if err != nil {
			return out, err
		}
	}
	cut := len(stem)
	tag := func(re *regexp.Regexp) string {
		pos := re.FindStringIndex(stem)
		if pos == nil {
			return ""
		}
		cut = min(cut, pos[0])
		return strings.ToUpper(stem[pos[0]:pos[1]])
	}
	out.Resolution = tag(resTag)
	switch out.Resolution {
	case "4K", "UHD":
		out.Resolution = "2160p"
	case "8K":
		out.Resolution = "4320p"
	default:
		out.Resolution = strings.ToLower(out.Resolution)
	}
	out.Codec = strings.NewReplacer(".", "", " ", "", "-", "").Replace(tag(codecTag))
	tag(sourceTag)
	tag(hdrTag)
	var hdr, dv bool
	for _, v := range hdrTag.FindAllString(stem, -1) {
		if strings.HasPrefix(strings.ToLower(v), "hdr") {
			hdr = true
		} else {
			dv = true
		}
	}
	switch {
	case hdr && dv:
		out.DynamicRange = "DV+HDR"
	case dv:
		out.DynamicRange = "DV"
	case hdr:
		out.DynamicRange = "HDR"
	}
	out.MediaType = "movie"
	for _, re := range []*regexp.Regexp{seasonTag, chineseTag, extraTag} {
		m := re.FindStringSubmatchIndex(stem)
		if m == nil {
			continue
		}
		cut = min(cut, m[0])
		out.MediaType = "tv"
		// Captures are all bounded digit strings, with season zero reserved for extras.
		var season, episode string
		end := m[3]
		switch {
		case re == extraTag:
			season, episode = "0", stem[m[2]:m[3]]
		case re == chineseTag && m[2] < 0:
			season, episode, end = "1", stem[m[4]:m[5]], m[5]
		case m[2] < 0:
			season, episode, end = stem[m[6]:m[7]], stem[m[8]:m[9]], m[9]
		default:
			season, episode, end = stem[m[2]:m[3]], stem[m[4]:m[5]], m[5]
		}
		var err error
		if out.Season, err = strconv.Atoi(season); err != nil {
			return out, err
		}
		if out.Episode, err = strconv.Atoi(episode); err != nil {
			return out, err
		}
		if out.Episode == 0 || moreEpisodes.MatchString(stem[end:]) {
			return out, ErrAmbiguous
		}
		break
	}
	if out.MediaType == "movie" && incomplete.MatchString(stem) {
		return out, ErrAmbiguous
	}
	// A leading number can be the title itself, e.g. "1917.2019.1080p".
	years := yearTag.FindAllStringIndex(stem[:cut], -1)
	for i := len(years) - 1; i >= 0; i-- {
		m := years[i]
		if !hasTitle(stem[:m[0]]) || (m[0] > 0 && digit(stem[m[0]-1])) || (m[1] < len(stem) && digit(stem[m[1]])) {
			continue
		}
		year, err := strconv.Atoi(stem[m[0]:m[1]])
		if err != nil {
			return out, err
		}
		out.Year = year
		cut = m[0]
		break
	}
	if m := suffixGroup.FindStringSubmatchIndex(stem); m != nil && m[0] > cut {
		g := stem[m[2]:m[3]]
		if !startsWithTag(g) && !strings.EqualFold(g, "DL") {
			out.Group = g
		}
	}
	title := strings.Trim(stem[:cut], " ._-–—[]()【】（）")
	if anime {
		title, out.Alternate = animeTitles(title)
	}
	out.Title = strings.Join(strings.Fields(strings.ReplaceAll(title, ".", " ")), " ")
	if anime && out.MediaType == "tv" {
		out.Title = stripSeason(out.Title, out.Season)
		animeDirectory(path, &out)
	}
	if !hasTitle(out.Title) {
		return out, ErrAmbiguous
	}
	return out, nil
}

func digit(b byte) bool { return b >= '0' && b <= '9' }

func hasTitle(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0
}

func startsWithTag(s string) bool {
	for _, re := range []*regexp.Regexp{resTag, hdrTag, codecTag, sourceTag, seasonTag, yearTag} {
		if m := re.FindStringIndex(s); m != nil && m[0] == 0 {
			return true
		}
	}
	return false
}
