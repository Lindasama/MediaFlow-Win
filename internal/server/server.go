// Package server exposes the embedded local or authenticated LAN console.
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/deploy"
	"mediaflow/internal/qbittorrent"
	"mediaflow/internal/scheduler"
	"mediaflow/internal/tmdb"
	"mediaflow/internal/transfer"
	"mediaflow/web"
)

type App struct {
	trayState   atomic.Pointer[trayStatus]
	diagnosing  sync.Map
	relocation  *database.Relocation
	mirrored    int64
	health      libraryCheck
	restore     *database.Snapshot
	scans       scanJobs
	inspectFile func(context.Context, database.Source) (transfer.Preview, error)
	auth        loginState
	dataNets    []netip.Prefix
	Upgrade     *deploy.Package
	Shutdown    bool
	cfg         config.Config
	dir         string
	db          *database.Store
	queue       *scheduler.Scheduler
	tmdb        *tmdb.Client
	engine      *transfer.Engine
	mux         *http.ServeMux
	configured  sync.Mutex
	Changed     chan struct{}
	Next        net.Listener
	NextConfig  config.Config
}

func New(dir string, c config.Config, db *database.Store, q *scheduler.Scheduler) (*App, error) {
	a := &App{dir: dir, cfg: c, db: db, queue: q, mux: http.NewServeMux(), Changed: make(chan struct{})}
	var err error
	a.dataNets, err = c.DataNetworks()
	if err != nil {
		return nil, err
	}
	a.tmdb, err = tmdb.NewLookup(c)
	if err != nil {
		return nil, err
	}
	if a.cfg.Provider == "" {
		a.cfg.Provider = "tmdb"
	}
	if a.cfg.TargetType == "" {
		a.cfg.TargetType = "nas"
	}
	if c.Destination() != "" {
		a.engine, err = transfer.New(c)
		if err != nil {
			return nil, err
		}
	}
	m := a.mux
	m.HandleFunc("GET /login-background", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, web.Assets, "themes/studio-cel.png")
	})
	for _, path := range []string{"GET /favicon.png", "GET /favicon.ico"} {
		m.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Cache-Control", "public, max-age=86400")
			http.ServeContent(w, r, "favicon.png", time.Time{}, bytes.NewReader(deploy.LogoPNG()))
		})
	}
	for _, route := range []string{"GET /api/admin/status", "GET /api/admin/diagnostics", "POST /api/admin/revoke", "POST /api/admin/startup", "GET /api/admin/update", "POST /api/admin/install"} {
		m.HandleFunc(route, a.admin)
	}
	for _, route := range []string{"GET /api/data/status", "GET /api/data/export", "POST /api/data/check", "POST /api/data/cache", "POST /api/data/import", "POST /api/data/share", "POST /api/data/relocate"} {
		m.HandleFunc(route, a.manageData)
	}
	a.inspectFile = a.inspectCandidate
	m.HandleFunc("GET /api/exclusions", a.exclusions)
	m.HandleFunc("POST /api/exclusions/restore", a.restoreExclusions)
	m.HandleFunc("POST /api/scan/jobs", a.startScan)
	m.HandleFunc("GET /api/scan/jobs/{id}", a.scanStatus)
	m.HandleFunc("DELETE /api/scan/jobs/{id}", a.cancelScan)
	m.HandleFunc("POST /api/login", a.login)
	m.HandleFunc("POST /api/logout", a.logout)
	m.HandleFunc("POST /api/service", a.service)
	m.Handle("POST "+qbittorrent.WebhookPath, qbittorrent.Handler(c, dir, q))
	m.HandleFunc("GET /api/dashboard", a.dashboard)
	m.HandleFunc("GET /api/sources", a.sources)
	m.HandleFunc("GET /api/records", a.records)
	m.HandleFunc("GET /api/series", a.series)
	m.HandleFunc("GET /api/seasons", a.seasons)
	m.HandleFunc("POST /api/seasons/recheck", a.recheckSeason)
	m.HandleFunc("DELETE /api/series/{key}", a.forgetSeries)
	m.HandleFunc("PUT /api/series/{key}", a.editSeries)
	m.HandleFunc("GET /api/editions", a.editions)
	m.HandleFunc("POST /api/editions/{id}", a.changeEdition)
	m.HandleFunc("GET /api/records/{id}/poster", a.poster)
	m.HandleFunc("POST /api/records/{id}/emby", a.refreshEmby)
	m.HandleFunc("POST /api/emby/check", a.checkEmby)
	m.HandleFunc("POST /api/records/{id}/undo", a.undo)
	m.HandleFunc("POST /api/records/{id}/retry", a.retry)
	m.HandleFunc("POST /api/queue", a.pause)
	m.HandleFunc("POST /api/scan", a.scan)
	m.HandleFunc("GET /api/scan/preview", a.preview)
	m.HandleFunc("GET /api/tmdb/search", a.search)
	m.HandleFunc("GET /api/metadata/search", a.search)
	m.HandleFunc("POST /api/metadata/diagnose", a.diagnose)
	m.HandleFunc("POST /api/review/bind", a.bind)
	m.HandleFunc("POST /api/review/parse", a.parseReviewName)
	m.HandleFunc("POST /api/review/dismiss", a.dismiss)
	m.HandleFunc("POST /api/review/recognize", a.recognize)
	m.HandleFunc("GET /api/settings", a.settings)
	m.HandleFunc("GET /api/lan", a.lanInfo)
	m.HandleFunc("GET /api/tracking/downloads", a.downloads)
	m.HandleFunc("POST /api/rules/test", a.testRules)
	m.HandleFunc("PUT /api/settings", a.save)
	m.HandleFunc("GET /api/qb/command", a.command)
	m.HandleFunc("POST /api/qb/map", a.testMapping)
	m.HandleFunc("GET /api/health", a.healthCheck)
	m.HandleFunc("POST /api/library/plan", a.libraryPlan)
	m.HandleFunc("GET /api/library/jobs", a.libraryJob)
	m.HandleFunc("POST /api/library/jobs", a.libraryJob)
	m.HandleFunc("DELETE /api/library/jobs", a.libraryJob)
	m.HandleFunc("POST /api/health", a.healthCheck)
	m.HandleFunc("DELETE /api/health", a.healthCheck)
	m.HandleFunc("GET /api/notifications", a.notifications)
	m.HandleFunc("POST /api/notifications/read", a.notifications)
	m.HandleFunc("POST /api/notifications/retry", a.notifications)
	m.HandleFunc("GET /api/backups", a.backups)
	m.HandleFunc("POST /api/backups", a.backups)
	m.HandleFunc("POST /api/backups/{id}/restore", a.backups)
	index, err := web.Console()
	if err != nil {
		return nil, fmt.Errorf("assemble embedded console: %w", err)
	}
	m.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(index))
	})
	m.Handle("GET /", http.FileServer(http.FS(web.Assets)))
	return a, nil
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https://image.tmdb.org https://lain.bgm.tv https://lain.bangumi.tv https://s4.anilist.co https://s.anilist.co; object-src 'none'; frame-ancestors 'none'; base-uri 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if !a.authorize(w, r) {
		return
	}
	if r.URL.Path != qbittorrent.WebhookPath {
		origin := r.Header.Get("Origin")
		landing := r.Method == http.MethodGet && (r.URL.Path == "/" || r.URL.Path == "/login.html")
		if !landing && ((origin != "" && origin != "http://"+r.Host) || r.Header.Get("Sec-Fetch-Site") == "cross-site") {
			fail(w, 403, errors.New("拒绝跨站请求"))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasSuffix(r.URL.Path, "/poster") && r.Header.Get("X-MediaFlow") != "console" {
			fail(w, 403, errors.New("请通过控制台访问"))
			return
		}
	}
	a.mux.ServeHTTP(w, r)
}

type object = map[string]any

func (a *App) Paused() bool { return a.queue.Paused() }

func respond(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write JSON: %v", err)
	}
}
func fail(w http.ResponseWriter, code int, err error) { respond(w, code, object{"error": err.Error()}) }
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	var limit int64 = 1 << 20
	if r.URL.Path == "/api/data/import" {
		limit = 40 << 20
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil || dec.Decode(new(any)) != io.EOF {
		fail(w, 400, errors.New("JSON 数据格式或字段不正确"))
		return false
	}
	return true
}
func recordID(w http.ResponseWriter, r *http.Request) int64 {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		fail(w, 400, errors.New("无效任务编号"))
		return 0
	}
	return id
}
