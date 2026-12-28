package storage

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

func TestMigrateLegacy(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	old, err := config.LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := config.DatabasePath(dir, false)
	path, err := parser.AppFile(p)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+url.PathEscape(path))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE media_records(id INTEGER PRIMARY KEY AUTOINCREMENT,fingerprint TEXT UNIQUE NOT NULL,source_path TEXT,target_path TEXT,media_type TEXT,tmdb_id INTEGER,title TEXT,season INTEGER,episode INTEGER,file_size INTEGER,status TEXT,error_msg TEXT,created_at DATETIME DEFAULT CURRENT_TIMESTAMP,updated_at DATETIME DEFAULT CURRENT_TIMESTAMP);
 CREATE TABLE settings(key TEXT PRIMARY KEY,value TEXT);
 INSERT INTO media_records(id,fingerprint,source_path,file_size,status) VALUES(42,'fingerprint','Example.mkv',8192,'MANUAL_REVIEW');
 INSERT INTO media_records(id,fingerprint,source_path,target_path,file_size,status) VALUES(43,'show_900','show','show.mkv',900,'COMPLETED');
 INSERT INTO settings VALUES ('webhook_token','old'),('custom','keep'),('dismissed:abc','1'),
 ('files:43','["show.mkv"]'),('published:show.mkv','{"Path":"show.mkv","Size":900,"Owners":[43]}')`)
	if err = errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
	before, _, err := database.MigrationDigest(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Initialize(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Hybrid || c.Token != old.Token {
		t.Fatal("invalid profile")
	}
	r, err := ReadReport(dir)
	if err != nil || r.Digest != before || r.Counts.Records != 2 || r.Counts.Exclusions != 1 || r.Counts.Files != 1 || r.Counts.Completed != 1 {
		t.Fatal(r, err)
	}
	for _, file := range []string{p, filepath.Join(dir, "backups", "migration", r.Backup, "mediaflow.db")} {
		d, _, err := database.MigrationDigest(ctx, file, "")
		if err != nil || d != before {
			t.Fatal(file, err)
		}
	}
	active, err := database.Open(ctx, config.DatabasePath(dir, true))
	if err != nil {
		t.Fatal(err)
	}
	defer active.Close()
	if row, e := active.Record(ctx, 43); e != nil || row.Target != "show.mkv" || !row.Undo {
		t.Fatal(row, e)
	}
	if files, _, e := active.AuditFiles(ctx); e != nil || len(files) != 1 || files[0].Owners[0] != 43 {
		t.Fatal(files, e)
	}
	if _, err = active.Setting(ctx, "webhook_token"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("credentials retained", err)
	}
	if k, err := active.Setting(ctx, "custom"); err != nil || k != "keep" {
		t.Fatal(k, err)
	}
	again, err := Initialize(ctx, dir)
	if err != nil || again.ConfigHash != c.ConfigHash {
		t.Fatal("not idempotent", err)
	}
}
func TestInterruptedActivation(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	original, err := Initialize(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	r, err := ReadReport(dir)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := parser.StateRead(filepath.Join(dir, "backups", "migration", r.Backup, config.Filename), 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err = parser.StateWrite(filepath.Join(dir, config.Filename), raw); err != nil {
		t.Fatal(err)
	}
	if _, err = Initialize(ctx, dir); err == nil {
		t.Fatal("mixed generations accepted without marker")
	}
	if err = parser.StateWrite(filepath.Join(dir, "data", "activation.pending"), []byte(r.ConfigDigest)); err != nil {
		t.Fatal(err)
	}
	next, err := Initialize(ctx, dir)
	if err != nil || next.Token != original.Token || !next.Hybrid {
		t.Fatal("activation did not resume", err)
	}
	if err = parser.StateWrite(config.DatabasePath(dir, true), nil); err != nil {
		t.Fatal(err)
	}
	if _, err = Initialize(ctx, dir); err == nil {
		t.Fatal("empty database silently initialized")
	}
}
func TestFreshAndDamagedStorage(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	unlock, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Lock(dir); err == nil {
		t.Fatal("second writer")
	}
	if err = unlock(); err != nil {
		t.Fatal(err)
	}
	c, err := Initialize(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	c.CacheMB = 45
	next, err := c.Commit(dir)
	if err != nil || next.ConfigHash == c.ConfigHash {
		t.Fatal("save failed", err)
	}
	if _, err = c.Commit(dir); err == nil {
		t.Fatal("stale profile saved")
	}
	if err = os.Remove(filepath.Join(dir, "data", "profiles", next.Revision, "rules.json")); err != nil {
		t.Fatal(err)
	}
	if _, err = Initialize(ctx, dir); err == nil {
		t.Fatal("profile reset")
	}
	dir = t.TempDir()
	old, err := config.LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = parser.StateWrite(config.DatabasePath(dir, false), []byte("invalid")); err != nil {
		t.Fatal(err)
	}
	if _, err = Initialize(ctx, dir); err == nil {
		t.Fatal("corrupt db accepted")
	}
	again, err := config.Load(dir)
	if err != nil || again.Token != old.Token || again.Hybrid {
		t.Fatal("old config damaged", err)
	}
}
