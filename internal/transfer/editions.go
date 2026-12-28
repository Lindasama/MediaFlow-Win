package transfer

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

type Edition struct {
	ID         int64      `json:"id"`
	File       string     `json:"file"`
	Target     string     `json:"target"`
	Size       int64      `json:"size"`
	Group      string     `json:"group"`
	Source     string     `json:"source"`
	Resolution string     `json:"resolution"`
	Codec      string     `json:"codec"`
	HDR        string     `json:"hdr"`
	Team       string     `json:"team"`
	Revision   string     `json:"revision"`
	Held       *time.Time `json:"held,omitempty"`
	Expires    *time.Time `json:"expires,omitempty"`
}

type EditionGroup struct {
	Title     string    `json:"title"`
	Provider  string    `json:"provider"`
	ID        int       `json:"id"`
	Season    int       `json:"season"`
	Episode   int       `json:"episode"`
	Keep      bool      `json:"keep"`
	Versions  []Edition `json:"versions"`
	Advice    string    `json:"advice,omitempty"`
	Suggested int64     `json:"suggested,omitempty"`
}

// Only compare explicit release labels. No inference about actual picture
// quality from file size, encoder or an absent label.
func (g *EditionGroup) compare(confirmed map[int64]bool) {
	var live []Edition
	for _, v := range g.Versions {
		if v.Held == nil {
			live = append(live, v)
		}
	}
	if len(live) != 2 {
		return
	}
	disc, web := live[0], live[1]
	if disc.Group != "BDrip" {
		disc, web = web, disc
	}
	height := func(v Edition) int {
		n, err := strconv.Atoi(strings.TrimRight(v.Resolution, "pi"))
		if err != nil {
			return 0
		}
		return n
	}
	d, w := height(disc), height(web)
	var caution []string
	if disc.Group != "BDrip" || web.Group == "BDrip" {
		caution = append(caution, "存在同类版本")
	} else if !confirmed[disc.ID] {
		caution = append(caution, "蓝光标记不足或与来源路径、分类冲突")
	} else if d > 0 && w > 0 && d < w {
		caution = append(caution, "蓝光标注分辨率低于网络版")
	}
	if disc.HDR != web.HDR {
		caution = append(caution, "HDR 标记不同")
	}
	if len(caution) > 0 {
		g.Advice = strings.Join(caution, "，") + "。建议保留双版并核对播放效果。"
	} else {
		g.Suggested = disc.ID
		g.Advice = "文件名含明确蓝光标记，按蓝光优先规则建议选择 BDrip。"
		if d == 0 || w == 0 {
			g.Advice += "部分分辨率未知，请先核对。"
		}
	}
	if disc.Team != "" && web.Team != "" && !strings.EqualFold(disc.Team, web.Team) {
		g.Advice += "字幕组不同，请核对翻译和字幕。"
	}
}

type EditionAction struct {
	Action  string     `json:"action"`
	Other   int64      `json:"other"`
	Confirm bool       `json:"confirm"`
	SavedAt *time.Time `json:"saved_at,omitempty"`
}

func seasonOf(r database.Record) database.SeasonKey {
	return database.SeasonKey{Provider: r.Provider, ID: r.MetadataID, Season: r.Season}
}
func (e *Engine) policyKey(r database.Record) string {
	return fmt.Sprintf("edition:v1:%x:%s:%d:%d:%d", sha256.Sum256([]byte(strings.ToLower(e.root))), r.Provider, r.MetadataID, r.Season, r.Episode)
}

func (e *Engine) keepBoth(ctx context.Context, db *database.Store, r database.Record) (bool, error) {
	v, err := db.Setting(ctx, e.policyKey(r))
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if v != "keep" && v != "auto" {
		return false, errors.New("版本策略无效")
	}
	return v == "keep", nil
}

var (
	revision = regexp.MustCompile(`(?i)(?:^|[^a-z])(v[1-9][0-9]?|repack|proper)(?:$|[^a-z0-9])`)
	medium   = regexp.MustCompile(`(?i)\b(?:blu[ ._-]?ray|b[dr][ ._-]?rip|bdmv|bd|web[ ._-]?(?:dl|rip)|remux|hdtv|dvd(?:rip)?)\b`)
)

func (e *Engine) Editions(ctx context.Context, db *database.Store) ([]EditionGroup, error) {
	records, err := db.PublishedEpisodes(ctx, database.SeasonKey{})
	if err != nil {
		return nil, err
	}
	held, err := db.HeldEditions(ctx)
	if err != nil {
		return nil, err
	}
	policies, err := db.EditionPolicies(ctx)
	if err != nil {
		return nil, err
	}
	groups := map[string][]publication{}
	snapshots := map[int64]time.Time{}
	for _, h := range held {
		snapshots[h.Record.ID] = h.SavedAt
		records = append(records, h.Record)
	}
	for _, r := range records {
		if p, ok := e.publication(r); ok {
			key := e.policyKey(r)
			groups[key] = append(groups[key], p)
		}
	}
	out := []EditionGroup{}
	for k, items := range groups {
		r := items[0].r
		_, stored := snapshots[r.ID]
		if len(items) < 2 && !stored && policies[k] != "keep" {
			continue
		}
		g := EditionGroup{Title: r.Title, Provider: r.Provider, ID: r.MetadataID, Season: r.Season, Episode: r.Episode, Keep: policies[k] == "keep"}
		confirmed := map[int64]bool{}
		for _, p := range items {
			r := p.r
			confirmed[r.ID] = config.ConfirmedDisc(r.Source, r.Category)
			file := filepath.Base(r.Source)
			v := Edition{ID: r.ID, File: file, Target: r.Target, Size: r.Size, Group: p.group, Source: medium.FindString(file)}
			if match := revision.FindStringSubmatch(file); match != nil {
				v.Revision = match[1]
			}
			if meta, parseErr := parser.ParseAnimeFilename(file, nil); parseErr == nil {
				v.HDR, v.Team, v.Codec, v.Resolution = meta.DynamicRange, meta.Group, meta.Codec, meta.Resolution
			}
			if saved, ok := snapshots[r.ID]; ok {
				v.Held = &saved
				if e.retention > 0 {
					expires := saved.AddDate(0, 0, e.retention)
					v.Expires = &expires
				}
			}
			g.Versions = append(g.Versions, v)
		}
		g.compare(confirmed)
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Title != b.Title {
			return a.Title < b.Title
		}
		if a.Season != b.Season {
			return a.Season < b.Season
		}
		if a.Episode != b.Episode {
			return a.Episode < b.Episode
		}
		return a.Versions[0].ID < b.Versions[0].ID
	})
	return out, nil
}

func (e *Engine) expireEditions(ctx context.Context, db *database.Store, refresh func(string)) error {
	held, err := db.HeldEditions(ctx)
	if err != nil {
		return err
	}
	var failures error
	for _, h := range held {
		if ctx.Err() != nil {
			return errors.Join(failures, ctx.Err())
		}
		if _, ok := e.publication(h.Record); !ok || !e.expired(h) {
			continue
		}
		if err = e.changeEdition(ctx, db, h.Record.ID, EditionAction{Action: "purge"}, refresh, &h); err != nil {
			failures = errors.Join(failures, fmt.Errorf("旧版 %d 暂缓清理: %w", h.Record.ID, err))
		}
	}
	return failures
}
func (e *Engine) expired(h database.HeldEdition) bool {
	return e.retention > 0 && !time.Now().Before(h.SavedAt.AddDate(0, 0, e.retention))
}

func (e *Engine) ChangeEdition(ctx context.Context, db *database.Store, id int64, a EditionAction, refresh func(string)) error {
	if a.Action == "purge" && !a.Confirm {
		return errors.New("请先确认永久清理暂存版")
	}
	return e.changeEdition(ctx, db, id, a, refresh, nil)
}

func (e *Engine) changeEdition(ctx context.Context, db *database.Store, id int64, a EditionAction, refresh func(string), scheduled *database.HeldEdition) error {
	if refresh == nil {
		return errors.New("缺少媒体库刷新回调")
	}
	var h database.HeldEdition
	var r database.Record
	var err error
	held := a.Action == "restore" || a.Action == "purge"
	if held {
		if scheduled != nil {
			h = *scheduled
		} else {
			list, err := db.HeldEditions(ctx)
			if err != nil {
				return err
			}
			for _, candidate := range list {
				if candidate.Record.ID == id {
					h = candidate
					break
				}
			}
		}
		if scheduled == nil && (a.SavedAt == nil || !a.SavedAt.Equal(h.SavedAt)) {
			return errors.New("暂存版本已变化，请刷新后确认")
		}
		r = h.Record
	} else {
		r, err = db.Record(ctx, id)
		if err != nil {
			return err
		}
	}
	p, ok := e.publication(r)
	if !ok || id <= 0 || r.ID != id {
		return errors.New("已无对应版本，请刷新列表")
	}
	key := e.policyKey(r)
	selected := []publication{p}
	peer := a.Other
	if scheduled != nil {
		peer = h.Replacement
	}
	if a.Action == "primary" || scheduled != nil {
		other, err := db.Record(ctx, peer)
		if err != nil {
			return err
		}
		q, ok := e.publication(other)
		if !ok || peer == id || e.policyKey(other) != key {
			return errors.New("替代版已变化，已保留原文件")
		}
		selected = append(selected, q)
	}
	unlock, err := e.lockLibraries(ctx, selected)
	if err != nil {
		return err
	}
	defer unlock()
	for i, v := range selected {
		if held && i == 0 {
			continue
		}
		current, err := db.Record(ctx, v.r.ID)
		if err != nil {
			return err
		}
		if v.r != current {
			return errors.New("入库记录已变化，请刷新")
		}
	}
	switch a.Action {
	case "keep", "auto":
		return db.SaveSettings(ctx, map[string]string{key: a.Action})
	case "primary":
		old := selected[1]
		if _, err = e.verifyPublication(ctx, db, &p); err != nil {
			return err
		}
		protected, err := e.verifyPublication(ctx, db, &old)
		if err != nil {
			return err
		}
		if err = e.stash(ctx, db, &old, &p, protected, key); err != nil {
			return err
		}
		refresh(old.lib)
	case "restore", "purge":
		var main *publication
		if scheduled != nil {
			if !e.expired(h) {
				return errors.New("暂存尚未到期")
			}
			main = &selected[1]
			if _, err = e.verifyPublication(ctx, db, main); err != nil {
				return err
			}
			p.files = h.Original
			if err = checkSubtitleCoverage(&p, main); err != nil {
				return err
			}
		}
		if a.Action == "restore" {
			if err = e.checkEdition(ctx, db, p); err != nil {
				return err
			}
		}
		if err = e.releaseHold(ctx, db, p, h, a.Action == "restore", main); err != nil {
			return err
		}
	default:
		return errors.New("未知版本操作")
	}
	refresh(p.lib)
	return nil
}
