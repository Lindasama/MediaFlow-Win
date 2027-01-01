// Package library derives collection state from immutable publication receipts.
// Filesystem changes remain in the transactional transfer engine.
package library

import (
	"sort"
	"strings"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/tmdb"
)

type Entry struct {
	Record database.Record
	Folder string
}

// Broadcast snapshots are informative only. A cached diagnostic must never
// authorize a move. Maintenance always obtains a new decision from lookup.
type Check struct {
	At        time.Time
	Broadcast tmdb.Broadcast
	Issue     string
	Losses    map[int64]bool `json:",omitempty"` // true if the video itself is absent
	FileIssue string         `json:",omitempty"`
}

type Season struct {
	PosterID   int64           `json:"poster_id,omitempty"`
	Aired      int             `json:"aired"`
	Next       int             `json:"next"`
	NextDate   string          `json:"next_date"`
	Schedule   []tmdb.Airing   `json:"-"`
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
	Source  string `json:"-"`
	Lost    bool   `json:"lost,omitempty"`
	Damaged bool   `json:"damaged,omitempty"`
	Number  int    `json:"number"`
	Folder  string `json:"folder"`
	Path    string `json:"path"`
}

func Finished(provider string, b tmdb.Broadcast) bool {
	return b.Count > 0 && b.Count <= 9999 && (b.Ended && !b.Airing || provider == "tmdb" && b.FinalePending)
}

func Describe(k database.SeasonKey, items []Entry, c Check, archive, paused bool, conflict error) Season {
	if len(items) == 0 {
		return Season{Provider: k.Provider, ID: k.ID, Season: k.Season, State: "unknown", Reason: "暂无入库记录"}
	}
	b := c.Broadcast
	s := Season{Provider: k.Provider, ID: k.ID, Season: k.Season, Title: items[len(items)-1].Record.Title, Issue: c.Issue,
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
	// Use an existing record ID, never a browser-supplied path. Prefer a
	// healthy publication when a season spans several library folders.
	posterHealthy := false
	extra := false
	for _, p := range items {
		ep := p.Record.Episode
		lost, damaged := c.Losses[p.Record.ID]
		if s.PosterID == 0 || (!posterHealthy && !damaged) {
			s.PosterID, posterHealthy = p.Record.ID, !damaged
		}
		if damaged {
			s.RepairIDs = append(s.RepairIDs, p.Record.ID)
		}
		s.Episodes = append(s.Episodes, SeasonEpisode{Number: ep, Folder: p.Folder, Source: p.Record.Source, Path: p.Record.Target, Lost: lost, Damaged: damaged})
		if lost {
			s.LostVideos = append(s.LostVideos, p.Record.ID)
			continue
		}
		seen[ep]++
		if seen[ep] == 2 {
			s.Duplicates = append(s.Duplicates, ep)
		}
		if s.Expected > 0 && ep > s.Expected {
			extra = true
		}
		s.Folders[p.Folder]++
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
	s.Schedule = b.Schedule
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
	if conflict != nil {
		s.Issue = conflict.Error()
		s.CaughtUp = false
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
	case !archive:
		s.State, s.Reason = "disabled", "完结自动归档未开启"
	case paused:
		s.State, s.Reason = "paused", "队列已暂停，暂缓自动整理"
	case s.Expected == 0:
		s.State, s.Reason = "unknown", "总集数未确认，暂不能判定收齐"
	case !Finished(k.Provider, b):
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
