package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"sort"
	"time"

	"mediaflow/internal/deploy"
)

type trayStatus struct {
	State   string `json:"state"`
	Message string `json:"message"`
}

func (a *App) trayInfo() trayStatus {
	if !a.cfg.Tray {
		return trayStatus{State: "off"}
	}
	if p := a.trayState.Load(); p != nil {
		return *p
	}
	return trayStatus{State: "starting"}
}
func (a *App) RunTray(ctx context.Context) {
	if !deploy.Desktop() {
		a.trayState.Store(&trayStatus{State: "service", Message: "Windows 服务没有桌面托盘，请以桌面模式运行。"})
		return
	}
	err := deploy.Tray(ctx, a.cfg.Port, func(e error) {
		if e == nil {
			a.trayState.Store(&trayStatus{State: "ready"})
			return
		}
		a.trayState.Store(&trayStatus{State: "retrying", Message: e.Error()})
	})
	if err != nil && ctx.Err() == nil {
		a.trayState.Store(&trayStatus{State: "error", Message: err.Error()})
		a.db.Notify("托盘", "warning", err.Error())
	}
}

type device struct {
	ID      string    `json:"id"`
	Expires time.Time `json:"expires"`
	IP      string    `json:"ip"`
	Current bool      `json:"current"`
}

func (s *loginState) devices(r *http.Request, revoke string) ([]device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := ""
	if c, err := r.Cookie(sessionCookie); err == nil {
		current = c.Value
	}
	result := []device{}
	found := false
	for token, expires := range s.sessions {
		digest := sha256.Sum256([]byte(token))
		id := fmt.Sprintf("%x", digest[:16])
		if !time.Now().Before(expires) || id == revoke {
			if id == revoke && token == current {
				return nil, errors.New("请通过退出登录关闭当前会话")
			}
			delete(s.sessions, token)
			delete(s.peers, token)
			if id == revoke {
				found = true
			}
			continue
		}
		result = append(result, device{id, expires, s.peers[token], token == current})
	}
	if revoke != "" && !found {
		return nil, errors.New("会话已失效")
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Expires.After(result[j].Expires) })
	return result, nil
}
func (a *App) admin(w http.ResponseWriter, r *http.Request) {
	if !localConsole(r) {
		fail(w, 403, errors.New("部署维护仅限本机"))
		return
	}
	ctx := r.Context()
	var revoke string
	switch r.URL.Path {
	case "/api/admin/diagnostics":
		stats, err := a.db.Stats(ctx)
		if err != nil {
			fail(w, 500, err)
			return
		}
		respond(w, 200, object{"version": deploy.Version, "go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH, "tray_state": a.trayInfo().State, "at": time.Now(), "stats": stats, "paused": a.Paused(), "hybrid": a.cfg.Hybrid, "source_count": len(a.cfg.SourcePaths), "target_count": len(a.cfg.Targets), "rule_count": len(a.cfg.Rules), "webui": a.cfg.WebUI(), "lan": a.cfg.LANEnabled, "resume": a.cfg.Resume, "metadata": a.cfg.MetadataOrder(), "backup_hours": a.cfg.BackupHours})
		return
	case "/api/admin/update":
		info, err := deploy.Check(ctx)
		if err != nil {
			fail(w, 502, err)
			return
		}
		respond(w, 200, info)
		return
	case "/api/admin/install":
		a.install(w, r)
		return
	case "/api/admin/startup":
		var in struct{ Enabled *bool }
		if !decode(w, r, &in) {
			return
		}
		if in.Enabled == nil {
			fail(w, 400, errors.New("缺少启用状态"))
			return
		}
		if _, err := deploy.Startup(in.Enabled); err != nil {
			fail(w, 409, err)
			return
		}
	case "/api/admin/revoke":
		var in struct{ ID string }
		if !decode(w, r, &in) {
			return
		}
		revoke = in.ID
		if len(revoke) != 32 {
			fail(w, 400, errors.New("会话编号无效"))
			return
		}
	case "/api/admin/status":
	default:
		fail(w, 404, errors.New("无效操作"))
		return
	}
	sessions, err := a.auth.devices(r, revoke)
	if err != nil {
		fail(w, 409, err)
		return
	}
	desktop := deploy.Desktop()
	mode := "服务模式"
	startup := false
	warning := ""
	if desktop {
		mode = "Windows 桌面"
		startup, err = deploy.Startup(nil)
		if err != nil {
			warning = err.Error()
		}
	}
	respond(w, 200, object{"mode": mode, "desktop": desktop, "tray_status": a.trayInfo(), "version": deploy.Version, "sessions": sessions, "startup": startup, "startup_error": warning})
}
func (a *App) install(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Version string
		Confirm bool
	}
	if !decode(w, r, &in) {
		return
	}
	if !in.Confirm || in.Version == "" {
		fail(w, 400, errors.New("请明确确认升级版本"))
		return
	}
	if !a.configured.TryLock() {
		fail(w, 409, errors.New("请等待其他维护操作完成"))
		return
	}
	defer a.configured.Unlock()
	select {
	case <-a.Changed:
		fail(w, 409, errors.New("正在重启"))
		return
	default:
	}
	idle := func() bool {
		stats, err := a.db.Stats(r.Context())
		return err == nil && stats.Active == 0 && a.Paused() && !a.queue.LibraryStatus().Running
	}
	if !idle() {
		fail(w, 409, errors.New("请暂停队列，等待任务完成"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 24*time.Second)
	defer cancel()
	pkg, err := deploy.Stage(ctx, a.dir, in.Version, a.cfg.SourcePaths)
	if err != nil {
		fail(w, 409, err)
		return
	}
	if !idle() {
		fail(w, 409, errors.New("状态已变化，请暂停队列再试"))
		return
	}
	backup, err := a.createBackup(ctx)
	if err != nil {
		fail(w, 409, err)
		return
	}
	a.Upgrade = pkg
	a.Shutdown = true
	respond(w, 202, object{"backup": backup.ID, "accepted": true})
	close(a.Changed)
}
