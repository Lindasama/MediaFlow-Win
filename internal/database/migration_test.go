package database

import (
	"context"
	"path/filepath"
	"testing"
)

func TestLegacyProviderMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.db.ExecContext(ctx, `DROP INDEX media_season;
 ALTER TABLE media_records DROP COLUMN metadata_provider;
 ALTER TABLE media_records DROP COLUMN metadata_id;
 INSERT INTO media_records(fingerprint,source_path,file_size,status,tmdb_id,media_type) VALUES('a','a',1,'DETECTED',42,'movie')`)
	if e := db.Close(); e != nil {
		t.Error(e)
	}
	if err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e := db.Close(); e != nil {
			t.Error(e)
		}
	}()
	rows, err := db.Pending(ctx)
	if err != nil || len(rows) != 1 || rows[0].MetadataID != 42 || rows[0].Provider != "tmdb" || rows[0].TMDBID != 42 {
		t.Fatal(rows, err)
	}
	if err = db.Transition(ctx, 1, Detected, Failed, ""); err != nil {
		t.Fatal(err)
	}
	b := Binding{Type: "tv", Provider: "anilist", MetadataID: 42, IDs: []int64{1}, Season: 1, Start: 3}
	if err = db.Bind(ctx, b); err != nil {
		t.Fatal(err)
	}
	rows, err = db.Pending(ctx)
	if err != nil || len(rows) != 1 || rows[0].MetadataID != 42 || rows[0].Provider != "anilist" || rows[0].TMDBID != 0 || rows[0].Episode != 3 {
		t.Fatal(rows, err)
	}
}
