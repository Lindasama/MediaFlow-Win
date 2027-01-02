// Package tmdb resolves a media file and prepares local Emby sidecars.
package tmdb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"maps"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"

	"mediaflow/internal/cache"
	"mediaflow/internal/config"
	"mediaflow/internal/parser"
)

var ErrManualReview = errors.New("manual review required")

type Client struct {
	artQuality                               string
	extraArt                                 bool
	targets                                  map[string]string
	allowMissingArt, globalSeries            bool
	titleProvider, plotProvider, artProvider string
	globalNames                              map[string]string
	fallbacks                                []string
	seriesMemory                             bool
	bangumiAliases                           bool
	provider, bangumi, anilist               string
	clients                                  map[string]*http.Client
	retries                                  int
	api, images, key, tempDir                string
	appDir, destination                      string
	roots                                    []string
	replacements                             map[string]string
	cache                                    responseCache
}

// NewClient is shared by all tasks for a configuration. No credential is sent
// to the artwork host, redirects or error logs.
func NewClient(cfg config.Config) (*Client, error) {
	if !cfg.MetadataReady() {
		return nil, errors.New("请先配置 TMDB API Key 或选择动画数据源")
	}
	return NewLookup(cfg)
}

// NewLookup also supports manually chosen public sources before TMDB setup.
func NewLookup(cfg config.Config) (*Client, error) {
	if !config.ValidArtQuality(cfg.ArtQuality) {
		return nil, errors.New("无效的元数据图片质量")
	}
	key := strings.TrimSpace(cfg.TMDBKey)
	if cfg.Provider == "" {
		cfg.Provider = "tmdb"
	}
	if !config.ValidProvider(cfg.Provider) || strings.ContainsAny(key, "\r\n") {
		return nil, errors.New("invalid or missing tmdb_api_key")
	}
	clients, err := metadataClients(cfg)
	if err != nil {
		return nil, err
	}
	targets, err := cfg.TargetRoots()
	if err != nil {
		return nil, err
	}
	c := &Client{artQuality: cfg.ArtQuality, extraArt: cfg.ExtraArt == nil || *cfg.ExtraArt, targets: targets, allowMissingArt: cfg.AllowMissingArt, globalSeries: cfg.GlobalSeries, titleProvider: cfg.TitleProvider, plotProvider: cfg.PlotProvider, artProvider: cfg.ArtProvider,
		appDir:         cfg.AppDir,
		bangumiAliases: cfg.BangumiAliases,
		fallbacks:      append([]string(nil), cfg.Fallbacks...), seriesMemory: cfg.SeriesMemory,
		provider: cfg.Provider, bangumi: "https://api.bgm.tv/v0", anilist: "https://graphql.anilist.co",
		api: "https://api.themoviedb.org/3", images: "https://image.tmdb.org/t/p",
		key: key, tempDir: os.TempDir(), replacements: maps.Clone(cfg.Replacements),
		clients: clients, retries: cfg.RetryCount(),
	}
	index, err := cfg.AliasIndex()
	if err != nil {
		return nil, err
	}
	c.globalNames = index
	c.cache.disk = cache.New(cfg)
	if cfg.Destination() != "" {
		var err error
		c.destination, err = cfg.LibraryRoot()
		if err != nil {
			return nil, err
		}
	}
	for _, root := range cfg.SourcePaths {
		clean, err := parser.Absolute(root)
		if err != nil {
			return nil, err
		}
		c.roots = append(c.roots, clean)
	}
	return c, nil
}

type HTTPError struct {
	Status  int
	Service string
}

func (e *HTTPError) Error() string { return fmt.Sprintf("%s HTTP %d", e.Service, e.Status) }

func (c *Client) download(ctx context.Context, endpoint string, limit int64) (data []byte, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New("invalid TMDB endpoint")
	}
	return c.fetch(req, "tmdb", "TMDB", limit)
}

func (c *Client) request(ctx context.Context, path string, q url.Values, dst any) error {
	switch {
	case strings.HasPrefix(path, "/search/"):
		ReportPreview(ctx, "TMDB · 搜索片名")
	case strings.Contains(path, "/season/"):
		ReportPreview(ctx, "TMDB · 获取分集")
	default:
		ReportPreview(ctx, "TMDB · 获取条目")
	}
	if q == nil {
		q = make(url.Values)
	}
	q.Set("language", "zh-CN")
	key := path + "?" + q.Encode()
	data, err := c.cache.get(ctx, key, func() ([]byte, error) {
		q.Set("api_key", c.key)
		data, err := c.download(ctx, c.api+path+"?"+q.Encode(), 16<<20)
		if err != nil {
			return nil, err
		}
		if !json.Valid(data) || bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
			return nil, errors.New("invalid TMDB JSON")
		}
		return data, nil
	})
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

var imagePath = regexp.MustCompile(`^/[a-zA-Z0-9_-]+\.jpg$`)

func (c *Client) artworkAt(ctx context.Context, link string, poster bool, provider string) ([]byte, error) {
	if poster {
		ReportPreview(ctx, provider+" · 获取海报")
	} else {
		ReportPreview(ctx, provider+" · 获取背景图")
	}
	key := fmt.Sprintf("art:%s:%t:%s", provider, poster, link)
	if provider == "tmdb" && poster {
		// Previously cached TMDB posters may already contain black padding.
		key = "art:tmdb:poster-original:" + link
	}
	return c.cache.get(ctx, key, func() ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
		if err != nil {
			return nil, err
		}
		raw, err := c.fetch(req, provider, provider+" artwork", 16<<20)
		if err != nil {
			return nil, err
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("invalid artwork: %w", err)
		}
		w, h := cfg.Width, cfg.Height
		if !validDimensions(w, h) {
			return nil, fmt.Errorf("%w: invalid artwork dimensions: %dx%d", errOversized, w, h)
		}
		img, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("corrupt artwork: %w", err)
		}
		if provider == "tmdb" && !poster && w <= h {
			return nil, fmt.Errorf("TMDB 背景图需要横版图片，收到 %d×%d", w, h)
		}
		// Keep the provider's full frame. Only the web UI fits it to a card.
		if format == "jpeg" {
			return raw, nil
		}
		var dst bytes.Buffer
		if err = jpeg.Encode(&dst, img, &jpeg.Options{Quality: 92}); err != nil {
			return nil, err
		}
		return dst.Bytes(), nil
	})
}

func validDimensions(w, h int) bool {
	return w > 0 && h > 0 && w <= 8192 && h <= 8192 && w*h <= 16000000
}
