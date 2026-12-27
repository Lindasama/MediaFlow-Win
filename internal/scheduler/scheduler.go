// Package scheduler runs the persistent discovery queue and local media pipeline.
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"sync"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/emby"
	"mediaflow/internal/qbittorrent"
	"mediaflow/internal/tmdb"
	"mediaflow/internal/transfer"
)

type Scheduler struct {
	cfg                    config.Config
	polling                sync.Mutex
	lastPoll               PollStatus
	db                     *database.Store
	roots                  []string
	interval, stable, base time.Duration
	wake                   chan struct{}
	emby                   *emby.Client
	engine                 *transfer.Engine
	broadcast              transfer.SeasonLookup
	scrape                 func(context.Context, *database.Store, int64, *tmdb.Binding) (*tmdb.Prepared, error)
	push                   func(context.Context, *database.Store, int64, *tmdb.Prepared, func(transfer.Progress)) (transfer.Result, error)
	mu                     sync.Mutex
	progress               map[int64]transfer.Progress
	paused                 bool
	manualOnly             bool
}

func New(cfg config.Config, db *database.Store) (*Scheduler, error) {
	if db == nil {
		return nil, errors.New("missing scheduler database")
	}
	if cfg.ScanMinutes < 1 || cfg.ScanMinutes > int((1<<63-1)/time.Minute) {
		return nil, errors.New("invalid scan interval")
	}
	s := &Scheduler{cfg: cfg, db: db, roots: append([]string(nil), cfg.SourcePaths...), interval: time.Duration(cfg.ScanMinutes) * time.Minute,
		stable: stableWindow, base: 5 * time.Second, wake: make(chan struct{}, 1), progress: make(map[int64]transfer.Progress)}
	// First launch still accepts notifications and scans before setup is complete.
	if cfg.Destination() == "" {
		return s, nil
	}
	s.manualOnly = !cfg.MetadataReady()
	scraper, err := tmdb.NewLookup(cfg)
	if err != nil {
		return nil, err
	}
	engine, err := transfer.New(cfg)
	if err != nil {
		return nil, err
	}
	s.scrape = scraper.ScrapeRecord
	s.push = engine.TryTransferRecord
	if (cfg.AutoArchive || cfg.AutoUpgradeBD) && (cfg.Layout == "categorized" || cfg.Layout == "merged") {
		s.engine = engine
		s.broadcast = scraper.SeasonBroadcast
	}
	if cfg.EmbyURL != "" || cfg.EmbyKey != "" {
		s.emby, err = emby.New(cfg)
		if err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Discover implements qbittorrent.Recorder. The request can finish as soon as
// SQLite commits; subsequent work uses the service context, not the request.
func (s *Scheduler) Discover(ctx context.Context, files []database.Source) (int64, error) {
	n, err := s.db.Discover(ctx, files)
	if err == nil && n > 0 {
		s.Wake()
	}
	return n, err
}

func (s *Scheduler) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

type PollStatus struct {
	qbittorrent.Report
	Running bool      `json:"running"`
	Time    time.Time `json:"time"`
	Error   string    `json:"error,omitempty"`
	Videos  int       `json:"videos"`
}

func (s *Scheduler) PollStatus() PollStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastPoll
}

func (s *Scheduler) Poll(ctx context.Context) (qbittorrent.PollResult, error) {
	if !s.polling.TryLock() {
		return qbittorrent.PollResult{}, errors.New("正在查询 qBittorrent，请稍后重试")
	}
	defer s.polling.Unlock()
	s.mu.Lock()
	s.lastPoll.Running = true
	s.mu.Unlock()
	result, err := qbittorrent.Poll(ctx, s.cfg)
	status := PollStatus{Report: result.Report, Time: time.Now(), Videos: len(result.Files)}
	if err != nil {
		status.Error = err.Error()
	}
	s.mu.Lock()
	s.lastPoll = status
	s.mu.Unlock()
	return result, err
}

// WebUI mode must not fall through to directory enumeration on failure.
// A missing root must not suppress discovery under the remaining roots.
func (s *Scheduler) Scan(ctx context.Context) (int64, error) {
	if s.cfg.WebUI() {
		result, err := s.Poll(ctx)
		if err != nil {
			return 0, err
		}
		n, err := s.db.DiscoverScan(ctx, result.Files)
		if n > 0 {
			s.Wake()
		}
		return n, err
	}
	var total int64
	var failures error
	for _, root := range s.roots {
		if err := ctx.Err(); err != nil {
			return total, errors.Join(failures, err)
		}
		files, err := qbittorrent.Scan(ctx, root)
		if err == nil {
			var count int64
			count, err = s.db.DiscoverScan(ctx, files)
			if count > 0 {
				s.Wake()
			}
			total += count
		}
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("scan %s: %w", root, err))
		}
	}
	return total, failures
}

func (s *Scheduler) Pause(value bool) {
	s.mu.Lock()
	s.paused = value
	s.mu.Unlock()
	s.Wake()
}
func (s *Scheduler) Paused() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.paused
}

func (s *Scheduler) scanLoop(ctx context.Context) {
	if s.cfg.QBMode == "webui_preview" {
		return
	}
	if s.cfg.QBMode == "webui_auto" {
		if _, err := s.Scan(ctx); err != nil && ctx.Err() == nil {
			log.Print(err)
		}
	}
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := s.Scan(ctx); err != nil && ctx.Err() == nil {
				log.Print(err)
			}
		}
	}
}

func (s *Scheduler) refresh(lib string) {
	if s.emby != nil {
		if err := s.emby.Enqueue(lib); err != nil {
			log.Printf("Emby enqueue: %v", err)
		}
	}
}

func (s *Scheduler) maintain(ctx context.Context, key database.SeasonKey, lookup transfer.SeasonLookup) {
	if s.engine == nil || s.Paused() {
		return
	}
	if err := s.engine.Maintain(ctx, s.db, key, lookup, s.refresh); err != nil && ctx.Err() == nil {
		log.Printf("动画库自动整理，稍后复查: %v", err)
	}
}

// Also recheck completed records when the last broadcast status changes
// after the final download. This loop never discovers or enqueues downloads.
func (s *Scheduler) maintenanceLoop(ctx context.Context) {
	if s.engine == nil {
		return
	}
	ticker := time.NewTicker(min(s.interval, transfer.RetryDelay))
	defer ticker.Stop()
	for {
		s.maintain(ctx, database.SeasonKey{}, s.broadcast)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Progress includes tasks waiting for their next retry.
func (s *Scheduler) Progress() map[int64]transfer.Progress {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.progress)
}

func (s *Scheduler) update(id int64, p transfer.Progress) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.Status == "" {
		delete(s.progress, id)
	} else {
		s.progress[id] = p
	}
}

// Run owns the scanner, workers and refresh consumer for the service lifetime.
func (s *Scheduler) Run(ctx context.Context) error {
	if s.scrape != nil {
		if err := s.db.RecoverQueue(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("recover queue: %w", err)
		}
	}
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	scanDone := make(chan struct{})
	go func() { defer close(scanDone); s.scanLoop(work) }()
	var stopRefresh context.CancelFunc
	var flushed chan error
	if s.emby != nil {
		var refresh context.Context
		refresh, stopRefresh = context.WithCancel(context.Background())
		flushed = make(chan error, 1)
		go func() { flushed <- s.emby.Run(refresh) }()
	}
	maintenanceDone := make(chan struct{})
	go func() { defer close(maintenanceDone); s.maintenanceLoop(work) }()
	if s.scrape != nil {
		s.dispatch(work)
	} else {
		<-work.Done()
	}
	cancel()
	<-scanDone
	<-maintenanceDone
	if stopRefresh != nil {
		stopRefresh()
		return <-flushed
	}
	return nil
}
