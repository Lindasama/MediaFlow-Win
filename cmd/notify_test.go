package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mediaflow/internal/config"
	"mediaflow/internal/parser"
	"mediaflow/internal/qbittorrent"
)

func TestNotify(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	expected := qbittorrent.Notification{Path: filepath.Join(root, "A & B (电影).mkv"), Root: root, Name: "A & B (电影)", Category: "电影", Hash: strings.Repeat("f", 40), Token: "TEST_SECRET"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != qbittorrent.WebhookPath || r.Header.Get("Content-Type") != "application/json" {
			t.Error("unexpected request")
		}
		var got qbittorrent.Notification
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil || got != expected {
			t.Error(err, got)
		}
		w.WriteHeader(200)
	}))
	defer server.Close()
	data, err := json.Marshal(map[string]any{"port": server.Listener.Addr().(*net.TCPAddr).Port, "webhook_token": expected.Token})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := parser.Native(filepath.Join(dir, config.Filename))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(cfg, data, 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--path", expected.Path, "--root", root, "--name", expected.Name, "--category", expected.Category, "--hash", expected.Hash, "--token", expected.Token}
	if err = notify(dir, args); err != nil {
		t.Fatal(err)
	}
	native, err := parser.Native(dir)
	if err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(native); err != nil || len(entries) != 1 {
		t.Fatal("notify created files", entries, err)
	}
	server.Close()
	if err = notify(dir, args); err == nil {
		t.Fatal("missing connection error")
	}
	path, err := parser.Native(filepath.Join(dir, "notify_error.log"))
	if err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil || len(data) == 0 || strings.Contains(string(data), expected.Token) {
		t.Fatal("missing or unsafe log", err)
	}
}
