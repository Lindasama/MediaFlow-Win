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
	"mediaflow/internal/library"
	"mediaflow/internal/tmdb"
)

type seasonCheck = library.Check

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

type Season = library.Season
type SeasonEpisode = library.SeasonEpisode

func (e *Engine) describe(k database.SeasonKey, items []publication, c seasonCheck, paused bool) Season {
	entries := make([]library.Entry, len(items))
	for i, p := range items {
		entries[i] = library.Entry{Record: p.r, Folder: p.group}
	}
	return library.Describe(k, entries, c, e.archive, paused, duplicateEditions(items))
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
