package tmdb

import (
	"context"
	"errors"
	"mediaflow/internal/cache"
	"strings"
	"sync"
	"time"
)

// Keys include the full API path (including series ID and season number)
// and language. Concurrent readers share one load and may cancel independently.
type responseCache struct {
	disk    *cache.Disk
	mu      sync.Mutex
	entries map[string]*entry
	bytes   int
}

type entry struct {
	ready   chan struct{}
	data    []byte
	err     error
	expires time.Time
}

type refreshBroadcastKey struct{}

// Retry inconsistent metadata on the next maintenance cycle while sharing
// the current response across a burst of simultaneous episode scrapes.
func (c *responseCache) retrySoon(keys ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	deadline := time.Now().Add(time.Minute)
	for _, key := range keys {
		c.disk.Drop(key)
		if e := c.entries[key]; e != nil && e.expires.After(deadline) {
			e.expires = deadline
		}
	}
}

func (c *responseCache) get(ctx context.Context, key string, load func() ([]byte, error)) ([]byte, error) {
	for {
		data, err, shared := c.lookup(ctx, key, load)
		// A cancelled owner must not cancel the other episodes awaiting it.
		if shared && ctx.Err() == nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
			continue
		}
		return data, err
	}
}

func (c *responseCache) lookup(ctx context.Context, key string, load func() ([]byte, error)) ([]byte, error, bool) {
	if err := ctx.Err(); err != nil {
		return nil, err, false
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[string]*entry)
	}
	now := time.Now()
	if e := c.entries[key]; e != nil {
		if e.expires.IsZero() || (e.expires.After(now) && ctx.Value(refreshBroadcastKey{}) != true) {
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err(), false
			case <-e.ready:
				return e.data, e.err, true
			}
		}
		c.bytes -= len(e.data)
	}
	e := &entry{ready: make(chan struct{})}
	c.entries[key] = e
	c.mu.Unlock()

	var data []byte
	var expires time.Time
	var err error
	if ctx.Value(refreshBroadcastKey{}) != true {
		data, expires = c.disk.Read(key)
	}
	if data == nil {
		if p, ok := ctx.Value(previewKey{}).(previewStep); ok {
			data, err = p.batch.load(ctx, key, load)
		} else {
			data, err = load()
		}
		if err == nil {
			ttl := 6 * time.Hour
			if strings.HasPrefix(key, "art:") {
				ttl = 7 * 24 * time.Hour
			}
			expires = time.Now().Add(ttl)
			c.disk.Put(key, data, expires)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e.data, e.err = data, err
	close(e.ready)
	if err != nil {
		delete(c.entries, key)
		return nil, err, false
	}
	e.expires = expires
	c.bytes += len(data)
	for c.bytes > 64<<20 || len(c.entries) > 512 {
		oldest := ""
		for k, item := range c.entries {
			if !item.expires.IsZero() && (oldest == "" || item.expires.Before(c.entries[oldest].expires)) {
				oldest = k
			}
		}
		if oldest == "" {
			break
		}
		c.bytes -= len(c.entries[oldest].data)
		delete(c.entries, oldest)
	}
	return data, nil, false
}
