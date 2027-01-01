package schedule

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/library"
	"mediaflow/internal/qbittorrent"
)

type Planner struct {
	cfg          config.Config
	db           *database.Store
	client       source
	wake         chan struct{}
	track        chan struct{}
	index        catalogue
	catalogueDue time.Time
	linksDue     time.Time

	// Readers only observe immutable snapshots. External services and SQLite
	// are never called with the read-side lock held.
	writes       sync.Mutex
	mu           sync.RWMutex
	states       map[key]snapshot
	rows         []library.Season
	links        []database.Series
	downloadedAt time.Time
	current      downloads
}

func New(cfg config.Config, db *database.Store, client source) *Planner {
	return &Planner{cfg: cfg, db: db, client: client, wake: make(chan struct{}, 1), track: make(chan struct{}, 1), states: map[key]snapshot{}}
}

func (p *Planner) Wake() {
	if p == nil {
		return
	}
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func cacheKey(k key) string { return fmt.Sprintf("airing:v1:%s:%d:%d", k.Provider, k.ID, k.Season) }

func (p *Planner) state(k key) (snapshot, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	v, ok := p.states[k]
	return v, ok
}

func (p *Planner) restore(ctx context.Context, k key) error {
	if _, ok := p.state(k); ok {
		return nil
	}
	var v snapshot
	raw, err := p.db.Setting(ctx, cacheKey(k))
	if err == nil {
		if err = json.Unmarshal([]byte(raw), &v); err != nil {
			log.Printf("忽略损坏的放送缓存 %s: %v", cacheKey(k), err)
			v = snapshot{}
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	p.mu.Lock()
	p.states[k] = v
	p.mu.Unlock()
	return nil
}

func (p *Planner) save(ctx context.Context, k key, change func(*snapshot) bool) error {
	p.writes.Lock()
	defer p.writes.Unlock()
	v, ok := p.state(k)
	if !ok || !change(&v) {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err = p.db.SaveSettings(ctx, map[string]string{cacheKey(k): string(raw)}); err != nil {
		return err
	}
	p.mu.Lock()
	p.states[k] = v
	p.mu.Unlock()
	return nil
}

func (p *Planner) catalogue(ctx context.Context, now time.Time) {
	if now.Before(p.catalogueDue) {
		return
	}
	request, cancel := context.WithTimeout(ctx, 24*time.Second)
	defer cancel()
	raw, err := p.client.CalendarData(request)
	var idx catalogue
	if err == nil {
		idx, err = parseCatalogue(raw)
	}
	if err != nil {
		if ctx.Err() == nil {
			log.Print("Bangumi Data 暂不可用，保留原有排期映射")
		}
		p.catalogueDue = now.Add(30 * time.Minute)
		return
	}
	p.index = idx
	p.catalogueDue = now.Add(6 * time.Hour)
}

func (p *Planner) update(ctx context.Context, rows []library.Season, now time.Time) error {
	var active []library.Season
	for _, s := range rows {
		if s.ID <= 0 || s.Season < 1 || s.Folders["Serial"] == 0 || s.Broadcast == "已完结" || !config.ValidProvider(s.Provider) {
			continue
		}
		k := identify(s)
		if err := p.restore(ctx, k); err != nil {
			return err
		}
		prev, _ := p.state(k)
		if prev.Ended && (s.CheckedAt == nil || !s.CheckedAt.After(prev.Checked) || s.Broadcast != "连载中") {
			continue
		}
		active = append(active, s)
	}
	links := p.links
	if len(active) > 0 {
		if !now.Before(p.linksDue) {
			var err error
			links, err = p.db.SeriesList(ctx)
			if err != nil {
				return err
			}
			p.linksDue = now.Add(5 * time.Minute)
		}
	} else {
		links = nil
		p.linksDue = time.Time{}
	}
	p.mu.Lock()
	first := len(p.rows) == 0
	p.rows, p.links = active, links
	p.mu.Unlock()
	if first && len(active) > 0 && p.cfg.WebUI() {
		select {
		case p.track <- struct{}{}:
		default:
		}
	}
	for _, s := range active {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		k := identify(s)
		old, _ := p.state(k)
		if old.Due.After(now) && old.Due.Sub(now) <= 6*time.Hour {
			continue
		}
		p.catalogue(ctx, now)
		idx := p.index
		if idx == nil {
			lookup := k
			if lookup.Provider != "tmdb" {
				lookup.Season = 0
			}
			idx = catalogue{lookup: &old.Listing}
		}
		linked, l := idx.resolve(k, links)
		updated := p.query(ctx, s, old, linked, l, now)
		if updated.Due.After(p.catalogueDue) && p.index == nil {
			updated.Due = p.catalogueDue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := p.save(ctx, k, func(v *snapshot) bool {
			updated.History = v.History
			*v = updated
			return true
		}); err != nil {
			return err
		}
	}
	return nil
}

func (p *Planner) syncDownloads(ctx context.Context) error {
	p.mu.RLock()
	rows, links := p.rows, p.links
	p.mu.RUnlock()
	if len(rows) == 0 {
		return nil
	}
	var active []library.Season
	for _, s := range rows {
		if v, ok := p.state(identify(s)); ok && !v.Ended {
			active = append(active, s)
		}
	}
	if len(active) == 0 {
		return nil
	}
	request, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	list, err := qbittorrent.Tracking(request, p.cfg)
	if err != nil {
		return err
	}
	current := matchDownloads(active, links, list)
	now := time.Now()
	p.mu.Lock()
	p.current, p.downloadedAt = current, now
	p.mu.Unlock()
	for _, s := range active {
		k := identify(s)
		if err := p.save(ctx, k, func(v *snapshot) bool {
			h := history(v.History, current[k], now.Unix())
			if slices.Equal(h, v.History) {
				return false
			}
			v.History = h
			return true
		}); err != nil {
			return err
		}
	}
	return nil
}

func (p *Planner) trackLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	failed := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-p.track:
		}
		err := p.syncDownloads(ctx)
		if err != nil && !failed && ctx.Err() == nil {
			log.Print("放送日历暂时无法更新下载状态，将自动重试")
		}
		failed = err != nil
	}
}

func (p *Planner) Run(ctx context.Context, read func(context.Context) ([]library.Season, error)) {
	if p == nil {
		return
	}
	if p.cfg.WebUI() {
		done := make(chan struct{})
		go func() { defer close(done); p.trackLoop(ctx) }()
		defer func() { <-done }()
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	var rows []library.Season
	var reload time.Time
	for ctx.Err() == nil {
		now := time.Now()
		var err error
		if !now.Before(reload) {
			rows, err = read(ctx)
			if err == nil {
				reload = now.Add(5 * time.Minute)
			}
		}
		if err == nil {
			err = p.update(ctx, rows, now)
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("读取放送日历失败，将自动重试: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-p.wake:
			reload = time.Time{}
			p.linksDue = time.Time{}
		case <-ticker.C:
		}
	}
}

// Calendar uses current receipts even if polling has not yet noticed a
// rollback, a new episode or an archive.
func (p *Planner) Calendar(rows []library.Season) []library.CalendarSeason {
	if p == nil {
		return library.Following(rows)
	}
	now := time.Now()
	p.mu.RLock()
	defer p.mu.RUnlock()
	result := make([]library.CalendarSeason, 0)
	for _, s := range rows {
		k := identify(s)
		v := p.states[k]
		if v.Ended || s.Broadcast == "已完结" {
			continue
		}
		if s.Broadcast == "未确认" && (v.Airing || v.Hiatus) {
			s.Broadcast = "连载中"
		}
		shows := library.Following([]library.Season{s})
		if len(shows) == 0 {
			continue
		}
		show := shows[0]
		if !v.Checked.IsZero() {
			show.Checked = v.Checked.Unix()
		}
		show.Stale = v.Stale || !v.Due.IsZero() && now.After(v.Due.Add(10*time.Minute))
		if !p.cfg.WebUI() {
			show.Tracking = "disabled"
		} else if now.Sub(p.downloadedAt) >= 3*time.Minute {
			show.Tracking = "offline"
		} else {
			show.Tracking = "online"
		}
		if v.Hiatus {
			show.Note = "休播中"
			show.Slots = []library.CalendarSlot{}
		} else {
			if !v.Checked.IsZero() || len(v.Events) > 0 {
				show.Slots = slices.Clone(v.Events)
			}
			owned := collected(s)
			slots := make([]library.CalendarSlot, 0, len(show.Slots))
			for _, event := range show.Slots {
				if !valid(event.Airing, 0) {
					continue
				}
				event.Collected = owned[event.Episode]
				addDownload(&event, p.current[k], p.downloadedAt, now)
				// Completed seeds can remain in qBittorrent indefinitely after
				// a rollback. They are history, not today's pending imports.
				oldSeed := event.At < now.Add(-24*time.Hour).Unix() && (event.Download == "" || event.Download == awaitingImport)
				if event.Date < localDay(now.Unix()) && (event.Collected || oldSeed) {
					continue
				}
				if !show.Stale && show.Tracking == "online" {
					predict(&event, v.History, v.Events)
				}
				slots = append(slots, event)
			}
			show.Slots = slots
			if len(slots) == 0 {
				show.Note = "排期待确认"
				if v.Withdrawn > 0 {
					show.Note = "原排期已撤回"
				}
			}
		}
		result = append(result, show)
	}
	return result
}
