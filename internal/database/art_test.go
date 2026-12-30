package database

import (
	"context"
	"path/filepath"
	"testing"
)

func TestPendingArtCountMatchesQueue(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "art.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e := db.Close(); e != nil {
			t.Error(e)
		}
	}()
	_, err = db.db.ExecContext(ctx, `
 INSERT INTO media_records(id,fingerprint,source_path,target_path,status,file_size) VALUES
 (1,'one','s','d','COMPLETED',10),(2,'two','s2','d2','FAILED',10),
 (3,'three','s3',NULL,'COMPLETED',10),(4,'four','s4','d4','COMPLETED',10);
 INSERT INTO published_files(key,value) VALUES ('files:1','[]'),('files:2','[]'),('files:3','[]');
 INSERT INTO settings(key,value) VALUES ('pending-art:1','["poster.jpg","fanart.jpg"]'),
 ('pending-art:2','[]'),('pending-art:3','[]'),('pending-art:4','[]'),
 ('pending-art:01','invalid'),('pending-art:1x','invalid'),('pending-art:999','invalid');`)
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := db.PendingArt(ctx)
	if err != nil || len(jobs) != 1 || jobs[0].ID != 1 || len(jobs[0].Names) != 2 {
		t.Fatal(jobs, err)
	}
	n, err := db.PendingArtCount(ctx)
	if err != nil || n != len(jobs) {
		t.Fatal(n, err)
	}
	if _, err = db.db.ExecContext(ctx, "DELETE FROM settings WHERE key='pending-art:1'"); err != nil {
		t.Fatal(err)
	}
	if n, err = db.PendingArtCount(ctx); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

// Use a populated library with a small outstanding backlog. Compare the cost of
// loading the jobs for a worker with the lightweight dashboard query.
func BenchmarkPendingArt(b *testing.B) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() {
		if e := db.Close(); e != nil {
			b.Error(e)
		}
	}()
	_, err = db.db.ExecContext(ctx, `
 WITH RECURSIVE episodes(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM episodes WHERE n<10000)
 INSERT INTO media_records(id,fingerprint,source_path,target_path,status,file_size)
 SELECT n,'f'||n,'s'||n,'t'||n,'COMPLETED',10 FROM episodes;
 INSERT INTO published_files(key,value) SELECT 'files:'||id,'[]' FROM media_records;
 INSERT INTO settings(key,value) SELECT 'pending-art:'||id,'["poster.jpg","fanart.jpg"]' FROM media_records WHERE id%100=0;`)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("List", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			rows, e := db.PendingArt(ctx)
			if e != nil || len(rows) != 100 {
				b.Fatal(len(rows), e)
			}
		}
	})
	b.Run("Count", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			n, e := db.PendingArtCount(ctx)
			if e != nil || n != 100 {
				b.Fatal(n, e)
			}
		}
	})
}
