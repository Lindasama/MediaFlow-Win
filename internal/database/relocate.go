package database

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"mediaflow/internal/config"
	"mediaflow/internal/parser"
)

type Relocation struct {
	Root       string `json:"root"`
	To         string `json:"to"`
	Version    string `json:"version"`
	Records    int    `json:"records"`
	Series     int    `json:"series"`
	Exclusions int    `json:"exclusions"`
	Missing    int    `json:"missing"`
}

// Build a logical snapshot. The drained service repeats this pass before
// restoring in one transaction. Never rewrite publication paths or media.
func (s *Store) Relocate(ctx context.Context, c config.Config, id, to string) (Relocation, Snapshot, error) {
	var p Relocation
	var snap Snapshot
	i := slices.Index(c.RootIDs, id)
	if i < 0 || i >= len(c.SourcePaths) {
		return p, snap, errors.New("未知下载目录")
	}
	from := c.SourcePaths[i]
	to, err := parser.Absolute(to)
	if err != nil {
		return p, snap, err
	}
	native, err := parser.ReadPath(to)
	if err != nil {
		return p, snap, err
	}
	st, err := os.Stat(native)
	if err != nil {
		return p, snap, err
	}
	if !st.IsDir() {
		return p, snap, errors.New("请选择已存在的下载目录")
	}
	for j, root := range c.SourcePaths {
		if parser.Within(to, root) || parser.Within(root, to) || j != i && (parser.Within(from, root) || parser.Within(root, from)) {
			return p, snap, errors.New("请避免重叠或嵌套的下载目录")
		}
	}
	p.Root, p.To = id, to
	remap := func(path string) (string, error) {
		if !parser.Within(from, path) {
			return path, nil
		}
		rel, e := filepath.Rel(from, path)
		if e != nil {
			return "", e
		}
		return parser.Absolute(filepath.Join(to, rel))
	}
	c.SourcePaths = slices.Clone(c.SourcePaths)
	c.SourcePaths[i] = to
	c.QBMappings = slices.Clone(c.QBMappings)
	for j, m := range c.QBMappings {
		c.QBMappings[j].Local, err = remap(m.Local)
		if err != nil {
			return p, snap, err
		}
	}
	if err = c.Validate(c.AppDir); err != nil {
		return p, snap, err
	}
	snap, err = s.Snapshot(ctx, c)
	if err != nil {
		return p, snap, err
	}
	var rows [][]json.RawMessage
	if err = json.Unmarshal(snap.Records, &rows); err != nil {
		return p, snap, err
	}
	moved := map[int64]string{}
	seen := map[string]bool{}
	for _, row := range rows {
		if err = ctx.Err(); err != nil {
			return p, snap, err
		}
		var src, fp, status string
		var rid, size int64
		for col, field := range map[int]any{0: &rid, 1: &fp, 2: &src, 12: &size, 13: &status} {
			if err = json.Unmarshal(row[col], field); err != nil {
				return p, snap, err
			}
		}
		path, e := remap(src)
		if e != nil {
			return p, snap, e
		}
		if path != src {
			if fp != (Source{Path: src, Size: size}).fingerprint() {
				return p, snap, fmt.Errorf("任务 %d 的指纹不匹配", rid)
			}
			target, e := parser.ReadPath(path)
			if errors.Is(e, os.ErrNotExist) && Status(status) == Completed {
				p.Missing++
			} else {
				if e != nil {
					return p, snap, fmt.Errorf("任务 %d: %w", rid, e)
				}
				info, e := os.Stat(target)
				if e != nil {
					return p, snap, e
				}
				if !info.Mode().IsRegular() || info.Size() != size {
					return p, snap, fmt.Errorf("任务 %d 的文件类型或大小有变化", rid)
				}
				fp = (Source{Path: path, Size: size}).fingerprint()
				if row[1], e = json.Marshal(fp); e != nil {
					return p, snap, e
				}
				if row[2], e = json.Marshal(path); e != nil {
					return p, snap, e
				}
				moved[rid] = path
				p.Records++
			}
		}
		k := strings.ToLower(fp)
		if seen[k] {
			return p, snap, errors.New("检测到重复任务指纹，已阻止重绑")
		}
		seen[k] = true
	}
	if snap.Records, err = json.Marshal(rows); err != nil {
		return p, snap, err
	}
	var settings [][2]string
	if err = json.Unmarshal(snap.Settings, &settings); err != nil {
		return p, snap, err
	}
	keys := map[string]bool{}
	aliasMap := map[string][2]string{}
	for j, pair := range settings {
		k, v := pair[0], pair[1]
		switch {
		case strings.HasPrefix(k, seriesPrefix):
			var m Series
			if err = json.Unmarshal([]byte(v), &m); err != nil {
				return p, snap, err
			}
			if !parser.Within(from, m.Directory) {
				continue
			}
			old := m
			if m.Directory, err = remap(m.Directory); err != nil {
				return p, snap, err
			}
			m.Key = m.keyFor(parser.SimplifiedTitle(m.Name))
			aliases, _, e := old.aliasKeys()
			if e != nil {
				return p, snap, e
			}
			for a, name := range aliases {
				target := m.keyFor(parser.SimplifiedTitle(name))
				aliasMap[aliasPrefix+a] = [2]string{aliasPrefix + target, strconv.Quote(m.Key)}
			}
			raw, e := json.Marshal(m)
			if e != nil {
				return p, snap, e
			}
			settings[j] = [2]string{seriesPrefix + m.Key, string(raw)}
			p.Series++
		case strings.HasPrefix(k, "held:v1:"):
			var h HeldEdition
			if err = json.Unmarshal([]byte(v), &h); err != nil {
				return p, snap, err
			}
			if path, ok := moved[h.Record.ID]; ok {
				h.Record.Source = path
				raw, e := json.Marshal(h)
				if e != nil {
					return p, snap, e
				}
				settings[j][1] = string(raw)
			}
		case strings.HasPrefix(k, "dismissed:") || strings.HasPrefix(k, "undone:"):
			prefix, fp, _ := strings.Cut(k, ":")
			cut := strings.LastIndexByte(fp, '_')
			if cut <= 0 || !parser.Within(from, fp[:cut]) {
				continue
			}
			next, e := remap(fp[:cut])
			if e != nil {
				return p, snap, e
			}
			settings[j][0] = prefix + ":" + next + fp[cut:]
			p.Exclusions++
		}
	}
	for j, pair := range settings {
		if dest, ok := aliasMap[pair[0]]; ok {
			settings[j] = dest
			delete(aliasMap, pair[0])
		}
		k := strings.Replace(settings[j][0], aliasPrefix, seriesPrefix, 1)
		if keys[k] {
			return p, snap, errors.New("迁移后出现识别或排除规则冲突")
		}
		keys[k] = true
	}
	if len(aliasMap) > 0 {
		return p, snap, errors.New("系列别名索引缺失")
	}
	if snap.Settings, err = json.Marshal(settings); err != nil {
		return p, snap, err
	}
	h := sha256.New()
	h.Write([]byte(c.Revision))
	h.Write([]byte(id + "\x00" + to))
	h.Write(snap.Records)
	h.Write(snap.Settings)
	p.Version = fmt.Sprintf("%x", h.Sum(nil))
	return p, snap, nil
}
