package qbittorrent

import (
	"context"
	"encoding/json"
	"mediaflow/internal/config"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestDownloadTrackingReadOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "[Aster] Show S01E02.mkv")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.RequestURI() {
		case "POST /api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "fake", Path: "/"})
			if _, err := w.Write([]byte("Ok.")); err != nil {
				t.Error(err)
			}
		case "GET /api/v2/torrents/info?filter=all":
			if err := json.NewEncoder(w).Encode([]torrent{{Name: "Show", Content: path, Progress: 0.5, State: "downloading", Added: 1234}, {Name: "Seed", Content: filepath.Join(dir, "Show S01E01.mkv"), Progress: 1, State: "uploading"}, {Name: "Else", Content: filepath.Join(filepath.Dir(dir), "else.mkv")}}); err != nil {
				t.Error(err)
			}
		default:
			t.Error("unexpected action", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	list, err := Tracking(context.Background(), config.Config{SourcePaths: []string{dir}, QBMode: "webui_auto", QBURL: srv.URL, QBUsername: "user", QBPassword: "test", AnimeDownloads: true})
	if err != nil || len(list) != 2 || list[0].Episode != 2 || list[0].Ready || !list[1].Ready || list[0].Added != 1234 || list[0].Group != "Aster" {
		t.Fatal(list, err)
	}
}
