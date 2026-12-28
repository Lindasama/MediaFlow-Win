package database

import (
	"context"
	"errors"
)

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
