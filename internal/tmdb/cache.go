package tmdb

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Keys include the full API path (including series ID and season number)
// and language. Concurrent readers share one load and may cancel independently.
type responseCache struct {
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
		if e.expires.IsZero() || e.expires.After(now) {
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

	data, err := load()
	c.mu.Lock()
	defer c.mu.Unlock()
	e.data, e.err = data, err
	close(e.ready)
	if err != nil {
		delete(c.entries, key)
		return nil, err, false
	}
	e.expires = time.Now().Add(6 * time.Hour)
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
