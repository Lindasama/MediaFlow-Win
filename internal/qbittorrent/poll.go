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

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

type torrent struct {
	Hash     string  `json:"hash"`
	Name     string  `json:"name"`
	Category string  `json:"category"`
	Content  string  `json:"content_path"`
	Progress float64 `json:"progress"`
	Left     int64   `json:"amount_left"`
	State    string  `json:"state"`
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
	Total    int      `json:"total"`
	Eligible int      `json:"eligible"`
	Failed   int      `json:"failed"`
	Warnings []string `json:"warnings,omitempty"`
}

type PollResult struct {
	Report
	Files []database.Source
}

func (s *webSession) completed(ctx context.Context, c config.Config, t torrent) ([]database.Source, error) {
	if len(t.Hash) != 40 && len(t.Hash) != 64 {
		return nil, errors.New("无效种子标识")
	}
	if _, err := hex.DecodeString(t.Hash); err != nil {
		return nil, errors.New("无效种子标识")
	}
	content, err := parser.MapDownload(t.Content, c.QBRemoteRoot, c.SourcePaths[0])
	if err != nil {
		return nil, err
	}
	if !allowed(content, c.AppDir, c.SourcePaths) {
		return nil, errors.New("下载路径不在已配置的源目录中")
	}
	entries, err := s.files(ctx, t.Hash)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if video(entry.Name) && entry.Progress == 1 && (entry.Priority == nil || *entry.Priority > 0) {
			if entry.Priority == nil || entry.Size == nil || *entry.Size <= 0 {
				return nil, errors.New("WebUI 缺少文件大小或优先级")
			}
		}
	}
	files, err := completedFiles(ctx, content, "", entries)
	if err != nil {
		return nil, err
	}
	for i := range files {
		if !allowed(files[i].Path, c.AppDir, c.SourcePaths) || c.AppDir != "" && parser.Within(filepath.Dir(files[i].Path), c.AppDir) {
			return nil, errors.New("下载文件超出允许范围")
		}
		files[i].Category = t.Category
	}
	return files, nil
}

// Poll uses a single authenticated session. Only read operations are issued
// after login. A bad or unavailable torrent must not starve the other shows.
func Poll(ctx context.Context, c config.Config) (PollResult, error) {
	var result PollResult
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
	sort.SliceStable(jobs, func(i, j int) bool { return jobs[i].Hash < jobs[j].Hash })
	type batch struct {
		files []database.Source
		err   error
	}
	batches := make([]batch, len(jobs))
	var wg sync.WaitGroup
	work := make(chan int)
	for i := 0; i < min(4, len(jobs)); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range work {
				batches[idx].files, batches[idx].err = s.completed(ctx, c, jobs[idx])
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
	for i, b := range batches {
		if b.err != nil {
			result.Failed++
			if len(result.Warnings) < 5 {
				result.Warnings = append(result.Warnings, fmt.Sprintf("%s · %v", jobs[i].Name, b.err))
			}
			continue
		}
		for _, file := range b.files {
			key := strings.ToLower(file.Path)
			if !seen[key] {
				result.Files = append(result.Files, file)
				seen[key] = true
			}
		}
	}
	sort.Slice(result.Files, func(i, j int) bool { return result.Files[i].Path < result.Files[j].Path })
	return result, nil
}
