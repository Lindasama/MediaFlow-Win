package scheduler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"syscall"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/tmdb"
	"mediaflow/internal/transfer"
)

const maxRetries = 5

func offline(err error) bool {
	var code syscall.Errno
	if !errors.As(err, &code) {
		return false
	}
	switch code {
	case 53, 64, 67, 121, 1203, 1231, 1232:
		return true
	}
	return false
}

func (s *Scheduler) attempt(ctx context.Context, j *job) time.Time {
	id := j.task.ID
	rule := s.cfg.MatchRule(j.task.Path, j.task.Category, j.task.Size)
	if wait := rule.WaitUntil(time.Now()); !wait.IsZero() {
		j.phase = "等待定时执行"
		return wait
	}
	j.phase = ""
	s.update(id, transfer.Progress{Status: database.Detected, Phase: "检查文件就绪"})
	published, err := s.process(ctx, j)
	if err == nil || errors.Is(err, tmdb.ErrManualReview) || errors.Is(err, transfer.ErrConflict) || errors.Is(err, sql.ErrNoRows) && !published {
		return time.Time{}
	}
	if errors.Is(err, errWriting) {
		// A downloader can legitimately keep a writer open for hours.
		j.phase = "等待文件释放"
		delay := min(s.base<<j.probes, 5*time.Minute)
		j.probes = min(j.probes+1, 6)
		return time.Now().Add(delay)
	}
	var delay time.Duration
	var api *tmdb.HTTPError
	switch {
	case published:
		// Never retransmit because of a post-rename bookkeeping error.
		log.Printf("record %d needs reconciliation: %v", id, err)
	case ctx.Err() != nil:
		delay = s.base
	case offline(err):
		j.phase = "等待共享上线"
		delay = time.Minute
	case errors.Is(err, transfer.ErrSpace), errors.Is(err, syscall.Errno(112)):
		j.phase = "等待磁盘空间"
		delay = time.Minute
	case errors.Is(err, transfer.ErrBusy):
		j.phase = "等待文件释放"
		delay = transfer.RetryDelay
	case errors.Is(err, errChanged), errors.Is(err, os.ErrExist), errors.Is(err, os.ErrPermission), errors.Is(err, transfer.ErrRecovery):
	case errors.As(err, &api) && api.Status >= 400 && api.Status < 500 && api.Status != 429 && api.Status != 408:
	case j.failures < maxRetries:
		delay = s.base << j.failures
		j.failures++
	}
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if dbErr := s.db.FinishAttempt(finish, id, err.Error(), delay > 0); dbErr != nil {
		log.Printf("record %d: %v; persist failure: %v", id, err, dbErr)
		return time.Time{}
	}
	if delay == 0 {
		log.Printf("record %d failed: %v", id, err)
		return time.Time{}
	}
	if ctx.Err() == nil {
		log.Printf("record %d retry in %v: %v", id, delay, err)
	}
	return time.Now().Add(delay)
}

func (s *Scheduler) process(ctx context.Context, j *job) (bool, error) {
	t := &j.task
	allowed := len(s.roots) == 0
	for _, root := range s.roots {
		if parser.Within(root, t.Path) {
			allowed = true
			break
		}
	}
	if !allowed {
		return false, fmt.Errorf("source outside configured roots: %w", os.ErrPermission)
	}
	if err := ready(ctx, t.Source, s.stable); err != nil {
		return false, err
	}
	j.probes = 0
	if err := s.db.Transition(ctx, t.ID, database.Detected, database.Scraping, ""); err != nil {
		return false, err
	}
	s.update(t.ID, transfer.Progress{Status: database.Scraping})
	rule := s.cfg.MatchRule(t.Path, t.Category, t.Size)
	if rule.Action == "ignore" || rule.Action == "review" && t.MetadataID == 0 {
		reason := "命中整理规则 " + rule.Name
		if err := s.db.Transition(ctx, t.ID, database.Scraping, database.ManualReview, reason); err != nil {
			return false, err
		}
		return false, tmdb.ErrManualReview
	}
	var binding *tmdb.Binding
	if t.MetadataID > 0 {
		binding = &tmdb.Binding{Retry: t.Title != "", Provider: t.Provider, ID: t.MetadataID, MediaType: t.Type, Season: t.Season, Episode: t.Episode}
	}
	p, err := s.scrape(ctx, s.db, t.ID, binding)
	if err != nil {
		return false, err
	}
	defer func() {
		if err := p.Cleanup(); err != nil {
			log.Printf("record %d cleanup: %v", t.ID, err)
		}
	}()
	t.Provider, t.MetadataID, t.Type = p.Metadata.Provider, p.Metadata.ID, p.Metadata.MediaType
	p.SourceCategory = t.Category
	t.Title = p.Metadata.Title
	t.Season, t.Episode = p.Parsed.Season, p.Parsed.Episode
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case s.slots <- struct{}{}:
	}
	result, err := s.push(ctx, s.db, t.ID, p, func(progress transfer.Progress) { s.update(t.ID, progress) })
	<-s.slots
	if result.CleanupErr != nil {
		log.Printf("record %d cleanup: %v", t.ID, result.CleanupErr)
	}
	if err != nil {
		return result.Target != "", err
	}
	if len(p.PendingArt) > 0 {
		s.db.Notify("补图", "warning", fmt.Sprintf("任务 %d 已入库，等待补齐 %v", t.ID, p.PendingArt))
	}
	s.refresh(result.Library)
	if t.Type == "tv" && t.Season > 0 && t.MetadataID > 0 {
		s.maintain(ctx, database.SeasonKey{Provider: t.Provider, ID: t.MetadataID, Season: t.Season}, func(context.Context, string, int, int) (tmdb.Broadcast, error) { return p.Metadata.Broadcast, nil })
		s.calendar.Wake()
	}
	return true, nil
}
