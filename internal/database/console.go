package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

type Record struct {
	ID         int64     `json:"id"`
	Source     string    `json:"source_path"`
	Category   string    `json:"-"`
	Target     string    `json:"target_path"`
	MediaType  string    `json:"media_type"`
	TMDBID     int       `json:"tmdb_id"`
	Provider   string    `json:"provider"`
	MetadataID int       `json:"metadata_id"`
	Title      string    `json:"title"`
	Season     int       `json:"season"`
	Episode    int       `json:"episode"`
	Size       int64     `json:"file_size"`
	Status     Status    `json:"status"`
	Error      string    `json:"error_msg"`
	Updated    time.Time `json:"updated_at"`
	Undo       bool      `json:"can_undo"`
}

const recordSQL = `SELECT id,source_path,COALESCE(target_path,''),COALESCE(media_type,''),COALESCE(tmdb_id,0),COALESCE(title,''),COALESCE(season,0),COALESCE(episode,0),file_size,status,COALESCE(error_msg,''),updated_at,
 metadata_provider,COALESCE(metadata_id,tmdb_id,0),EXISTS(SELECT 1 FROM published_files WHERE key='files:'||media_records.id),source_category FROM media_records `

func readRecord(row interface{ Scan(...any) error }) (r Record, err error) {
	err = row.Scan(&r.ID, &r.Source, &r.Target, &r.MediaType, &r.TMDBID, &r.Title, &r.Season, &r.Episode, &r.Size, &r.Status, &r.Error, &r.Updated, &r.Provider, &r.MetadataID, &r.Undo, &r.Category)
	return r, err
}

func (s *Store) Record(ctx context.Context, id int64) (Record, error) {
	return readRecord(s.db.QueryRowContext(ctx, recordSQL+"WHERE id=?", id))
}

type Statistics struct {
	Today  int   `json:"today"`
	Review int   `json:"review"`
	Bytes  int64 `json:"bytes"`
	Queue  int   `json:"queued"`
	Failed int   `json:"failed"`
	Active int   `json:"active"`
}

func (s *Store) Stats(ctx context.Context) (v Statistics, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT
 COUNT(CASE WHEN status='COMPLETED' AND date(updated_at,'localtime')=date('now','localtime') THEN 1 END),
 COUNT(CASE WHEN status='MANUAL_REVIEW' OR (status='FAILED' AND title IS NULL) THEN 1 END),
 COALESCE(SUM(CASE WHEN status='COMPLETED' THEN file_size ELSE 0 END),0),
 COUNT(CASE WHEN status='DETECTED' THEN 1 END),
 COUNT(CASE WHEN status='FAILED' THEN 1 END),
 COUNT(CASE WHEN status IN ('SCRAPING','TRANSFERRING','VERIFYING') THEN 1 END) FROM media_records`).Scan(&v.Today, &v.Review, &v.Bytes, &v.Queue, &v.Failed, &v.Active)
	return v, err
}

func (s *Store) Records(ctx context.Context, view, filter, keyword string, page, size int) (list []Record, total int, err error) {
	where := map[string]string{
		"queue":   "status IN ('DETECTED','SCRAPING','TRANSFERRING','VERIFYING','FAILED')",
		"review":  "(status='MANUAL_REVIEW' OR (status='FAILED' AND title IS NULL))",
		"history": "1=1",
	}[view]
	if where == "" || page < 1 || page > 1000000 || size < 1 || size > 100 {
		return nil, 0, errors.New("invalid record query")
	}
	var args []any
	if filter != "" {
		if filter == "ACTIVE" {
			where += " AND status IN ('SCRAPING','TRANSFERRING','VERIFYING')"
		} else {
			where += " AND status=?"
			args = append(args, filter)
		}
	}
	if keyword = strings.TrimSpace(keyword); keyword != "" {
		where += " AND instr(lower(source_path||' '||COALESCE(title,'')||' '||COALESCE(target_path,'')),lower(?))>0"
		args = append(args, keyword)
	}
	order := "updated_at DESC,id DESC"
	if view == "queue" {
		order = "CASE WHEN status='DETECTED' THEN 1 WHEN status='FAILED' THEN 2 ELSE 0 END,id"
	}
	if view == "review" {
		order = "source_path COLLATE media_natural,id"
	}
	if err = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM media_records WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, recordSQL+"WHERE "+where+" ORDER BY "+order+" LIMIT ? OFFSET ?", append(args, size, (page-1)*size)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	list = []Record{}
	for rows.Next() {
		r, e := readRecord(rows)
		if e != nil {
			return nil, 0, e
		}
		list = append(list, r)
	}
	return list, total, rows.Err()
}

type Binding struct {
	IDs          []int64           `json:"ids"`
	Type         string            `json:"media_type"`
	TMDB         int               `json:"tmdb_id"`
	Provider     string            `json:"provider"`
	MetadataID   int               `json:"metadata_id"`
	Season       int               `json:"season"`
	Start        int               `json:"start_episode"`
	Offset       int               `json:"episode_offset"`
	Episodes     []int             `json:"episodes,omitempty"`
	Mapping      []EpisodeTarget   `json:"mapping,omitempty"`
	Replacements map[string]string `json:"-"`
}

// Retry keeps the saved identity. A review task may resume only after
// successful identification and before any file transaction was committed.
func (s *Store) Retry(ctx context.Context, id int64) error {
	result, err := s.db.ExecContext(ctx, `UPDATE media_records SET status=?,error_msg=NULL,updated_at=CURRENT_TIMESTAMP
 WHERE id=? AND (status=? OR (status=? AND COALESCE(title,'')<>'' AND target_path IS NULL
 AND COALESCE(metadata_id,tmdb_id,0)>0 AND NOT EXISTS(SELECT 1 FROM published_files WHERE key='files:'||media_records.id)))
 AND NOT EXISTS(SELECT 1 FROM file_operations WHERE key='fileop:v1:'||media_records.id)`, Detected, id, Failed, ManualReview)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return sql.ErrNoRows
	}
	return nil
}

// RequeueReview re-runs recognition without discarding a binding or a
// publication receipt. Only unresolved, unbound files may be selected.
func (s *Store) RequeueReview(ctx context.Context, ids []int64) error {
	if len(ids) == 0 || len(ids) > 500 {
		return errors.New("请选择 1 至 500 个待确认任务")
	}
	return s.transaction(ctx, func(tx *sql.Tx) error {
		for _, id := range ids {
			if id <= 0 {
				return errors.New("无效的任务编号")
			}
			res, err := tx.ExecContext(ctx, `UPDATE media_records SET status='DETECTED',error_msg=NULL,updated_at=CURRENT_TIMESTAMP
 WHERE id=? AND status IN ('MANUAL_REVIEW','FAILED') AND title IS NULL AND target_path IS NULL
 AND COALESCE(metadata_id,0)=0 AND COALESCE(tmdb_id,0)=0`, id)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n != 1 {
				return errors.New("所选任务已有绑定、状态已变化或重复，请刷新后选择未绑定的待确认任务")
			}
		}
		return nil
	})
}

func (s *Store) Bind(ctx context.Context, b Binding) error {
	p, mid, tmdb, err := (Identity{Provider: b.Provider, MetadataID: b.MetadataID, TMDBID: b.TMDB}).ids()
	if err != nil {
		return err
	}
	if len(b.IDs) == 0 || len(b.IDs) > 500 {
		return errors.New("请选择 1 至 500 个待确认文件")
	}
	if b.Mapping != nil {
		if err = b.checkMapping(mid); err != nil {
			return err
		}
	} else if b.Type == "movie" {
		if len(b.IDs) != 1 {
			return errors.New("电影每次只能绑定一个文件")
		}
	} else if b.Type != "tv" || b.Season < 0 || b.Season > 999 || b.Start < 1 || b.Start > 9999 || b.Offset < -9999 || b.Offset > 9999 || b.Start+b.Offset < 1 || b.Start+b.Offset+len(b.IDs) > 10000 {
		return errors.New("季号或集号超出范围")
	}
	return s.transaction(ctx, func(tx *sql.Tx) error {
		episodes, err := b.assignments(ctx, tx)
		if err != nil {
			return err
		}
		for i, id := range b.IDs {
			var season, episode any
			mid, tmdb := mid, tmdb
			if b.Mapping != nil {
				row := b.Mapping[i]
				season, episode = *row.Season, row.Episode
				if row.MetadataID != nil {
					mid = *row.MetadataID
					if p == "tmdb" {
						tmdb = mid
					}
				}
			} else if b.Type == "tv" {
				season = b.Season
				episode = episodes[i]
			}
			r, err := tx.ExecContext(ctx, `UPDATE media_records SET media_type=?,metadata_provider=?,metadata_id=?,tmdb_id=?,season=?,episode=?,title=NULL,status=?,error_msg=NULL,updated_at=CURRENT_TIMESTAMP WHERE id=? AND (status=? OR (status=? AND title IS NULL)) AND target_path IS NULL AND NOT EXISTS(SELECT 1 FROM all_settings WHERE key IN ('files:'||media_records.id,'fileop:v1:'||media_records.id))`, b.Type, p, mid, tmdb, season, episode, Detected, id, ManualReview, Failed)
			if err != nil {
				return err
			}
			n, err := r.RowsAffected()
			if err != nil {
				return err
			}
			if n != 1 {
				return fmt.Errorf("任务 %d 状态已变化，请刷新后再试", id)
			}
			if b.Mapping != nil {
				_, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO settings(key,value) VALUES('mapped:v1:'||?,'1')", id)
			} else {
				_, err = tx.ExecContext(ctx, "DELETE FROM settings WHERE key='mapped:v1:'||?", id)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}
