package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/tmdb"
	"mediaflow/internal/transfer"
)

type scanRequest struct {
	Full     bool           `json:"full"`
	Action   string         `json:"action"`
	Version  string         `json:"version"`
	Selected []int          `json:"selected"`
	Checks   map[int]string `json:"checks"`
}

type scanState struct {
	ID       string    `json:"id"`
	Stage    string    `json:"stage"`
	Done     bool      `json:"done"`
	Current  int       `json:"current"`
	Total    int       `json:"total"`
	Name     string    `json:"name,omitempty"`
	Error    string    `json:"error,omitempty"`
	Plan     *scanPlan `json:"plan,omitempty"`
	Detected int64     `json:"detected"`
}

type scanJob struct {
	scanState
	cancel   context.CancelFunc
	finished chan struct{}
	expires  time.Time
}

type scanJobs struct {
	sync.Mutex
	closed bool
	recent []*scanJob
}

func (a *App) CloseScans() {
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
		if len(req.Selected) != 0 || len(req.Checks) != 0 {
			fail(w, 400, errors.New("扫描不接受文件列表"))
			return
		}
	case "inspect", "submit":
		if len(req.Selected) == 0 || len(req.Version) != 64 {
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
	// One bounded worker per service, independent of HTTP write deadlines.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	state := scanState{ID: hex.EncodeToString(id[:]), Stage: "scan"}
	j := &scanJob{scanState: state, cancel: cancel, finished: make(chan struct{})}
	s.recent = append([]*scanJob{j}, s.recent[:min(2, len(s.recent))]...)
	s.Unlock()
	go func() {
		defer close(j.finished)
		defer cancel()
		plan, n, err := a.executeScan(ctx, req, func(stage string, current, total int, name string) error {
			s.Lock()
			defer s.Unlock()
			if err := ctx.Err(); err != nil {
				return err
			}
			j.Stage, j.Current, j.Total, j.Name = stage, current, total, name
			return nil
		})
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
		j.expires = time.Now().Add(10 * time.Minute)
	}()
	respond(w, 202, state)
}

func (a *App) inspectCandidate(ctx context.Context, src database.Source) (out transfer.Preview, err error) {
	p, err := a.tmdb.PreparePreview(ctx, a.db, src.Path)
	if err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, p.Cleanup()) }()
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

type scanProgress func(string, int, int, string) error

func (a *App) executeScan(ctx context.Context, req scanRequest, progress scanProgress) (*scanPlan, int64, error) {
	var progressErr error
	p, err := a.planProgress(ctx, func(n, total int, name string) {
		if name != "" {
			name = filepath.Base(name)
		}
		if progressErr == nil {
			progressErr = progress("scan", n, total, name)
		}
	}, req.Full || req.Action != "scan")
	if progressErr != nil {
		return nil, 0, progressErr
	}
	if err != nil {
		return nil, 0, err
	}
	if req.Action == "scan" {
		return &p, 0, ctx.Err()
	}
	items, err := selection(&p, req)
	if err != nil {
		return nil, 0, err
	}
	seen := map[string]bool{}
	files := make([]database.Source, 0, len(items))
	for i, item := range items {
		if err := progress(req.Action, i, len(items), filepath.Base(item.Path)); err != nil {
			return nil, 0, err
		}
		src := p.files[item.Ref-1]
		files = append(files, src)
		check, checked := req.Checks[item.Ref]
		if req.Action == "submit" && !checked {
			continue
		}
		d, err := a.inspectFile(ctx, src)
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		if err != nil {
			d.Check = ""
			d.Message = err.Error()
			switch {
			case errors.Is(err, transfer.ErrConflict):
				d.Action = "conflict"
			case errors.Is(err, tmdb.ErrManualReview):
				d.Action = "review"
			default:
				d.Action = "error"
			}
		}
		item.Detail = &d
		if req.Action == "inspect" {
			continue
		}
		if err != nil || d.Check != check {
			return nil, 0, fmt.Errorf("%s 的预演结果已变化，请重新预演", filepath.Base(item.Path))
		}
		key := strings.ToLower(d.Target)
		if seen[key] || d.Edition != "" && seen[d.Edition] {
			return nil, 0, errors.New("所选文件中有重复目标或同一集的多个版本，请只保留一份")
		}
		seen[key] = true
		if d.Edition != "" {
			seen[d.Edition] = true
		}
	}
	if req.Action == "inspect" {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		if available, err := a.engine.AvailableSpace(); err != nil {
			p.SpaceError = "无法读取目标剩余空间，请手动核对"
		} else {
			p.Available = &available
		}
		if err := progress("inspect", len(items), len(items), ""); err != nil {
			return nil, 0, err
		}
		return &p, 0, nil
	}
	if err := progress("commit", len(items), len(items), ""); err != nil {
		return nil, 0, err
	}
	n, err := a.db.DiscoverSelection(ctx, files)
	if err == nil && n > 0 {
		a.queue.Wake()
	}
	return nil, n, err
}
