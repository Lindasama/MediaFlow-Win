package server

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"

	"mediaflow/internal/config"
	"mediaflow/internal/parser"
	"mediaflow/internal/scheduler"
)

func (a *App) settings(w http.ResponseWriter, r *http.Request) {
	c := a.cfg
	n := c.RetryCount()
	c.NetworkRetries = &n
	c.LANKey = ""
	if !localConsole(r) {
		c.DataAllowlist = nil
	}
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
	c.Hybrid, c.ConfigHash, c.AppDir = a.cfg.Hybrid, a.cfg.ConfigHash, a.dir
	// An omitted list (including older clients) keeps the existing policy.
	// Only a local operator may explicitly replace it or clear it with [].
	if c.DataAllowlist == nil {
		c.DataAllowlist = a.cfg.DataAllowlist
	} else if !localConsole(r) {
		fail(w, 403, errors.New("数据管理白名单仅可在部署机上通过 127.0.0.1 设置"))
		return
	}
	if !a.dataAllowed(r) && (c.CacheMB != a.cfg.CacheMB || c.BackupHours != a.cfg.BackupHours || c.BackupKeep != a.cfg.BackupKeep || c.BackupDays != a.cfg.BackupDays) {
		fail(w, 403, errors.New("当前 IP 未加入数据管理白名单，不能更改缓存和自动备份设置"))
		return
	}
	if !localConsole(r) && (c.ShareMode != a.cfg.ShareMode || c.SharePath != a.cfg.SharePath || c.Protect != a.cfg.Protect || c.Tray != a.cfg.Tray) {
		fail(w, 403, errors.New("托盘、共享目录与凭据保护仅可在部署机设置"))
		return
	}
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
	if c.Hybrid {
		c.AssignRoots(a.cfg)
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
	if c, err = c.Commit(a.dir); err != nil {
		fail(w, 500, err)
		return
	}
	if !c.Hybrid {
		if err = a.db.SaveSettings(r.Context(), values); err != nil {
			fail(w, 500, errors.Join(err, a.cfg.Save(a.dir)))
			return
		}
	}
	a.Next = next
	a.NextConfig = c
	respond(w, 200, object{"port": c.Port, "saved": true})
	close(a.Changed)
}
