// Package tmdb resolves a media file and prepares local Emby sidecars.
package tmdb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"mediaflow/internal/cache"
	"mediaflow/internal/config"
	"mediaflow/internal/parser"
)

var ErrManualReview = errors.New("manual review required")

type Client struct {
	globalNames                map[string]string
	fallbacks                  []string
	seriesMemory               bool
	bangumiAliases             bool
	provider, bangumi, anilist string
	http                       *http.Client
	api, images, key, tempDir  string
	appDir, destination        string
	roots                      []string
	replacements               map[string]string
	cache                      responseCache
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
	key := strings.TrimSpace(cfg.TMDBKey)
	if cfg.Provider == "" {
		cfg.Provider = "tmdb"
	}
	if !config.ValidProvider(cfg.Provider) || strings.ContainsAny(key, "\r\n") {
		return nil, errors.New("invalid or missing tmdb_api_key")
	}
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, errors.New("TMDB requires an HTTP transport")
	}
	transport := base.Clone()
	transport.Proxy = nil
	if cfg.Proxy != "" {
		u, err := url.Parse(cfg.Proxy)
		if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5") {
			return nil, errors.New("invalid TMDB proxy")
		}
		transport.Proxy = http.ProxyURL(u)
	}
	c := &Client{
		appDir:         cfg.AppDir,
		bangumiAliases: cfg.BangumiAliases,
		fallbacks:      append([]string(nil), cfg.Fallbacks...), seriesMemory: cfg.SeriesMemory,
		provider: cfg.Provider, bangumi: "https://api.bgm.tv/v0", anilist: "https://graphql.anilist.co",
		api: "https://api.themoviedb.org/3", images: "https://image.tmdb.org/t/p",
		key: key, tempDir: os.TempDir(), replacements: maps.Clone(cfg.Replacements),
		http: &http.Client{Transport: transport, Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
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
	return c.fetch(req, "TMDB", limit)
}

func (c *Client) fetch(req *http.Request, service string, limit int64) (data []byte, err error) {
	ctx := req.Context()
	if p, ok := ctx.Value(previewKey{}).(previewStep); ok {
		parent := ctx
		budget := p.batch.timeout()
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(parent, budget)
		defer cancel()
		defer func() {
			if err != nil && parent.Err() == nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
				err = fmt.Errorf("%s 预演请求超时（%s），请检查网络或代理后重试", service, budget)
			}
		}()
		req = req.WithContext(ctx)
	}
	req.Header.Set("User-Agent", "MediaFlow-Win/1.0 (Windows; personal media organizer)")
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// url.Error includes the complete query, including the API key.
		var u *url.Error
		if errors.As(err, &u) {
			return nil, fmt.Errorf("%s request: %w", service, u.Err)
		}
		return nil, fmt.Errorf("%s request failed", service)
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	if res.StatusCode != http.StatusOK {
		if service == "anilist" && res.StatusCode == 429 {
			aniGate.backoff(res.Header.Get("Retry-After"))
		}
		return nil, &HTTPError{Status: res.StatusCode, Service: service}
	}
	if res.ContentLength > limit {
		return nil, errors.New("metadata response too large")
	}
	data, err = io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("metadata response too large")
	}
	return data, nil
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

func (c *Client) artwork(ctx context.Context, link string, poster bool, provider string) ([]byte, error) {
	if poster {
		ReportPreview(ctx, provider+" · 获取海报")
	} else {
		ReportPreview(ctx, provider+" · 获取背景图")
	}
	key := fmt.Sprintf("art:%s:%t:%s", provider, poster, link)
	return c.cache.get(ctx, key, func() ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
		if err != nil {
			return nil, err
		}
		raw, err := c.fetch(req, provider+" artwork", 16<<20)
		if err != nil {
			return nil, err
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("invalid artwork: %w", err)
		}
		w, h := cfg.Width, cfg.Height
		if !validDimensions(w, h) {
			return nil, fmt.Errorf("invalid artwork dimensions: %dx%d", w, h)
		}
		img, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("corrupt artwork: %w", err)
		}
		if provider == "tmdb" && !poster && w <= h {
			return nil, fmt.Errorf("TMDB 背景图需要横版图片，收到 %d×%d", w, h)
		}
		if provider == "tmdb" && poster && 3*w != 2*h {
			// TMDB's w500 fixes the width only. Center the complete image
			// on the smallest 2:3 canvas so titles at the edges survive.
			unit := max((w+1)/2, (h+2)/3)
			pw, ph := 2*unit, 3*unit
			if !validDimensions(pw, ph) {
				return nil, fmt.Errorf("poster canvas too large: %dx%d", pw, ph)
			}
			canvas := image.NewRGBA(image.Rect(0, 0, pw, ph))
			draw.Draw(canvas, canvas.Bounds(), image.Black, image.Point{}, draw.Src)
			offset := image.Pt((pw-w)/2, (ph-h)/2)
			draw.Draw(canvas, image.Rectangle{Min: offset, Max: offset.Add(img.Bounds().Size())}, img, img.Bounds().Min, draw.Over)
			img = canvas
		} else if format == "jpeg" {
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
