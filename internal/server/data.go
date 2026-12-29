package server

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"mediaflow/internal/cache"
	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/storage"
)

type rulesPack struct {
	Schema       int               `json:"schema_version"`
	Kind         string            `json:"kind"`
	Aliases      []config.Alias    `json:"aliases"`
	Replacements map[string]string `json:"regex_replacements"`
	Categories   []string          `json:"categories"`
	Anime        bool              `json:"anime_downloads"`
}

func rules(c config.Config) rulesPack {
	return rulesPack{1, "rules", c.Aliases, c.Replacements, c.Categories, c.AnimeDownloads}
}

type dataRequest struct {
	Source  string `json:"source"`
	Data    string `json:"data"`
	Version string `json:"version"`
	Replace bool   `json:"replace"`
	Confirm bool   `json:"confirm"`
	Root    string `json:"root"`
	To      string `json:"to"`
}

func (a *App) manageData(w http.ResponseWriter, r *http.Request) {
	if !a.dataAllowed(r) {
		fail(w, 403, errors.New("当前 IP 未加入数据管理白名单，请在部署机的「系统设置 → 数据与共享」中配置"))
		return
	}
	action := r.URL.Path[len("/api/data/"):]
	if action == "relocate" && !localConsole(r) {
		fail(w, 403, errors.New("重绑下载目录仅可在部署机上操作"))
		return
	}
	if !a.cfg.Hybrid {
		fail(w, 409, errors.New("请先完成混合存储升级"))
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
	ctx := r.Context()
	if action == "export" {
		a.export(w, r)
		return
	}
	var req dataRequest
	if r.Method == http.MethodPost && !decode(w, r, &req) {
		return
	}
	if (action == "cache" || req.Version != "") && !req.Confirm {
		fail(w, 400, errors.New("请明确确认操作"))
		return
	}
	v, reload, err := a.dataAction(ctx, action, req)
	if err != nil {
		fail(w, 409, err)
		return
	}
	if reload {
		if a.NextConfig.Port == 0 {
			a.NextConfig = a.cfg
		}
		respond(w, 202, object{"reload": true, "result": v})
		close(a.Changed)
		return
	}
	respond(w, 200, v)
}
func (a *App) dataAction(ctx context.Context, action string, req dataRequest) (any, bool, error) {
	switch action {
	case "status":
		report, err := storage.ReadReport(a.dir)
		if err != nil {
			return nil, false, err
		}
		counts, err := a.db.Counts(ctx)
		if err != nil {
			return nil, false, err
		}
		stats, err := cache.New(a.cfg).Inspect(false, false)
		if err != nil {
			return nil, false, err
		}
		_, external, err := a.mirrorState(ctx)
		return object{"migration": report, "counts": counts, "cache": stats, "external": external, "roots": a.cfg.SourcePaths, "ids": a.cfg.RootIDs, "revision": a.cfg.Revision, "mode": a.cfg.ShareMode, "backup_hours": a.cfg.BackupHours, "protected": a.cfg.Protect}, false, err
	case "check":
		current, err := config.Load(a.dir)
		if err != nil {
			return nil, false, err
		}
		if current.ConfigHash != a.cfg.ConfigHash {
			return nil, false, errors.New("配置已修改，请重启服务")
		}
		return object{"ok": true}, false, a.db.MigrationCheck(ctx)
	case "cache":
		stats, err := cache.New(a.cfg).Inspect(true, true)
		return stats, true, err
	case "relocate":
		if !a.Paused() || a.queue.LibraryStatus().Running {
			return nil, false, errors.New("重绑下载目录前请暂停调度")
		}
		p, _, err := a.db.Relocate(ctx, a.cfg, req.Root, req.To)
		if err != nil || req.Version == "" {
			return p, false, err
		}
		if p.Version != req.Version {
			return nil, false, errors.New("下载历史有变化，请重新预演")
		}
		a.relocation = &p
		return p, true, nil
	case "import":
		return a.importData(ctx, req)
	case "share":
		return a.publish(ctx, req)
	}
	return nil, false, errors.New("未知操作")
}

func safeField(s string) string {
	if strings.ContainsAny(s, "\r\n\t") || strings.ContainsAny(first(strings.TrimSpace(s)), "=+-@") {
		return "'" + s
	}
	return s
}
func first(s string) string {
	if s == "" {
		return ""
	}
	return s[:1]
}
func (a *App) export(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	kind := r.URL.Query().Get("kind")
	var data []byte
	var err error
	ext := ".json"
	switch kind {
	case "series":
		data, err = a.seriesJSON(ctx)
	case "rules":
		data, err = json.MarshalIndent(rules(a.cfg), "", "  ")
	case "history", "csv":
		var rows []database.HistoryRow
		rows, err = a.db.History(ctx)
		if err != nil {
			break
		}
		if kind == "history" {
			data, err = json.MarshalIndent(rows, "", "  ")
			break
		}
		ext = ".csv"
		var buf bytes.Buffer
		buf.WriteString("\ufeff")
		out := csv.NewWriter(&buf)
		err = out.Write([]string{"编号", "片名", "来源", "条目", "季", "集", "状态", "更新时间"})
		for _, v := range rows {
			if err != nil {
				break
			}
			err = out.Write([]string{strconv.FormatInt(v.ID, 10), safeField(v.Title), safeField(v.Provider), strconv.Itoa(v.MetadataID), strconv.Itoa(v.Season), strconv.Itoa(v.Episode), string(v.Status), safeField(v.Updated)})
		}
		out.Flush()
		err = errors.Join(err, out.Error())
		data = buf.Bytes()
	default:
		err = errors.New("未知导出格式")
	}
	if err != nil {
		fail(w, 400, err)
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=MediaFlow-%s%s", kind, ext))
	w.Header().Set("Content-Type", "application/octet-stream")
	if _, err = w.Write(data); err != nil {
		log.Printf("导出数据: %v", err)
	}
}

func strict(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("存在多余的 JSON 内容")
	}
	return nil
}
func (a *App) shareFile() (string, error) {
	share, err := parser.Absolute(a.cfg.SharePath)
	if err != nil {
		return "", err
	}
	for _, source := range a.cfg.SourcePaths {
		native, err := parser.ReadPath(source)
		if err != nil {
			return "", err
		}
		info, err := os.Stat(native)
		if err != nil {
			return "", err
		}
		if _, err = parser.ReadPathOutside(share, info); err != nil {
			return "", err
		}
	}
	return filepath.Join(share, "mediaflow-series.json"), nil
}
func (a *App) publish(ctx context.Context, req dataRequest) (any, bool, error) {
	if a.cfg.ShareMode != "publisher" {
		return nil, false, errors.New("未设置发布端")
	}
	path, err := a.shareFile()
	if err != nil {
		return nil, false, err
	}
	existing, err := parser.StateRead(path, maxPack)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}
	var prior database.SeriesPack
	if err == nil {
		if err = strict(existing, &prior); err != nil || prior.Kind != "series" || prior.Schema != 1 || prior.Items == nil {
			return nil, false, errors.New("共享位置已被其他文件占用")
		}
	}
	data, err := a.seriesJSON(ctx)
	if err != nil {
		return nil, false, err
	}
	var pack database.SeriesPack
	if err = json.Unmarshal(data, &pack); err != nil {
		return nil, false, err
	}
	version := digest(existing) + digest(data)
	if req.Version == "" {
		return object{"version": version, "old": len(prior.Items), "count": len(pack.Items), "unmapped": pack.Unmapped, "same": bytes.Equal(existing, data)}, false, nil
	}
	if req.Version != version {
		return nil, false, errors.New("共享识别库已有变化，请重新预演")
	}
	if !bytes.Equal(existing, data) {
		err = parser.StateWrite(path, data)
	}
	return object{"ok": true}, false, err
}

func (a *App) importData(ctx context.Context, req dataRequest) (any, bool, error) {
	var data []byte
	var err error
	switch req.Source {
	case "upload":
		data = []byte(req.Data)
	case "mirror":
		data, err = parser.StateRead(a.mirrorPath(), maxPack)
	case "share":
		if a.cfg.ShareMode != "subscriber" || req.Replace {
			return nil, false, errors.New("仅订阅端可以增量合并，禁止覆盖本地条目")
		}
		path, e := a.shareFile()
		if e != nil {
			return nil, false, e
		}
		data, err = parser.StateRead(path, maxPack)
	default:
		return nil, false, errors.New("未知导入来源")
	}
	if err != nil {
		return nil, false, err
	}
	if len(data) > maxPack {
		return nil, false, errors.New("识别库和规则包限 16 MiB")
	}
	raw := bytes.TrimPrefix(data, []byte{239, 187, 191})
	var kind struct {
		Kind string `json:"kind"`
	}
	if err = json.Unmarshal(raw, &kind); err != nil {
		return nil, false, err
	}
	if kind.Kind == "rules" && req.Source == "upload" {
		var p rulesPack
		if err = strict(raw, &p); err != nil {
			return nil, false, err
		}
		var fields map[string]json.RawMessage
		if err = json.Unmarshal(raw, &fields); err != nil {
			return nil, false, err
		}
		if p.Schema != 1 || len(fields) != 6 || string(fields["anime_downloads"]) == "null" {
			return nil, false, errors.New("规则包版本错误或内容不完整")
		}
		next := a.cfg
		next.Aliases, next.Replacements, next.Categories, next.AnimeDownloads = p.Aliases, p.Replacements, p.Categories, p.Anime
		if err = next.Validate(a.dir); err != nil {
			return nil, false, err
		}
		version := digest(data) + a.cfg.Revision
		if req.Version == "" {
			return object{"version": version, "before": rules(a.cfg), "after": p}, false, nil
		}
		if req.Version != version {
			return nil, false, errors.New("规则已变更，请重新预演")
		}
		if _, err = a.createBackup(ctx); err != nil {
			return nil, false, err
		}
		committed, e := next.Commit(a.dir)
		if e != nil {
			return nil, false, e
		}
		a.NextConfig = committed
		return object{"ok": true}, true, nil
	}
	var pack database.SeriesPack
	if err = strict(raw, &pack); err != nil {
		return nil, false, err
	}
	if req.Version != "" {
		preview, e := a.db.ImportSeries(ctx, a.cfg, pack, req.Replace, "")
		if e != nil {
			return nil, false, e
		}
		if preview.Version != req.Version {
			return nil, false, errors.New("预览已过期，请重新核对")
		}
		if preview.Added+preview.Changed == 0 && req.Source != "mirror" {
			return preview, false, nil
		}
		if _, err = a.createBackup(ctx); err != nil {
			return nil, false, err
		}
		if req.Source == "mirror" {
			previous, e := parser.StateDir(a.dir, "backups", "imports")
			if e != nil {
				return nil, false, e
			}
			if e = parser.StateWrite(filepath.Join(previous, digest(data)+".json"), data); e != nil {
				return nil, false, e
			}
		}
	}
	plan, err := a.db.ImportSeries(ctx, a.cfg, pack, req.Replace, req.Version)
	if err != nil || req.Version == "" {
		return plan, false, err
	}
	if req.Source == "mirror" {
		if err = a.db.SaveSettings(ctx, map[string]string{mirrorKey: digest(data)}); err != nil {
			return nil, false, err
		}
	}
	a.mirrored = 0
	a.db.Notify("存储", "info", fmt.Sprintf("识别库新增 %d，更新 %d，跳过 %d", plan.Added, plan.Changed, plan.Skipped))
	return plan, false, a.syncMirror(ctx)
}
