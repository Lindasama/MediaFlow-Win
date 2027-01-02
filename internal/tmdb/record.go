package tmdb

import (
	"context"
	"errors"
	"fmt"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

func (c *Client) seriesBinding(ctx context.Context, db *database.Store, source string, bound *Binding) (*Binding, *database.Series, int, error) {
	if !c.seriesMemory || bound != nil && (bound.MediaType != "tv" || bound.Retry) {
		return bound, nil, 0, nil
	}
	f, err := parser.ParseAnimeFilename(source, c.replacements)
	if errors.Is(err, parser.ErrAmbiguous) {
		return bound, nil, 0, nil
	}
	if err != nil {
		return nil, nil, 0, err
	}
	if f.MediaType != "tv" {
		return bound, nil, 0, nil
	}
	entry, err := database.SeriesFor(source, f)
	if err != nil {
		return nil, nil, 0, err
	}
	if bound != nil {
		entry.Confirmed = true
		return bound, &entry, f.Episode, nil
	}
	prior, ok, err := db.SeriesMatch(ctx, entry.Key)
	global := false
	if !ok && err == nil && c.globalSeries {
		list, e := db.SeriesList(ctx)
		if e != nil {
			return nil, nil, 0, e
		}
		prior, ok, err = globalMatch(list, f)
		global = ok
	}
	if errors.Is(err, database.ErrSeriesConflict) {
		return nil, nil, 0, fmt.Errorf("%w: %v", ErrManualReview, err)
	}
	if err != nil {
		return nil, nil, 0, err
	}
	if !ok {
		return nil, &entry, f.Episode, nil
	}
	entry.IDs = prior.IDs
	ep := f.Episode + prior.Offset
	if ep < 1 || ep > 9999 {
		return nil, nil, 0, fmt.Errorf("%w: 系列记忆中的集号偏移超出范围", ErrManualReview)
	}
	return &Binding{links: prior.IDs, memory: true, global: global, Provider: prior.Provider, ID: prior.MetadataID, MediaType: "tv", Season: prior.Season, Episode: ep}, &entry, f.Episode, nil
}

// On retries and repairs, keep the publication identity fixed. Only reuse
// supplementary IDs when both the title mapping and the episode mapping agree.
func (c *Client) linkedBinding(ctx context.Context, db *database.Store, source string, b *Binding) (*Binding, error) {
	if b != nil && b.MediaType == "tv" && !b.memory && c.seriesMemory && (c.plotProvider != "" || c.titleProvider != "" || c.artProvider != "") {
		saved, _, _, err := c.seriesBinding(ctx, db, source, nil)
		if err != nil && !errors.Is(err, ErrManualReview) {
			return nil, err
		}
		if saved != nil && saved.Provider == b.Provider && saved.ID == b.ID && saved.Season == b.Season && saved.Episode == b.Episode {
			clone := *b
			clone.links = saved.links
			b = &clone
		}
	}
	return b, nil
}
func (c *Client) PrepareBound(ctx context.Context, db *database.Store, source string, b *Binding) (*Prepared, error) {
	linked, err := c.linkedBinding(ctx, db, source, b)
	if err != nil {
		return nil, err
	}
	return c.Prepare(ctx, source, linked)
}

// PreparePreview follows the same binding and fallback rules as a new queue
// item, without claiming a record or learning a series mapping.
func (c *Client) PreparePreview(ctx context.Context, db *database.Store, source string) (*Prepared, error) {
	bound, _, _, err := c.seriesBinding(ctx, db, source, nil)
	if err != nil {
		return nil, err
	}
	return c.Prepare(ctx, source, bound)
}

// ScrapeRecord handles one record already claimed for SCRAPING after readiness
// checks. Only a successful result may be handed to the transfer worker.
func (c *Client) ScrapeRecord(ctx context.Context, db *database.Store, id int64, manual *Binding) (*Prepared, error) {
	if db == nil || id <= 0 {
		return nil, errors.New("invalid scrape record")
	}
	source, err := db.ScrapingSource(ctx, id)
	if err != nil {
		return nil, err
	}
	bound, entry, ep, err := c.seriesBinding(ctx, db, source, manual)
	var p *Prepared
	if err == nil {
		p, err = c.PrepareBound(ctx, db, source, bound)
	}
	if err == nil {
		identity := database.Identity{Type: p.Metadata.MediaType, Title: p.Metadata.Title, Provider: p.Metadata.Provider, MetadataID: p.Metadata.ID, Season: p.Parsed.Season, Episode: p.Parsed.Episode}
		if entry != nil {
			entry.Provider, entry.MetadataID, entry.Title = identity.Provider, identity.MetadataID, identity.Title
			entry.Season, entry.Offset = identity.Season, identity.Episode-ep
		}
		if err = db.SaveMatch(ctx, id, identity, entry); err != nil {
			err = errors.Join(err, p.Cleanup())
			if errors.Is(err, database.ErrSeriesConflict) {
				err = fmt.Errorf("%w: %v", ErrManualReview, err)
			}
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		state := database.Failed
		if errors.Is(err, ErrManualReview) {
			state = database.ManualReview
		}
		return nil, errors.Join(err, db.Transition(ctx, id, database.Scraping, state, err.Error()))
	}
	return p, nil
}
