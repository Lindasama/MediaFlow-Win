// Package server exposes the embedded local or authenticated LAN console.
package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/qbittorrent"
	"mediaflow/internal/scheduler"
	"mediaflow/internal/tmdb"
	"mediaflow/internal/transfer"
	"mediaflow/web"
)

type App struct {
	auth       loginState
	Shutdown   bool
	cfg        config.Config
	dir        string
	db         *database.Store
	queue      *scheduler.Scheduler
	tmdb       *tmdb.Client
	engine     *transfer.Engine
	mux        *http.ServeMux
	configured sync.Mutex
	Changed    chan struct{}
	Next       net.Listener
	NextConfig config.Config
}

func New(dir string, c config.Config, db *database.Store, q *scheduler.Scheduler) (*App, error) {
	a := &App{dir: dir, cfg: c, db: db, queue: q, mux: http.NewServeMux(), Changed: make(chan struct{})}
	var err error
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
	m.HandleFunc("POST /api/login", a.login)
	m.HandleFunc("POST /api/logout", a.logout)
	m.HandleFunc("POST /api/service", a.service)
	m.Handle("POST "+qbittorrent.WebhookPath, qbittorrent.Handler(c, dir, q))
	m.HandleFunc("GET /api/dashboard", a.dashboard)
	m.HandleFunc("GET /api/records", a.records)
	m.HandleFunc("GET /api/series", a.series)
	m.HandleFunc("DELETE /api/series/{key}", a.forgetSeries)
	m.HandleFunc("GET /api/records/{id}/poster", a.poster)
	m.HandleFunc("POST /api/records/{id}/undo", a.undo)
	m.HandleFunc("POST /api/records/{id}/retry", a.retry)
	m.HandleFunc("POST /api/queue", a.pause)
	m.HandleFunc("POST /api/scan", a.scan)
	m.HandleFunc("GET /api/scan/preview", a.preview)
	m.HandleFunc("GET /api/tmdb/search", a.search)
	m.HandleFunc("GET /api/metadata/search", a.search)
	m.HandleFunc("POST /api/review/bind", a.bind)
	m.HandleFunc("POST /api/review/dismiss", a.dismiss)
	m.HandleFunc("POST /api/review/recognize", a.recognize)
	m.HandleFunc("GET /api/settings", a.settings)
	m.HandleFunc("GET /api/lan", a.lanInfo)
	m.HandleFunc("PUT /api/settings", a.save)
	m.HandleFunc("GET /api/qb/command", a.command)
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
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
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

func (a *App) dashboard(w http.ResponseWriter, r *http.Request) {
	stats, err := a.db.Stats(r.Context())
	if err != nil {
		fail(w, 500, err)
		return
	}
	respond(w, 200, object{"stats": stats, "progress": a.queue.Progress(), "paused": a.queue.Paused(), "metadata_order": a.cfg.MetadataOrder(),
		"qb_mode": a.cfg.QBMode, "qb_poll": a.queue.PollStatus(),
		"configured": a.engine != nil && a.cfg.MetadataReady(), "nas": a.cfg.NASRoot, "target_type": a.cfg.TargetType, "destination": a.cfg.Destination(), "provider": a.cfg.Provider, "metadata_ready": a.cfg.MetadataReady(), "emby": a.cfg.EmbyURL != "", "tmdb": a.cfg.TMDBKey != "", "scan_minutes": a.cfg.ScanMinutes})
}
func (a *App) records(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, size := 1, 20
	var pageErr, sizeErr error
	if q.Has("page") {
		page, pageErr = strconv.Atoi(q.Get("page"))
	}
	if q.Has("size") {
		size, sizeErr = strconv.Atoi(q.Get("size"))
	}
	if pageErr != nil || sizeErr != nil || page < 1 || page > 1000000 || size < 1 || size > 100 {
		fail(w, 400, errors.New("分页参数错误"))
		return
	}
	list, total, err := a.db.Records(r.Context(), q.Get("view"), q.Get("status"), q.Get("q"), page, size)
	if err != nil {
		fail(w, 400, err)
		return
	}
	result := object{"items": list, "total": total}
	if q.Get("view") == "review" {
		hints := make(map[int64]object)
		for _, item := range list {
			f, err := parser.ParseAnimeFilename(item.Source, a.cfg.Replacements)
			if errors.Is(err, parser.ErrAmbiguous) {
				continue
			}
			if err != nil {
				fail(w, 422, err)
				return
			}
			hints[item.ID] = object{"title": f.Title, "type": f.MediaType, "season": f.Season, "episode": f.Episode}
		}
		result["hints"] = hints
	}
	respond(w, 200, result)
}

func (a *App) scan(w http.ResponseWriter, r *http.Request) {
	if len(a.cfg.SourcePaths) == 0 {
		fail(w, 409, errors.New("请先在系统设置中添加源目录"))
		return
	}
	var n int64
	var err error
	if r.URL.Query().Has("version") {
		p, planErr := a.plan(r.Context())
		if planErr != nil {
			fail(w, 422, planErr)
			return
		}
		if p.Version != r.URL.Query().Get("version") {
			fail(w, 409, errors.New("候选文件已变化，请关闭后重新预览"))
			return
		}
		n, err = a.db.DiscoverScan(r.Context(), p.files)
		if n > 0 {
			a.queue.Wake()
		}
	} else {
		n, err = a.queue.Scan(r.Context())
	}
	if err != nil {
		fail(w, 422, err)
		return
	}
	respond(w, 200, object{"detected": n})
}
func (a *App) pause(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Paused *bool `json:"paused"`
	}
	if !decode(w, r, &p) {
		return
	}
	if p.Paused == nil {
		fail(w, 400, errors.New("需要队列状态"))
		return
	}
	a.queue.Pause(*p.Paused)
	respond(w, 200, object{"paused": a.queue.Paused()})
}
func (a *App) retry(w http.ResponseWriter, r *http.Request) {
	id := recordID(w, r)
	if id == 0 {
		return
	}
	if err := a.db.Transition(r.Context(), id, database.Failed, database.Detected, ""); err != nil {
		fail(w, 409, errors.New("只能重试失败任务"))
		return
	}
	a.queue.Wake()
	respond(w, 200, object{"ok": true})
}

func (a *App) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	provider := q.Get("provider")
	if r.URL.Path == "/api/tmdb/search" {
		provider = "tmdb"
	}
	if provider == "" {
		provider = a.cfg.Provider
	}
	if provider == "tmdb" && a.cfg.TMDBKey == "" {
		fail(w, 409, errors.New("请先设置 TMDB API Key"))
		return
	}
	results, err := a.tmdb.SearchProvider(r.Context(), provider, q.Get("type"), q.Get("q"), q.Get("by_id") == "true")
	if err != nil {
		fail(w, 422, err)
		return
	}
	respond(w, 200, results)
}
func (a *App) bind(w http.ResponseWriter, r *http.Request) {
	var b database.Binding
	if !decode(w, r, &b) {
		return
	}
	if err := a.db.Bind(r.Context(), b); err != nil {
		fail(w, 409, err)
		return
	}
	a.queue.Wake()
	respond(w, 200, object{"bound": len(b.IDs)})
}

func (a *App) recognize(w http.ResponseWriter, r *http.Request) {
	var b struct {
		IDs []int64 `json:"ids"`
	}
	if !decode(w, r, &b) {
		return
	}
	if !a.cfg.MetadataReady() {
		fail(w, 409, errors.New("请先配置刮削来源"))
		return
	}
	if err := a.db.RequeueReview(r.Context(), b.IDs); err != nil {
		fail(w, 409, err)
		return
	}
	a.queue.Wake()
	respond(w, 200, object{"queued": len(b.IDs)})
}

func (a *App) dismiss(w http.ResponseWriter, r *http.Request) {
	var b struct {
		IDs []int64 `json:"ids"`
	}
	if !decode(w, r, &b) {
		return
	}
	if err := a.db.Dismiss(r.Context(), b.IDs); err != nil {
		fail(w, 409, err)
		return
	}
	respond(w, 200, object{"dismissed": len(b.IDs)})
}

func (a *App) undo(w http.ResponseWriter, r *http.Request) {
	id := recordID(w, r)
	if id == 0 {
		return
	}
	if a.engine == nil {
		fail(w, 409, errors.New("尚未配置整理目标"))
		return
	}
	if err := a.engine.Undo(r.Context(), a.db, id); err != nil {
		fail(w, 409, err)
		return
	}
	respond(w, 200, object{"ok": true})
}
func (a *App) poster(w http.ResponseWriter, r *http.Request) {
	id := recordID(w, r)
	if id == 0 {
		return
	}
	if a.engine == nil {
		http.NotFound(w, r)
		return
	}
	f, err := a.engine.Poster(r.Context(), a.db, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer func() {
		if e := f.Close(); e != nil {
			log.Print(e)
		}
	}()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16<<20 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeContent(w, r, "poster.jpg", info.ModTime(), f)
}

func (a *App) series(w http.ResponseWriter, r *http.Request) {
	list, err := a.db.SeriesList(r.Context())
	if err != nil {
		fail(w, 500, err)
		return
	}
	respond(w, 200, list)
}

func (a *App) forgetSeries(w http.ResponseWriter, r *http.Request) {
	if err := a.db.ForgetSeries(r.Context(), r.PathValue("key")); err != nil {
		fail(w, 409, err)
		return
	}
	respond(w, 200, object{"ok": true})
}

func (a *App) settings(w http.ResponseWriter, r *http.Request) {
	c := a.cfg
	c.LANKey = ""
	respond(w, 200, c)
}
func (a *App) command(w http.ResponseWriter, r *http.Request) {
	exe, err := os.Executable()
	if err == nil {
		exe, err = parser.Absolute(exe)
	}
	if err != nil {
		fail(w, 500, err)
		return
	}
	cmd := fmt.Sprintf(`"%s" notify --path "%%F" --root "%%R" --name "%%N" --category "%%L" --hash "%%I" --token "%s"`, exe, a.cfg.Token)
	respond(w, 200, object{"command": cmd})
}

func (a *App) save(w http.ResponseWriter, r *http.Request) {
	a.configured.Lock()
	defer a.configured.Unlock()
	select {
	case <-a.Changed:
		fail(w, 409, errors.New("配置正在切换"))
		return
	default:
	}
	var input struct {
		config.Config
		Password string `json:"lan_password"`
	}
	if !decode(w, r, &input) {
		return
	}
	c := input.Config
	if err := a.configureAccess(r, &c, input.Password); err != nil {
		fail(w, 400, err)
		return
	}
	for i, path := range c.SourcePaths {
		normalized, err := parser.Absolute(path)
		if err != nil {
			fail(w, 400, err)
			return
		}
		c.SourcePaths[i] = normalized
	}
	if err := c.Validate(a.dir); err != nil {
		fail(w, 400, err)
		return
	}
	if _, err := scheduler.New(c, a.db); err != nil {
		fail(w, 400, err)
		return
	}
	values, err := c.Values()
	if err != nil {
		fail(w, 400, err)
		return
	}
	var next net.Listener
	if c.Port != a.cfg.Port {
		next, err = net.Listen("tcp4", c.ListenAddress())
		if err != nil {
			fail(w, 409, err)
			return
		}
	}
	defer func() {
		if next != nil && a.Next == nil {
			if e := next.Close(); e != nil {
				log.Print(e)
			}
		}
	}()
	if err = c.Save(a.dir); err != nil {
		fail(w, 500, err)
		return
	}
	if err = a.db.SaveSettings(r.Context(), values); err != nil {
		fail(w, 500, errors.Join(err, a.cfg.Save(a.dir)))
		return
	}
	a.Next = next
	a.NextConfig = c
	respond(w, 200, object{"port": c.Port, "saved": true})
	close(a.Changed)
}
