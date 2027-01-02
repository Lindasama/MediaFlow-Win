package tmdb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"net/url"
	"regexp"
	"strings"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

type remoteImage struct {
	Path          string `json:"file_path"`
	Language      string `json:"iso_639_1"`
	Width, Height int
	Rating        float64 `json:"vote_average"`
}
type artworkSet struct{ Posters, Backdrops, Logos []remoteImage }

var logoPath = regexp.MustCompile(`^/[a-zA-Z0-9_-]+\.png$`)

func languageRank(lang string, backdrop bool) int {
	lang = strings.ToLower(strings.SplitN(lang, "-", 2)[0])
	if backdrop && lang == "" {
		return 5
	}
	switch lang {
	case "zh":
		return 4
	case "ja":
		return 3
	case "en":
		return 2
	case "":
		return 1
	default:
		return 0
	}
}

// Prefer unlabelled backdrops and localized posters. Resolve ties by
// resolution, then the provider's rating. Never use a remote URL as a path.
func selectImage(candidates []remoteImage, kind, fallback string) string {
	var best remoteImage
	rank := -1
	for _, v := range candidates {
		if v.Width <= 0 || v.Height <= 0 || v.Width > 100000 || v.Height > 100000 {
			continue
		}
		switch kind {
		case "logo":
			if !logoPath.MatchString(v.Path) {
				continue
			}
		case "poster":
			if !imagePath.MatchString(v.Path) || v.Width >= v.Height {
				continue
			}
		case "backdrop":
			if !imagePath.MatchString(v.Path) || v.Width <= v.Height {
				continue
			}
		default:
			continue
		}
		priority := languageRank(v.Language, kind == "backdrop")
		area, old := int64(v.Width)*int64(v.Height), int64(best.Width)*int64(best.Height)
		if priority > rank || priority == rank && (area > old || area == old && v.Rating > best.Rating) {
			best = v
			rank = priority
		}
	}
	if rank >= 0 {
		return best.Path
	}
	return fallback
}

func (c *Client) imageURL(path string, width int) string {
	if !imagePath.MatchString(path) {
		return ""
	}
	size := "original"
	if width > 0 {
		size = fmt.Sprintf("w%d", width)
	}
	return c.images + "/" + size + path
}

func (c *Client) selectArtwork(d details, m *Metadata) {
	poster, backdrop := config.ArtworkWidths(c.artQuality)
	m.PosterURL = c.imageURL(selectImage(d.Images.Posters, "poster", d.Poster), poster)
	m.FanartURL = c.imageURL(selectImage(d.Images.Backdrops, "backdrop", d.Backdrop), backdrop)
	if !c.extraArt {
		return
	}
	if logo := selectImage(d.Images.Logos, "logo", ""); logo != "" {
		m.LogoURL = c.images + "/original" + logo
	}
	if ep := m.Episode; ep != nil {
		m.SeasonURL = c.imageURL(m.seasonPoster, poster)
		// Still images have their own set of available sizes.
		still := 0
		if c.artQuality == "compact" {
			still = 300
		}
		m.StillURL = c.imageURL(ep.Still, still)
	}
}

// BoundArtwork never requires the original video to be online. Only query the
// recorded provider and IDs, and only fetch the requested managed pictures.
func (c *Client) BoundArtwork(ctx context.Context, db *database.Store, r database.Record, names []string) (map[string][]byte, error) {
	b, err := c.linkedBinding(ctx, db, r.Source, &Binding{Retry: true, Provider: r.Provider, ID: r.MetadataID, MediaType: r.MediaType, Season: r.Season, Episode: r.Episode})
	if err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, recognitionKey{}, &recognition{ids: b.links, artOnly: true})
	f, m, err := c.lookup(ctx, r.Provider, parser.Filename{}, b)
	if err != nil {
		return nil, err
	}
	if m.ID != r.MetadataID || m.Provider != r.Provider || m.MediaType != r.MediaType || r.MediaType == "tv" && (m.Episode == nil || m.Episode.Number != r.Episode || m.Episode.Season != r.Season) {
		return nil, database.ErrOwnership
	}
	c.enrich(ctx, f, &m)
	result := make(map[string][]byte)
	for _, name := range names {
		var link, provider string
		poster := false
		switch {
		case name == "poster.jpg":
			link, provider, poster = m.PosterURL, first(m.posterFrom, m.Provider), true
		case name == "fanart.jpg":
			link, provider = m.FanartURL, first(m.fanartFrom, m.Provider)
		case name == SeasonPosterName(r.Season):
			link, provider, poster = m.SeasonURL, "tmdb", true
		case strings.HasSuffix(name, "-thumb.jpg"):
			link, provider = m.StillURL, "tmdb"
		default:
			return nil, database.ErrOwnership
		}
		if link == "" {
			continue
		}
		if strings.HasSuffix(name, "-thumb.jpg") {
			result[name], err = c.artworkAt(ctx, link, false, provider)
		} else {
			result[name], err = c.artwork(ctx, link, poster, provider)
		}
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

func detailQuery() url.Values {
	return url.Values{"append_to_response": {"credits,images"}, "include_image_language": {"zh,ja,en,null"}}
}

func (c *Client) artwork(ctx context.Context, link string, poster bool, provider string) ([]byte, error) {
	data, err := c.artworkAt(ctx, link, poster, provider)
	if err == nil || provider != "tmdb" || !strings.HasPrefix(link, c.images+"/original/") || ctx.Err() != nil {
		return data, err
	}
	var response *HTTPError
	if !errors.Is(err, errOversized) && !(errors.As(err, &response) && response.Status == 404) {
		return nil, err
	}
	width := 1280
	if poster {
		width = 780
	}
	smaller := c.imageURL(strings.TrimPrefix(link, c.images+"/original"), width)
	if smaller == "" {
		return nil, err
	}
	note(ctx, 0, fmt.Sprintf("原图不可用，改用 w%d", width))
	return c.artworkAt(ctx, smaller, poster, provider)
}

func (c *Client) logo(ctx context.Context, link string) ([]byte, error) {
	if !strings.HasPrefix(link, c.images+"/original/") || !logoPath.MatchString(strings.TrimPrefix(link, c.images+"/original")) {
		return nil, errors.New("无效的徽标地址")
	}
	return c.cache.get(ctx, "art:tmdb:logo:"+link, func() ([]byte, error) {
		raw, err := c.download(ctx, link, 16<<20)
		if err != nil {
			return nil, err
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil || format != "png" || !validDimensions(cfg.Width, cfg.Height) {
			return nil, errors.New("徽标不是有效的 PNG 图片")
		}
		if _, _, err = image.Decode(bytes.NewReader(raw)); err != nil {
			return nil, err
		}
		return raw, nil
	})
}

func SeasonPosterName(season int) string {
	if season == 0 {
		return "season-specials-poster.jpg"
	}
	return fmt.Sprintf("season%02d-poster.jpg", season)
}

// Image names in the local staging area are fixed. The transfer engine
// derives the episode thumbnail name from the final, sanitized video stem.
func (c *Client) supplementalArt(ctx context.Context, m Metadata, add func(string, []byte)) error {
	type artLink struct{ name, link string }
	images := []artLink{{"logo.png", m.LogoURL}}
	if m.Episode != nil {
		images = append(images, artLink{SeasonPosterName(m.Episode.Season), m.SeasonURL}, artLink{"episode-thumb.jpg", m.StillURL})
	}
	for _, art := range images {
		if art.link == "" {
			continue
		}
		var data []byte
		var err error
		switch art.name {
		case "logo.png":
			data, err = c.logo(ctx, art.link)
		case "episode-thumb.jpg":
			data, err = c.artworkAt(ctx, art.link, false, "tmdb")
		default:
			data, err = c.artwork(ctx, art.link, true, "tmdb")
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			note(ctx, 0, fmt.Sprintf("跳过附加图片 %s（%v）", art.name, err))
			continue
		}
		add(art.name, data)
	}
	return nil
}
