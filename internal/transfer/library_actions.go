package transfer

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

const (
	UpgradeArt = "upgrade_art"
	Repair     = "repair"
	Clear      = "clear"
	UndoBatch  = "undo"
	Rebind     = "rebind"
)

type LibraryRequest struct {
	NextProvider string  `json:"next_provider,omitempty"`
	NextID       int     `json:"next_id,omitempty"`
	NextSeason   int     `json:"next_season,omitempty"`
	Offset       int     `json:"offset,omitempty"`
	Action       string  `json:"action"`
	IDs          []int64 `json:"ids,omitempty"`
	Provider     string  `json:"provider,omitempty"`
	ID           int     `json:"id,omitempty"`
	Season       *int    `json:"season,omitempty"`
	Version      string  `json:"version,omitempty"`
	Confirm      bool    `json:"confirm,omitempty"`
}

func (req LibraryRequest) Validate() error {
	if req.Action == Rebind {
		if req.Season == nil || !config.ValidProvider(req.NextProvider) || req.NextID < 1 || req.NextID > 2147483647 || req.NextSeason < 0 || req.NextSeason > 999 || req.Offset < -9999 || req.Offset > 9999 {
			return errors.New("请指定有效的来源、条目、季号和集号偏移")
		}
		req.Action = UndoBatch
	}
	if req.Action == UpgradeArt && len(req.IDs) != 1 {
		return errors.New("每次预览一条记录的图片")
	}
	if req.Action != UpgradeArt && req.Action != Repair && req.Action != Clear && req.Action != UndoBatch {
		return errors.New("未知媒体库操作")
	}
	if req.Action == UndoBatch {
		if len(req.IDs) != 0 || !config.ValidProvider(req.Provider) || req.ID <= 0 || req.ID > 2147483647 || req.Season != nil && (*req.Season < 0 || *req.Season > 999) {
			return errors.New("请指定有效的剧集来源、条目和季")
		}
		return nil
	}
	if len(req.IDs) == 0 || len(req.IDs) > 1000 || req.Provider != "" || req.ID != 0 || req.Season != nil {
		return errors.New("每次请选择 1 至 1000 条入库记录")
	}
	seen := map[int64]bool{}
	for _, id := range req.IDs {
		if id <= 0 || seen[id] {
			return errors.New("入库记录编号无效或重复")
		}
		seen[id] = true
	}
	return nil
}

type LibraryItem struct {
	Images       []ImageUpgrade  `json:"images,omitempty"`
	NextTarget   string          `json:"next_target,omitempty"`
	Record       database.Record `json:"record"`
	Paths        []string        `json:"paths"`
	MissingVideo bool            `json:"missing_video"`
	root         os.FileInfo
}
type LibraryPlan struct {
	Version   string        `json:"version"`
	Items     []LibraryItem `json:"items"`
	FileCount int           `json:"file_count"`
	changes   []database.PublicationChange
	libraries []string
}

// Only an accessible root and an actually absent directory entry constitute
// a loss. Windows can report "path not found" for a disconnected share.
func (e *Engine) RootInfo() (info os.FileInfo, err error) {
	native, err := parser.ReadPath(e.root)
	if err != nil {
		return nil, fmt.Errorf("媒体库根目录不可用，请检查共享连接: %w", err)
	}
	d, err := os.Open(native)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, d.Close()) }()
	info, err = d.Stat()
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("媒体库根路径不是目录")
	}
	if _, err = d.ReadDir(1); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return info, nil
}

func (e *Engine) missing(path string, protected os.FileInfo) (bool, error) {
	e = e.scoped(path)
	if !parser.Within(e.root, path) || strings.EqualFold(path, e.root) {
		return false, database.ErrOwnership
	}
	for _, src := range e.sources {
		if parser.Within(src, path) {
			return false, errors.New("目标位于下载源下")
		}
	}
	_, err := parser.ReadPathOutside(path, protected)
	if err == nil {
		return false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	for child := path; ; child = filepath.Dir(child) {
		parent := filepath.Dir(child)
		if !parser.Within(e.root, parent) || parent == child {
			return false, errors.New("无法确认媒体库根目录")
		}
		native, err := parser.ReadPathOutside(parent, protected)
		if errors.Is(err, os.ErrNotExist) && !strings.EqualFold(parent, e.root) {
			continue
		}
		if err != nil {
			return false, err
		}
		entries, err := os.ReadDir(native)
		if err != nil {
			return false, err
		}
		for _, entry := range entries {
			if strings.EqualFold(entry.Name(), filepath.Base(child)) {
				return false, fmt.Errorf("目录内容已变化或文件无法读取: %s", child)
			}
		}
		return true, nil
	}
}

func (e *Engine) actionRecords(ctx context.Context, db *database.Store, req LibraryRequest) ([]publication, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	var rows []database.Record
	if req.Action == UndoBatch {
		var err error
		rows, err = db.Work(ctx, req.Provider, req.ID, req.Season)
		if err != nil {
			return nil, err
		}
	} else {
		for _, id := range req.IDs {
			r, err := db.Record(ctx, id)
			if err != nil {
				return nil, fmt.Errorf("任务 #%d 不存在或已变更: %w", id, err)
			}
			rows = append(rows, r)
		}
	}
	var out []publication
	for _, r := range rows {
		if req.Action == UndoBatch && !parser.Within(e.rootFor(r.Target), r.Target) {
			continue
		}
		lib, err := e.library(r)
		if err != nil {
			return nil, err
		}
		if r.Status != database.Completed || !r.Undo {
			return nil, database.ErrOwnership
		}
		for _, src := range e.sources {
			if overlap(src, lib) {
				return nil, errors.New("作品目录与下载源重叠")
			}
		}
		out = append(out, publication{r: r, lib: lib})
	}
	if len(out) == 0 {
		return nil, errors.New("当前媒体库没有符合条件的有效入库记录")
	}
	return out, nil
}

func (e *Engine) PlanLibrary(ctx context.Context, db *database.Store, req LibraryRequest) (LibraryPlan, error) {
	var plan LibraryPlan
	if req.Action == UpgradeArt {
		return plan, errors.New("请使用图片升级预览")
	}
	pubs, err := e.actionRecords(ctx, db, req)
	if err != nil {
		return plan, err
	}
	roots := map[string]os.FileInfo{}
	chosen := map[int64]bool{}
	seen := map[string]bool{}
	for _, p := range pubs {
		chosen[p.r.ID] = true
	}
	for _, p := range pubs {
		r := p.r
		guard, err := e.sourceGuard(&p)
		if err != nil {
			return plan, err
		}
		files, err := db.Files(ctx, r.ID)
		if err != nil {
			return plan, err
		}
		if len(files) == 0 || files[0].Path != r.Target || files[0].Size != r.Size || !slices.Equal(files[0].Owners, []int64{r.ID}) {
			return plan, database.ErrOwnership
		}
		name := e.rootFor(r.Target)
		root := roots[name]
		if root == nil {
			root, err = e.scoped(r.Target).RootInfo()
			if err != nil {
				return plan, err
			}
			roots[name] = root
		}
		line := LibraryItem{Record: r, Paths: []string{}, root: root}
		for i, f := range files {
			if err = ctx.Err(); err != nil {
				return plan, err
			}
			path, err := parser.Absolute(f.Path)
			if err != nil || path != f.Path || !parser.Within(p.lib, path) || !allowedFile(r, p.lib, path) || len(f.Owners) > 1 && filepath.Dir(path) != p.lib {
				return plan, database.ErrOwnership
			}
			if req.Action == Clear && i != 0 {
				continue
			}
			if req.Action == UndoBatch && slices.ContainsFunc(f.Owners, func(id int64) bool { return !chosen[id] }) {
				continue
			}
			lost, err := e.missing(path, guard)
			if err != nil {
				return plan, err
			}
			if i == 0 {
				line.MissingVideo = lost
			}
			if req.Action == Clear {
				if !lost {
					return plan, fmt.Errorf("主视频仍存在，不能清除记录: %s", path)
				}
				continue
			}
			if !lost {
				if _, err = checkStamp(f, guard); err != nil {
					return plan, err
				}
			}
			if lost != (req.Action == Repair) {
				continue
			}
			if !seen[strings.ToLower(path)] {
				line.Paths = append(line.Paths, path)
				seen[strings.ToLower(path)] = true
				plan.FileCount++
			}
		}
		if req.Action == Repair && len(line.Paths) == 0 {
			continue
		}
		plan.changes = append(plan.changes, database.PublicationChange{Record: r, Before: files})
		plan.Items = append(plan.Items, line)
		if !slices.Contains(plan.libraries, p.lib) {
			plan.libraries = append(plan.libraries, p.lib)
		}
	}
	if len(plan.Items) == 0 {
		return plan, errors.New("没有仍需修复的清单文件，请刷新后重试")
	}
	raw, err := json.Marshal([]any{req.Action, req.IDs, req.Provider, req.ID, req.Season, plan.Items, plan.changes})
	if err != nil {
		return plan, err
	}
	plan.Version = fmt.Sprintf("%x", sha256.Sum256(raw))
	if req.Version != "" && req.Version != plan.Version {
		return plan, errors.New("文件或入库清单已变化，请重新预览")
	}
	return plan, nil
}

func (e *Engine) RemoveBatch(ctx context.Context, db *database.Store, req LibraryRequest, progress func(int)) (err error) {
	if req.Action != Clear && req.Action != UndoBatch || !req.Confirm || req.Version == "" {
		return errors.New("请先预览并确认清理范围")
	}
	pubs, err := e.actionRecords(ctx, db, req)
	if err != nil {
		return err
	}
	unlock, err := e.lockLibraries(ctx, pubs)
	if err != nil {
		return err
	}
	defer unlock()
	plan, err := e.PlanLibrary(ctx, db, req)
	if err != nil {
		return err
	}
	if len(pubs) != len(plan.Items) {
		return errors.New("操作范围已变化，请重新预览")
	}
	for i, item := range plan.Items {
		if item.Record != pubs[i].r {
			return errors.New("入库记录已变化，请重新预览")
		}
	}
	op := database.FileJournal{Record: plan.Items[0].Record, Kind: database.BatchRemove, Libraries: plan.libraries}
	for _, item := range plan.Items[1:] {
		op.Members = append(op.Members, item.Record)
	}
	if err = db.BeginFiles(ctx, &op); err != nil {
		return err
	}
	tx := &fileTxn{db: db, log: op}
	defer func() {
		if !tx.log.Committed {
			err = errors.Join(err, tx.finish())
		}
	}()
	for i, line := range plan.Items {
		files := plan.changes[i].Before
		for _, path := range line.Paths {
			idx := slices.IndexFunc(files, func(f database.PublishedFile) bool { return f.Path == path })
			if idx < 0 {
				return database.ErrOwnership
			}
			f := files[idx]
			src, err := parser.ReadPath(path)
			if err != nil {
				return err
			}
			dst, err := parser.Native(path + ".undo")
			if err != nil {
				return err
			}
			if err = tx.move(ctx, src, dst, f.Size, f.Modified); err != nil {
				return err
			}
		}
		if progress != nil {
			progress(i + 1)
		}
	}
	for _, line := range plan.Items {
		current, err := e.scoped(line.Record.Target).RootInfo()
		if err != nil {
			return err
		}
		if !os.SameFile(line.root, current) {
			return errors.New("媒体库根目录已变化，停止操作")
		}
	}
	for _, line := range plan.Items {
		if line.MissingVideo {
			absent, err := e.missing(line.Record.Target, nil)
			if err != nil {
				return err
			}
			if !absent {
				return errors.New("目标视频已恢复，取消操作")
			}
		}
	}
	tx.committing = true
	if err = db.ForgetBatch(ctx, plan.changes, req.Action == UndoBatch); err != nil {
		return err
	}
	tx.log.Committed = true
	if err = tx.finish(); err != nil {
		return fmt.Errorf("记录已更新，文件操作日志或临时文件清理失败: %w", err)
	}
	if req.Action == UndoBatch {
		cleaned := map[string]bool{}
		for i, line := range plan.Items {
			dir := filepath.Dir(line.Record.Target)
			if len(line.Paths) == 0 || cleaned[dir] {
				continue
			}
			cleaned[dir] = true
			guard, guardErr := e.sourceGuard(&pubs[i])
			if guardErr != nil {
				err = errors.Join(err, guardErr)
				continue
			}
			err = errors.Join(err, cleanEmpty(dir, pubs[i].lib, guard))
		}
		if err != nil {
			return fmt.Errorf("已回滚，部分空目录清理失败: %w", err)
		}
	}
	return nil
}
