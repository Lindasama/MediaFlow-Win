package tmdb

import (
	"context"
	"fmt"
	"html"
	"regexp"
	"strings"
	"time"
)

const aniQuery = `query RinSort($search:String,$id:Int){
 Page(page:1,perPage:25){ media(type:ANIME,search:$search,id:$id){
 id format averageScore countryOfOrigin studios(isMain:true){nodes{name}} title{native romaji english} synonyms startDate{year month day}
 episodes status nextAiringEpisode{episode airingAt} endDate{year month day} genres description(asHtml:false) coverImage{extraLarge large medium} bannerImage
 } }
}`

var htmlTag = regexp.MustCompile(`<[^>]+>`)

func (c *Client) aniItems(ctx context.Context, kind, query string, id int) ([]anime, error) {
	vars := map[string]any{}
	if id > 0 {
		vars["id"] = id
	} else {
		vars["search"] = query
	}
	body := map[string]any{"query": aniQuery, "variables": vars}
	var payload struct {
		Data struct {
			Page struct {
				Media []struct {
					AverageScore      int
					CountryOfOrigin   string
					Studios           struct{ Nodes []struct{ Name string } }
					ID, Episodes      int
					NextAiringEpisode struct {
						Episode  int
						AiringAt int64
					}
					Format, Description, BannerImage string
					Title                            struct{ Native, Romaji, English string }
					Synonyms, Genres                 []string
					CoverImage                       struct{ ExtraLarge, Large, Medium string }
					Status                           string
					StartDate, EndDate               struct{ Year, Month, Day int }
				}
			}
		}
	}
	if err := c.animeJSON(ctx, "anilist", c.anilist, body, &payload); err != nil {
		return nil, err
	}
	var results []anime
	for _, s := range payload.Data.Page.Media {
		title := first(s.Title.Native, s.Title.Romaji, s.Title.English)
		if s.ID <= 0 || title == "" || id > 0 && s.ID != id || (s.Format == "MOVIE") != (kind == "movie") {
			continue
		}
		d := s.StartDate
		desc := html.UnescapeString(htmlTag.ReplaceAllString(strings.ReplaceAll(s.Description, "<br>", "\n"), ""))
		m := Metadata{Rating: float64(s.AverageScore) / 10, Countries: appendUnique(nil, s.CountryOfOrigin), Provider: "anilist", MediaType: kind, ID: s.ID, Title: title, OriginalTitle: s.Title.Native, Overview: desc, Genres: s.Genres, Year: d.Year, PosterURL: artURL("anilist", first(s.CoverImage.ExtraLarge, s.CoverImage.Large, s.CoverImage.Medium)), FanartURL: artURL("anilist", s.BannerImage)}
		for _, studio := range s.Studios.Nodes {
			m.Studios = appendUnique(m.Studios, studio.Name)
		}
		date := fmt.Sprintf("%04d-%02d-%02d", d.Year, d.Month, d.Day)
		end := s.EndDate
		m.Broadcast = Broadcast{Count: s.Episodes, Airing: s.Status == "RELEASING" || s.Status == "NOT_YET_RELEASED", Ended: s.Status == "FINISHED"}
		if next := s.NextAiringEpisode; next.Episode > 0 && next.Episode <= 9999 && next.AiringAt > time.Now().Unix() {
			m.Broadcast.Next = next.Episode
			m.Broadcast.NextDate = time.Unix(next.AiringAt, 0).Format(time.DateOnly)
			m.Broadcast.Schedule = []Airing{{Episode: next.Episode, Date: m.Broadcast.NextDate, At: next.AiringAt}}
			m.Broadcast.Aired = next.Episode - 1
		}
		if end.Year > 0 && fmt.Sprintf("%04d-%02d-%02d", end.Year, end.Month, end.Day) > today() {
			m.Broadcast.Ended = false
		}
		if _, err := time.Parse(time.DateOnly, date); err == nil {
			m.Premiere = date
		}
		results = append(results, anime{Metadata: m, format: s.Format, aliases: append(s.Synonyms, s.Title.Romaji, s.Title.English), count: s.Episodes})
	}
	return results, nil
}
