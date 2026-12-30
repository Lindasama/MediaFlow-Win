package server

import (
	"encoding/json"
	"strings"
	"testing"
)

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
