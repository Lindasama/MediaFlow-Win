package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/parser"
	"mediaflow/internal/tmdb"
	"mediaflow/internal/transfer"
)

func (a *App) diagnose(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Provider  string            `json:"provider"`
		Proxy     *string           `json:"proxy"`
		Overrides map[string]string `json:"provider_proxies"`
		Key       *string           `json:"tmdb_api_key"`
		Direct    bool              `json:"direct"`
	}
	if !decode(w, r, &input) {
		return
	}
	if !config.ValidProvider(input.Provider) {
		fail(w, 400, errors.New("未知的诊断来源"))
		return
	}
	cfg := a.cfg
	if input.Proxy != nil {
		cfg.Proxy = *input.Proxy
	}
	if input.Overrides != nil {
		cfg.ProviderProxies = input.Overrides
	}
	if input.Key != nil {
		cfg.TMDBKey = *input.Key
	}
	if _, busy := a.diagnosing.LoadOrStore(input.Provider, true); busy {
		fail(w, 409, errors.New("该数据源正在诊断，请稍后再试"))
		return
	}
	defer a.diagnosing.Delete(input.Provider)
	result, err := tmdb.Diagnose(r.Context(), cfg, input.Provider, input.Direct)
	if err != nil {
		fail(w, 400, err)
		return
	}
	respond(w, 200, result)
}

func (a *App) libraryPlan(w http.ResponseWriter, r *http.Request) {
	var req transfer.LibraryRequest
	if !decode(w, r, &req) {
		return
	}
	if err := req.Validate(); err != nil {
		fail(w, 400, err)
		return
	}
	if a.engine == nil || a.queue.LibraryStatus().Running {
		fail(w, 409, errors.New("请先配置媒体库或等待当前操作完成"))
		return
	}
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		fail(w, 500, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 110*time.Second)
	defer cancel()
	plan, err := a.engine.PlanLibrary(ctx, a.db, req)
	if err != nil {
		fail(w, 409, err)
		return
	}
	respond(w, 200, plan)
}

func (a *App) libraryJob(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		respond(w, 200, a.queue.LibraryStatus())
	case http.MethodDelete:
		if err := a.queue.CancelLibrary(r.URL.Query().Get("id")); err != nil {
			fail(w, 409, err)
			return
		}
		respond(w, 202, a.queue.LibraryStatus())
	case http.MethodPost:
		var req transfer.LibraryRequest
		if !decode(w, r, &req) {
			return
		}
		if err := req.Validate(); err != nil {
			fail(w, 400, err)
			return
		}
		if !req.Confirm || len(req.Version) != 64 {
			fail(w, 400, errors.New("请先预览并确认操作"))
			return
		}
		a.configured.Lock()
		defer a.configured.Unlock()
		select {
		case <-a.Changed:
			fail(w, 409, errors.New("服务正在重载"))
			return
		default:
		}
		job, err := a.queue.StartLibrary(req)
		if err != nil {
			fail(w, 409, err)
			return
		}
		respond(w, 202, job)
	}
}

func (a *App) testMapping(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Path     string           `json:"path"`
		Mappings []config.Mapping `json:"mappings"`
		Remote   string           `json:"remote"`
		Sources  []string         `json:"sources"`
	}
	if !decode(w, r, &v) {
		return
	}
	c := config.Config{SourcePaths: v.Sources, QBMappings: v.Mappings, QBRemoteRoot: v.Remote}
	if err := c.ValidateMappings(); err != nil {
		fail(w, 400, err)
		return
	}
	path, rule, err := c.ResolveDownload(v.Path)
	if err != nil {
		fail(w, 400, err)
		return
	}
	for _, src := range v.Sources {
		root, err := parser.Absolute(src)
		if err == nil && parser.Within(root, path) {
			respond(w, 200, object{"path": path, "rule": rule, "root": root})
			return
		}
	}
	fail(w, 400, errors.New("结果不在下载源目录内"))
}

func (a *App) notifications(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		entries, err := a.db.Events(r.Context())
		if err != nil {
			fail(w, 500, err)
			return
		}
		respond(w, 200, object{"items": entries})
		return
	}
	var v struct {
		IDs []int64 `json:"ids"`
	}
	if !decode(w, r, &v) {
		return
	}
	retry := strings.HasSuffix(r.URL.Path, "/retry")
	if err := a.db.HandleEvents(r.Context(), v.IDs, retry); err != nil {
		fail(w, 409, err)
		return
	}
	if retry {
		a.queue.Wake()
	}
	respond(w, 200, object{"count": len(v.IDs)})
}

type libraryCheck struct {
	mu              sync.Mutex
	running, closed bool
	progress        int
	report          *transfer.Health
	problem         string
	cancel          context.CancelFunc
	done            chan struct{}
}

func (h *libraryCheck) close() {
	h.mu.Lock()
	h.closed = true
	done := h.done
	if h.running {
		h.cancel()
	}
	h.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (a *App) healthCheck(w http.ResponseWriter, r *http.Request) {
	h := &a.health
	h.mu.Lock()
	defer h.mu.Unlock()
	status := 200
	switch r.Method {
	case http.MethodPost:
		if a.engine == nil || h.running || h.closed {
			fail(w, 409, errors.New("媒体库未配置、体检正在进行或服务正在重启"))
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
		h.running, h.progress, h.problem, h.report, h.done, h.cancel = true, 0, "", nil, make(chan struct{}), cancel
		status = 202
		go func(done chan struct{}) {
			defer close(done)
			defer cancel()
			report, err := a.engine.CheckLibrary(ctx, a.db, func(n int) { h.mu.Lock(); h.progress = n; h.mu.Unlock() })
			if err == nil {
				level := "info"
				if report.Issues > 0 {
					level = "warning"
				}
				a.db.Notify("体检", level, fmt.Sprintf("已检查 %d 个文件，发现 %d 项需核对，其中空间不足 %d 项", report.Scanned, report.Issues, report.Counts["空间不足"]))
			} else if !errors.Is(err, context.Canceled) {
				a.db.Notify("体检", "error", err.Error())
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			h.running = false
			if err == nil {
				h.progress, h.report = report.Scanned, &report
			} else if errors.Is(err, context.Canceled) {
				h.problem = "本次体检已取消"
			} else {
				h.problem = err.Error()
			}
		}(h.done)
	case http.MethodDelete:
		if h.running {
			h.cancel()
		}
	}
	respond(w, status, object{"running": h.running, "current": h.progress, "report": h.report, "error": h.problem})
}
