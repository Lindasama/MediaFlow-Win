package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mediaflow/internal/cache"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

const mirrorKey = database.MirrorKey
const maxPack = 16 << 20

func digest(data []byte) string   { return fmt.Sprintf("%x", sha256.Sum256(data)) }
func (a *App) mirrorPath() string { return filepath.Join(a.dir, "data", "series.json") }
func (a *App) mirrorState(ctx context.Context) (string, bool, error) {
	raw, err := parser.StateRead(a.mirrorPath(), maxPack)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	previous, err := a.db.Setting(ctx, mirrorKey)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", false, err
	}
	hash := digest(raw)
	return hash, hash != previous, nil
}

func (a *App) seriesJSON(ctx context.Context) ([]byte, error) {
	pack, err := a.db.Pack(ctx, a.cfg)
	if err != nil {
		return nil, err
	}
	raw, err := json.MarshalIndent(pack, "", "  ")
	if len(raw) > maxPack {
		return nil, errors.New("识别库超过 16 MiB，请使用完整备份")
	}
	return raw, err
}
func (a *App) syncMirror(ctx context.Context) error {
	rev, err := a.db.SeriesRevision(ctx)
	if err != nil || rev == a.mirrored {
		return err
	}
	previous, external, err := a.mirrorState(ctx)
	if err != nil {
		return err
	}
	if external {
		if a.mirrored != -1 {
			a.db.Notify("存储", "info", "series.json 已被外部修改，请在数据管理中预览导入")
		}
		a.mirrored = -1
		return nil
	}
	raw, err := a.seriesJSON(ctx)
	if err != nil {
		return err
	}
	if previous != digest(raw) {
		current, external, e := a.mirrorState(ctx)
		if e != nil {
			return e
		}
		if current != previous || external {
			return errors.New("识别库已被修改")
		}
		if err = parser.StateWrite(a.mirrorPath(), raw); err != nil {
			return err
		}
		if err = a.db.SaveSettings(ctx, map[string]string{mirrorKey: digest(raw)}); err != nil {
			return err
		}
	}
	a.mirrored = rev
	return nil
}

func (a *App) autoBackup(ctx context.Context) error {
	if a.cfg.BackupHours == 0 {
		return nil
	}
	const key = "backup:last"
	last, err := a.db.Setting(ctx, key)
	if err == nil {
		t, e := time.Parse(time.RFC3339, last)
		if e != nil {
			return e
		}
		if time.Since(t) < time.Duration(a.cfg.BackupHours)*time.Hour {
			return nil
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	info, err := a.writeBackup(ctx, true)
	if err != nil {
		return err
	}
	if err = a.db.SaveSettings(ctx, map[string]string{key: info.At.Format(time.RFC3339)}); err != nil {
		return err
	}
	a.db.Notify("备份", "info", "定时备份完成 "+info.ID)
	return a.pruneAutomatic(ctx, info)
}

// Only scheduled snapshots with our explicit prefix participate. Always keep the new one.
func (a *App) pruneAutomatic(ctx context.Context, current backupInfo) error {
	if a.cfg.BackupDays == 0 && a.cfg.BackupKeep == 0 {
		return nil
	}
	folder, err := backupFolder(a.dir, a.cfg, false)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return err
	}
	var list []backupInfo
	for _, ent := range entries {
		name := ent.Name()
		if !strings.HasPrefix(name, "auto-") || !backupName.MatchString(name) || name == current.ID || !ent.Type().IsRegular() {
			continue
		}
		fi, e := ent.Info()
		if e != nil {
			return e
		}
		if fi.Mode().IsRegular() && fi.ModTime().Before(current.At) {
			list = append(list, backupInfo{name, fi.ModTime(), fi.Size()})
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].At.After(list[j].At) })
	removed := 0
	for i, b := range list {
		if err = ctx.Err(); err != nil {
			return err
		}
		if (a.cfg.BackupKeep == 0 || i+1 < a.cfg.BackupKeep) && (a.cfg.BackupDays == 0 || !b.At.Before(current.At.AddDate(0, 0, -a.cfg.BackupDays))) {
			continue
		}
		p, e := parser.AppFile(filepath.Join(folder, b.ID))
		if e != nil {
			return e
		}
		fi, e := os.Lstat(p)
		if e != nil {
			return e
		}
		if !fi.Mode().IsRegular() || fi.Size() != b.Size || !fi.ModTime().Equal(b.At) {
			return errors.New("备份清理时文件已变化")
		}
		if e = os.Remove(p); e != nil {
			return e
		}
		removed++
	}
	if removed > 0 {
		a.db.Notify("备份", "info", fmt.Sprintf("已按保留策略清理 %d 份定时备份", removed))
	}
	return nil
}

func (a *App) RunData(ctx context.Context) {
	if !a.cfg.Hybrid {
		return
	}
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	var next time.Time
	var last string
	for ctx.Err() == nil {
		a.configured.Lock()
		select {
		case <-a.Changed:
			a.configured.Unlock()
			return
		default:
		}
		err := a.syncMirror(ctx)
		if time.Now().After(next) {
			_, e := cache.New(a.cfg).Inspect(true, false)
			err = errors.Join(err, e, a.autoBackup(ctx))
			next = time.Now().Add(5 * time.Minute)
		}
		if err != nil && ctx.Err() == nil && last != err.Error() {
			last = err.Error()
			a.db.Notify("存储", "error", last)
		}
		a.configured.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
