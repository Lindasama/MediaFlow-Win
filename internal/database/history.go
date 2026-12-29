package database

import (
	"context"
	"errors"
)

// Tracking uses the latest row for each download, without sending local paths to the browser.
func (s *Store) Tracking(ctx context.Context) (list []Record, err error) {
	rows, err := s.db.QueryContext(ctx, recordSQL+"ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		r, e := readRecord(rows)
		if e != nil {
			return nil, e
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

// History deliberately omits filenames, paths, error messages and credentials.
type HistoryRow struct {
	ID         int64  `json:"id"`
	Title      string `json:"title"`
	Provider   string `json:"provider"`
	MetadataID int    `json:"metadata_id"`
	Season     int    `json:"season"`
	Episode    int    `json:"episode"`
	Status     Status `json:"status"`
	Updated    string `json:"updated"`
}

func (s *Store) History(ctx context.Context) (list []HistoryRow, err error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,coalesce(title,''),metadata_provider,coalesce(metadata_id,tmdb_id,0),coalesce(season,0),coalesce(episode,0),status,updated_at FROM media_records ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	list = []HistoryRow{}
	for rows.Next() {
		var v HistoryRow
		if err = rows.Scan(&v.ID, &v.Title, &v.Provider, &v.MetadataID, &v.Season, &v.Episode, &v.Status, &v.Updated); err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, rows.Err()
}
