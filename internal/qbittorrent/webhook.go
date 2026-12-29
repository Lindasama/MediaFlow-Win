// Package qbittorrent handles completed-download notifications.
package qbittorrent

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

const WebhookPath = "/api/webhook/qb"

type Notification struct {
	Path     string `json:"path"`
	Root     string `json:"root"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Hash     string `json:"hash"`
	Token    string `json:"token"`
}

type Recorder interface {
	Discover(context.Context, []database.Source) (int64, error)
}

func allowed(path, dir string, roots []string) bool {
	if dir != "" && parser.Within(path, dir) {
		return false
	}
	for _, root := range roots {
		if parser.Within(root, path) {
			return true
		}
	}
	return len(roots) == 0
}

func ApplyRules(c config.Config, files []database.Source) []database.Source {
	if len(c.Rules) == 0 {
		return files
	}
	out := make([]database.Source, 0, len(files))
	for _, f := range files {
		if c.MatchRule(f.Path, f.Category, f.Size).Action != "ignore" {
			out = append(out, f)
		}
	}
	return out
}
func accepted(c config.Config, raw string) bool {
	category := strings.TrimSpace(raw)
	return c.AnimeDownloads && (category == "" || strings.EqualFold(category, "ani-rss")) || slices.Contains(c.Categories, category)
}

func Handler(c config.Config, dir string, store Recorder) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+WebhookPath, func(w http.ResponseWriter, r *http.Request) {
		var notice Notification
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&notice); err != nil || dec.Decode(new(any)) != io.EOF {
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		if c.Token == "" || subtle.ConstantTimeCompare([]byte(c.Token), []byte(notice.Token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if c.WebUI() || !accepted(c, notice.Category) {
			w.WriteHeader(http.StatusOK)
			return
		}
		path, err := parser.Absolute(notice.Path)
		if err != nil {
			http.Error(w, "invalid path", http.StatusBadRequest)
			return
		}
		if !allowed(path, dir, c.SourcePaths) {
			http.Error(w, "source not allowed", http.StatusForbidden)
			return
		}
		var files []database.Source
		ctx := r.Context()
		if c.QBUsername != "" {
			if _, err = hex.DecodeString(notice.Hash); err != nil || (len(notice.Hash) != 40 && len(notice.Hash) != 64) {
				http.Error(w, "invalid torrent hash", http.StatusBadRequest)
				return
			}
			root := ""
			if notice.Root != "" {
				root, err = parser.Absolute(notice.Root)
				if err != nil {
					http.Error(w, "invalid root", http.StatusBadRequest)
					return
				}
			}
			remote, cancel := context.WithTimeout(ctx, 4*time.Second)
			entries, fetchErr := fetchFiles(remote, c, notice.Hash)
			cancel()
			if fetchErr != nil {
				log.Printf("qBittorrent WebUI: %v", fetchErr)
				http.Error(w, "qBittorrent query failed", http.StatusBadGateway)
				return
			}
			files, err = completedFiles(ctx, path, root, entries)
			if err != nil && len(files) > 0 {
				log.Printf("qBittorrent 部分文件已跳过: %v", err)
				err = nil
			}
		} else {
			files, err = Scan(ctx, path)
		}
		if err != nil {
			log.Printf("discover source: %v", err)
			if errors.Is(err, context.Canceled) {
				return
			}
			http.Error(w, "source discovery failed", http.StatusInternalServerError)
			return
		}
		for i, file := range files {
			files[i].Category = notice.Category
			if parser.Within(filepath.Dir(file.Path), dir) {
				http.Error(w, "application directory overlaps downloads", http.StatusForbidden)
				return
			}
		}
		count, err := store.Discover(ctx, ApplyRules(c, files))
		if err != nil {
			log.Printf("record files: %v", err)
			http.Error(w, "database write failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err = json.NewEncoder(w).Encode(map[string]int64{"detected": count}); err != nil {
			log.Printf("webhook response: %v", err)
		}
	})
	return mux
}
