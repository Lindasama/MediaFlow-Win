package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/tmdb"
	"mediaflow/internal/transfer"
)

const previewWorkers = 3

type scanActivity struct {
	Ref     int    `json:"ref"`
	Name    string `json:"name"`
	Phase   string `json:"phase"`
	Elapsed int64  `json:"elapsed"`
	started time.Time
}

type scanProgress struct {
	jobs *scanJobs
	job  *scanJob
}

func (p scanProgress) update(ctx context.Context, stage string, current, total int, name string) error {
	p.jobs.Lock()
	defer p.jobs.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	p.job.Stage, p.job.Current, p.job.Total, p.job.Name = stage, current, total, name
	return nil
}

func (p scanProgress) activity(work scanActivity) {
	p.jobs.Lock()
	defer p.jobs.Unlock()
	p.job.active[work.Ref] = work
}

func (p scanProgress) finish(item *scanItem) {
	p.jobs.Lock()
	defer p.jobs.Unlock()
	delete(p.job.active, item.Ref)
	if item.Detail == nil {
		return
	}
	p.job.Current++
	switch item.Detail.Action {
	case "error", "conflict":
		p.job.Failed++
	case "review":
		p.job.Reviewed++
	}
}

func (a *App) inspectOne(ctx context.Context, batch *tmdb.PreviewBatch, progress scanProgress, item *scanItem, src database.Source) {
	activity := scanActivity{Ref: item.Ref, Name: filepath.Base(src.Path), Phase: "解析文件名与系列记忆", started: time.Now()}
	progress.activity(activity)
	defer progress.finish(item)
	timeout := progress.jobs.fileTimeout
	if timeout <= 0 {
		timeout = 40 * time.Second
	}
	child, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	child = batch.WithProgress(child, func(step string) {
		activity.Phase = step
		progress.activity(activity)
	})
	d, err := a.inspectFile(child, src)
	if ctx.Err() != nil {
		return
	}
	if child.Err() == context.DeadlineExceeded {
		err = fmt.Errorf("%s超时（单文件限时 %s），请重试此项", activity.Phase, timeout)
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
}

// selection has already rejected duplicate refs. Each worker owns one item
// at a time, and the complete plan is published only after all workers exit.
func (a *App) inspectSelection(ctx context.Context, req scanRequest, progress scanProgress, items []*scanItem, files []database.Source) error {
	pending := items
	if req.Action == "submit" {
		pending = make([]*scanItem, 0, len(req.Checks))
		for _, item := range items {
			if _, ok := req.Checks[item.Ref]; ok {
				pending = append(pending, item)
			}
		}
	}
	if err := progress.update(ctx, req.Action, len(items)-len(pending), len(items), ""); err != nil {
		return err
	}
	work, stop := context.WithCancel(ctx)
	defer stop()
	var next atomic.Int64
	var wg sync.WaitGroup
	var once sync.Once
	var failure error
	var batch tmdb.PreviewBatch
	for i := 0; i < min(previewWorkers, len(pending)); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for work.Err() == nil {
				n := int(next.Add(1) - 1)
				if n >= len(pending) {
					return
				}
				item := pending[n]
				a.inspectOne(work, &batch, progress, item, files[item.Ref-1])
				if work.Err() != nil {
					return
				}
				if req.Action == "submit" {
					d := item.Detail
					if d == nil || d.Check != req.Checks[item.Ref] {
						once.Do(func() {
							name := filepath.Base(item.Path)
							if d != nil && d.Message != "" {
								failure = fmt.Errorf("%s 复核失败，本批未入队。%s", name, d.Message)
							} else {
								failure = fmt.Errorf("%s 的预演结果已变化，请重新预演", name)
							}
							stop()
						})
						return
					}
				}
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return failure
}
