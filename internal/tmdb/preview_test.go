package tmdb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mediaflow/internal/database"
)

func TestPreviewSlowPosterSharedWithinBatch(t *testing.T) {
	c, api, source := mockClient(t)
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "preview.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	var hits atomic.Int32
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(3 * time.Second):
				t.Error("poster request was not canceled")
				return
			}
		}
		api.ServeHTTP(w, r)
	}))
	defer slow.Close()
	c.images = slow.URL + "/img"
	batch := PreviewBatch{requestTimeout: 300 * time.Millisecond}
	var phase string
	for _, file := range []string{"Show.2020.S01E01.mkv", "Show.2020.S01E02.mkv"} {
		child := batch.WithProgress(ctx, func(step string) { phase = step })
		p, err := c.PreparePreview(child, db, filepath.Join(source, file))
		if err == nil || p != nil || !strings.Contains(err.Error(), "请求超时") || !strings.Contains(phase, "海报") || strings.Contains(err.Error(), "test-secret") {
			t.Fatal(phase, err)
		}
	}
	if hits.Load() != 1 {
		t.Fatal("same failed poster was requested repeatedly", hits.Load())
	}
	if files, err := os.ReadDir(c.tempDir); err != nil || len(files) > 0 {
		t.Fatal("preview left staging files", files, err)
	}
	// A manual retry starts a fresh batch. Preserve successful catalogue lookups.
	retry := new(PreviewBatch)
	p, err := c.PreparePreview(retry.WithProgress(ctx, nil), db, filepath.Join(source, "Show.2020.S01E02.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 3 || api.count("/3/search/tv") != 1 {
		t.Fatal("retry failed to reuse successful metadata", hits.Load())
	}
	if series, err := db.SeriesList(ctx); err != nil || len(series) > 0 {
		t.Fatal(series, err)
	}
}

func TestPreviewDoesNotRetainFailureForNormalRequests(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if _, err := w.Write([]byte(`{"id":123}`)); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	c, _, _ := mockClient(t)
	c.api = server.URL
	batch := new(PreviewBatch)
	var v struct {
		ID int `json:"id"`
	}
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if err := c.request(batch.WithProgress(ctx, nil), "/tv/123", nil, &v); err == nil {
			t.Fatal("expected HTTP 503")
		}
	}
	if err := c.request(ctx, "/tv/123", nil, &v); err != nil || v.ID != 123 || calls.Load() != 2 {
		t.Fatal("normal query affected by preview", err, v, calls.Load())
	}
}
