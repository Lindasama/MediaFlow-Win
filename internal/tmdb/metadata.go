package tmdb

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

type Person struct {
	Name      string `json:"name"`
	Character string `json:"character"`
	Job       string `json:"job"`
	Profile   string `json:"profile_path"`
}

type Credits struct {
	Cast []Person `json:"cast"`
	Crew []Person `json:"crew"`
}

type Episode struct {
	EpisodeType string   `json:"episode_type"`
	Finale      string   `json:"finale_type"`
	ID          int      `json:"id"`
	Number      int      `json:"episode_number"`
	Season      int      `json:"season_number"`
	Name        string   `json:"name"`
	Overview    string   `json:"overview"`
	AirDate     string   `json:"air_date"`
	Guests      []Person `json:"guest_stars"`
	Crew        []Person `json:"crew"`
}

type Metadata struct {
	posterFrom, fanartFrom                   string
	Provider                                 string
	MediaType                                string
	ID, Year                                 int
	Title, OriginalTitle, Overview, Premiere string
	PosterURL, FanartURL                     string
	Genres                                   []string
	Animation                                bool
	Broadcast                                Broadcast
	Credits                                  Credits
	Episode                                  *Episode
}

type details struct {
	Status  string
	Seasons []struct {
		Number  int    `json:"season_number"`
		Count   int    `json:"episode_count"`
		AirDate string `json:"air_date"`
	}
	LastEpisode   *Episode `json:"last_episode_to_air"`
	NextEpisode   *Episode `json:"next_episode_to_air"`
	ID            int      `json:"id"`
	Title         string   `json:"title"`
	Name          string   `json:"name"`
	OriginalTitle string   `json:"original_title"`
	OriginalName  string   `json:"original_name"`
	Release       string   `json:"release_date"`
	FirstAir      string   `json:"first_air_date"`
	Overview      string   `json:"overview"`
	Poster        string   `json:"poster_path"`
	Backdrop      string   `json:"backdrop_path"`
	Credits       Credits  `json:"credits"`
	Genres        []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	} `json:"genres"`
}

func (d details) fields(kind string) (title, original, date string) {
	if kind == "tv" {
		return d.Name, d.OriginalName, d.FirstAir
	}
	return d.Title, d.OriginalTitle, d.Release
}

func normalized(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, parser.SimplifiedTitle(s))
}

// Title similarity is the Dice coefficient of character pairs. Exact matches
// work for one-character titles too. A conflicting known year cannot auto-match.
func similarity(a, b string) float64 {
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return 1
	}
	x, y := []rune(a), []rune(b)
	if len(x) < 2 || len(y) < 2 {
		return 0
	}
	pairs := make(map[[2]rune]int)
	for i := 1; i < len(x); i++ {
		pairs[[2]rune{x[i-1], x[i]}]++
	}
	hits := 0
	for i := 1; i < len(y); i++ {
		pair := [2]rune{y[i-1], y[i]}
		if pairs[pair] > 0 {
			pairs[pair]--
			hits++
		}
	}
	return 2 * float64(hits) / float64(len(x)+len(y)-2)
}

const minimumConfidence = 0.85

func (c *Client) match(ctx context.Context, f parser.Filename, assist bool) (int, error) {
	items, err := c.searchTMDB(ctx, f.MediaType, f.Title, f.Year)
	if err != nil {
		return 0, err
	}
	title := normalized(f.Title)
	var best, second float64
	var id int
	for _, item := range items {
		if item.ID <= 0 {
			continue
		}
		local, original, date := item.fields(f.MediaType)
		if f.Year != 0 && !strings.HasPrefix(date, strconv.Itoa(f.Year)+"-") {
			continue
		}
		score := max(similarity(title, normalized(local)), similarity(title, normalized(original)))
		if score > best {
			second, best, id = best, score, item.ID
		} else if item.ID != id {
			second = max(second, score)
		}
	}
	if best < minimumConfidence && assist && (f.MediaType == "tv" || f.Group != "" || f.Alternate != "") {
		// An explicit second title from the file gets a direct TMDB search
		// before consulting a third party for a different spelling.
		if f.Alternate != "" {
			alt := f
			alt.Title, alt.Alternate = f.Alternate, ""
			if other, err := c.match(ctx, alt, false); err == nil || !errors.Is(err, ErrManualReview) {
				return other, err
			}
		}
		matches, err := c.aliasMatches(ctx, f)
		if err != nil {
			return 0, err
		}
		if len(matches) == 1 {
			if matches[0].Warning != "" {
				return 0, fmt.Errorf("%w: %s", ErrManualReview, matches[0].Warning)
			}
			note(ctx, 0, "Bangumi 别名唯一命中 TMDB")
			return matches[0].ID, nil
		}
		if len(matches) > 1 {
			return 0, fmt.Errorf("%w: Bangumi 别名对应多个 TMDB 条目", ErrManualReview)
		}
	}
	if best < minimumConfidence || best-second < 0.05 {
		return 0, fmt.Errorf("%w: no unique match for %q (%.2f)", ErrManualReview, f.Title, best)
	}
	note(ctx, int(best*100+0.5), "TMDB 标题匹配且候选唯一")
	return id, nil
}

// Binding bypasses automatic title guessing after manual confirmation.
type Binding struct {
	links               database.ProviderIDs
	memory, global      bool
	Retry               bool
	Provider            string
	MediaType           string
	ID, Season, Episode int
}

func (c *Client) resolve(ctx context.Context, source string, manual *Binding) (parser.Filename, Metadata, error) {
	return c.resolveChecked(ctx, source, manual, nil)
}

func (c *Client) lookup(ctx context.Context, provider string, f parser.Filename, manual *Binding) (parser.Filename, Metadata, error) {
	if provider == "tmdb" && c.key == "" {
		return parser.Filename{}, Metadata{}, fmt.Errorf("%w: 请先配置 TMDB API Key", ErrManualReview)
	}
	var err error
	var meta Metadata
	var id int
	if manual != nil {
		if manual.ID <= 0 || (manual.MediaType != "movie" && manual.MediaType != "tv") ||
			(manual.MediaType == "tv" && (manual.Season < 0 || manual.Episode <= 0)) ||
			(manual.MediaType == "movie" && (manual.Season != 0 || manual.Episode != 0)) {
			return f, meta, errors.New("invalid metadata binding")
		}
		id, f.MediaType, f.Season, f.Episode = manual.ID, manual.MediaType, manual.Season, manual.Episode
	} else {
		if provider != "tmdb" {
			return c.resolveAnime(ctx, provider, f, 0)
		}
		id = f.TMDBHint
		if id > 0 {
			note(ctx, 0, "ani-rss 目录编号与季号一致")
		}
		if id == 0 {
			id, err = c.match(ctx, f, c.bangumiAliases)
			if err != nil {
				return f, meta, err
			}
		}
	}
	if provider != "tmdb" {
		return c.resolveAnime(ctx, provider, f, id)
	}
	var d details
	path := fmt.Sprintf("/%s/%d", f.MediaType, id)
	err = c.request(ctx, path, url.Values{"append_to_response": {"credits"}}, &d)
	if manual == nil && f.TMDBHint != 0 {
		title, original, _ := d.fields(f.MediaType)
		name := normalized(f.Title)
		if errors.Is(reviewMissing(err), ErrManualReview) || err == nil && (d.ID != id || max(similarity(name, normalized(title)), similarity(name, normalized(original))) < minimumConfidence) {
			f.TMDBHint = 0
			return c.lookup(ctx, provider, f, nil)
		}
	}
	if err != nil {
		return f, meta, reviewMissing(err)
	}
	if d.ID != id {
		return f, meta, errors.New("TMDB detail ID mismatch")
	}
	title, original, date := d.fields(f.MediaType)
	premiere, err := time.Parse(time.DateOnly, date)
	if strings.TrimSpace(title) == "" || err != nil || premiere.Year() <= 0 {
		return f, meta, fmt.Errorf("%w: missing title or release date", ErrManualReview)
	}
	if manual == nil && f.Year != 0 && f.Year != premiere.Year() {
		return f, meta, fmt.Errorf("%w: release year mismatch", ErrManualReview)
	}
	meta = Metadata{Provider: "tmdb", MediaType: f.MediaType, ID: id, Title: title, OriginalTitle: original, Year: premiere.Year(), Premiere: date, Overview: d.Overview, Credits: d.Credits}
	for _, g := range d.Genres {
		if g.ID == 16 {
			meta.Animation = true
		}
		if g.Name != "" {
			meta.Genres = append(meta.Genres, g.Name)
		}
	}
	if f.MediaType == "tv" {
		season, err := c.season(ctx, d, f.Season)
		if err != nil {
			return f, meta, err
		}
		meta.Broadcast = season.Broadcast
		for i := range season.Episodes {
			ep := &season.Episodes[i]
			if ep.Number == f.Episode && ep.Season == f.Season && ep.ID > 0 && strings.TrimSpace(ep.Name) != "" {
				meta.Episode = ep
				break
			}
		}
		if meta.Episode == nil {
			return f, meta, fmt.Errorf("%w: S%02dE%02d not found", ErrManualReview, f.Season, f.Episode)
		}
	}
	if !c.allowMissingArt && (!imagePath.MatchString(d.Poster) || !imagePath.MatchString(d.Backdrop)) {
		return f, meta, errors.New("TMDB details lack a valid poster or backdrop")
	}
	if imagePath.MatchString(d.Poster) {
		meta.PosterURL = c.images + "/w500" + d.Poster
	}
	if imagePath.MatchString(d.Backdrop) {
		meta.FanartURL = c.images + "/w1280" + d.Backdrop
	}
	return f, meta, nil
}

func reviewMissing(err error) error {
	var httpErr *HTTPError
	if errors.As(err, &httpErr) && httpErr.Status == 404 {
		return fmt.Errorf("%w: TMDB item not found", ErrManualReview)
	}
	return err
}
