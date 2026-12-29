package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"

	"mediaflow/internal/config"
	"mediaflow/internal/parser"
)

// Series hints never replace the path + size fingerprint used by Discover.
type Series struct {
	IDs          ProviderIDs `json:"ids"`
	Key          string      `json:"key"`
	Directory    string      `json:"directory"`
	Name         string      `json:"name"`
	Year         int         `json:"year"`
	SourceSeason int         `json:"source_season"`
	Special      string      `json:"special"`
	Provider     string      `json:"provider"`
	MetadataID   int         `json:"metadata_id"`
	Title        string      `json:"title"`
	Season       int         `json:"season"`
	Offset       int         `json:"offset"`
	Confirmed    bool        `json:"confirmed"`
	Aliases      string      `json:"aliases"`
	Locked       bool        `json:"locked"`
}

func SeriesFor(source string, f parser.Filename) (Series, error) {
	if f.MediaType != "tv" || f.Title == "" || f.Episode < 1 {
		return Series{}, errors.New("not a single episode")
	}
	path, err := parser.Absolute(source)
	if err != nil {
		return Series{}, err
	}
	dir := filepath.Dir(path)
	name := strings.Join(strings.Fields(f.Title), " ")
	m := Series{Name: name, Directory: dir, Year: f.Year, SourceSeason: f.Season, Special: f.Special}
	m.Key = m.keyFor(parser.SimplifiedTitle(name))
	return m, nil
}

func (m Series) keyFor(title string) string {
	// Keep the v1 layout and the actual directory. Only normalize the title.
	raw := fmt.Sprintf("%s\x00%s\x00%d\x00%d\x00%s", strings.ToLower(m.Directory), strings.ToLower(title), m.Year, m.SourceSeason, m.Special)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
}

// Index old spellings without rewriting or merging any existing bindings.
func (s *Store) indexLegacySeries(ctx context.Context) error {
	list, err := s.readSeries(ctx, true)
	if err != nil {
		return err
	}
	s.legacySeries = make(map[string][]string)
	for _, m := range list {
		key := m.keyFor(parser.SimplifiedTitle(m.Name))
		if key != m.Key && m.Key == m.keyFor(m.Name) {
			s.legacySeries[key] = append(s.legacySeries[key], m.Key)
		}
	}
	return nil
}

const seriesPrefix = "series:v1:"

var ErrSeriesConflict = errors.New("同系列已有不同的识别结果，请核对系列记忆")

func validSeriesKey(key string) bool {
	if len(key) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(key)
	return err == nil
}

func (m Series) valid() bool {
	return validSeriesKey(m.Key) && config.ValidProvider(m.Provider) && m.MetadataID > 0 && m.MetadataID <= 2147483647 && m.Season >= 0 && m.Season <= 999 && m.Offset >= -9999 && m.Offset <= 9999
}

func (m Series) sameBinding(other Series) bool {
	return m.Provider == other.Provider && m.MetadataID == other.MetadataID && m.Season == other.Season && m.Offset == other.Offset
}

func (s *Store) findSeries(ctx context.Context, tx *sql.Tx, key string) (Series, bool, error) {
	var prior Series
	keys := append([]string{key}, s.legacySeries[key]...)
	var alias string
	if err := getJSON(ctx, tx, aliasPrefix+key, &alias); err == nil {
		if !validSeriesKey(alias) {
			return Series{}, false, errors.New("系列别名指向无效")
		}
		keys = append(keys, alias)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return Series{}, false, err
	}
	for _, k := range keys {
		var m Series
		err := getJSON(ctx, tx, seriesPrefix+k, &m)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return Series{}, false, err
		}
		if m.Key != k || !m.valid() {
			return Series{}, false, errors.New("系列记忆内容无效")
		}
		if prior.Key != "" && !prior.sameBinding(m) {
			return Series{}, false, ErrSeriesConflict
		}
		if prior.Key == "" || !prior.Locked && (m.Confirmed || m.Locked) {
			prior = m
		}
	}
	return prior, prior.Key != "", nil
}

func (s *Store) SeriesMatch(ctx context.Context, key string) (Series, bool, error) {
	var prior Series
	var found bool
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		var err error
		prior, found, err = s.findSeries(ctx, tx, key)
		return err
	})
	return prior, found, err
}

func (s *Store) rememberSeries(ctx context.Context, tx *sql.Tx, m Series) error {
	if !m.valid() {
		return errors.New("无效的系列记忆")
	}
	if !m.Confirmed {
		prior, ok, err := s.findSeries(ctx, tx, m.Key)
		if err != nil {
			return err
		}
		if ok {
			if !prior.sameBinding(m) {
				return ErrSeriesConflict
			}
			return nil
		}
	} else {
		prior, ok, err := s.findSeries(ctx, tx, m.Key)
		if err != nil && !errors.Is(err, ErrSeriesConflict) {
			return err
		}
		if ok && prior.Locked {
			return nil
		}
		if ok && (prior.Aliases != "" || prior.IDs != (ProviderIDs{})) {
			// Update the canonical entry, keeping its directory and alias index.
			if prior.Provider == m.Provider && prior.MetadataID != m.MetadataID {
				prior.IDs = ProviderIDs{}
			}
			prior.Provider, prior.MetadataID, prior.Title = m.Provider, m.MetadataID, m.Title
			prior.updateID()
			prior.Season, prior.Offset, prior.Confirmed = m.Season, m.Offset, true
			return setJSON(ctx, tx, seriesPrefix+prior.Key, prior)
		}
		// Only a manual rebind may resolve conflicting legacy aliases.
		for _, key := range append([]string{m.Key}, s.legacySeries[m.Key]...) {
			var item Series
			if err := getJSON(ctx, tx, seriesPrefix+key, &item); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if item.Locked || item.Aliases != "" {
				return nil
			}
		}
		for _, key := range s.legacySeries[m.Key] {
			if _, err := tx.ExecContext(ctx, "DELETE FROM series_memory WHERE key=?", seriesPrefix+key); err != nil {
				return err
			}
		}
	}
	return setJSON(ctx, tx, seriesPrefix+m.Key, m)
}

func (s *Store) SeriesList(ctx context.Context) (list []Series, err error) {
	return s.readSeries(ctx, false)
}

func (s *Store) readSeries(ctx context.Context, indexing bool) (list []Series, err error) {
	rows, err := s.db.QueryContext(ctx, "SELECT key,COALESCE(value,'') FROM series_memory WHERE key GLOB 'series:v1:*' ORDER BY rowid DESC")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	list = []Series{}
	for rows.Next() {
		var key, data string
		var item Series
		if err = rows.Scan(&key, &data); err != nil {
			return nil, err
		}
		parseErr := json.Unmarshal([]byte(data), &item)
		if parseErr == nil && (seriesPrefix+item.Key != key || !item.valid()) {
			parseErr = errors.New("系列记忆编号或内容无效")
		}
		if parseErr != nil {
			// A damaged hint must not prevent the service or recovery log from opening.
			if !indexing {
				return nil, parseErr
			}
			log.Printf("跳过无法建立简繁索引的系列记忆: %v", parseErr)
			continue
		}
		list = append(list, item)
	}
	return list, rows.Err()
}

func (s *Store) ForgetSeries(ctx context.Context, key string) error {
	if !validSeriesKey(key) {
		return errors.New("无效的系列编号")
	}
	return s.transaction(ctx, func(tx *sql.Tx) error {
		var prior Series
		if err := getJSON(ctx, tx, seriesPrefix+key, &prior); err != nil {
			return err
		}
		if prior.Locked {
			return errors.New("请先解除系列锁定")
		}
		if err := removeAliases(ctx, tx, prior); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM series_memory WHERE key=?", seriesPrefix+key)
		return err
	})
}
