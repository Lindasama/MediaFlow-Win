package qbittorrent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

type captures struct{ files []database.Source }

func TestPartialPackAndUnsafePaths(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Pack")
	first := filepath.Join(dir, "Show.E01.mkv")
	fixture(t, first, 10)
	fixture(t, filepath.Join(dir, "Show.E03.mkv"), 9)
	priority, size := 1, int64(10)
	entry := func(name string) torrentFile {
		return torrentFile{Name: name, Progress: 1, Priority: &priority, Size: &size}
	}
	entries := []torrentFile{entry("Pack/Show.E01.mkv"), entry("Pack/Show.E02.mkv"), entry("Pack/Show.E03.mkv")}
	ctx := context.Background()
	files, err := completedFiles(ctx, dir, root, entries)
	if err == nil || !strings.Contains(err.Error(), "E02") || !strings.Contains(err.Error(), "E03") || len(files) != 1 || files[0].Path != first {
		t.Fatal(files, err)
	}
	for _, bad := range []string{"../outside.mkv", "Pack/../../other.mkv", "/absolute.mkv", "C:/drive.mkv"} {
		if got, err := completedFiles(ctx, dir, root, append(entries, entry(bad))); err == nil || len(got) > 0 {
			t.Fatal(bad, got, err)
		}
	}
	hash := strings.Repeat("a", 40)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data any
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "demo", Path: "/"})
			w.WriteHeader(204)
			return
		case "/api/v2/torrents/info":
			data = []torrent{{Hash: hash, Name: "Pack", State: "stoppedUP", Progress: 1, Content: "/data/Pack", Category: "tv"}}
		case "/api/v2/torrents/files":
			data = entries
		default:
			t.Error(r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if err := json.NewEncoder(w).Encode(data); err != nil {
			t.Error(err)
		}
	}))
	defer remote.Close()
	cfg := config.Config{QBMode: "webui_auto", QBRemoteRoot: "/data", QBURL: remote.URL, QBUsername: "test", QBPassword: "secret", SourcePaths: []string{root}, Categories: []string{"tv"}}
	progress := 0
	res, err := PollProgress(ctx, cfg, func(n, total int, name string) {
		if total != 1 || n != progress || n == 1 && name != "Pack" {
			t.Errorf("invalid progress: %d/%d %s", n, total, name)
		}
		progress++
	})
	if progress != 2 {
		t.Fatal(progress)
	}
	if err != nil || res.Failed != 0 || res.Partial != 1 || len(res.Warnings) != 1 || len(res.Files) != 1 || res.Files[0].Path != first || res.Files[0].Category != "tv" {
		t.Fatal(res, err)
	}
}

func (c *captures) Discover(_ context.Context, files []database.Source) (int64, error) {
	c.files = append(c.files, files...)
	return int64(len(files)), nil
}
func fixture(t *testing.T, path string, size int64) {
	t.Helper()
	native, err := parser.Native(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(native), 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(native)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(size); err != nil {
		t.Error(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
}
func hook(t *testing.T, h http.Handler, n Notification, status int) string {
	t.Helper()
	data, err := json.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, WebhookPath, bytes.NewReader(data)))
	if w.Code != status {
		t.Fatalf("expected %d, got %d: %s", status, w.Code, w.Body.String())
	}
	return w.Body.String()
}

func TestLocalWebhook(t *testing.T) {
	root, app := t.TempDir(), t.TempDir()
	c := config.Config{Token: "secret", Categories: []string{"电影"}, SourcePaths: []string{root}}
	db, err := database.Open(context.Background(), filepath.Join(app, "records.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	h := Handler(c, app, db)
	n := Notification{Path: root, Category: "电影"}
	hook(t, h, n, 401)
	n.Token = c.Token
	n.Category = "games"
	if hook(t, h, n, 200) != "" {
		t.Fatal("ignored category should have empty body")
	}
	n.Category = "电影"
	n.Path = t.TempDir()
	hook(t, h, n, 403)
	n.Path = root
	path := filepath.Join(root, strings.Repeat("a", 120), strings.Repeat("b", 120), "A & B (2023).MKV")
	fixture(t, path, minVideoSize+1)
	fixture(t, filepath.Join(root, "edge.mp4"), minVideoSize)
	fixture(t, filepath.Join(root, "other.mkv.!qB"), minVideoSize+1)
	files, err := Scan(context.Background(), root)
	want := []database.Source{{Path: path, Size: minVideoSize + 1}}
	if err != nil || !reflect.DeepEqual(files, want) {
		t.Fatal(err, files)
	}
	if body := hook(t, h, n, 200); !strings.Contains(body, `"detected":1`) {
		t.Fatal(body)
	}
	n.Path = path
	if body := hook(t, h, n, 200); !strings.Contains(body, `"detected":0`) {
		t.Fatal(body)
	}
	if files, err = Scan(context.Background(), root); err != nil || !reflect.DeepEqual(files, want) {
		t.Fatal("source changed", err, files)
	}
	for _, bad := range []string{"{", "{}{}", `{"token":"secret","extra":1}`, strings.Repeat(" ", 1<<20) + "{}"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", WebhookPath, strings.NewReader(bad)))
		if w.Code != 400 {
			t.Fatal(w.Code)
		}
	}
}

func TestAnimeNotifications(t *testing.T) {
	app, root := t.TempDir(), t.TempDir()
	c, err := config.LoadOrCreate(app)
	if err != nil {
		t.Fatal(err)
	}
	c.SourcePaths = []string{root}
	fixture(t, filepath.Join(root, "Show.E23.mkv"), minVideoSize+1)
	fixture(t, filepath.Join(root, "Extras", "SP04.mkv"), minVideoSize+2)
	fixture(t, filepath.Join(root, "Show.OVA02.mkv"), minVideoSize+1)
	for _, category := range []string{"ani-rss", "", "Ani-RSS"} {
		n := Notification{Token: c.Token, Category: category, Path: root}
		store := new(captures)
		hook(t, Handler(c, app, store), n, 200)
		if len(store.files) != 2 {
			t.Fatal(store.files)
		}
		disabled := c
		disabled.AnimeDownloads = false
		hook(t, Handler(disabled, app, store), n, 200)
		if len(store.files) != 2 {
			t.Fatal("ignored category submitted")
		}
	}
}

func TestWebUI(t *testing.T) {
	root := t.TempDir()
	content := filepath.Join(root, "Show")
	episode := filepath.Join(content, "01.ts")
	fixture(t, episode, 1024)
	hash := strings.Repeat("a", 40)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			user := r.FormValue("username")
			if r.Method != "POST" || (user != "user" && user != "user204") || r.FormValue("password") != "&pass" {
				http.Error(w, "bad login", 403)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "session", Path: "/"})
			if user == "user204" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if _, err := w.Write([]byte("Ok.")); err != nil {
				t.Error(err)
			}
		case "/api/v2/torrents/files":
			cookie, err := r.Cookie("SID")
			if err != nil || cookie.Value != "session" || r.Method != "GET" || r.URL.Query().Get("hash") != hash {
				http.Error(w, "bad query", 403)
				return
			}
			if _, err = w.Write([]byte(`[{"name":"Show/01.ts","progress":1,"size":1024},{"name":"Show/Extras/SP04.mkv","progress":1},{"name":"Show/02.ts","progress":0.99},{"name":"Show/03.mp4","priority":0,"progress":1},{"name":"Show/a.txt","progress":1}]`)); err != nil {
				t.Error(err)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer remote.Close()
	c := config.Config{Token: "secret", Categories: []string{"tv"}, QBURL: remote.URL, QBUsername: "user", QBPassword: "&pass"}
	store := new(captures)
	app := t.TempDir()
	h := Handler(c, app, store)
	n := Notification{Token: c.Token, Category: "tv", Path: content, Root: content}
	hook(t, h, n, 400)
	n.Hash = hash
	hook(t, h, n, 200)
	if !reflect.DeepEqual(store.files, []database.Source{{Path: episode, Size: 1024, Category: "tv"}}) {
		t.Fatal(store.files)
	}
	modern := c
	modern.QBUsername = "user204"
	other := new(captures)
	hook(t, Handler(modern, app, other), n, 200)
	if !reflect.DeepEqual(other.files, store.files) {
		t.Fatal(other.files)
	}
	c.QBPassword = "wrong"
	hook(t, Handler(c, app, store), n, 502)
	if len(store.files) != 1 {
		t.Fatal("unexpected fallback")
	}
	for _, name := range []string{"../x.mp4", "/x.mp4", "C:/x.ts", "Show/../x.mp4"} {
		if _, err := locate(content, root, name, false); err == nil {
			t.Fatal("accepted", name)
		}
	}
}
