package tmdb

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"mediaflow/internal/config"
	"mediaflow/internal/parser"
)

// Try a complete set of metadata and artwork from one source at a time.
// Never pass a bound ID to another provider, even on a temporary failure.
func (c *Client) resolveChecked(ctx context.Context, source string, bound *Binding, check func(Metadata) error) (parser.Filename, Metadata, error) {
	f, err := parser.ParseAnimeFilename(source, c.replacements)
	if err != nil {
		if !errors.Is(err, parser.ErrAmbiguous) {
			return f, Metadata{}, err
		}
		if bound == nil {
			return f, Metadata{}, fmt.Errorf("%w: %v", ErrManualReview, err)
		}
	}
	if bound == nil {
		if canonical := config.Canonical(c.globalNames, f.Title); canonical != f.Title {
			f.Title, f.Alternate = canonical, f.Title
		}
	}
	providers := (config.Config{Provider: c.provider, TMDBKey: c.key, Fallbacks: c.fallbacks}).MetadataOrder()
	if bound != nil {
		providers = []string{first(bound.Provider, c.provider)}
	} else if c.provider == "tmdb" && f.MediaType == "movie" && f.Group == "" && f.Alternate == "" && c.key != "" {
		// Avoid replacing an ordinary live-action film with its animated namesake.
		providers = []string{"tmdb"}
	}
	if len(providers) == 0 {
		return f, Metadata{}, fmt.Errorf("%w: 没有可用的刮削来源", ErrManualReview)
	}
	var failure error
	var reasons []string
	for _, provider := range providers {
		if err := ctx.Err(); err != nil {
			return f, Metadata{}, err
		}
		parsed, m, e := c.lookup(ctx, provider, f, bound)
		if bound == nil && f.Alternate != "" && errors.Is(e, ErrManualReview) && ctx.Err() == nil {
			alt := f
			alt.Title, alt.Alternate = f.Alternate, f.Title
			parsed, m, e = c.lookup(ctx, provider, alt, nil)
		}
		if e == nil {
			if f.Year > 0 && f.Year == m.Year {
				note(ctx, 0, "年份一致")
			}
			c.enrich(ctx, parsed, &m)
		}
		if e == nil && check != nil {
			e = check(m)
		}
		if err := ctx.Err(); err != nil {
			return f, Metadata{}, err
		}
		if e == nil {
			return parsed, m, nil
		}
		if len(providers) == 1 {
			return f, Metadata{}, e
		}
		note(ctx, 0, provider+" 未通过，尝试备用来源")
		reasons = append(reasons, provider+" · "+e.Error())
		if !errors.Is(e, ErrManualReview) {
			// Preserve a retriable error when the remaining catalogues only reported misses.
			var api *HTTPError
			if failure == nil || !errors.As(e, &api) || api.Status == 429 || api.Status == 408 || api.Status >= 500 {
				failure = e
			}
		}
	}
	if failure == nil {
		failure = ErrManualReview
	}
	return f, Metadata{}, fmt.Errorf("%s (%w)", strings.Join(reasons, " / "), failure)
}
