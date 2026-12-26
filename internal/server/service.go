package server

import (
	"errors"
	"net/http"

	"mediaflow/internal/config"
)

// Serialize lifecycle changes with settings saves. The service loop owns
// shutdown, draining requests and closing SQLite before reopening the listener.
func (a *App) service(w http.ResponseWriter, r *http.Request) {
	var cmd struct {
		Action  string `json:"action"`
		Confirm bool   `json:"confirm"`
	}
	if !decode(w, r, &cmd) {
		return
	}
	if !cmd.Confirm || (cmd.Action != "restart" && cmd.Action != "shutdown") {
		fail(w, 400, errors.New("需要明确确认重启或关闭服务"))
		return
	}
	a.configured.Lock()
	defer a.configured.Unlock()
	select {
	case <-a.Changed:
		fail(w, 409, errors.New("正在重载或关闭服务"))
		return
	default:
	}
	if cmd.Action == "restart" {
		c, err := config.Load(a.dir)
		if err != nil {
			fail(w, 409, err)
			return
		}
		if c.ListenAddress() != a.cfg.ListenAddress() {
			fail(w, 409, errors.New("监听地址已变化，请先通过系统设置保存"))
			return
		}
		a.NextConfig = c
	} else {
		a.Shutdown = true
	}
	respond(w, http.StatusAccepted, object{"action": cmd.Action})
	close(a.Changed)
}
