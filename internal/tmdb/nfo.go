package tmdb

import (
	"encoding/xml"
	"slices"
	"strings"
)

func appendUnique(list []string, value string) []string {
	value = strings.TrimSpace(value)
	if value != "" && !slices.Contains(list, value) {
		list = append(list, value)
	}
	return list
}

type uniqueID struct {
	Type    string `xml:"type,attr"`
	Default bool   `xml:"default,attr"`
	Value   int    `xml:",chardata"`
}

type actor struct {
	Name  string `xml:"name"`
	Role  string `xml:"role,omitempty"`
	Thumb string `xml:"thumb,omitempty"`
}

type nfo struct {
	Rating    float64  `xml:"rating,omitempty"`
	Votes     int      `xml:"votes,omitempty"`
	Studios   []string `xml:"studio"`
	Countries []string `xml:"country"`
	XMLName   xml.Name
	Title     string    `xml:"title"`
	Original  string    `xml:"originaltitle,omitempty"`
	Show      string    `xml:"showtitle,omitempty"`
	Year      int       `xml:"year,omitempty"`
	Premiere  string    `xml:"premiered,omitempty"`
	Aired     string    `xml:"aired,omitempty"`
	Season    *int      `xml:"season,omitempty"`
	Episode   int       `xml:"episode,omitempty"`
	Plot      string    `xml:"plot"`
	TMDBID    int       `xml:"tmdbid,omitempty"`
	Unique    *uniqueID `xml:"uniqueid,omitempty"`
	Genres    []string  `xml:"genre"`
	Actors    []actor   `xml:"actor"`
	Directors []string  `xml:"director"`
	Writers   []string  `xml:"credits"`
}

func (c *Client) encodeNFO(meta Metadata, ep *Episode) ([]byte, error) {
	doc := nfo{XMLName: xml.Name{Local: "movie"}, Title: meta.Title, Original: meta.OriginalTitle,
		Year: meta.Year, Premiere: meta.Premiere, Plot: meta.Overview, Genres: meta.Genres, TMDBID: meta.ID}
	if meta.MediaType == "tv" {
		doc.XMLName.Local = "tvshow"
	}
	doc.Studios, doc.Countries = meta.Studios, meta.Countries
	rating, votes := meta.Rating, meta.Votes
	credits := meta.Credits
	if ep != nil {
		doc = nfo{XMLName: xml.Name{Local: "episodedetails"}, Title: ep.Name, Show: meta.Title,
			Season: &ep.Season, Episode: ep.Number, Aired: ep.AirDate, Plot: ep.Overview, TMDBID: ep.ID}
		rating, votes = ep.Rating, ep.Votes
		credits = episodeCredits(meta.Credits, ep)
	}
	if rating > 0 && rating <= 10 {
		doc.Rating = rating
	}
	if votes > 0 {
		doc.Votes = votes
	}
	provider := meta.Provider
	if provider == "" {
		provider = "tmdb"
	}
	if doc.TMDBID > 0 {
		doc.Unique = &uniqueID{Type: provider, Default: true, Value: doc.TMDBID}
	}
	if provider != "tmdb" {
		doc.TMDBID = 0
	}
	for _, p := range credits.Cast {
		if p.Name == "" {
			continue
		}
		a := actor{Name: p.Name, Role: p.Character}
		if imagePath.MatchString(p.Profile) {
			a.Thumb = c.images + "/w185" + p.Profile
		}
		doc.Actors = append(doc.Actors, a)
	}
	for _, p := range credits.Crew {
		if p.Name == "" {
			continue
		}
		switch p.Job {
		case "Director":
			doc.Directors = append(doc.Directors, p.Name)
		case "Writer", "Screenplay", "Story", "Teleplay":
			doc.Writers = append(doc.Writers, p.Name)
		}
	}
	body, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), body...), nil
}

func episodeCredits(series Credits, ep *Episode) Credits {
	cast := make([]Person, 0, len(series.Cast)+len(ep.Guests))
	cast = append(cast, series.Cast...)
	return Credits{Cast: append(cast, ep.Guests...), Crew: ep.Crew}
}
