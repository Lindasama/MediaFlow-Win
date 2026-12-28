package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"mediaflow/internal/config"
)

// ScrapingSource binds a worker to the path actually registered in SQLite.
func (s *Store) ScrapingSource(ctx context.Context, id int64) (string, error) {
	var source string
	err := s.db.QueryRowContext(ctx, "SELECT source_path FROM media_records WHERE id=? AND status=?", id, Scraping).Scan(&source)
	return source, err
}

type Identity struct {
	Provider                string
	MetadataID              int
	Type, Title             string
	TMDBID, Season, Episode int
}

func (m Identity) ids() (string, int, any, error) {
	p, id := m.Provider, m.MetadataID
	if p == "" {
		p = "tmdb"
	}
	if p == "tmdb" && id == 0 {
		id = m.TMDBID
	}
	if !config.ValidProvider(p) || id <= 0 || id > 2147483647 || m.TMDBID != 0 && (p != "tmdb" || id != m.TMDBID) {
		return "", 0, nil, errors.New("无效的元数据来源或条目编号")
	}
	if p == "tmdb" {
		return p, id, id, nil
	}
	return p, id, nil, nil
}

// SaveIdentity leaves the task in SCRAPING until the transfer worker claims it.
func (s *Store) SaveIdentity(ctx context.Context, id int64, m Identity) error {
	return s.SaveMatch(ctx, id, m, nil)
}

// The series mapping must not survive a stale worker's failed claim.
func (s *Store) SaveMatch(ctx context.Context, id int64, m Identity, series *Series) error {
	p, mid, tmdb, err := m.ids()
	if err != nil {
		return err
	}
	if id <= 0 || strings.TrimSpace(m.Title) == "" {
		return errors.New("invalid media identity")
	}
	var season, episode any
	switch m.Type {
	case "movie":
		if m.Season != 0 || m.Episode != 0 {
			return errors.New("unexpected movie episode")
		}
	case "tv":
		if m.Season < 0 || m.Episode <= 0 {
			return errors.New("invalid TV episode")
		}
		season, episode = m.Season, m.Episode
	default:
		return errors.New("invalid media type")
	}
	return s.transaction(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE media_records SET media_type=?,metadata_provider=?,metadata_id=?,tmdb_id=?,title=?,season=?,episode=?,
 error_msg=NULL,updated_at=CURRENT_TIMESTAMP WHERE id=? AND status=?`, m.Type, p, mid, tmdb, m.Title, season, episode, id, Scraping)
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
		// Consume the explicit mapping only on a successful atomic save.
		marker, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE key='mapped:v1:'||?", id)
		if err != nil {
			return err
		}
		mapped, err := marker.RowsAffected()
		if err != nil {
			return err
		}
		if series != nil && mapped == 0 {
			if m.Type != "tv" || series.Season != m.Season || series.MetadataID != mid || series.Provider != p {
				return errors.New("系列与当前条目不符")
			}
			return s.rememberSeries(ctx, tx, *series)
		}
		return nil
	})
}
