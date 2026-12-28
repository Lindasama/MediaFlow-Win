package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
)

// Capture record changes in the transaction that actually commits them.
// Never send a success when the file transaction rolls back.
const eventSchema = `
CREATE TABLE IF NOT EXISTS notifications(
 id INTEGER PRIMARY KEY AUTOINCREMENT,kind TEXT NOT NULL,level TEXT NOT NULL,
 message TEXT NOT NULL,record_id INTEGER NOT NULL DEFAULT 0,
 created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,is_read INTEGER NOT NULL DEFAULT 0
);
CREATE TRIGGER IF NOT EXISTS trim_events AFTER INSERT ON notifications
BEGIN
 DELETE FROM notifications WHERE id <= (SELECT id FROM notifications ORDER BY id DESC LIMIT 1 OFFSET 1000);
END;
CREATE TRIGGER IF NOT EXISTS task_event AFTER UPDATE OF status ON media_records
WHEN OLD.status<>NEW.status AND NEW.status IN ('MANUAL_REVIEW','FAILED','COMPLETED')
BEGIN
 INSERT INTO notifications(kind,level,message,record_id) VALUES(
 CASE NEW.status WHEN 'FAILED' THEN '失败' WHEN 'MANUAL_REVIEW' THEN '待确认' ELSE '入库' END,
 CASE NEW.status WHEN 'FAILED' THEN 'error' WHEN 'MANUAL_REVIEW' THEN 'warning' ELSE 'info' END,
 substr(COALESCE(NULLIF(NEW.target_path,''),NEW.source_path)||COALESCE(' · '||NEW.error_msg,''),1,1500),NEW.id);
END;
CREATE TRIGGER IF NOT EXISTS media_event AFTER UPDATE OF target_path,error_msg ON media_records
WHEN OLD.status='COMPLETED' AND NEW.status='COMPLETED' AND (NEW.target_path IS NOT OLD.target_path OR NEW.error_msg IS NOT OLD.error_msg)
BEGIN
 INSERT INTO notifications(kind,level,message,record_id) VALUES(
 CASE WHEN OLD.target_path IS NOT NULL AND NEW.target_path IS NOT NULL THEN '归档' ELSE '版本' END,'info',
 COALESCE(NEW.error_msg,CASE WHEN OLD.target_path IS NULL THEN '恢复旧版' ELSE '归档完成' END)||' · '||COALESCE(NEW.target_path,OLD.target_path,NEW.source_path),NEW.id);
END;
CREATE TRIGGER IF NOT EXISTS undo_event AFTER DELETE ON media_records WHEN OLD.status='COMPLETED'
BEGIN
 INSERT INTO notifications(kind,level,message,record_id) VALUES('回滚','info',COALESCE(OLD.target_path,OLD.source_path),OLD.id);
END;
`

type Event struct {
	ID       int64     `json:"id"`
	Kind     string    `json:"kind"`
	Level    string    `json:"level"`
	Message  string    `json:"message"`
	RecordID int64     `json:"record_id"`
	At       time.Time `json:"at"`
	Read     bool      `json:"read"`
	Retry    bool      `json:"retry"`
}

// Non-transactional notifications must not turn a successful operation into
// a failed transfer. Repeated maintenance warnings are coalesced for a day.
func (s *Store) Notify(kind, level, message string) {
	if s == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	message = strings.TrimSpace(message)
	if runes := []rune(message); len(runes) > 1500 {
		message = string(runes[:1500])
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO notifications(kind,level,message)
 SELECT ?,?,? WHERE ?='info' OR NOT EXISTS(SELECT 1 FROM notifications WHERE kind=? AND level=? AND message=? AND created_at>datetime('now','-1 day'))`, kind, level, message, level, kind, level, message)
	if err != nil {
		log.Printf("通知记录失败: %v", err)
	}
}

func (s *Store) Unread(ctx context.Context) (int, int64, error) {
	var n int
	var last int64
	err := s.db.QueryRowContext(ctx, "SELECT count(*),COALESCE(max(id),0) FROM notifications WHERE is_read=0").Scan(&n, &last)
	return n, last, err
}

func (s *Store) Events(ctx context.Context) (items []Event, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT n.id,n.kind,n.level,n.message,n.record_id,n.created_at,n.is_read,
 n.kind='失败' AND COALESCE(m.status='FAILED',0) AND n.id=(SELECT max(id) FROM notifications e WHERE e.record_id=n.record_id AND e.kind='失败')
 FROM notifications n LEFT JOIN media_records m ON m.id=n.record_id ORDER BY n.id DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	items = []Event{}
	for rows.Next() {
		var e Event
		if err = rows.Scan(&e.ID, &e.Kind, &e.Level, &e.Message, &e.RecordID, &e.At, &e.Read, &e.Retry); err != nil {
			return nil, err
		}
		items = append(items, e)
	}
	return items, rows.Err()
}

func (s *Store) HandleEvents(ctx context.Context, ids []int64, retry bool) error {
	if len(ids) < 1 || len(ids) > 1000 {
		return errors.New("请选择 1 至 1000 条通知")
	}
	return s.transaction(ctx, func(tx *sql.Tx) error {
		seen := map[int64]bool{}
		for _, id := range ids {
			if id <= 0 || seen[id] {
				return errors.New("通知编号无效或重复")
			}
			seen[id] = true
			if retry {
				r, err := tx.ExecContext(ctx, `UPDATE media_records SET status='DETECTED',error_msg=NULL,updated_at=CURRENT_TIMESTAMP
 WHERE status='FAILED' AND target_path IS NULL AND id=(SELECT record_id FROM notifications n WHERE id=? AND kind='失败' AND NOT EXISTS(SELECT 1 FROM notifications x WHERE x.record_id=n.record_id AND x.kind='失败' AND x.id>n.id))
 AND NOT EXISTS(SELECT 1 FROM all_settings WHERE key IN ('files:'||media_records.id,'fileop:v1:'||media_records.id))`, id)
				if err != nil {
					return err
				}
				n, err := r.RowsAffected()
				if err != nil {
					return err
				}
				if n != 1 {
					return fmt.Errorf("通知 %d 对应任务状态已变化，请刷新后重试", id)
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE notifications SET is_read=1 WHERE id=?", id); err != nil {
				return err
			}
		}
		return nil
	})
}
