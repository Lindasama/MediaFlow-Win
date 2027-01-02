package tmdb

import (
	"context"
	"errors"
	"fmt"
	"mediaflow/internal/matcher"
	"strconv"
	"strings"
	"time"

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
	Still       string   `json:"still_path"`
	Rating      float64  `json:"vote_average"`
	Votes       int      `json:"vote_count"`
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
	Rating                                     float64
	Votes                                      int
	Studios, Countries                         []string
	LogoURL, SeasonURL, StillURL, seasonPoster string
	posterFrom, fanartFrom                     string
	Provider                                   string
	MediaType                                  string
	ID, Year                                   int
	Title, OriginalTitle, Overview, Premiere   string
	PosterURL, FanartURL                       string
	Genres                                     []string
	Animation                                  bool
	Broadcast                                  Broadcast
	Credits                                    Credits
	Episode                                    *Episode
}

type details struct {
	Images    artworkSet
	Rating    float64                 `json:"vote_average"`
	Votes     int                     `json:"vote_count"`
	Companies []struct{ Name string } `json:"production_companies"`
	Countries []struct {
		Name string
		Code string `json:"iso_3166_1"`
	} `json:"production_countries"`
	Origin  []string `json:"origin_country"`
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

func (c *Client) match(ctx context.Context, f parser.Filename, assist bool) (int, error) {
	items, err := c.searchTMDB(ctx, f.MediaType, f.Title, f.Year)
	if err != nil {
		return 0, err
	}
	title := matcher.Normalize(f.Title)
	var ranking matcher.Ranking
	for _, item := range items {
		if item.ID <= 0 {
			continue
		}
		local, original, date := item.fields(f.MediaType)
		if f.Year != 0 && !strings.HasPrefix(date, strconv.Itoa(f.Year)+"-") {
			continue
		}
		score := max(matcher.Similarity(title, matcher.Normalize(local)), matcher.Similarity(title, matcher.Normalize(original)))
		ranking.Consider(item.ID, score)
	}
	if ranking.Best < matcher.MinimumConfidence && assist && (f.MediaType == "tv" || f.Group != "" || f.Alternate != "") {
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
	if !ranking.Unique() {
		return 0, fmt.Errorf("%w: no unique match for %q (%.2f)", ErrManualReview, f.Title, ranking.Best)
	}
	note(ctx, int(ranking.Best*100+0.5), "TMDB 标题匹配且候选唯一")
	return ranking.ID, nil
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

func (p tmdbCatalog) Resolve(ctx context.Context, f parser.Filename, id int) (parser.Filename, Metadata, error) {
	c := p.client
	var meta Metadata
	var err error
	if c.key == "" {
		return f, meta, fmt.Errorf("%w: 请先配置 TMDB API Key", ErrManualReview)
	}
	automatic := id == 0
	if automatic {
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
	var d details
	path := fmt.Sprintf("/%s/%d", f.MediaType, id)
	err = c.request(ctx, path, detailQuery(), &d)
	if automatic && f.TMDBHint != 0 {
		title, original, _ := d.fields(f.MediaType)
		name := matcher.Normalize(f.Title)
		if errors.Is(reviewMissing(err), ErrManualReview) || err == nil && (d.ID != id || max(matcher.Similarity(name, matcher.Normalize(title)), matcher.Similarity(name, matcher.Normalize(original))) < matcher.MinimumConfidence) {
			f.TMDBHint = 0
			return p.Resolve(ctx, f, 0)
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
	if automatic && f.Year != 0 && f.Year != premiere.Year() {
		return f, meta, fmt.Errorf("%w: release year mismatch", ErrManualReview)
	}
	meta = Metadata{Provider: "tmdb", MediaType: f.MediaType, ID: id, Title: title, OriginalTitle: original, Year: premiere.Year(), Premiere: date, Overview: d.Overview, Credits: d.Credits}
	meta.Rating, meta.Votes = d.Rating, d.Votes
	for _, studio := range d.Companies {
		meta.Studios = appendUnique(meta.Studios, studio.Name)
	}
	for _, country := range d.Countries {
		meta.Countries = appendUnique(meta.Countries, first(country.Name, country.Code))
	}
	if len(meta.Countries) == 0 {
		for _, country := range d.Origin {
			meta.Countries = appendUnique(meta.Countries, country)
		}
	}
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
		meta.seasonPoster = season.Poster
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
	c.selectArtwork(d, &meta)
	// An upgrade may request just one image. Do not require an unrelated
	// backdrop or poster to still exist at the provider.
	trace, _ := ctx.Value(recognitionKey{}).(*recognition)
	if !c.allowMissingArt && (trace == nil || !trace.artOnly) && (meta.PosterURL == "" || meta.FanartURL == "") {
		return f, meta, errors.New("TMDB details lack a valid poster or backdrop")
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
