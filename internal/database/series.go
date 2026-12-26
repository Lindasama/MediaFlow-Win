package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"mediaflow/internal/config"
	"mediaflow/internal/parser"
)

// Series hints never replace the path + size fingerprint used by Discover.
type Series struct {
	Key          string `json:"key"`
	Directory    string `json:"directory"`
	Name         string `json:"name"`
	Year         int    `json:"year"`
	SourceSeason int    `json:"source_season"`
	Special      string `json:"special"`
	Provider     string `json:"provider"`
	MetadataID   int    `json:"metadata_id"`
	Title        string `json:"title"`
	Season       int    `json:"season"`
	Offset       int    `json:"offset"`
	Confirmed    bool   `json:"confirmed"`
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
	// Delimit components so titles ending in a number cannot absorb a year or season.
	raw := fmt.Sprintf("%s\x00%s\x00%d\x00%d\x00%s", strings.ToLower(dir), strings.ToLower(name), f.Year, f.Season, f.Special)
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
	return Series{Key: key, Name: name, Directory: dir, Year: f.Year, SourceSeason: f.Season, Special: f.Special}, nil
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

func (s *Store) SeriesMatch(ctx context.Context, key string) (Series, bool, error) {
	v, err := s.Setting(ctx, seriesPrefix+key)
	if errors.Is(err, sql.ErrNoRows) {
		return Series{}, false, nil
	}
	if err != nil {
		return Series{}, false, err
	}
	var m Series
	if err = json.Unmarshal([]byte(v), &m); err != nil {
		return Series{}, false, err
	}
	if m.Key != key || !m.valid() {
		return Series{}, false, errors.New("系列记忆内容无效")
	}
	return m, true, nil
}

func rememberSeries(ctx context.Context, tx *sql.Tx, m Series) error {
	if !m.valid() {
		return errors.New("无效的系列记忆")
	}
	key := seriesPrefix + m.Key
	if !m.Confirmed {
		var prior Series
		err := getJSON(ctx, tx, key, &prior)
		if err == nil {
			if prior.Provider != m.Provider || prior.MetadataID != m.MetadataID || prior.Season != m.Season || prior.Offset != m.Offset {
				return ErrSeriesConflict
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return setJSON(ctx, tx, key, m)
}

func (s *Store) SeriesList(ctx context.Context) (list []Series, err error) {
	rows, err := s.db.QueryContext(ctx, "SELECT value FROM settings WHERE key GLOB 'series:v1:*' ORDER BY rowid DESC")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	list = []Series{}
	for rows.Next() {
		var data string
		var item Series
		if err = rows.Scan(&data); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(data), &item); err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	return list, rows.Err()
}

func (s *Store) ForgetSeries(ctx context.Context, key string) error {
	if !validSeriesKey(key) {
		return errors.New("无效的系列编号")
	}
	result, err := s.db.ExecContext(ctx, "DELETE FROM settings WHERE key=?", seriesPrefix+key)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	return nil
}
