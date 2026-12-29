package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/scheduler"
)

const maxBackupSize = 512 << 20

var backupName = regexp.MustCompile(`^(?:auto-)?[0-9]{8}-[0-9]{6}-[0-9a-f]{16}\.mfb$`)

type backupInfo struct {
	ID   string    `json:"id"`
	At   time.Time `json:"at"`
	Size int64     `json:"size"`
}

func backupFolder(dir string, c config.Config, create bool) (string, error) {
	folder, err := parser.LocalRoot(filepath.Join(dir, "MediaFlow.Backups"))
	if err != nil {
		return "", err
	}
	for _, root := range c.SourcePaths {
		if parser.Within(root, folder) || parser.Within(folder, root) {
			return "", errors.New("备份目录与下载源目录重叠")
		}
	}
	if create {
		if _, err = parser.ReadPath(dir); err != nil {
			return "", err
		}
		native, err := parser.Native(folder)
		if err != nil {
			return "", err
		}
		if err = os.Mkdir(native, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return parser.ReadPath(folder)
}

func (a *App) createBackup(ctx context.Context) (backupInfo, error) {
	return a.writeBackup(ctx, false)
}
func (a *App) writeBackup(ctx context.Context, automatic bool) (backupInfo, error) {
	var info backupInfo
	folder, err := backupFolder(a.dir, a.cfg, true)
	if err != nil {
		return info, err
	}
	snap, err := a.db.Snapshot(ctx, a.cfg)
	if err != nil {
		return info, err
	}
	sealed, err := snap.Config.SealConfig()
	if err != nil {
		return info, err
	}
	data, err := json.Marshal(struct {
		database.Snapshot
		Config json.RawMessage
	}{snap, sealed})
	if err != nil {
		return info, err
	}
	if len(data)+65 > maxBackupSize {
		return info, errors.New("备份超过 512 MiB 上限")
	}
	var suffix [8]byte
	if _, err = rand.Read(suffix[:]); err != nil {
		return info, err
	}
	now := time.Now()
	name := fmt.Sprintf("%s-%x.mfb", now.Format("20060102-150405"), suffix)
	if automatic {
		name = "auto-" + name
	}
	target, err := parser.AppFile(filepath.Join(folder, name))
	if err != nil {
		return info, err
	}
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return info, err
	}
	if _, err = fmt.Fprintf(f, "%x\n", sha256.Sum256(data)); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return info, errors.Join(err, os.Remove(target))
	}
	return backupInfo{name, now, int64(65 + len(data))}, nil
}

func (a *App) readBackup(name string) (database.Snapshot, error) {
	var snap database.Snapshot
	if !backupName.MatchString(name) {
		return snap, errors.New("无效的备份编号")
	}
	folder, err := backupFolder(a.dir, a.cfg, false)
	if err != nil {
		return snap, err
	}
	path, err := parser.AppFile(filepath.Join(folder, name))
	if err != nil {
		return snap, err
	}
	f, err := os.Open(path)
	if err != nil {
		return snap, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBackupSize+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return snap, err
	}
	if len(data) <= 65 || len(data) > maxBackupSize || fmt.Sprintf("%x\n", sha256.Sum256(data[65:])) != string(data[:65]) {
		return snap, errors.New("备份大小或校验值异常")
	}
	var wire struct {
		database.Snapshot
		Config json.RawMessage
	}
	if err = json.Unmarshal(data[65:], &wire); err != nil {
		return snap, err
	}
	snap = wire.Snapshot
	if snap.Config, err = config.OpenConfig(wire.Config); err != nil {
		return snap, err
	}
	if snap.Version != 1 {
		return snap, errors.New("无法读取该版本备份")
	}
	// Do not change how the operator signs in or which interfaces are exposed.
	c := &snap.Config
	c.Protect = a.cfg.Protect
	c.DataAllowlist = a.cfg.DataAllowlist
	c.Port, c.LANEnabled, c.LANKey, c.Token, c.AppDir = a.cfg.Port, a.cfg.LANEnabled, a.cfg.LANKey, a.cfg.Token, a.dir
	if err = c.Validate(a.dir); err != nil {
		return snap, err
	}
	if _, err = backupFolder(a.dir, *c, false); err != nil {
		return snap, err
	}
	if _, err = scheduler.New(*c, a.db); err != nil {
		return snap, err
	}
	return snap, nil
}

func (a *App) backups(w http.ResponseWriter, r *http.Request) {
	if !a.dataAllowed(r) {
		fail(w, 403, errors.New("当前 IP 未加入数据管理白名单"))
		return
	}
	if r.PathValue("id") != "" && !localConsole(r) {
		fail(w, 403, errors.New("恢复备份仅可在部署机上操作"))
		return
	}
	a.configured.Lock()
	defer a.configured.Unlock()
	select {
	case <-a.Changed:
		fail(w, 409, errors.New("服务正在重新加载"))
		return
	default:
	}
	if r.Method == http.MethodGet {
		list := []backupInfo{}
		folder, err := backupFolder(a.dir, a.cfg, false)
		if err == nil {
			entries, e := os.ReadDir(folder)
			if e != nil {
				fail(w, 500, e)
				return
			}
			for _, item := range entries {
				if !item.Type().IsRegular() || !backupName.MatchString(item.Name()) {
					continue
				}
				st, e := item.Info()
				if e != nil {
					fail(w, 500, e)
					return
				}
				if st.Mode().IsRegular() {
					list = append(list, backupInfo{item.Name(), st.ModTime(), st.Size()})
				}
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			fail(w, 500, err)
			return
		}
		sort.Slice(list, func(i, j int) bool { return list[i].At.After(list[j].At) })
		respond(w, 200, object{"items": list})
		return
	}
	var req struct {
		Confirm bool `json:"confirm"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !req.Confirm {
		fail(w, 400, errors.New("请明确确认本地备份或恢复"))
		return
	}
	if id := r.PathValue("id"); id != "" {
		if !a.queue.Paused() || a.queue.LibraryStatus().Running {
			fail(w, 409, errors.New("请先暂停队列并等待任务完成"))
			return
		}
		snap, err := a.readBackup(id)
		if err != nil {
			fail(w, 409, err)
			return
		}
		if _, err = a.db.Snapshot(r.Context(), a.cfg); err != nil {
			fail(w, 409, err)
			return
		}
		a.restore = &snap
		a.NextConfig = a.cfg
		respond(w, 202, object{"accepted": true})
		close(a.Changed)
		return
	}
	info, err := a.createBackup(r.Context())
	if err != nil {
		fail(w, 409, err)
		return
	}
	a.db.Notify("备份", "info", "已创建本地备份 "+info.ID)
	respond(w, 201, info)
}

// ApplyRestore runs only after draining workers and HTTP requests. Always
// snapshot the final live state, including any just-completed requests.
func (a *App) ApplyRestore(ctx context.Context, sessionErr error) error {
	if a.restore == nil && a.relocation == nil {
		return sessionErr
	}
	if sessionErr == nil && a.cfg.Hybrid {
		current, err := config.Load(a.dir)
		if err != nil {
			sessionErr = err
		} else if current.ConfigHash != a.cfg.ConfigHash {
			sessionErr = errors.New("配置已发生变化，请重新启动后再操作")
		}
	}
	if sessionErr == nil && a.relocation != nil {
		req := a.relocation
		p, snap, err := a.db.Relocate(ctx, a.cfg, req.Root, req.To)
		if err != nil {
			sessionErr = err
		} else if p.Version != req.Version {
			sessionErr = errors.New("下载历史有变化，请重新预演")
		} else {
			a.restore = &snap
		}
	}
	if sessionErr == nil {
		var safety backupInfo
		safety, sessionErr = a.createBackup(ctx)
		if sessionErr == nil {
			sessionErr = a.db.Restore(ctx, *a.restore)
			if sessionErr == nil {
				message := "已恢复数据库，恢复前快照 "
				if a.relocation != nil {
					message = "下载目录已重绑，迁移前快照 "
				}
				a.db.Notify("备份", "info", message+safety.ID)
				return nil
			}
		}
	}
	a.db.Notify("备份", "error", "恢复未完成，请核对当前状态。"+sessionErr.Error())
	return sessionErr
}
