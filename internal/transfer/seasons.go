package transfer

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/tmdb"
)

// Broadcast snapshots are informative only. A cached diagnostic must never
// authorize a move. Maintenance always obtains a new decision from lookup.
type seasonCheck struct {
	At        time.Time
	Broadcast tmdb.Broadcast
	Issue     string
	Losses    map[int64]bool `json:",omitempty"` // true if the video itself is absent
	FileIssue string         `json:",omitempty"`
}

func (e *Engine) checkKey(k database.SeasonKey) string {
	return fmt.Sprintf("season:v1:%x:%s:%d:%d", sha256.Sum256([]byte(strings.ToLower(e.root))), k.Provider, k.ID, k.Season)
}

func (e *Engine) lastCheck(ctx context.Context, db *database.Store, k database.SeasonKey) (seasonCheck, error) {
	var c seasonCheck
	data, err := db.Setting(ctx, e.checkKey(k))
	if errors.Is(err, sql.ErrNoRows) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal([]byte(data), &c); err != nil {
		return c, fmt.Errorf("读取复查记录失败: %w", err)
	}
	return c, nil
}

func (e *Engine) saveCheck(ctx context.Context, db *database.Store, k database.SeasonKey, b tmdb.Broadcast, queried bool, problem error, checked *seasonCheck) error {
	c := seasonCheck{At: time.Now().UTC(), Broadcast: b}
	if !queried || checked == nil {
		last, err := e.lastCheck(ctx, db, k)
		if err != nil {
			return err
		}
		if !queried {
			c.Broadcast = last.Broadcast
		}
		if checked == nil {
			checked = &last
		}
	}
	c.Losses, c.FileIssue = checked.Losses, checked.FileIssue
	if problem != nil {
		c.Issue = problem.Error()
	}
	return e.storeCheck(ctx, db, k, c)
}

func (e *Engine) storeCheck(ctx context.Context, db *database.Store, k database.SeasonKey, c seasonCheck) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return db.SaveSettings(ctx, map[string]string{e.checkKey(k): string(data)})
}

// Inspect every episode even if the first receipt is missing. Keep file
// diagnostics separate from network and broadcast errors.
func (e *Engine) inspectSeason(ctx context.Context, db *database.Store, items []publication, c *seasonCheck) error {
	c.Losses = map[int64]bool{}
	c.FileIssue = ""
	var first error
	for i, p := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := e.verifyPublication(ctx, db, &items[i])
		if err == nil {
			continue
		}
		if first == nil {
			first = fmt.Errorf("E%02d 文件核验失败: %w", p.r.Episode, err)
			c.FileIssue = first.Error()
		}
		if !errors.Is(err, os.ErrNotExist) {
			continue
		}
		files, err := db.Files(ctx, p.r.ID)
		if err != nil {
			return err
		}
		for _, f := range files {
			lost, err := e.missing(f.Path, nil)
			if err != nil {
				break
			}
			if lost {
				c.Losses[p.r.ID] = f.Path == p.r.Target
				break
			}
		}
	}
	return first
}

func (e *Engine) RefreshLosses(ctx context.Context, db *database.Store, k database.SeasonKey) error {
	c, err := e.lastCheck(ctx, db, k)
	if err != nil {
		return err
	}
	groups, err := e.seasonGroups(ctx, db, k)
	if err != nil {
		return err
	}
	if err = e.inspectSeason(ctx, db, groups[k], &c); err != nil && c.FileIssue == "" {
		return err
	}
	return e.storeCheck(ctx, db, k, c)
}

type Season struct {
	Aired      int             `json:"aired"`
	Next       int             `json:"next"`
	NextDate   string          `json:"next_date"`
	CaughtUp   bool            `json:"caught_up"`
	Pending    []int           `json:"pending,omitempty"`
	RepairIDs  []int64         `json:"repair_ids,omitempty"`
	LostVideos []int64         `json:"lost_videos,omitempty"`
	Provider   string          `json:"provider"`
	ID         int             `json:"id"`
	Season     int             `json:"season"`
	Title      string          `json:"title"`
	Expected   int             `json:"expected"`
	Collected  int             `json:"collected"`
	Missing    []int           `json:"missing"`
	Duplicates []int           `json:"duplicates"`
	Folders    map[string]int  `json:"folders"`
	Episodes   []SeasonEpisode `json:"episodes"`
	Broadcast  string          `json:"broadcast"`
	State      string          `json:"state"`
	Reason     string          `json:"reason"`
	CheckedAt  *time.Time      `json:"checked_at,omitempty"`
	Issue      string          `json:"issue,omitempty"`
}

type SeasonEpisode struct {
	Lost    bool   `json:"lost,omitempty"`
	Damaged bool   `json:"damaged,omitempty"`
	Number  int    `json:"number"`
	Folder  string `json:"folder"`
	Path    string `json:"path"`
}

func (e *Engine) describe(k database.SeasonKey, items []publication, c seasonCheck, paused bool) Season {
	b := c.Broadcast
	s := Season{Provider: k.Provider, ID: k.ID, Season: k.Season, Title: items[len(items)-1].r.Title, Issue: c.Issue,
		Missing: []int{}, Duplicates: []int{}, Folders: map[string]int{}, Broadcast: "未确认"}
	if !c.At.IsZero() {
		s.CheckedAt = &c.At
	}
	if b.Count > 0 && b.Count <= 9999 {
		s.Expected = b.Count
	}
	switch {
	case b.FinalePending:
		s.Broadcast = "大结局先行配信"
	case b.Ended && !b.Airing:
		s.Broadcast = "已完结"
	case b.Airing:
		s.Broadcast = "连载中"
	}
	seen := make(map[int]int)
	extra := false
	for _, p := range items {
		ep := p.r.Episode
		lost, damaged := c.Losses[p.r.ID]
		if damaged {
			s.RepairIDs = append(s.RepairIDs, p.r.ID)
		}
		s.Episodes = append(s.Episodes, SeasonEpisode{Number: ep, Folder: p.group, Path: p.r.Target, Lost: lost, Damaged: damaged})
		if lost {
			s.LostVideos = append(s.LostVideos, p.r.ID)
			continue
		}
		seen[ep]++
		if seen[ep] == 2 {
			s.Duplicates = append(s.Duplicates, ep)
		}
		if s.Expected > 0 && ep > s.Expected {
			extra = true
		}
		s.Folders[p.group]++
	}
	if c.FileIssue != "" && (len(c.Losses) == 0 || len(s.RepairIDs) > 0) {
		s.Issue = strings.TrimSpace(s.Issue + "\n" + c.FileIssue)
	}
	s.Collected = len(seen)
	sort.Ints(s.Duplicates)
	sort.SliceStable(s.Episodes, func(i, j int) bool { return s.Episodes[i].Number < s.Episodes[j].Number })
	// With no declared total, only the gaps between received episodes are known.
	upper := s.Expected
	last := min(9999, s.Episodes[len(s.Episodes)-1].Number)
	if upper == 0 {
		upper = last
	}
	s.Next, s.NextDate = b.Next, b.NextDate
	if b.Airing && !b.Ended {
		upper = max(last, min(9999, b.Aired))
		if s.Expected > 0 {
			upper = min(upper, s.Expected)
		}
		for n := upper + 1; n <= s.Expected; n++ {
			s.Pending = append(s.Pending, n)
		}
	}
	s.Aired = min(9999, max(0, b.Aired))
	if b.Ended && !b.Airing && s.Expected > 0 {
		s.Aired = s.Expected
	}
	for i := 1; i <= upper; i++ {
		if seen[i] == 0 {
			s.Missing = append(s.Missing, i)
		}
	}
	s.CaughtUp = b.Airing && b.Aired > 0 && len(s.Missing) == 0 && s.Collected >= b.Aired && !extra && s.Issue == ""
	if err := duplicateEditions(items); err != nil {
		s.Issue = err.Error()
	}
	switch {
	case s.Issue != "":
		s.State, s.Reason = "issue", "上次复查遇到问题，请查看详情"
	case extra:
		s.State, s.Reason = "issue", "已有集号超过来源总集数，请核对分季"
	case s.Folders["Serial"] == 0:
		s.State, s.Reason = "archived", "没有待转入 WEBrip 的连载副本"
		if s.Folders["WEBrip"] == 0 {
			s.Reason = "已收版本均为蓝光，保留在 BDrip"
		}
	case !e.archive:
		s.State, s.Reason = "disabled", "完结自动归档未开启"
	case paused:
		s.State, s.Reason = "paused", "队列已暂停，暂缓自动整理"
	case s.Expected == 0:
		s.State, s.Reason = "unknown", "总集数未确认，暂不能判定收齐"
	case !finished(k.Provider, b):
		s.State, s.Reason = "waiting", "尚未确认本季完结"
		if b.Airing {
			s.Reason = "仍在连载，等待完结"
		}
	case len(s.Missing) > 0 || len(s.Pending) > 0:
		s.State, s.Reason = "missing", "完结后仍有缺集，等待补齐"
	default:
		s.State, s.Reason = "ready", "已满足集数条件，等待文件核验和归档"
	}
	return s
}

func (e *Engine) Seasons(ctx context.Context, db *database.Store, paused bool) ([]Season, error) {
	if e.layout == "" || e.layout == "legacy" {
		return []Season{}, nil
	}
	groups, err := e.seasonGroups(ctx, db, database.SeasonKey{})
	if err != nil {
		return nil, err
	}
	rows := make([]Season, 0, len(groups))
	for k, items := range groups {
		c, err := e.lastCheck(ctx, db, k)
		if err != nil {
			return nil, err
		}
		rows = append(rows, e.describe(k, items, c, paused))
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.Title != b.Title {
			return a.Title < b.Title
		}
		if a.Provider != b.Provider {
			return a.Provider < b.Provider
		}
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		return a.Season < b.Season
	})
	return rows, nil
}

// Recheck accepts only a season already owned by this library.
func (e *Engine) Recheck(ctx context.Context, db *database.Store, k database.SeasonKey, lookup SeasonLookup, refresh func(string), paused func() bool) error {
	if e.layout == "" || e.layout == "legacy" {
		return errors.New("当前目录布局不支持动画归档复查")
	}
	if k.ID <= 0 || k.Season <= 0 || paused == nil || lookup == nil || refresh == nil {
		return errors.New("无效的复查请求")
	}
	groups, err := e.seasonGroups(ctx, db, k)
	if err != nil {
		return err
	}
	if len(groups[k]) == 0 {
		return errors.New("当前媒体库中没有该季的有效入库记录")
	}
	initiallyPaused := paused()
	return e.checkSeason(ctx, db, k, groups[k], lookup, refresh, true, func() bool { return initiallyPaused || paused() })
}
