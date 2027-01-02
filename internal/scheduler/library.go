package scheduler

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/transfer"
)

type LibraryStatus struct {
	ID      string `json:"id"`
	Action  string `json:"action"`
	Running bool   `json:"running"`
	Auto    bool   `json:"auto"`
	Current int    `json:"current"`
	Total   int    `json:"total"`
	Failed  int    `json:"failed"`
	Name    string `json:"name"`
	Message string `json:"message"`
	Problem string `json:"error,omitempty"`
}

type libraryJobs struct {
	sync.Mutex
	status LibraryStatus
	cancel context.CancelFunc
	done   chan struct{}
	closed bool
}

func (s *Scheduler) LibraryStatus() LibraryStatus {
	s.library.Lock()
	defer s.library.Unlock()
	return s.library.status
}

func (s *Scheduler) CancelLibrary(id string) error {
	l := &s.library
	l.Lock()
	defer l.Unlock()
	if !l.status.Running || l.status.ID != id {
		return errors.New("该媒体库操作已经结束或已变化")
	}
	l.cancel()
	return nil
}

func (s *Scheduler) CloseLibraryJobs() {
	l := &s.library
	l.Lock()
	l.closed = true
	if l.status.Running {
		l.cancel()
	}
	done := l.done
	l.Unlock()
	if done != nil {
		<-done
	}
}

func (s *Scheduler) StartLibrary(req transfer.LibraryRequest) (LibraryStatus, error) {
	return s.startLibrary(context.Background(), req, lossSnapshot{})
}

func (s *Scheduler) startLibrary(parent context.Context, req transfer.LibraryRequest, auto lossSnapshot) (LibraryStatus, error) {
	l := &s.library
	l.Lock()
	defer l.Unlock()
	if l.closed || l.status.Running || s.engine == nil {
		return l.status, errors.New("已有操作正在进行、媒体库未配置或服务正在退出")
	}
	if err := req.Validate(); err != nil {
		return l.status, err
	}
	if !req.Confirm || len(req.Version) != 64 && auto.root == nil {
		return l.status, errors.New("请先核对操作范围")
	}
	if (req.Action == transfer.UpgradeArt || req.Action == transfer.Rebind || req.Action == transfer.Repair) && s.Paused() {
		return l.status, errors.New("队列已暂停，请恢复队列后再修复")
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	l.cancel, l.done = cancel, done
	l.status = LibraryStatus{ID: fmt.Sprint(time.Now().UnixNano()), Running: true, Auto: auto.root != nil, Action: req.Action, Message: "正在重新核对文件清单"}
	go func() {
		defer close(done)
		defer cancel()
		err := s.runLibrary(ctx, req, auto)
		l.Lock()
		defer l.Unlock()
		status := &l.status
		status.Running = false
		status.Name = ""
		label := map[string]string{transfer.UpgradeArt: "图片升级", transfer.Rebind: "重新整理", transfer.Clear: "清除记录", transfer.UndoBatch: "批量回滚", transfer.Repair: "缺失修复"}[req.Action]
		if status.Auto {
			label = "自动" + label
		}
		level := "info"
		if err != nil {
			level = "error"
			status.Problem = err.Error()
			if errors.Is(err, context.Canceled) {
				status.Problem = "操作已取消，已提交的结果保留"
			}
			status.Message = label + "未全部完成"
		} else {
			status.Message = fmt.Sprintf("%s完成，共 %d 条记录", label, status.Total)
		}
		s.db.Notify(label, level, strings.TrimSpace(status.Message+" "+status.Problem))
	}()
	return l.status, nil
}

func (s *Scheduler) runLibrary(ctx context.Context, req transfer.LibraryRequest, auto lossSnapshot) error {
	l := &s.library
	var plan transfer.LibraryPlan
	var err error
	total := len(req.IDs)
	if auto.root == nil {
		plan, err = s.PlanLibrary(ctx, req)
		if err != nil {
			return err
		}
		total = len(plan.Items)
	}
	l.Lock()
	l.status.Total = total
	l.status.Message = "正在处理媒体库记录"
	l.Unlock()
	progress := func(n int) { l.Lock(); l.status.Current = n; l.Unlock() }
	seasons := map[database.SeasonKey]bool{}
	changed := func(r database.Record) {
		if r.MediaType == "tv" && r.Season > 0 {
			seasons[database.SeasonKey{Provider: r.Provider, ID: r.MetadataID, Season: r.Season}] = true
		}
		if req.Action != transfer.Clear {
			dir := filepath.Dir(r.Target)
			if r.MediaType == "tv" {
				dir = filepath.Dir(dir)
			}
			s.refresh(dir)
		}
	}
	if req.Action == transfer.UpgradeArt {
		if s.Paused() {
			return errors.New("队列已暂停，停止图片升级")
		}
		if err = s.engine.ApplyArtwork(ctx, s.db, req, plan); err != nil {
			return err
		}
		changed(plan.Items[0].Record)
		progress(1)
		return nil
	}
	if req.Action == transfer.Rebind {
		for i, line := range plan.Items {
			l.Lock()
			l.status.Name = filepath.Base(line.Record.Source)
			l.status.Message = "正在重新整理"
			l.Unlock()
			if s.Paused() {
				return errors.New("队列暂停，已停止重新整理")
			}
			if _, err = s.engine.RebindItem(ctx, s.db, line, req, s.prepareRepair, true, s.refresh); err != nil {
				return fmt.Errorf("任务 %d 重新整理中止: %w", line.Record.ID, err)
			}
			progress(i + 1)
		}
		return nil
	}
	if req.Action != transfer.Repair {
		if err = s.engine.RemoveBatch(ctx, s.db, req, progress); err != nil {
			progress(0)
			return err
		}
		for _, line := range plan.Items {
			changed(line.Record)
		}
	} else {
		l.Lock()
		l.status.Message = "正在核对下载源"
		l.Unlock()
		var selected map[string]int64
		if s.cfg.WebUI() {
			poll, err := s.Sync(ctx, nil, true, false)
			if err != nil {
				return err
			}
			selected = map[string]int64{}
			for _, src := range append(poll.Files, poll.Filtered...) {
				selected[strings.ToLower(src.Path)] = src.Size
			}
		}
		var problems []error
		for i := 0; i < total; i++ {
			if ctx.Err() != nil {
				err = ctx.Err()
				break
			}
			if s.Paused() {
				err = errors.New("队列已暂停，停止后续修复")
				break
			}
			var line transfer.LibraryItem
			var reason error
			if auto.root == nil {
				line = plan.Items[i]
			} else {
				// An edited sidecar on one title must not block unrelated repairs.
				line, reason = s.automaticItem(ctx, req.IDs[i], auto)
			}
			r := line.Record
			l.Lock()
			l.status.Message = "正在补齐缺失文件"
			l.status.Name = filepath.Base(r.Target)
			l.Unlock()
			if reason == nil {
				reason = s.repairOne(ctx, line, selected, auto)
			}
			if reason != nil {
				if len(problems) < 5 {
					problems = append(problems, fmt.Errorf("#%d %s: %w", r.ID, filepath.Base(r.Target), reason))
				}
				l.Lock()
				l.status.Failed++
				l.Unlock()
			} else {
				changed(r)
			}
			progress(i + 1)
		}
		err = errors.Join(err, errors.Join(problems...))
	}
	for k := range seasons {
		if ctx.Err() != nil {
			break
		}
		err = errors.Join(err, s.engine.RefreshLosses(ctx, s.db, k))
	}
	return err
}

func (s *Scheduler) automaticItem(ctx context.Context, id int64, auto lossSnapshot) (transfer.LibraryItem, error) {
	plan, err := s.engine.PlanLibrary(ctx, s.db, transfer.LibraryRequest{Action: transfer.Repair, IDs: []int64{id}})
	if err != nil {
		return transfer.LibraryItem{Record: database.Record{ID: id}}, err
	}
	line := plan.Items[0]
	// A shared poster belongs to several receipts. Only its designated owner
	// restores it. New losses need their own second observation.
	line.Paths = slices.DeleteFunc(line.Paths, func(path string) bool {
		return !slices.Contains(auto.files[id], path)
	})
	if len(line.Paths) == 0 || len(line.Paths) != len(auto.files[id]) {
		return line, errors.New("缺失范围已变化，等待下一轮复查")
	}
	return line, nil
}

func (s *Scheduler) repairOne(ctx context.Context, line transfer.LibraryItem, selected map[string]int64, auto lossSnapshot) error {
	r := line.Record
	if selected != nil && selected[strings.ToLower(r.Source)] != r.Size {
		return errors.New("qBittorrent 未勾选、未完成或下载路径及大小已变化")
	}
	if !slices.ContainsFunc(s.roots, func(root string) bool { return parser.Within(root, r.Source) }) {
		return errors.New("原文件不在当前下载源下")
	}
	if auto.root != nil {
		current, err := s.engine.RootInfo()
		if err != nil {
			return err
		}
		if !os.SameFile(auto.root, current) || !s.sameVolumes(auto.secondary) {
			return errors.New("媒体库根目录已切换")
		}
	}
	if err := ready(ctx, database.Source{Path: r.Source, Size: r.Size, Category: r.Category}, s.stable); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case s.slots <- struct{}{}:
	}
	defer func() { <-s.slots; s.update(r.ID, transfer.Progress{}) }()
	if s.Paused() {
		return errors.New("队列已暂停")
	}
	return s.engine.RepairItem(ctx, s.db, line, s.prepareRepair, func(p transfer.Progress) { s.update(r.ID, p) })
}

type lossSnapshot struct {
	root       os.FileInfo
	secondary  map[string]os.FileInfo
	files      map[int64][]string
	pauseCount uint64
}

func (s *Scheduler) sameVolumes(prior map[string]os.FileInfo) bool {
	current, err := s.engine.SecondaryRoots()
	if err != nil || len(current) != len(prior) {
		return false
	}
	for key, info := range current {
		if prior[key] == nil || !os.SameFile(info, prior[key]) {
			return false
		}
	}
	return true
}

// Require two consecutive, identical observations on the same accessible
// volume. A pause, interrupted walk, remount or restart resets the evidence.
func (s *Scheduler) autoRepair(ctx context.Context, last lossSnapshot) lossSnapshot {
	s.mu.Lock()
	paused, pauses := s.paused, s.pauseCount
	s.mu.Unlock()
	if !s.cfg.AutoRepair || paused || s.engine == nil || ctx.Err() != nil || s.LibraryStatus().Running {
		return lossSnapshot{}
	}
	secondary, err := s.engine.SecondaryRoots()
	if err != nil {
		s.db.Notify("自动修复", "warning", "分类目录不可访问，已跳过本轮核验 "+err.Error())
		return lossSnapshot{}
	}
	files, root, err := s.engine.MissingRecords(ctx, s.db)
	if err != nil {
		if ctx.Err() == nil {
			s.db.Notify("自动修复", "warning", "已跳过本轮核验 "+err.Error())
		}
		return lossSnapshot{}
	}
	s.mu.Lock()
	interrupted := s.paused || pauses != s.pauseCount
	s.mu.Unlock()
	if interrupted {
		return lossSnapshot{}
	}
	if !s.sameVolumes(secondary) {
		return lossSnapshot{}
	}
	next := lossSnapshot{root: root, secondary: secondary, files: files, pauseCount: pauses}
	if last.root == nil || last.pauseCount != pauses || !os.SameFile(last.root, root) || !s.sameVolumes(last.secondary) {
		return next
	}
	var ids []int64
	for id, paths := range files {
		if slices.Equal(last.files[id], paths) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return next
	}
	slices.Sort(ids)
	ids = ids[:min(len(ids), 1000)]
	if _, err := s.startLibrary(ctx, transfer.LibraryRequest{Action: transfer.Repair, Confirm: true, IDs: ids}, next); err != nil {
		if ctx.Err() == nil {
			s.db.Notify("自动修复", "warning", err.Error())
		}
	}
	return lossSnapshot{}
}
