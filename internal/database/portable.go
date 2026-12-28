package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"mediaflow/internal/config"
	"mediaflow/internal/parser"
)

type ProviderIDs struct {
	TMDB    int `json:"tmdb"`
	Bangumi int `json:"bangumi"`
	AniList int `json:"anilist"`
}

func (p ProviderIDs) valid() bool {
	return min(p.TMDB, p.Bangumi, p.AniList) >= 0 && max(p.TMDB, p.Bangumi, p.AniList) <= 2147483647
}
func (m *Series) updateID() {
	switch m.Provider {
	case "tmdb":
		m.IDs.TMDB = m.MetadataID
	case "bangumi":
		m.IDs.Bangumi = m.MetadataID
	case "anilist":
		m.IDs.AniList = m.MetadataID
	}
}

type SeriesItem struct {
	Root     string `json:"root"`
	Relative string `json:"relative"`
	Series
}
type SeriesPack struct {
	Schema   int          `json:"schema_version"`
	Kind     string       `json:"kind"`
	Unmapped int          `json:"unmapped"`
	Items    []SeriesItem `json:"items"`
}

func (s *Store) Pack(ctx context.Context, c config.Config) (SeriesPack, error) {
	c.EnsureIDs()
	p := SeriesPack{Schema: 1, Kind: "series", Items: []SeriesItem{}}
	list, err := s.SeriesList(ctx)
	if err != nil {
		return p, err
	}
	for _, m := range list {
		i := -1
		for j, r := range c.SourcePaths {
			if parser.Within(r, m.Directory) && (i < 0 || len(r) > len(c.SourcePaths[i])) {
				i = j
			}
		}
		if i < 0 {
			p.Unmapped++
			continue
		}
		rel, err := filepath.Rel(c.SourcePaths[i], m.Directory)
		if err != nil {
			return p, err
		}
		m.Key, m.Directory = "", ""
		m.updateID()
		p.Items = append(p.Items, SeriesItem{c.RootIDs[i], filepath.ToSlash(rel), m})
	}
	return p, nil
}

type ImportPlan struct {
	Version string   `json:"version"`
	Added   int      `json:"added"`
	Changed int      `json:"changed"`
	Same    int      `json:"same"`
	Skipped int      `json:"skipped"`
	Issues  []string `json:"issues"`
	Changes []string `json:"changes"`
}

func describeBinding(m Series) string {
	return fmt.Sprintf("%s · %s #%d · S%02d · 偏移 %+d", m.Title, m.Provider, m.MetadataID, m.Season, m.Offset)
}

func (p *ImportPlan) skip(v string) {
	p.Skipped++
	if len(p.Issues) < 50 {
		p.Issues = append(p.Issues, v)
	}
}
func (p SeriesItem) resolve(c config.Config) (Series, error) {
	m := p.Series
	rel := filepath.FromSlash(p.Relative)
	if m.Directory != "" || m.Key != "" || rel == "" || !filepath.IsLocal(rel) || rel != filepath.Clean(rel) || strings.Contains(p.Relative, `\`) || strings.Contains(p.Relative, ":") {
		return m, errors.New("只允许规范的相对目录")
	}
	i := slices.Index(c.RootIDs, p.Root)
	if i < 0 {
		return m, sql.ErrNoRows
	}
	root := c.SourcePaths[i]
	dir, err := parser.Absolute(filepath.Join(root, rel))
	if err != nil || !parser.Within(root, dir) {
		return m, errors.New("非法目录映射")
	}
	m.Directory = dir
	m.Key = m.keyFor(parser.SimplifiedTitle(m.Name))
	if !m.valid() || !m.IDs.valid() || m.Year < 0 || m.Year > 9999 || m.SourceSeason < 0 || m.SourceSeason > 999 || len(m.Name) > 1024 || len(m.Title) > 1200 || len(m.Special) > 100 || strings.TrimSpace(m.Name) == "" || strings.TrimSpace(m.Title) == "" || strings.IndexFunc(m.Title+m.Name+m.Special, unicode.IsControl) >= 0 {
		return m, errors.New("条目名称、季号或数据源编号无效")
	}
	ids := m.IDs
	m.updateID()
	if (ids.TMDB > 0 && ids.TMDB != m.IDs.TMDB) || (ids.AniList > 0 && ids.AniList != m.IDs.AniList) || (ids.Bangumi > 0 && ids.Bangumi != m.IDs.Bangumi) {
		return m, errors.New("主数据源编号与对应 ID 不一致")
	}
	return m, nil
}

// The second pass repeats collision checks in the very same transaction that
// writes the entries. An empty version is always a read-only preview.
func (s *Store) ImportSeries(ctx context.Context, c config.Config, pack SeriesPack, replace bool, version string) (ImportPlan, error) {
	var plan ImportPlan
	if pack.Schema != 1 || pack.Kind != "series" || pack.Items == nil || len(pack.Items) > 50000 {
		return plan, errors.New("不支持的系列包")
	}
	c.EnsureIDs()
	raw, err := json.Marshal(pack)
	if err != nil {
		return plan, err
	}
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		var revision int64
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM series_changes WHERE id=1").Scan(&revision); err != nil {
			return err
		}
		plan.Version = fmt.Sprintf("%x", sha256.Sum256(append(raw, fmt.Sprintf("/%d/%s/%t", revision, c.Revision, replace)...)))
		if version != "" && version != plan.Version {
			return errors.New("预览已过期，请重新核对")
		}
		reserved := map[string]bool{}
		type change struct {
			m, old Series
			keys   map[string]string
		}
		var changes []change
		for _, item := range pack.Items {
			m, err := item.resolve(c)
			if errors.Is(err, sql.ErrNoRows) {
				plan.skip("目录未映射 · " + item.Root)
				continue
			}
			if err != nil {
				return fmt.Errorf("%s: %w", item.Name, err)
			}
			keys, names, err := m.aliasKeys()
			if err != nil {
				return err
			}
			m.Aliases = names
			for k := range keys {
				if reserved[k] {
					return fmt.Errorf("导入包内别名重复 %s", keys[k])
				}
				reserved[k] = true
			}
			if reserved[m.Key] {
				return fmt.Errorf("导入包内条目重复 %s", m.Name)
			}
			reserved[m.Key] = true
			prior, found, err := s.findSeries(ctx, tx, m.Key)
			if errors.Is(err, ErrSeriesConflict) {
				plan.skip("旧版绑定冲突 · " + m.Name)
				continue
			}
			if err != nil {
				return err
			}
			if found {
				prior.updateID()
				if prior == m {
					plan.Same++
					continue
				}
				if prior.Locked || prior.Key != m.Key || !replace {
					reason := "已有不同绑定"
					if prior.Locked {
						reason = "已锁定"
					} else if prior.Key != m.Key {
						reason = "重名或别名冲突"
					}
					plan.skip(fmt.Sprintf("%s · %s · 本机 %s · 导入 %s", reason, m.Name, describeBinding(prior), describeBinding(m)))
					continue
				}
			}
			conflict := false
			for k := range keys {
				other, ok, e := s.findSeries(ctx, tx, k)
				if e != nil && !errors.Is(e, ErrSeriesConflict) {
					return e
				}
				if e != nil || ok && other.Key != m.Key {
					conflict = true
					break
				}
			}
			if conflict {
				plan.skip("别名已被占用 · " + m.Name)
				continue
			}
			if found {
				plan.Changed++
			} else {
				plan.Added++
			}
			changes = append(changes, change{m, prior, keys})
			if len(plan.Changes) < 100 {
				from := "新增"
				if found {
					from = "更新 " + describeBinding(prior)
				}
				plan.Changes = append(plan.Changes, fmt.Sprintf("%s → %s · %s · %s", from, describeBinding(m), m.Name, m.Directory))
			}
		}
		if version == "" {
			return nil
		}
		for _, v := range changes {
			if v.old.Key != "" {
				if err := removeAliases(ctx, tx, v.old); err != nil {
					return err
				}
			}
			if err := setJSON(ctx, tx, seriesPrefix+v.m.Key, v.m); err != nil {
				return err
			}
			for k := range v.keys {
				if err := setJSON(ctx, tx, aliasPrefix+k, v.m.Key); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return plan, err
}
