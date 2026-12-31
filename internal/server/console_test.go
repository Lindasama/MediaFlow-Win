package server

import (
	"bytes"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublicTabIconAndLogin(t *testing.T) {
	a := testApp(t)
	for _, page := range []string{"/", "/login.html"} {
		if !strings.Contains(request(t, a, "GET", page, "", 200), `rel="icon" type="image/png" href="/favicon.png"`) {
			t.Fatal(page)
		}
	}
	a.cfg.LANEnabled = true
	for _, path := range []string{"/favicon.png", "/favicon.ico"} {
		r := httptest.NewRequest("GET", "http://127.0.0.1:8080"+path, nil)
		r.RemoteAddr = "127.0.0.1:12345"
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" {
			t.Fatal(w.Code)
		}
		if _, err := png.Decode(bytes.NewReader(w.Body.Bytes())); err != nil {
			t.Fatal(err)
		}
	}
	request(t, a, "GET", "/api/seasons", "", 401)
}

func TestEmbyCheckDraftIsolated(t *testing.T) {
	a := testApp(t)
	root := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("X-Emby-Token") != "test-secret" {
			t.Error("unexpected Emby request")
		}
		switch r.URL.Path {
		case "/emby/Library/VirtualFolders":
			if err := json.NewEncoder(w).Encode([]map[string][]string{{"Locations": {root}}}); err != nil {
				t.Error(err)
			}
		case "/emby/Environment/DirectoryContents":
			if r.URL.Query().Get("Path") != root {
				t.Error("unexpected folder")
			}
			http.Error(w, "private test-secret", 500)
		default:
			t.Error("unexpected endpoint")
		}
	}))
	defer srv.Close()
	body, err := json.Marshal(map[string]string{"emby_url": srv.URL, "emby_api_key": "test-secret", "target_type": "local", "local_root": root, "library_layout": "merged"})
	if err != nil {
		t.Fatal(err)
	}
	reply := request(t, a, "POST", "/api/emby/check", string(body), 200)
	if strings.Contains(reply, "test-secret") || !strings.Contains(reply, "无法读取") || strings.Contains(reply, "AMovies") || a.cfg.EmbyURL != "" {
		t.Fatal("wrong draft report")
	}
	request(t, a, "POST", "/api/records/1/emby", `{"path":"invalid"}`, 400)
	request(t, a, "POST", "/api/records/1/emby", "{}", 409)
}

func TestConsoleSourcesAndEmbeddedPages(t *testing.T) {
	a := testApp(t)
	a.cfg.SourcePaths = []string{"D:\\Inbox"}
	a.cfg.QBMode = "webui_preview"
	a.cfg.Targets = map[string]string{"Serial": "D:\\Media"}
	a.cfg.QBPassword = "test-password"
	a.cfg.TMDBKey = "test-secret"
	a.cfg.QBURL = "http://download.invalid"
	text := request(t, a, "GET", "/api/sources", "", 200)
	var src struct {
		Paths   []string          `json:"paths"`
		Targets map[string]string `json:"targets"`
		Mode    string            `json:"mode"`
	}
	if err := json.Unmarshal([]byte(text), &src); err != nil {
		t.Fatal(err)
	}
	if len(src.Paths) != 1 || src.Paths[0] != a.cfg.SourcePaths[0] || src.Targets["Serial"] != a.cfg.Targets["Serial"] || src.Mode != a.cfg.QBMode {
		t.Fatal(text)
	}
	for _, key := range []string{a.cfg.Token, a.cfg.QBPassword, a.cfg.QBURL, a.cfg.TMDBKey} {
		if key != "" && strings.Contains(text, key) {
			t.Fatal("sensitive configuration in source overview")
		}
	}
	page := request(t, a, "GET", "/", "", 200)
	if strings.Contains(page, "<!--{template") || !strings.Contains(page, "下载来源") || !strings.Contains(page, "Windows 托盘图标") {
		t.Fatal("incomplete page")
	}
	for _, s := range []string{"/pages/tasks.js", "/services/api.js", "/styles/workspace.css", "/styles/responsive.css", "/components/navigation.js"} {
		if !strings.Contains(page, s) || request(t, a, "GET", s, "", 200) == "" {
			t.Fatal("missing asset", s)
		}
	}
}
