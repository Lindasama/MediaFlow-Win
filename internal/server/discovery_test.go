package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

func TestScanPreviewAndDismiss(t *testing.T) {
	a := testApp(t)
	ctx := context.Background()
	root := t.TempDir()
	a.cfg.SourcePaths = []string{root}
	video := func(name string) string {
		native, err := parser.Native(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(native), 0700); err != nil {
			t.Fatal(err)
		}
		file, err := os.Create(native)
		if err != nil {
			t.Fatal(err)
		}
		if err := file.Truncate(51 << 20); err != nil {
			t.Error(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		return native
	}
	first := video("Show.E23.mkv")
	video("Extras/SP04.mkv")
	video("Show.NCOP02.mp4")
	video("MENU.mkv")
	video("cover.jpg")
	var p scanPlan
	read := func() {
		if err := json.Unmarshal([]byte(request(t, a, "GET", "/api/scan/preview", "", 200)), &p); err != nil {
			t.Fatal(err)
		}
	}
	read()
	if p.Count != 1 || len(p.Items) != 4 || p.Version == "" {
		t.Fatal(p)
	}
	if items, err := a.db.Pending(ctx); err != nil || len(items) != 0 {
		t.Fatal(items, err)
	}
	video("Show.E24.mkv")
	request(t, a, "POST", "/api/scan?version="+p.Version, "", 409)
	read()
	if n := request(t, a, "POST", "/api/scan?version="+p.Version, "", 200); !strings.Contains(n, `"detected":2`) {
		t.Fatal(n)
	}
	if err := a.db.Transition(ctx, 1, database.Detected, database.Scraping, ""); err != nil {
		t.Fatal(err)
	}
	if err := a.db.Transition(ctx, 1, database.Scraping, database.ManualReview, "review"); err != nil {
		t.Fatal(err)
	}
	const api = "/api/review/dismiss"
	if body := request(t, a, "GET", "/api/records?view=review", "", 200); !strings.Contains(body, `"episode":23`) || !strings.Contains(body, `"title":"Show"`) {
		t.Fatal("missing episode suggestion", body)
	}
	for _, ids := range []string{"[]", "[0]", "[1,1]", "[1,2]"} {
		request(t, a, "POST", api, `{"ids":`+ids+"}", 409)
	}
	if r, err := a.db.Record(ctx, 1); err != nil || r.Status != database.ManualReview {
		t.Fatal(r, err)
	}
	if err := a.db.Transition(ctx, 2, database.Detected, database.Failed, "unidentified"); err != nil {
		t.Fatal(err)
	}
	request(t, a, "POST", api, `{"ids":[1,2]}`, 200)
	read()
	if p.Count != 0 {
		t.Fatal(p)
	}
	if info, err := os.Stat(first); err != nil || info.Size() != 51<<20 {
		t.Fatal("source changed", err)
	}
	files := []database.Source{{Path: filepath.Join(root, "Show.E23.mkv"), Size: 51 << 20}}
	for _, fn := range []func(context.Context, []database.Source) (int64, error){a.db.Discover, a.db.DiscoverScan} {
		if n, err := fn(ctx, files); err != nil || n != 0 {
			t.Fatal(n, err)
		}
	}
	files[0].Size++
	if n, err := a.db.Discover(ctx, files); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

func consoleRequest(t *testing.T, a *App, host, peer, method, path, body string, session *http.Cookie, status int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "http://"+host+":8080"+path, strings.NewReader(body))
	r.RemoteAddr = net.JoinHostPort(peer, "4567")
	r.Header.Set("X-MediaFlow", "console")
	r.Header.Set("X-Forwarded-For", "192.168.1.21, 127.0.0.1")
	r.Header.Set("X-Real-IP", "192.168.1.21")
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("192.168.1.10"), Port: 8080}))
	if session != nil {
		r.AddCookie(session)
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s: %d want %d", host, path, w.Code, status)
	}
	return w
}

func TestLANAccess(t *testing.T) {
	a := testApp(t)
	const host, peer = "192.168.1.10", "192.168.1.21"
	call := func(host, peer, method, path, body string, session *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		return consoleRequest(t, a, host, peer, method, path, body, session, status)
	}
	call(host, peer, "GET", "/", "", nil, 403)
	c := a.cfg
	c.LANEnabled = true
	makeSettings := func(pass string) string {
		data, err := json.Marshal(struct {
			config.Config
			Password string `json:"lan_password"`
		}{c, pass})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	request(t, a, "PUT", "/api/settings", makeSettings("short"), 400)
	const password = "Test-login-123!"
	request(t, a, "PUT", "/api/settings", makeSettings(password), 200)
	saved, err := config.Load(a.dir)
	if err != nil || !saved.LANEnabled || strings.Contains(saved.LANKey, password) || saved.ListenAddress() != "0.0.0.0:8080" {
		t.Fatal("bad login settings", err)
	}
	a, err = New(a.dir, saved, a.db, a.queue)
	if err != nil {
		t.Fatal(err)
	}
	if w := call(host, peer, "GET", "/", "", nil, 303); w.Header().Get("Location") != "/login.html" {
		t.Fatal("login page missing")
	}
	call(host, peer, "GET", "/login.html", "", nil, 200)
	call(host, peer, "GET", "/api/settings", "", nil, 401)
	call(host, peer, "POST", "/api/service", `{"action":"shutdown","confirm":true}`, nil, 401)
	call(host, peer, "POST", "/api/login", `{"username":"admin","password":"wrong"}`, nil, 401)
	w := call(host, peer, "POST", "/api/login", `{"username":"admin","password":"Test-login-123!"}`, nil, 200)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("invalid session cookie")
	}
	session := cookies[0]
	call(host, peer, "GET", "/api/data/status", "", session, 403)
	call(host, peer, "GET", "/api/backups", "", session, 403)
	call("127.0.0.1", peer, "GET", "/", "", session, 403)
	call("192.168.1.22", peer, "GET", "/", "", session, 403)
	call(host, "203.0.113.1", "GET", "/", "", session, 403)
	call(host, peer, "POST", "/api/webhook/qb", "", session, 403)
	for _, path := range []string{"/", "/api/lan", "/api/settings", "/api/dashboard"} {
		body := call(host, peer, "GET", path, "", session, 200).Body.String()
		if strings.Contains(body, saved.LANKey) || strings.Contains(body, password) {
			t.Fatal("login secret exposed")
		}
	}
	call(host, peer, "POST", "/api/logout", "", session, 200)
	call(host, peer, "GET", "/api/settings", "", session, 401)
	call(host, peer, "POST", "/api/service", `{"action":"restart","confirm":true}`, session, 401)
}

func TestServiceCommands(t *testing.T) {
	for _, action := range []string{"restart", "shutdown"} {
		a := testApp(t)
		request(t, a, "POST", "/api/service", `{"action":"shutdown"}`, 400)
		request(t, a, "POST", "/api/service", `{"action":"other","confirm":true}`, 400)
		body := `{"action":"` + action + `","confirm":true}`
		request(t, a, "POST", "/api/service", body, 202)
		select {
		case <-a.Changed:
		default:
			t.Fatal("no lifecycle signal")
		}
		if a.Shutdown != (action == "shutdown") {
			t.Fatal("wrong command")
		}
		request(t, a, "POST", "/api/service", body, 409)
	}
}
