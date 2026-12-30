package tmdb

import (
	"context"
	"errors"

	"mediaflow/internal/parser"
)

// Catalog keeps search, resolution and broadcast checks in the same ID namespace.
// Resolve receives zero for an automatic match. Only the coordinator can select
// a fallback, and only while the record has no binding.
type Catalog interface {
	Search(context.Context, string, string, bool) ([]Match, error)
	Resolve(context.Context, parser.Filename, int) (parser.Filename, Metadata, error)
	Broadcast(context.Context, int, int) (Broadcast, error)
}

type tmdbCatalog struct{ client *Client }
type animeCatalog struct {
	client *Client
	name   string
	fetch  func(context.Context, string, string, int) ([]anime, error)
}

func (c *Client) catalog(name string) (Catalog, error) {
	switch name {
	case "tmdb":
		return tmdbCatalog{c}, nil
	case "bangumi":
		return animeCatalog{c, name, c.bgmItems}, nil
	case "anilist":
		return animeCatalog{c, name, c.aniItems}, nil
	default:
		return nil, errors.New("未知元数据来源")
	}
}

func (c *Client) SearchProvider(ctx context.Context, provider, kind, query string, byID bool) ([]Match, error) {
	p, err := c.catalog(provider)
	if err != nil {
		return nil, err
	}
	return p.Search(ctx, kind, query, byID)
}

func (c *Client) lookup(ctx context.Context, provider string, f parser.Filename, manual *Binding) (parser.Filename, Metadata, error) {
	p, err := c.catalog(provider)
	if err != nil {
		return f, Metadata{}, err
	}
	var id int
	if manual != nil {
		if manual.ID <= 0 || (manual.MediaType != "movie" && manual.MediaType != "tv") ||
			(manual.MediaType == "tv" && (manual.Season < 0 || manual.Episode <= 0)) ||
			(manual.MediaType == "movie" && (manual.Season != 0 || manual.Episode != 0)) {
			return f, Metadata{}, errors.New("invalid metadata binding")
		}
		id, f.MediaType, f.Season, f.Episode = manual.ID, manual.MediaType, manual.Season, manual.Episode
	}
	return p.Resolve(ctx, f, id)
}

// SeasonBroadcast shares the scraper's bounded cache. Rechecking does not
// require a download, artwork or even access to the original video.
func (c *Client) SeasonBroadcast(ctx context.Context, provider string, id, n int) (Broadcast, error) {
	if id <= 0 || n <= 0 {
		return Broadcast{}, errors.New("invalid season")
	}
	p, err := c.catalog(provider)
	if err != nil {
		return Broadcast{}, err
	}
	return p.Broadcast(ctx, id, n)
}
