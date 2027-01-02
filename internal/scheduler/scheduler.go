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
	"mediaflow/internal/library"
	"mediaflow/internal/qbittorrent"
	"mediaflow/internal/schedule"
	"mediaflow/internal/tmdb"
	"mediaflow/internal/transfer"
)

type Scheduler struct {
	calendar               *schedule.Planner
	library                libraryJobs
	fetchImages            transfer.FetchImages
	prepareRepair          transfer.PrepareRepair
	slots                  chan struct{}
	cfg                    config.Config
	polling                sync.Mutex
	qbCache                qbittorrent.Cache
	lastPoll               PollStatus
	maintenanceWarning     string
	db                     *database.Store
	roots                  []string
	interval, stable, base time.Duration
	wake                   chan struct{}
	emby                   *emby.Client
	engine                 *transfer.Engine
	broadcast              transfer.SeasonLookup
	freshBroadcast         transfer.SeasonLookup
	rechecking             sync.Mutex
	scrape                 func(context.Context, *database.Store, int64, *tmdb.Binding) (*tmdb.Prepared, error)
	push                   func(context.Context, *database.Store, int64, *tmdb.Prepared, func(transfer.Progress)) (transfer.Result, error)
	mu                     sync.Mutex
	progress               map[int64]transfer.Progress
	paused                 bool
	pauseCount             uint64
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
		slots:  make(chan struct{}, parallelism),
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
	s.fetchImages = func(ctx context.Context, r database.Record, names []string) (map[string][]byte, error) {
		return scraper.BoundArtwork(ctx, db, r, names)
	}
	s.prepareRepair = func(ctx context.Context, source string, b *tmdb.Binding) (*tmdb.Prepared, error) {
		return scraper.PrepareBound(ctx, db, source, b)
	}
	s.push = engine.TryTransferRecord
	s.engine = engine
	s.calendar = schedule.New(cfg, db, scraper)
	s.broadcast = scraper.SeasonBroadcast
	s.freshBroadcast = scraper.RecheckBroadcast
	if cfg.EmbyURL != "" || cfg.EmbyKey != "" {
		s.emby, err = emby.New(cfg)
		if err != nil {
			return nil, err
		}
		s.emby.OnBatch = func(n int, err error) {
			if err != nil {
				db.Notify("Emby", "error", fmt.Sprintf("本批 %d 项刷新异常。%v", n, err))
				return
			}
			db.Notify("Emby", "info", fmt.Sprintf("Emby 已接受 %d 项局部刷新请求，入库结果以 Emby 索引为准", n))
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
	return s.PollProgress(ctx, nil)
}

func (s *Scheduler) PollProgress(ctx context.Context, progress func(int, int, string)) (qbittorrent.PollResult, error) {
	return s.Sync(ctx, progress, false, true)
}

func (s *Scheduler) Sync(ctx context.Context, progress func(int, int, string), full, verifyNew bool) (qbittorrent.PollResult, error) {
	if !s.polling.TryLock() {
		return qbittorrent.PollResult{}, errors.New("正在查询 qBittorrent，请稍后重试")
	}
	defer s.polling.Unlock()
	s.mu.Lock()
	s.lastPoll.Running = true
	s.mu.Unlock()
	var verify *database.Store
	if verifyNew {
		verify = s.db
	}
	result, err := qbittorrent.PollCached(ctx, s.cfg, progress, &s.qbCache, full, verify)
	status := PollStatus{Report: result.Report, Time: time.Now(), Videos: len(result.Files)}
	if err != nil {
		status.Error = err.Error()
	}
	s.mu.Lock()
	s.lastPoll = status
	s.mu.Unlock()
	if ctx.Err() == nil {
		if err != nil {
			s.db.Notify("同步", "error", "qBittorrent 查询失败，请在资源中心检查连接和映射")
		} else if result.Failed+result.Partial > 0 {
			s.db.Notify("同步", "warning", fmt.Sprintf("%d 个种子无法读取，%d 个种子部分可用", result.Failed, result.Partial))
		}
	}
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
		n, err := s.db.DiscoverScan(ctx, qbittorrent.ApplyRules(s.cfg, result.Files))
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
			count, err = s.db.DiscoverScan(ctx, qbittorrent.ApplyRules(s.cfg, files))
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
	if value && !s.paused {
		s.pauseCount++
	}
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
			s.db.Notify("Emby", "error", "刷新请求未入队。"+err.Error())
		}
	}
}

func (s *Scheduler) RefreshEmby(ctx context.Context, id int64) error {
	if s.emby == nil || s.engine == nil {
		return errors.New("请先保存 Emby 服务地址、API Key 和媒体库目标")
	}
	video, err := s.engine.RefreshVideo(ctx, s.db, id)
	if err != nil {
		return err
	}
	return s.emby.Enqueue(video)
}

func (s *Scheduler) Seasons(ctx context.Context) ([]transfer.Season, error) {
	if s.engine == nil {
		return []transfer.Season{}, nil
	}
	return s.engine.Seasons(ctx, s.db, s.Paused())
}

func (s *Scheduler) Calendar(rows []transfer.Season) []library.CalendarSeason {
	return s.calendar.Calendar(rows)
}

func (s *Scheduler) ChangeEdition(ctx context.Context, id int64, v transfer.EditionAction) error {
	if s.engine == nil {
		return errors.New("请先配置媒体库")
	}
	return s.engine.ChangeEdition(ctx, s.db, id, v, s.refresh)
}

func (s *Scheduler) Recheck(ctx context.Context, k database.SeasonKey) error {
	if s.engine == nil {
		return errors.New("请先配置媒体库")
	}
	if !s.rechecking.TryLock() {
		return errors.New("另一个季正在复查，请稍后再试")
	}
	defer s.rechecking.Unlock()
	err := s.engine.Recheck(ctx, s.db, k, s.freshBroadcast, s.refresh, s.Paused)
	if err == nil {
		s.calendar.Wake()
	}
	return err
}

func (s *Scheduler) MaintenanceWarning() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.maintenanceWarning
}

func (s *Scheduler) maintain(ctx context.Context, key database.SeasonKey, lookup transfer.SeasonLookup) {
	if s.engine == nil || s.Paused() {
		return
	}
	err := s.engine.Maintain(ctx, s.db, key, lookup, s.refresh)
	if ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	if err != nil {
		s.maintenanceWarning = err.Error()
	} else if key.ID == 0 {
		s.maintenanceWarning = ""
	}
	s.mu.Unlock()
	if err != nil {
		log.Printf("动画库自动整理，稍后复查: %v", err)
		s.db.Notify("整理", "warning", err.Error())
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
	var previous lossSnapshot
	for {
		s.maintain(ctx, database.SeasonKey{}, s.broadcast)
		if !s.Paused() && s.prepareRepair != nil {
			jobs, e := s.db.PendingArt(ctx)
			if e != nil && ctx.Err() == nil {
				log.Printf("补图队列: %v", e)
			}
			for _, j := range jobs {
				if ctx.Err() != nil || s.Paused() {
					break
				}
				if e = s.engine.FillArt(ctx, s.db, j, s.prepareRepair, s.refresh); e != nil && ctx.Err() == nil {
					log.Printf("任务 %d 补图: %v", j.ID, e)
				}
			}
		}
		if s.cfg.AutoRepair {
			previous = s.autoRepair(ctx, previous)
		}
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
	if s.engine != nil {
		if err := s.engine.Recover(ctx, s.db); err != nil {
			log.Printf("媒体库恢复: %v", err)
			s.db.Notify("恢复", "error", err.Error())
		}
	}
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
	calendarDone := make(chan struct{})
	go func() { defer close(calendarDone); s.calendar.Run(work, s.Seasons) }()
	if s.scrape != nil {
		s.dispatch(work)
	} else {
		<-work.Done()
	}
	cancel()
	s.CloseLibraryJobs()
	<-scanDone
	<-maintenanceDone
	<-calendarDone
	if stopRefresh != nil {
		stopRefresh()
		return <-flushed
	}
	return nil
}
