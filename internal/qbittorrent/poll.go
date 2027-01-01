package qbittorrent

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	diskcache "mediaflow/internal/cache"
	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

type torrent struct {
	Added     int64   `json:"added_on"`
	ETA       int64   `json:"eta"`
	Hash      string  `json:"hash"`
	Name      string  `json:"name"`
	Category  string  `json:"category"`
	Content   string  `json:"content_path"`
	Progress  float64 `json:"progress"`
	Left      int64   `json:"amount_left"`
	State     string  `json:"state"`
	Size      int64   `json:"size"`
	TotalSize int64   `json:"total_size"`
	Completed int64   `json:"completed"`
	Finished  int64   `json:"completion_on"`
	SavePath  string  `json:"save_path"`
}

func (t torrent) ready() bool {
	if t.Progress != 1 || t.Left != 0 {
		return false
	}
	switch t.State {
	case "uploading", "queuedUP", "pausedUP", "stoppedUP", "stalledUP", "forcedUP":
		return true
	}
	return false
}

type Report struct {
	Total    int            `json:"total"`
	Eligible int            `json:"eligible"`
	Failed   int            `json:"failed"`
	Partial  int            `json:"partial"`
	Warnings []string       `json:"warnings,omitempty"`
	Cached   int            `json:"cached"`
	Loaded   int            `json:"loaded"`
	Mappings map[string]int `json:"mappings,omitempty"`
}

type PollResult struct {
	Report
	Files    []database.Source
	Filtered []database.Source
}

type cachedTorrent struct {
	Info    torrent
	Entries []torrentFile
	At      time.Time
}
type Cache struct {
	mu    sync.Mutex
	items map[string]cachedTorrent
}
type batch struct {
	files          []database.Source
	err            error
	mapping        string
	cache          cachedTorrent
	reused, loaded bool
}

func (s *webSession) completed(ctx context.Context, c config.Config, t torrent, prev cachedTorrent, b *batch, db *database.Store) ([]database.Source, error) {
	if len(t.Hash) != 40 && len(t.Hash) != 64 {
		return nil, errors.New("无效种子标识")
	}
	if _, err := hex.DecodeString(t.Hash); err != nil {
		return nil, errors.New("无效种子标识")
	}
	content, rule, err := c.ResolveDownload(t.Content)
	if err != nil {
		return nil, err
	}
	if !allowed(content, c.AppDir, c.SourcePaths) {
		return nil, errors.New("下载路径不在已配置的源目录中")
	}
	b.mapping = rule
	var files []database.Source
	if prev.Info == t && !prev.At.After(time.Now()) && time.Since(prev.At) < 2*time.Hour {
		files, err = verifiedFiles(ctx, content, "", prev.Entries, true)
		b.reused = err == nil
		// A changed selection may leave completion and size unchanged.
		// Re-fetch before any new candidate can enter the automatic queue.
		if db != nil && b.reused {
			for _, f := range files {
				if ExtraReason(f.Path) != "" {
					continue
				}
				reason, e := db.ScanReason(ctx, f)
				if e != nil {
					return nil, e
				}
				if reason == "" {
					b.reused = false
					break
				}
			}
		}
	}
	if b.reused {
		b.cache = prev
	} else {
		b.loaded = true
		entries, e := s.files(ctx, t.Hash)
		if e != nil {
			return nil, e
		}
		files, err = verifiedFiles(ctx, content, "", entries, true)
		if err == nil {
			b.cache = cachedTorrent{t, entries, time.Now()}
		}
	}
	for i := range files {
		if !allowed(files[i].Path, c.AppDir, c.SourcePaths) || c.AppDir != "" && parser.Within(filepath.Dir(files[i].Path), c.AppDir) {
			return nil, errors.New("下载文件超出允许范围")
		}
		files[i].Category = t.Category
	}
	return files, err
}

// Poll uses a single authenticated session. Only read operations are issued
// after login. A bad or unavailable torrent must not starve the other shows.
func Poll(ctx context.Context, c config.Config) (PollResult, error) {
	return PollProgress(ctx, c, nil)
}

func PollProgress(ctx context.Context, c config.Config, progress func(int, int, string)) (PollResult, error) {
	return PollCached(ctx, c, progress, nil, true, nil)
}

func PollCached(ctx context.Context, c config.Config, progress func(int, int, string), cache *Cache, full bool, db *database.Store) (PollResult, error) {
	var result PollResult
	var prior map[string]cachedTorrent
	disk := diskcache.New(c)
	key := "qb:" + c.Revision + ":" + c.QBURL
	if cache != nil {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		if !full && !c.QBFullScan {
			prior = cache.items
			if prior == nil {
				if raw, _ := disk.Read(key); raw != nil {
					if err := json.Unmarshal(raw, &prior); err != nil {
						disk.Drop(key)
						prior = nil
					}
				}
			}
		}
	}
	if !c.WebUI() || len(c.SourcePaths) == 0 || c.QBUsername == "" || c.QBPassword == "" || c.QBURL == "" {
		return result, errors.New("请先配置 qBittorrent WebUI 与下载源目录")
	}
	s, err := login(ctx, c)
	if err != nil {
		return result, err
	}
	body, err := s.fetch(ctx, http.MethodGet, "/api/v2/torrents/info?filter=completed", nil, 32<<20)
	if err != nil {
		return result, err
	}
	var torrents []torrent
	if err = json.Unmarshal(body, &torrents); err != nil || torrents == nil {
		return result, errors.New("无法解析 qBittorrent 已完成任务列表")
	}
	result.Total = len(torrents)
	var jobs []torrent
	for _, t := range torrents {
		if t.ready() && accepted(c, t.Category) {
			jobs = append(jobs, t)
		}
	}
	result.Eligible = len(jobs)
	if progress != nil {
		progress(0, len(jobs), "")
	}
	var progressMu sync.Mutex
	finished := 0
	sort.SliceStable(jobs, func(i, j int) bool { return jobs[i].Hash < jobs[j].Hash })
	batches := make([]batch, len(jobs))
	var wg sync.WaitGroup
	work := make(chan int)
	for i := 0; i < min(4, len(jobs)); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range work {
				t := jobs[idx]
				b := &batches[idx]
				b.files, b.err = s.completed(ctx, c, t, prior[t.Hash], b, db)
				if progress != nil {
					progressMu.Lock()
					finished++
					progress(finished, len(jobs), jobs[idx].Name)
					progressMu.Unlock()
				}
			}
		}()
	}
send:
	for idx := range jobs {
		select {
		case work <- idx:
		case <-ctx.Done():
			break send
		}
	}
	close(work)
	wg.Wait()
	if err = ctx.Err(); err != nil {
		return result, err
	}
	seen := map[string]bool{}
	next := make(map[string]cachedTorrent)
	budget := 100000
	result.Mappings = map[string]int{}
	for i, b := range batches {
		if b.reused {
			result.Cached++
		}
		if b.loaded {
			result.Loaded++
		}
		if b.mapping != "" {
			result.Mappings[b.mapping]++
		}
		if b.err == nil && b.cache.Entries != nil && len(b.cache.Entries) <= budget && len(next) < 10000 {
			next[jobs[i].Hash] = b.cache
			budget -= len(b.cache.Entries)
		}
		if b.err != nil {
			if len(b.files) > 0 {
				result.Partial++
			} else {
				result.Failed++
			}
			if len(result.Warnings) < 5 {
				result.Warnings = append(result.Warnings, fmt.Sprintf("%s · %v", jobs[i].Name, b.err))
			}
		}
		for _, file := range b.files {
			key := strings.ToLower(file.Path)
			if !seen[key] {
				if ExtraReason(file.Path) != "" {
					result.Filtered = append(result.Filtered, file)
				} else {
					result.Files = append(result.Files, file)
				}
				seen[key] = true
			}
		}
	}
	if cache != nil {
		cache.items = next
		if disk != nil {
			raw, e := json.Marshal(next)
			if e != nil {
				return result, e
			}
			disk.Put(key, raw, time.Now().Add(2*time.Hour))
		}
	}
	sort.Slice(result.Files, func(i, j int) bool { return result.Files[i].Path < result.Files[j].Path })
	sort.Slice(result.Filtered, func(i, j int) bool { return result.Filtered[i].Path < result.Filtered[j].Path })
	return result, nil
}
