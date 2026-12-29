package scheduler

import (
	"container/heap"
	"context"
	"log"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/transfer"
)

const parallelism = 2

type job struct {
	phase            string
	task             database.Task
	due              time.Time
	failures, probes int
}

type queue []*job

func (q queue) Len() int { return len(q) }
func (q queue) Less(i, j int) bool {
	if q[i].due.Equal(q[j].due) {
		return q[i].task.ID < q[j].task.ID
	}
	return q[i].due.Before(q[j].due)
}
func (q queue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *queue) Push(v any)   { *q = append(*q, v.(*job)) }
func (q *queue) Pop() any {
	n := len(*q) - 1
	v := (*q)[n]
	(*q)[n] = nil
	*q = (*q)[:n]
	return v
}

// One owner manages the heap. A delayed or running ID cannot be enqueued a
// second time by a simultaneous webhook, periodic scan or database poll.
func (s *Scheduler) dispatch(ctx context.Context) {
	var q queue
	known := make(map[int64]bool)
	done := make(chan *job, parallelism)
	running := 0
	reload := func() {
		tasks, err := s.db.Pending(ctx)
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("load queue: %v", err)
			}
			return
		}
		now := time.Now()
		for _, t := range tasks {
			if s.manualOnly && (t.MetadataID == 0 || t.Provider == "tmdb") {
				continue
			}
			if !known[t.ID] {
				known[t.ID] = true
				heap.Push(&q, &job{task: t, due: now})
			}
		}
	}
	reload()
	poll := time.NewTicker(30 * time.Second)
	defer poll.Stop()
	for ctx.Err() == nil {
		for !s.Paused() && running < parallelism && len(q) > 0 && !q[0].due.After(time.Now()) && ctx.Err() == nil {
			j := heap.Pop(&q).(*job)
			running++
			go func() {
				j.due = s.attempt(ctx, j)
				done <- j
			}()
		}
		var due <-chan time.Time
		var timer *time.Timer
		if !s.Paused() && running < parallelism && len(q) > 0 {
			timer = time.NewTimer(time.Until(q[0].due))
			due = timer.C
		}
		select {
		case <-ctx.Done():
		case <-due:
		case <-s.wake:
			reload()
		case <-poll.C:
			reload()
		case j := <-done:
			running--
			id := j.task.ID
			if j.due.IsZero() {
				delete(known, id)
				s.update(id, transfer.Progress{})
			} else {
				heap.Push(&q, j)
				s.update(id, transfer.Progress{Status: database.Detected, RetryAt: j.due, Phase: j.phase})
			}
		}
		if timer != nil {
			timer.Stop()
		}
	}
	// Do not close SQLite while a worker is restoring backups or recording its outcome.
	for ; running > 0; running-- {
		<-done
	}
	s.mu.Lock()
	clear(s.progress)
	s.mu.Unlock()
}
