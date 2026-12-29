package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"mediaflow/internal/config"
	"mediaflow/internal/tmdb"
)

func TestDiagnosticDraftAndPrivacy(t *testing.T) {
	a := testApp(t)
	const endpoint = "/api/metadata/diagnose"
	before := request(t, a, "GET", "/api/settings", "", 200)
	request(t, a, "POST", endpoint, `{"provider":"other"}`, 400)
	request(t, a, "POST", endpoint, `{"provider":"tmdb","url":"http://localhost/"}`, 400)
	invalid := request(t, a, "POST", endpoint, `{"provider":"bangumi","proxy":"http://secret@127.0.0.1:99999"}`, 400)
	if strings.Contains(invalid, "secret") {
		t.Fatal("proxy credentials in response")
	}
	missing := request(t, a, "POST", endpoint, `{"provider":"tmdb","direct":true}`, 200)
	if !strings.Contains(missing, `"state":"skipped"`) || !strings.Contains(missing, `"route":"direct"`) {
		t.Fatal(missing)
	}
	var count atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.Method != "CONNECT" || r.Host != "api.themoviedb.org:443" {
			t.Error("unexpected target")
		}
		http.Error(w, "private proxy text", 407)
	}))
	defer proxy.Close()
	payload := `{"provider":"tmdb","tmdb_api_key":"private-key","provider_proxies":{"tmdb":"` + proxy.URL + `"}}`
	body := request(t, a, "POST", endpoint, payload, 200)
	var result tmdb.Diagnosis
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, "private") || strings.Contains(body, proxy.URL) || count.Load() != 1 || result.Route != "custom" || result.API.State != "failed" || result.Artwork.State != "skipped" || !strings.Contains(result.API.Message, "HTTP 407") {
		t.Fatal(body, count.Load())
	}
	a.diagnosing.Store("tmdb", true)
	request(t, a, "POST", endpoint, payload, 409)
	a.diagnosing.Delete("tmdb")
	if request(t, a, "GET", "/api/settings", "", 200) != before {
		t.Fatal("diagnostic persisted temporary config")
	}
	stats, err := a.db.Stats(context.Background())
	if err != nil || stats.Queue != 0 || stats.Active != 0 {
		t.Fatal(stats, err)
	}
}

func TestSaveNetworkSettings(t *testing.T) {
	a := testApp(t)
	var c config.Config
	if err := json.Unmarshal([]byte(request(t, a, "GET", "/api/settings", "", 200)), &c); err != nil || c.NetworkRetries == nil || *c.NetworkRetries != 2 {
		t.Fatal(err)
	}
	c.Proxy = "http://127.0.0.1:9999"
	c.ProviderProxies = map[string]string{"bangumi": "direct", "anilist": "socks5://localhost:1234"}
	*c.NetworkRetries = 0
	body, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	request(t, a, "PUT", "/api/settings", string(body), 200)
	reloaded, err := config.Load(a.dir)
	if err != nil || reloaded.RetryCount() != 0 || reloaded.ProxyFor("tmdb") != c.Proxy || reloaded.ProxyFor("anilist") != c.ProviderProxies["anilist"] || reloaded.ProxyFor("bangumi") != "" {
		t.Fatal("incorrect saved proxy settings", err)
	}
}
