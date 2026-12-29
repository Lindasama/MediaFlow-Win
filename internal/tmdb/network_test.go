package tmdb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mediaflow/internal/config"
)

type probeTransport func(*http.Request) (*http.Response, error)

func (f probeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func probeResponse(code int, data string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), ContentLength: int64(len(data)), Body: io.NopCloser(strings.NewReader(data))}
}

func TestReadRetriesReplayQueryAndCancel(t *testing.T) {
	c, err := NewLookup(config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	var body string
	var calls int
	c.clients["bangumi"].Transport = probeTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		if err = r.Body.Close(); err != nil {
			t.Fatal(err)
		}
		if calls == 1 {
			body = string(raw)
		}
		if r.Method != "POST" || body == "" || string(raw) != body || r.Header.Get("Content-Type") != "application/json" {
			t.Fatal("lost POST body on replay")
		}
		switch calls {
		case 1:
			return nil, context.DeadlineExceeded
		case 2:
			return nil, io.ErrUnexpectedEOF
		}
		return probeResponse(200, `{"id":253}`), nil
	})
	var dest struct{ ID int }
	var phases []string
	ctx := new(PreviewBatch).WithProgress(context.Background(), func(s string) { phases = append(phases, s) })
	if err = c.animeJSON(ctx, "bangumi", c.bangumi+"/search", map[string]string{"keyword": "test"}, &dest); err != nil || dest.ID != 253 || calls != 3 || !strings.Contains(strings.Join(phases, ","), "网络重试 2/2") {
		t.Fatal(dest, err, phases, calls)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx = new(PreviewBatch).WithProgress(ctx, func(msg string) {
		if strings.Contains(msg, "重试") {
			cancel()
		}
	})
	calls = 0
	c.clients["tmdb"].Transport = probeTransport(func(*http.Request) (*http.Response, error) { calls++; return nil, io.EOF })
	if _, err = c.download(ctx, c.api, 512); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal("cancellation ignored", err, calls)
	}
}

func TestReadRetryBoundaryAndRedaction(t *testing.T) {
	for _, tc := range []struct{ status, retries, attempts int }{{401, 2, 1}, {429, 2, 1}, {503, 2, 1}, {408, 1, 2}, {504, 0, 1}, {0, 0, 1}, {0, 1, 2}} {
		c, err := NewLookup(config.Config{NetworkRetries: &tc.retries})
		if err != nil {
			t.Fatal(err)
		}
		var calls int
		c.clients["tmdb"].Transport = probeTransport(func(*http.Request) (*http.Response, error) {
			calls++
			if tc.status == 0 {
				return nil, io.EOF
			}
			return probeResponse(tc.status, "proxy-secret"), nil
		})
		_, err = c.download(context.Background(), c.api+"?api_key=test-secret", 1024)
		if err == nil || strings.Contains(err.Error(), "secret") || calls != tc.attempts {
			t.Fatal(tc, err, calls)
		}
	}
}

func TestPreviewRetriesWithinBudget(t *testing.T) {
	c, err := NewLookup(config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			select {
			case <-r.Context().Done():
			case <-time.After(4 * time.Second):
				t.Error("first request never canceled")
			}
			return
		}
		if _, err := io.WriteString(w, "ok"); err != nil {
			t.Error(err)
		}
	}))
	defer origin.Close()
	ctx := (&PreviewBatch{requestTimeout: 3 * time.Second}).WithProgress(context.Background(), nil)
	start := time.Now()
	b, err := c.download(ctx, origin.URL, 16)
	if err != nil || string(b) != "ok" || calls.Load() != 2 || time.Since(start) > 3200*time.Millisecond {
		t.Fatal(string(b), err, calls.Load(), time.Since(start))
	}
}

func TestDistinctProxiesAndArtwork(t *testing.T) {
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, image.NewRGBA(image.Rect(0, 0, 12, 18)), nil); err != nil {
		t.Fatal(err)
	}
	var hits [3]atomic.Int32
	route := func(i int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits[i].Add(1)
			if strings.HasSuffix(r.URL.Path, ".jpg") {
				if _, err := w.Write(jpegData.Bytes()); err != nil {
					t.Error(err)
				}
			} else if _, err := io.WriteString(w, "{}"); err != nil {
				t.Error(err)
			}
		}))
	}
	shared, custom, origin := route(0), route(1), route(2)
	defer shared.Close()
	defer custom.Close()
	defer origin.Close()
	c, err := NewLookup(config.Config{Proxy: shared.URL, ProviderProxies: map[string]string{"bangumi": custom.URL, "anilist": "direct"}})
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range []string{"tmdb", "bangumi", "anilist"} {
		req, err := http.NewRequest(http.MethodGet, origin.URL+"/metadata", nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = c.fetch(req, p, p, 1024); err != nil {
			t.Fatal(err)
		}
		if _, err = c.artwork(context.Background(), origin.URL+"/poster.jpg", true, p); err != nil {
			t.Fatal(err)
		}
		if hits[i].Load() != 2 {
			t.Fatal(p, hits[i].Load())
		}
	}
}

func TestProbeUsesFixedTargetsAndNoSecrets(t *testing.T) {
	zero := 0
	c, err := NewLookup(config.Config{TMDBKey: "test-secret", NetworkRetries: &zero})
	if err != nil {
		t.Fatal(err)
	}
	c.clients["tmdb"].Transport = probeTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.themoviedb.org":
			if r.URL.Query().Get("api_key") != "test-secret" || r.URL.Path != "/3/tv/13916" {
				t.Fatal("unexpected API target")
			}
			return probeResponse(200, `{"id":13916,"poster_path":"/poster.jpg"}`), nil
		case "image.tmdb.org":
			if r.URL.RawQuery != "" || r.URL.Path != "/t/p/w500/poster.jpg" {
				t.Fatal("secret in image request or wrong path")
			}
			return nil, errors.New("test-secret in proxy response")
		}
		t.Fatal("invalid probe target")
		return nil, io.EOF
	})
	result := c.diagnose(context.Background(), "tmdb", "custom")
	raw, err := json.Marshal(result)
	if err != nil || bytes.Contains(raw, []byte("test-secret")) || result.API.State != "ok" || result.Artwork.State != "failed" {
		t.Fatal(result, err)
	}
}
