package tmdb

import (
	"context"
	"errors"
	"sync"
	"time"
)

// A batch lives only for one preview or one confirmation. Keep failed
// requests out of the normal metadata cache and out of subsequent retries.
type PreviewBatch struct {
	mu             sync.Mutex
	failed         map[string]previewFailure
	requestTimeout time.Duration
}
type previewFailure struct {
	err error
	at  time.Time
}
type previewKey struct{}
type previewStep struct {
	batch  *PreviewBatch
	report func(string)
}

func (b *PreviewBatch) WithProgress(ctx context.Context, report func(string)) context.Context {
	return context.WithValue(ctx, previewKey{}, previewStep{b, report})
}

func ReportPreview(ctx context.Context, phase string) {
	if p, ok := ctx.Value(previewKey{}).(previewStep); ok && p.report != nil {
		p.report(phase)
	}
}

func (b *PreviewBatch) timeout() time.Duration {
	if b.requestTimeout > 0 {
		return b.requestTimeout
	}
	return 8 * time.Second
}

func (b *PreviewBatch) load(ctx context.Context, key string, load func() ([]byte, error)) ([]byte, error) {
	b.mu.Lock()
	prior, ok := b.failed[key]
	b.mu.Unlock()
	if ok && time.Since(prior.at) < time.Minute {
		return nil, prior.err
	}
	data, err := load()
	if err != nil && ctx.Err() == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		b.mu.Lock()
		if b.failed == nil {
			b.failed = make(map[string]previewFailure)
		}
		if len(b.failed) < 512 || ok {
			b.failed[key] = previewFailure{err, time.Now()}
		}
		b.mu.Unlock()
	}
	return data, err
}
