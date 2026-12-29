package config

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"mediaflow/internal/parser"
)

func TestNetworkProfiles(t *testing.T) {
	dir := t.TempDir()
	c, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	zero := 0
	c.Hybrid = true
	c.Proxy = "http://127.0.0.1:7788"
	c.ProviderProxies = map[string]string{"bangumi": "direct", "anilist": "socks5://user:proxy-secret@localhost:1080"}
	c.NetworkRetries = &zero
	c, err = c.Commit(dir)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if saved.RetryCount() != 0 || saved.ProxyFor("tmdb") != c.Proxy || saved.ProxyFor("bangumi") != "" || saved.ProxyFor("anilist") != c.ProviderProxies["anilist"] {
		t.Fatal("network settings changed on disk")
	}
	root, err := parser.StateRead(filepath.Join(dir, Filename), 1<<20)
	if err != nil || bytes.Contains(root, []byte("proxy-secret")) {
		t.Fatal("credentials outside credential profile", err)
	}
	for name, field := range map[string]string{"credentials": "provider_proxies", "preferences": "network_retries"} {
		path := filepath.Join(dir, "data", "profiles", saved.Revision, name+".json")
		raw, err := parser.StateRead(path, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		var part partData
		if err = decodeJSON(raw, &part); err != nil || part.Values[field] == nil {
			t.Fatal(name, err)
		}
		delete(part.Values, field)
		raw, err = json.Marshal(part)
		if err != nil {
			t.Fatal(err)
		}
		if err = parser.StateWrite(path, raw); err != nil {
			t.Fatal(err)
		}
	}
	legacy, err := Load(dir)
	if err != nil || legacy.RetryCount() != 2 || legacy.ProxyFor("anilist") != c.Proxy || legacy.ProxyFor("bangumi") != c.Proxy {
		t.Fatal("upgrade lost proxy", err)
	}
}

func TestNetworkValidation(t *testing.T) {
	for _, addr := range []string{"http://:1080", "file:///test", "http://host:65536", "http://host:0", "http://name:proxy-secret@host:bad", "http://host/path", "socks5://host:", "https://host?key=proxy-secret", "direct "} {
		c := Config{ProviderProxies: map[string]string{"tmdb": addr}}
		if err := c.ValidateNetwork(); err == nil || strings.Contains(err.Error(), "proxy-secret") {
			t.Fatal("invalid address accepted or leaked")
		}
	}
	for _, n := range []int{-1, 4} {
		if err := (Config{NetworkRetries: &n}).ValidateNetwork(); err == nil {
			t.Fatal("invalid retry count")
		}
	}
	if err := (Config{ProviderProxies: map[string]string{"other": "direct"}}).ValidateNetwork(); err == nil {
		t.Fatal("unknown provider")
	}
}
