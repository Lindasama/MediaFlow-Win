package config

import (
	"errors"
	"fmt"
	"mediaflow/internal/parser"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var Collections = []string{"Serial", "WEBrip", "BDrip", "Movies", "AMovies", "Episodes"}

func (c Config) TargetRoots() (map[string]string, error) {
	roots := map[string]string{}
	for key, raw := range c.Targets {
		ok := false
		for _, k := range Collections {
			if key == k {
				ok = true
			}
		}
		if !ok || raw == "" {
			return nil, fmt.Errorf("分类目标无效 %q", key)
		}
		var p string
		var err error
		if strings.HasPrefix(raw, `\\`) {
			err = parser.UNC(raw)
			if err == nil {
				p, err = parser.Absolute(raw)
			}
		} else {
			p, err = parser.LocalRoot(raw)
		}
		if err != nil {
			return nil, fmt.Errorf("%s 目标根目录: %w", key, err)
		}
		roots[key] = p
	}
	return roots, nil
}

func (c Config) validateAutomation(dir string) error {
	if !ValidArtQuality(c.ArtQuality) {
		return errors.New("无效的元数据图片质量")
	}
	if c.BackupKeep < 0 || c.BackupKeep > 10000 || c.BackupDays < 0 || c.BackupDays > 3650 || c.ReserveGB < 0 || c.ReserveGB > 1000000 {
		return errors.New("定时备份保留 0–10000 份、0–3650 天，空间预留 0–1000000 GiB")
	}
	for _, v := range []string{c.TitleProvider, c.ArtProvider, c.PlotProvider} {
		if v != "" && !ValidProvider(v) {
			return errors.New("标题、图片或简介来源无效")
		}
	}
	if err := c.ValidateRules(); err != nil {
		return err
	}
	return c.validateTargets(dir)
}
func (c Config) ValidateRules() error {
	if len(c.Rules) > 100 {
		return errors.New("最多 100 条整理规则")
	}
	for i, r := range c.Rules {
		if err := r.validate(); err != nil {
			return fmt.Errorf("整理规则 %d: %w", i+1, err)
		}
	}
	return nil
}
func (c Config) validateTargets(dir string) error {
	targets, err := c.TargetRoots()
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return nil
	}
	if c.Layout == "" || c.Layout == "legacy" {
		return errors.New("多目标需要分类或合并布局")
	}
	root, err := c.LibraryRoot()
	if err != nil {
		return fmt.Errorf("需先设置默认目标: %w", err)
	}
	seen := []string{root}
	for k, p := range targets {
		if k == "AMovies" && c.Layout == "merged" {
			return errors.New("合并电影布局请使用 Movies 目标")
		}
		for _, a := range seen {
			if !strings.EqualFold(p, a) && (parser.Within(a, p) || parser.Within(p, a)) {
				return errors.New("不同媒体库根目录不能相互嵌套")
			}
		}
		seen = append(seen, p)
		if parser.Within(p, dir) || parser.Within(dir, p) {
			return errors.New("分类目标不能与程序目录重叠")
		}
		if c.ShareMode != "" && (parser.Within(p, c.SharePath) || parser.Within(c.SharePath, p)) {
			return errors.New("分类目标不能与共享目录重叠")
		}
		for _, s := range c.SourcePaths {
			src, e := parser.Absolute(s)
			if e != nil {
				return e
			}
			if SourceConflict(p, src) {
				return fmt.Errorf("%s 分类目标与下载源重叠", k)
			}
		}
	}
	return nil
}

type Rule struct {
	Enabled  bool   `json:"enabled"`
	Name     string `json:"name"`
	Pattern  string `json:"pattern"`
	Category string `json:"category"`
	MinMB    int    `json:"min_mb"`
	Action   string `json:"action"`
	Start    int    `json:"start"`
	End      int    `json:"end"`
}

func (r Rule) validate() error {
	if strings.TrimSpace(r.Name) == "" || len(r.Name) > 128 || len(r.Pattern) > 512 || r.MinMB < 0 || r.MinMB > 100000000 {
		return errors.New("名称、文件名正则或大小无效")
	}
	if _, err := regexp.Compile("(?i)" + r.Pattern); err != nil {
		return err
	}
	if r.Pattern == "" && r.Category == "" && r.MinMB == 0 {
		return errors.New("至少设置一项匹配条件")
	}
	switch r.Action {
	case "ignore", "review", "BDrip", "Serial", "WEBrip", "normal":
	case "window":
		if r.Start < 0 || r.Start > 23 || r.End < 0 || r.End > 23 || r.Start == r.End {
			return errors.New("执行时段需为不同的 0–23 时")
		}
	default:
		return errors.New("动作无效")
	}
	return nil
}
func (c Config) MatchRule(path, cat string, size int64) Rule {
	for _, r := range c.Rules {
		if !r.Enabled || size < int64(r.MinMB)<<20 || r.Category != "" && !strings.EqualFold(cat, r.Category) {
			continue
		}
		if r.Pattern != "" {
			re, err := regexp.Compile("(?i)" + r.Pattern)
			if err != nil || !re.MatchString(filepath.Base(path)) {
				continue
			}
		}
		return r
	}
	return Rule{}
}
func (r Rule) WaitUntil(now time.Time) time.Time {
	if r.Action != "window" {
		return time.Time{}
	}
	h := now.Hour()
	if r.Start < r.End && h >= r.Start && h < r.End || r.Start > r.End && (h >= r.Start || h < r.End) {
		return time.Time{}
	}
	t := time.Date(now.Year(), now.Month(), now.Day(), r.Start, 0, 0, 0, now.Location())
	if !t.After(now) {
		t = t.AddDate(0, 0, 1)
	}
	return t
}
