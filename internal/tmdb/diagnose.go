package tmdb

import (
	"context"
	"errors"
	"strings"
	"time"

	"mediaflow/internal/config"
)

type ProbeStep struct {
	State   string `json:"state"`
	Millis  int64  `json:"ms"`
	Message string `json:"message,omitempty"`
}
type Diagnosis struct {
	Provider string    `json:"provider"`
	Route    string    `json:"route"`
	API      ProbeStep `json:"api"`
	Artwork  ProbeStep `json:"artwork"`
}

// Each measurement gets fresh connections, no persistent cache, no retries
// and no access to the app's media directories. Only fixed examples are used.
func Diagnose(ctx context.Context, cfg config.Config, provider string, direct bool) (Diagnosis, error) {
	if !config.ValidProvider(provider) {
		return Diagnosis{}, errors.New("未知的诊断来源")
	}
	n := 0
	probe := config.Config{Provider: provider, NetworkRetries: &n, TMDBKey: cfg.TMDBKey}
	route := "direct"
	if !direct {
		if err := cfg.ValidateNetwork(); err != nil {
			return Diagnosis{}, err
		}
		probe.Proxy = cfg.ProxyFor(provider)
		if probe.Proxy != "" {
			route = "default"
			if cfg.ProviderProxies[provider] != "" {
				route = "custom"
			}
		}
	}
	c, err := NewLookup(probe)
	if err != nil {
		return Diagnosis{}, err
	}
	defer c.clients[provider].CloseIdleConnections()
	return c.diagnose(ctx, provider, route), nil
}

func probeResult(start time.Time, err error) ProbeStep {
	s := ProbeStep{State: "ok", Millis: time.Since(start).Milliseconds()}
	if err != nil {
		s.State = "failed"
		s.Message = networkMessage(err)
	}
	return s
}

func (c *Client) diagnose(ctx context.Context, provider, route string) Diagnosis {
	d := Diagnosis{Provider: provider, Route: route, Artwork: ProbeStep{State: "skipped", Message: "接口未通过，未检测海报"}}
	if provider == "tmdb" && strings.TrimSpace(c.key) == "" {
		d.API = ProbeStep{State: "skipped", Message: "请先填写 TMDB API Key"}
		return d
	}
	start := time.Now()
	apiCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	link, err := c.probeSample(apiCtx, provider)
	cancel()
	d.API = probeResult(start, err)
	if err != nil {
		return d
	}
	if link == "" {
		d.Artwork = ProbeStep{State: "skipped", Message: "样例没有可用的海报地址"}
		return d
	}
	start = time.Now()
	artCtx, stop := context.WithTimeout(ctx, 8*time.Second)
	defer stop()
	_, err = c.artwork(artCtx, link, true, provider)
	d.Artwork = probeResult(start, err)
	return d
}

func (c *Client) probeSample(ctx context.Context, provider string) (string, error) {
	if provider == "tmdb" {
		var d details
		if err := c.request(ctx, "/tv/13916", nil, &d); err != nil {
			return "", err
		}
		if d.ID != 13916 {
			return "", errors.New("意外的条目")
		}
		if imagePath.MatchString(d.Poster) {
			return c.images + "/w500" + d.Poster, nil
		}
		return "", nil
	}
	id := map[string]int{"anilist": 1, "bangumi": 253}[provider]
	items, err := c.animeItems(ctx, provider, "tv", "", id)
	if err != nil {
		return "", err
	}
	if len(items) != 1 || items[0].ID != id {
		return "", errors.New("未返回指定样例")
	}
	return items[0].PosterURL, nil
}
