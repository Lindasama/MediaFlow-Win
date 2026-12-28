package server

import (
	"context"
	"path/filepath"
	"testing"

	"mediaflow/internal/database"
)

func TestRetryAfterReviewConflict(t *testing.T) {
	a := testApp(t)
	ctx := context.Background()
	root := t.TempDir()
	first := database.Source{Path: filepath.Join(root, "Show.S01E01.mkv"), Size: 10}
	second := database.Source{Path: filepath.Join(root, "Unknown.mkv"), Size: 12}
	if n, err := a.db.Discover(ctx, []database.Source{first, second}); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	for _, id := range []int64{1, 2} {
		if err := a.db.Transition(ctx, id, database.Detected, database.Scraping, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.db.Transition(ctx, 2, database.Scraping, database.ManualReview, "no match"); err != nil {
		t.Fatal(err)
	}
	request(t, a, "POST", "/api/records/2/retry", "", 409)
	m := database.Identity{Type: "tv", Provider: "bangumi", Title: "Show", MetadataID: 77, Season: 2, Episode: 4}
	if err := a.db.SaveIdentity(ctx, 1, m); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.ClaimTransfer(ctx, 1, first.Path, m); err != nil {
		t.Fatal(err)
	}
	if err := a.db.Transition(ctx, 1, database.Transferring, database.ManualReview, "目标冲突"); err != nil {
		t.Fatal(err)
	}
	request(t, a, "POST", "/api/records/1/retry", "", 200)
	request(t, a, "POST", "/api/records/1/retry", "", 409)
	if rows, err := a.db.Pending(ctx); err != nil || len(rows) != 1 || rows[0].Identity != m {
		t.Fatal(rows, err)
	}
}

func TestReviewEpisodeMapping(t *testing.T) {
	a := testApp(t)
	ctx := context.Background()
	dir := t.TempDir()
	for i, name := range []string{"Show - 1.mkv", "Show - 10.mkv", "Show - 2.mkv", "Show S02E03.mkv", "Show - 02.mkv", "unknown.mkv"} {
		id := int64(i + 1)
		if n, err := a.db.Discover(ctx, []database.Source{{Path: filepath.Join(dir, name), Size: 50}}); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		if err := a.db.Transition(ctx, id, database.Detected, database.Scraping, ""); err != nil {
			t.Fatal(err)
		}
		if err := a.db.Transition(ctx, id, database.Scraping, database.ManualReview, "review"); err != nil {
			t.Fatal(err)
		}
	}
	rows, _, err := a.db.Records(ctx, "review", "", "", 1, 2)
	if err != nil || len(rows) != 2 || rows[0].ID != 1 || rows[1].ID != 3 {
		t.Fatal(rows, err)
	}
	const p = `{"media_type":"tv","tmdb_id":37,"season":2,"start_episode":4,"episode_offset":-1,`
	for _, input := range []string{`"ids":[1,2,3],"episodes":[3,4,5]}`, `"ids":[1,4]}`, `"ids":[3,5]}`, `"ids":[3,6]}`} {
		request(t, a, "POST", "/api/review/bind", p+input, 409)
	}
	if r, err := a.db.Record(ctx, 1); err != nil || r.Status != database.ManualReview {
		t.Fatal(r, err)
	}
	request(t, a, "POST", "/api/review/bind", p+`"ids":[1,2,3],"episodes":[3,12,4]}`, 200)
	for i, want := range []int{3, 12, 4} {
		r, err := a.db.Record(ctx, int64(i+1))
		if err != nil || r.Episode != want || r.Season != 2 || r.MetadataID != 37 || r.Status != database.Detected {
			t.Fatal(r, err)
		}
	}
}

func TestLegacyBindingKeepsGaps(t *testing.T) {
	a := testApp(t)
	ctx := context.Background()
	dir := t.TempDir()
	for i, name := range []string{"Show - 1.mkv", "Show - 10.mkv", "Show - 2.mkv"} {
		id := int64(i + 1)
		if n, err := a.db.Discover(ctx, []database.Source{{Path: filepath.Join(dir, name), Size: 50}}); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		if err := a.db.Transition(ctx, id, database.Detected, database.Failed, "offline"); err != nil {
			t.Fatal(err)
		}
	}
	request(t, a, "POST", "/api/review/bind", `{"ids":[1,2,3],"media_type":"tv","tmdb_id":37,"season":1,"start_episode":1}`, 200)
	for i, want := range []int{1, 10, 2} {
		if r, err := a.db.Record(ctx, int64(i+1)); err != nil || r.Episode != want {
			t.Fatal(r, err)
		}
	}
}
