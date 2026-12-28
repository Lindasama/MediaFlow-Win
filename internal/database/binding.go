package database

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"mediaflow/internal/parser"
	"modernc.org/sqlite"
)

// A missing season must not silently select the specials season.
type EpisodeTarget struct {
	ID         int64 `json:"id"`
	Season     *int  `json:"season"`
	Episode    int   `json:"episode"`
	MetadataID *int  `json:"metadata_id,omitempty"`
}

func (b Binding) checkMapping(defaultID int) error {
	if b.Type != "tv" || len(b.Mapping) != len(b.IDs) || b.Episodes != nil || b.Start != 0 || b.Offset != 0 || b.Season != 0 {
		return errors.New("逐集校对需要完整的剧集列表，不能混用统一编号")
	}
	seen := map[[3]int]bool{}
	ids := map[int64]bool{}
	for i, m := range b.Mapping {
		if m.ID <= 0 || ids[m.ID] || m.ID != b.IDs[i] || m.Season == nil || *m.Season < 0 || *m.Season > 999 || m.Episode < 1 || m.Episode > 9999 {
			return errors.New("请检查逐集校对中的文件顺序、季号和集号")
		}
		mid := defaultID
		if m.MetadataID != nil {
			mid = *m.MetadataID
		}
		if mid <= 0 || mid > 2147483647 {
			return errors.New("逐集条目 ID 无效")
		}
		key := [3]int{mid, *m.Season, m.Episode}
		if seen[key] {
			return errors.New("同一条目下的目标季集不能重复")
		}
		seen[key] = true
		ids[m.ID] = true
	}
	return nil
}

// Sort the entire result before LIMIT, so E10 cannot push E2 onto another page.
var collationErr = errors.Join(
	sqlite.RegisterCollationUtf8("media_natural", naturalPath),
	sqlite.RegisterCollationUtf8("media_path", func(a, b string) int {
		return strings.Compare(strings.ToLower(a), strings.ToLower(b))
	}),
)

func numberPrefix(s string) (string, string) {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return strings.TrimLeft(s[:n], "0"), s[n:]
}

func naturalPath(a, b string) int {
	a, b = strings.ToLower(a), strings.ToLower(b)
	for len(a) > 0 && len(b) > 0 {
		if a[0] >= '0' && a[0] <= '9' && b[0] >= '0' && b[0] <= '9' {
			x, restA := numberPrefix(a)
			y, restB := numberPrefix(b)
			if len(x) != len(y) {
				return len(x) - len(y)
			}
			if x != y {
				return strings.Compare(x, y)
			}
			a, b = restA, restB
			continue
		}
		if a[0] != b[0] {
			return int(a[0]) - int(b[0])
		}
		a, b = a[1:], b[1:]
	}
	return len(a) - len(b)
}

// The first target is the smallest parsed episode plus a uniform shift.
// Keep gaps even for legacy API clients that don't supply a preview.
func (b Binding) assignments(ctx context.Context, tx *sql.Tx) ([]int, error) {
	if b.Type == "movie" || b.Mapping != nil {
		return nil, nil
	}
	numbers := make([]int, len(b.IDs))
	start := b.Start + b.Offset
	known, first, season := 0, 10000, -1
	seen := map[int]bool{}
	if len(b.IDs) > 1 {
		for i, id := range b.IDs {
			var path string
			if err := tx.QueryRowContext(ctx, "SELECT source_path FROM media_records WHERE id=?", id).Scan(&path); err != nil {
				return nil, err
			}
			f, err := parser.ParseAnimeFilename(path, b.Replacements)
			if errors.Is(err, parser.ErrAmbiguous) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if f.MediaType != "tv" || f.Episode < 1 {
				continue
			}
			if season != -1 && season != f.Season {
				return nil, errors.New("选中了不同季，请分季绑定")
			}
			if seen[f.Episode] {
				return nil, errors.New("所选文件有重复集号，请分开绑定")
			}
			season = f.Season
			seen[f.Episode] = true
			numbers[i] = f.Episode
			first = min(first, f.Episode)
			known++
		}
	}
	if known > 0 && known != len(numbers) {
		return nil, errors.New("部分文件无法识别集号，请分开绑定")
	}
	for i, n := range numbers {
		if known == 0 {
			numbers[i] = start + i
		} else {
			numbers[i] = start + n - first
		}
		if numbers[i] < 1 || numbers[i] > 9999 {
			return nil, errors.New("目标集号超出范围")
		}
	}
	if b.Episodes != nil && !slices.Equal(numbers, b.Episodes) {
		return nil, errors.New("文件集号与预览不一致，请刷新后重新确认")
	}
	return numbers, nil
}
