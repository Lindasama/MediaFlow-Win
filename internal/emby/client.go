// Package emby batches local library refresh notifications after publication.
package emby

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/parser"
)

const DebounceWindow = 8 * time.Second

type Client struct {
	targets                       map[string]string
	OnBatch                       func(int, error)
	endpoint, token, root, prefix string
	http                          *http.Client
	window                        time.Duration
	mu                            sync.Mutex
	pending                       map[string]string
	first, last                   time.Time
	wake                          chan struct{}
	closed                        bool
}

func New(cfg config.Config) (*Client, error) {
	u, err := url.Parse(cfg.EmbyURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid Emby URL")
	}
	if strings.TrimSpace(cfg.EmbyKey) == "" || strings.ContainsAny(cfg.EmbyKey, "\r\n") {
		return nil, errors.New("invalid Emby API key")
	}
	root, err := cfg.LibraryRoot()
	if err != nil {
		return nil, fmt.Errorf("media root: %w", err)
	}
	prefix := root
	if cfg.EmbyPathPrefix != "" {
		prefix, err = parser.Absolute(cfg.EmbyPathPrefix)
		if err != nil {
			return nil, fmt.Errorf("Emby path prefix: %w", err)
		}
	}
	base := strings.TrimRight(cfg.EmbyURL, "/")
	if !strings.HasSuffix(strings.ToLower(base), "/emby") {
		base += "/emby"
	}
	targets, err := cfg.TargetRoots()
	if err != nil {
		return nil, err
	}
	return &Client{targets: targets, endpoint: base + "/Library/Media/Updated", token: cfg.EmbyKey, root: root, prefix: prefix,
		http:    &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		pending: make(map[string]string), wake: make(chan struct{}, 1), window: DebounceWindow}, nil
}

// Enqueue accepts Result.Library, the movie directory or the show's parent
// directory above all seasons. Never send a whole-library update.
func (c *Client) Enqueue(library string) error {
	path, err := parser.Absolute(library)
	if err != nil {
		return err
	}
	root, prefix := c.root, c.prefix
	for _, p := range c.targets {
		if !strings.EqualFold(p, c.root) && parser.Within(p, path) {
			root, prefix = p, p
			break
		}
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return errors.New("Emby update outside media library")
	}
	mapped, err := parser.Absolute(filepath.Join(prefix, rel))
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("Emby queue closed")
	}
	c.last = time.Now()
	if len(c.pending) == 0 {
		c.first = c.last
	}
	c.pending[strings.ToLower(mapped)] = mapped
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return nil
}

type update struct{ Path, UpdateType string }
type batch struct{ Updates []update }

func (c *Client) send(ctx context.Context, paths []string) (retry bool, err error) {
	body := batch{Updates: make([]update, 0, len(paths))}
	for _, p := range paths {
		body.Updates = append(body.Updates, update{Path: p, UpdateType: "Created"})
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Emby-Token", c.token)
	res, err := c.http.Do(req)
	if err != nil {
		return true, fmt.Errorf("Emby refresh: %w", err)
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	code := res.StatusCode
	if code < 200 || code >= 300 {
		return code == 408 || code == 429 || code >= 500, fmt.Errorf("Emby refresh HTTP %d", code)
	}
	return false, nil
}

// Run has one consumer. Network I/O never holds the producer lock. On shutdown
// perform one bounded flush, including a batch interrupted in flight.
func (c *Client) Run(ctx context.Context) error {
	var active []string
	var attempt int
	var next time.Time
	for {
		c.mu.Lock()
		if ctx.Err() != nil {
			c.closed = true
			for _, path := range active {
				c.pending[strings.ToLower(path)] = path
			}
			active = c.take()
			c.mu.Unlock()
			if len(active) == 0 {
				return nil
			}
			flush, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, err := c.send(flush, active)
			if c.OnBatch != nil {
				c.OnBatch(len(active), err)
			}
			return err
		}
		if len(active) == 0 {
			if len(c.pending) == 0 {
				c.mu.Unlock()
				select {
				case <-ctx.Done():
				case <-c.wake:
				}
				continue
			}
			next = c.last.Add(c.window)
			// Continuous downloads must not postpone the oldest directory forever.
			if limit := c.first.Add(2 * c.window); limit.Before(next) {
				next = limit
			}
		}
		if wait := time.Until(next); wait > 0 {
			c.mu.Unlock()
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
			case <-c.wake:
			case <-timer.C:
			}
			timer.Stop()
			continue
		}
		if len(active) == 0 {
			active = c.take()
		}
		c.mu.Unlock()
		// Let a bounded in-flight POST finish before draining shutdown work.
		// Cancelling a successful request before reading its response can
		// otherwise deliver the same batch again during the shutdown flush.
		retry, err := c.send(context.WithoutCancel(ctx), active)
		if err != nil && ctx.Err() != nil {
			continue
		}
		if c.OnBatch != nil && (err == nil || !retry || attempt >= 3) {
			c.OnBatch(len(active), err)
		}
		if err != nil {
			log.Printf("Emby batch (%d directories): %v", len(active), err)
			if retry && attempt < 3 {
				next = time.Now().Add(time.Second << attempt)
				attempt++
				continue
			}
		}
		active = nil
		attempt = 0
	}
}

// take requires c.mu.
func (c *Client) take() []string {
	paths := make([]string, 0, len(c.pending))
	for _, path := range c.pending {
		paths = append(paths, path)
	}
	clear(c.pending)
	sort.Strings(paths)
	return paths
}
