package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/tmdb"
	"mediaflow/internal/transfer"
)

type scanRequest struct {
	Restore  []string       `json:"restore"`
	Full     bool           `json:"full"`
	Action   string         `json:"action"`
	Version  string         `json:"version"`
	Selected []int          `json:"selected"`
	Checks   map[int]string `json:"checks"`
}

type scanState struct {
	Active   []scanActivity `json:"active,omitempty"`
	Elapsed  int64          `json:"elapsed"`
	Failed   int            `json:"failed"`
	Reviewed int            `json:"review"`
	ID       string         `json:"id"`
	Stage    string         `json:"stage"`
	Done     bool           `json:"done"`
	Current  int            `json:"current"`
	Total    int            `json:"total"`
	Name     string         `json:"name,omitempty"`
	Error    string         `json:"error,omitempty"`
	Plan     *scanPlan      `json:"plan,omitempty"`
	Detected int64          `json:"detected"`
}

type scanJob struct {
	scanState
	started  time.Time
	active   map[int]scanActivity
	cancel   context.CancelFunc
	finished chan struct{}
	expires  time.Time
}

type scanJobs struct {
	sync.Mutex
	fileTimeout time.Duration
	closed      bool
	recent      []*scanJob
}

func (a *App) CloseScans() {
	a.queue.CloseLibraryJobs()
	a.health.close()
	s := &a.scans
	s.Lock()
	s.closed = true
	jobs := s.recent
	s.recent = nil
	s.Unlock()
	for _, j := range jobs {
		j.cancel()
		<-j.finished
	}
}

func (s *scanJobs) find(id string) *scanJob {
	for _, j := range s.recent {
		if j.ID == id && (!j.Done || time.Now().Before(j.expires)) {
			return j
		}
	}
	return nil
}

func (a *App) scanStatus(w http.ResponseWriter, r *http.Request) {
	s := &a.scans
	s.Lock()
	j := s.find(r.PathValue("id"))
	if j == nil {
		s.Unlock()
		fail(w, 404, errors.New("扫描结果已过期，请重新预览"))
		return
	}
	state := j.scanState
	if !state.Done {
		state.Elapsed = int64(time.Since(j.started) / time.Second)
	}
	for _, work := range j.active {
		work.Elapsed = int64(time.Since(work.started) / time.Second)
		state.Active = append(state.Active, work)
	}
	slices.SortFunc(state.Active, func(a, b scanActivity) int { return a.Ref - b.Ref })
	s.Unlock()
	respond(w, 200, state)
}

func (a *App) cancelScan(w http.ResponseWriter, r *http.Request) {
	s := &a.scans
	s.Lock()
	j := s.find(r.PathValue("id"))
	if j == nil || j.Done || j.Stage == "commit" {
		s.Unlock()
		fail(w, 409, errors.New("任务已结束或正在提交，请查看处理结果"))
		return
	}
	j.cancel()
	s.Unlock()
	respond(w, 200, object{"ok": true})
}

func (a *App) startScan(w http.ResponseWriter, r *http.Request) {
	var req scanRequest
	if !decode(w, r, &req) {
		return
	}
	if len(a.cfg.SourcePaths) == 0 {
		fail(w, 409, errors.New("请先在系统设置中添加源目录"))
		return
	}
	switch req.Action {
	case "scan":
		if len(req.Selected) != 0 || len(req.Checks) != 0 || len(req.Restore) != 0 {
			fail(w, 400, errors.New("扫描不接受文件列表"))
			return
		}
	case "inspect", "submit":
		if len(req.Restore) > 0 {
			if err := validateRestore(req.Restore); err != nil {
				fail(w, 400, err)
				return
			}
		}
		firstRestore := len(req.Restore) > 0 && len(req.Selected) == 0 && req.Version == "" && len(req.Checks) == 0
		if !firstRestore && (len(req.Selected) == 0 || len(req.Version) != 64) {
			fail(w, 400, errors.New("缺少勾选项或预览版本"))
			return
		}
		if (req.Action == "inspect" || len(req.Checks) > 0) && a.engine == nil {
			fail(w, 409, errors.New("请先配置整理目标"))
			return
		}
	default:
		fail(w, 400, errors.New("无效的扫描操作"))
		return
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		fail(w, 500, err)
		return
	}
	s := &a.scans
	s.Lock()
	if s.closed || len(s.recent) > 0 && !s.recent[0].Done {
		s.Unlock()
		fail(w, 409, errors.New("已有扫描进行中或服务正在关闭，请稍后重试"))
		return
	}
	// One bounded job per service, independent of HTTP write deadlines.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	state := scanState{ID: hex.EncodeToString(id[:]), Stage: "scan"}
	j := &scanJob{scanState: state, cancel: cancel, finished: make(chan struct{}), started: time.Now(), active: make(map[int]scanActivity)}
	s.recent = append([]*scanJob{j}, s.recent[:min(2, len(s.recent))]...)
	s.Unlock()
	go func() {
		defer close(j.finished)
		defer cancel()
		plan, n, err := a.executeScan(ctx, req, scanProgress{s, j})
		s.Lock()
		defer s.Unlock()
		if err != nil {
			switch {
			case errors.Is(err, context.Canceled):
				j.Error = "扫描已取消"
			case errors.Is(err, context.DeadlineExceeded):
				j.Error = "扫描超时，请缩小范围后重试"
			default:
				j.Error = err.Error()
			}
		}
		j.Done, j.Plan, j.Detected = true, plan, n
		j.Elapsed = int64(time.Since(j.started) / time.Second)
		j.expires = time.Now().Add(10 * time.Minute)
	}()
	respond(w, 202, state)
}

func (a *App) inspectCandidate(ctx context.Context, src database.Source) (out transfer.Preview, err error) {
	if rule := a.cfg.MatchRule(src.Path, src.Category, src.Size); rule.Action == "review" {
		return out, errors.Join(tmdb.ErrManualReview, errors.New("规则要求人工确认 · "+rule.Name))
	}
	p, err := a.tmdb.PreparePreview(ctx, a.db, src.Path)
	if err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, p.Cleanup()) }()
	tmdb.ReportPreview(ctx, "核对字幕、目标路径和文件归属")
	return a.engine.Preview(ctx, a.db, src, p)
}

func selection(p *scanPlan, req scanRequest) ([]*scanItem, error) {
	if req.Version != p.Version {
		return nil, errors.New("候选文件或整理设置已变化，请重新扫描")
	}
	index := make(map[int]*scanItem, p.Count)
	for i := range p.Items {
		if ref := p.Items[i].Ref; ref > 0 {
			index[ref] = &p.Items[i]
		}
	}
	items := make([]*scanItem, 0, len(req.Selected))
	for _, ref := range req.Selected {
		item := index[ref]
		if item == nil {
			return nil, errors.New("候选编号无效或重复，请重新扫描")
		}
		delete(index, ref)
		items = append(items, item)
	}
	if len(items) == 0 {
		return nil, errors.New("请先勾选文件")
	}
	for ref, check := range req.Checks {
		if ref <= 0 || ref > p.Count || index[ref] != nil || len(check) != 64 {
			return nil, errors.New("预演校验值或勾选项无效")
		}
	}
	return items, nil
}

func (a *App) executeScan(ctx context.Context, req scanRequest, progress scanProgress) (*scanPlan, int64, error) {
	var progressErr error
	p, err := a.planProgress(ctx, func(n, total int, name string) {
		if name != "" {
			name = filepath.Base(name)
		}
		if progressErr == nil {
			progressErr = progress.update(ctx, "scan", n, total, name)
		}
	}, req.Full || req.Action == "submit" || len(req.Restore) > 0, req.Restore)
	if progressErr != nil {
		return nil, 0, progressErr
	}
	if err != nil {
		return nil, 0, err
	}
	if req.Action == "scan" {
		return &p, 0, ctx.Err()
	}
	if len(req.Restore) > 0 && len(req.Selected) == 0 {
		req.Version = p.Version
		for _, item := range p.Items {
			req.Selected = append(req.Selected, item.Ref)
		}
	}
	items, err := selection(&p, req)
	if err != nil {
		return nil, 0, err
	}
	if len(req.Restore) > 0 {
		for _, item := range items {
			if err := verifyRestoreSource(p.files[item.Ref-1]); err != nil {
				return nil, 0, err
			}
		}
	}
	if err = a.inspectSelection(ctx, req, progress, items, p.files); err != nil {
		if req.Action == "inspect" {
			return &p, 0, err
		}
		return nil, 0, err
	}
	if req.Action == "inspect" {
		if err := progress.update(ctx, "inspect", len(items), len(items), "查询目标可用空间"); err != nil {
			return &p, 0, err
		}
		if len(a.cfg.Targets) > 0 || a.cfg.ReserveGB > 0 {
			roots := map[string]bool{}
			for _, item := range items {
				if d := item.Detail; d != nil && d.Root != "" {
					roots[d.Root] = true
				}
			}
			p.Spaces = a.engine.Capacity(roots)
		} else if available, err := a.engine.AvailableSpace(); err != nil {
			p.SpaceError = "无法读取目标剩余空间，请手动核对"
		} else {
			p.Available = &available
		}
		return &p, 0, ctx.Err()
	}
	seen := map[string]bool{}
	var restore []string
	files := make([]database.Source, 0, len(items))
	for _, item := range items {
		files = append(files, p.files[item.Ref-1])
		if len(p.Restore) > 0 && (item.Kind == "dismissed" || item.Kind == "undone") {
			restore = append(restore, p.Restore[item.Ref-1])
		}
		if d := item.Detail; d != nil {
			key := strings.ToLower(d.Target)
			if seen[key] || d.Edition != "" && seen[d.Edition] {
				return nil, 0, errors.New("所选文件中有重复目标或同一集的多个版本，请只保留一份")
			}
			seen[key] = true
			if d.Edition != "" {
				seen[d.Edition] = true
			}
		}
	}
	if err := progress.update(ctx, "commit", len(items), len(items), ""); err != nil {
		return nil, 0, err
	}
	var n int64
	if len(restore) > 0 {
		n, err = a.db.RestoreSelection(ctx, files, restore)
	} else {
		n, err = a.db.DiscoverSelection(ctx, files)
	}
	if err == nil && n > 0 {
		a.queue.Wake()
	}
	return nil, n, err
}
