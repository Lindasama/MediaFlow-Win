package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"mediaflow/internal/parser"
)

const aliasPrefix = "series-alias:v1:"

type SeriesEdit struct {
	IDs        *ProviderIDs `json:"ids"`
	Before     Series       `json:"before"`
	Provider   string       `json:"provider"`
	MetadataID int          `json:"metadata_id"`
	Title      string       `json:"title"`
	Season     *int         `json:"season"`
	Offset     *int         `json:"offset"`
	Locked     *bool        `json:"locked"`
	Aliases    *string      `json:"aliases"`
}

func (m Series) aliasKeys() (map[string]string, string, error) {
	if len(m.Aliases) > 16384 {
		return nil, "", errors.New("系列别名过长")
	}
	names := []string{}
	keys := map[string]string{}
	original := m.keyFor(parser.SimplifiedTitle(m.Name))
	for _, line := range strings.Split(m.Aliases, "\n") {
		name := strings.Join(strings.Fields(line), " ")
		if name == "" {
			continue
		}
		if utf8.RuneCountInString(name) > 200 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return nil, "", errors.New("每个别名限 200 字且不能包含控制字符")
		}
		k := m.keyFor(parser.SimplifiedTitle(name))
		if k == original || keys[k] != "" {
			continue
		}
		keys[k] = name
		names = append(names, name)
		if len(names) > 32 {
			return nil, "", errors.New("最多可保存 32 个别名")
		}
	}
	return keys, strings.Join(names, "\n"), nil
}

func removeAliases(ctx context.Context, tx *sql.Tx, m Series) error {
	keys, _, err := m.aliasKeys()
	if err != nil {
		return err
	}
	for k := range keys {
		if _, err = tx.ExecContext(ctx, "DELETE FROM series_aliases WHERE key=? AND value=json_quote(?)", aliasPrefix+k, m.Key); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) EditSeries(ctx context.Context, key string, v SeriesEdit) (Series, error) {
	if !validSeriesKey(key) || v.Before.Key != key || v.Season == nil || v.Offset == nil || v.Locked == nil || v.Aliases == nil {
		return Series{}, errors.New("请提供完整的系列信息")
	}
	m := v.Before
	if v.IDs != nil {
		m.IDs = *v.IDs
	}
	m.Title = strings.TrimSpace(v.Title)
	m.Provider, m.MetadataID, m.Season, m.Offset, m.Confirmed, m.Locked, m.Aliases = v.Provider, v.MetadataID, *v.Season, *v.Offset, true, *v.Locked, *v.Aliases
	if m.IDs != (ProviderIDs{}) || v.IDs != nil {
		m.updateID()
	}
	if !m.IDs.valid() {
		return Series{}, errors.New("数据源编号无效")
	}
	if !m.valid() || m.Title == "" || utf8.RuneCountInString(m.Title) > 300 || strings.IndexFunc(m.Title, unicode.IsControl) >= 0 {
		return Series{}, errors.New("请检查来源、条目 ID、片名、季号和集号偏移")
	}
	keys, names, err := m.aliasKeys()
	if err != nil {
		return Series{}, err
	}
	m.Aliases = names
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		var prior Series
		if err := getJSON(ctx, tx, seriesPrefix+key, &prior); err != nil {
			return err
		}
		if prior != v.Before {
			return errors.New("系列已变更，请刷新后重试")
		}
		if err := removeAliases(ctx, tx, prior); err != nil {
			return err
		}
		for k, name := range keys {
			_, found, err := s.findSeries(ctx, tx, k)
			if err != nil {
				return err
			}
			if found {
				return fmt.Errorf("别名「%s」已绑定其他系列", name)
			}
			if err = setJSON(ctx, tx, aliasPrefix+k, key); err != nil {
				return err
			}
		}
		if err := setJSON(ctx, tx, seriesPrefix+key, m); err != nil {
			return err
		}
		_, _, err := s.findSeries(ctx, tx, m.keyFor(parser.SimplifiedTitle(m.Name)))
		return err
	})
	if err != nil {
		return Series{}, err
	}
	return m, nil
}
