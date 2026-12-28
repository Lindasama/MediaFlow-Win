package server

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

func TestEditionAndMappingAPI(t *testing.T) {
	a := testApp(t)
	if body := request(t, a, "POST", "/api/review/parse", `{"name":"Show S02E13.mkv"}`, 200); !strings.Contains(body, `"season":2`) || !strings.Contains(body, `"episode":13`) {
		t.Fatal(body)
	}
	request(t, a, "POST", "/api/review/parse", `{"name":"../Show S02E13.mkv"}`, 400)
	request(t, a, "POST", "/api/review/parse", `{"name":"unknown.mkv"}`, 422)
	ctx := context.Background()
	if body := request(t, a, "GET", "/api/editions", "", 200); !strings.Contains(body, `"retention":0`) {
		t.Fatal(body)
	}
	request(t, a, "POST", "/api/editions/1", `{"action":"purge","target_path":"unknown"}`, 400)
	request(t, a, "POST", "/api/editions/1", `{"action":"restore"}`, 409)
	dir := t.TempDir()
	for i, name := range []string{"Show.E013.mkv", "Show.E014.mkv", "Show SP.mkv"} {
		if _, err := a.db.Discover(ctx, []database.Source{{Path: filepath.Join(dir, name), Size: 9}}); err != nil {
			t.Fatal(err)
		}
		if err := a.db.Transition(ctx, int64(i+1), database.Detected, database.Failed, "offline"); err != nil {
			t.Fatal(err)
		}
	}
	const pre = `{"provider":"tmdb","metadata_id":17,"media_type":"tv","ids":[1,2,3],"mapping":[{"id":1,"season":1,"episode":13},{"id":2,"season":2,"episode":1},`
	for _, bad := range []string{
		`{"id":3,"season":2,"episode":1}]}`, `{"id":3,"season":1,"episode":0}]}`,
		`{"id":3,"episode":1}]}`, `{"id":1,"season":0,"episode":1}]}`,
		`{"id":3,"season":0,"episode":1}],"start_episode":1}`,
		`{"id":3,"season":0,"episode":1,"metadata_id":-1}]}`,
	} {
		request(t, a, "POST", "/api/review/bind", pre+bad, 409)
	}
	const valid = `{"id":3,"season":0,"episode":1,"metadata_id":91}]}`
	request(t, a, "POST", "/api/review/bind", strings.Replace(pre+valid, "1,2,3", "1,2,4", 1), 409)
	stale := strings.Replace(strings.Replace(pre+valid, "1,2,3", "1,2,4", 1), `"id":3`, `"id":4`, 1)
	request(t, a, "POST", "/api/review/bind", stale, 409)
	if rows, err := a.db.Pending(ctx); err != nil || len(rows) > 0 {
		t.Fatal("partial update", rows, err)
	}
	request(t, a, "POST", "/api/review/bind", pre+valid, 200)
	rows, err := a.db.Pending(ctx)
	if err != nil || len(rows) != 3 {
		t.Fatal(rows, err)
	}
	for i, want := range [][3]int{{1, 13, 17}, {2, 1, 17}, {0, 1, 91}} {
		task := rows[i]
		if task.Season != want[0] || task.Episode != want[1] || task.MetadataID != want[2] || task.TMDBID != want[2] {
			t.Fatal(task)
		}
	}
	if err = a.db.Transition(ctx, 1, database.Detected, database.Scraping, ""); err != nil {
		t.Fatal(err)
	}
	m, err := database.SeriesFor(filepath.Join(dir, "Show.E013.mkv"), parser.Filename{Title: "Show", MediaType: "tv", Season: 1, Episode: 13})
	if err != nil {
		t.Fatal(err)
	}
	m.Title, m.Season, m.Provider, m.MetadataID, m.Confirmed = "Show", 1, "tmdb", 17, true
	ident := rows[0].Identity
	ident.Title = "Show"
	if err = a.db.SaveMatch(ctx, 1, ident, &m); err != nil {
		t.Fatal(err)
	}
	if records, err := a.db.SeriesList(ctx); err != nil || len(records) != 0 {
		t.Fatal("learned ad-hoc mapping", records, err)
	}
}

func TestSeriesEditorAPI(t *testing.T) {
	a := testApp(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "Show S01E01.mkv")
	m, err := database.SeriesFor(path, parser.Filename{Title: "Show", MediaType: "tv", Season: 1, Episode: 1})
	if err != nil {
		t.Fatal(err)
	}
	m.Title, m.Season, m.Provider, m.MetadataID = "Show", 1, "tmdb", 17
	if _, err = a.db.Discover(ctx, []database.Source{{Path: path, Size: 10}}); err != nil {
		t.Fatal(err)
	}
	if err = a.db.Transition(ctx, 1, database.Detected, database.Scraping, ""); err != nil {
		t.Fatal(err)
	}
	if err = a.db.SaveMatch(ctx, 1, database.Identity{Type: "tv", Provider: "tmdb", Title: "Show", MetadataID: 17, Season: 1, Episode: 1}, &m); err != nil {
		t.Fatal(err)
	}
	aliases, locked, season, offset := "學生會也有洞！\n学生会也有洞！", true, 2, -12
	edit := database.SeriesEdit{Before: m, Title: "作品", Provider: "anilist", MetadataID: 91, Season: &season, Offset: &offset, Locked: &locked, Aliases: &aliases}
	b, err := json.Marshal(edit)
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "/api/series/" + m.Key
	request(t, a, "PUT", endpoint, string(b), 200)
	request(t, a, "PUT", endpoint, string(b), 409)
	request(t, a, "DELETE", endpoint, "", 409)
	alias, err := database.SeriesFor(path, parser.Filename{Title: "学生会也有洞！", MediaType: "tv", Season: 1, Episode: 2})
	if err != nil {
		t.Fatal(err)
	}
	expected, ok, err := a.db.SeriesMatch(ctx, alias.Key)
	if err != nil || !ok || expected.Key != m.Key || expected.Offset != -12 || !expected.Locked || strings.Contains(expected.Aliases, "\n") {
		t.Fatal(expected, err)
	}
	m.Confirmed = true
	if err = a.db.SaveMatch(ctx, 1, database.Identity{Type: "tv", Provider: "tmdb", Title: "Show", MetadataID: 17, Season: 1, Episode: 1}, &m); err != nil {
		t.Fatal(err)
	}
	if saved, ok, err := a.db.SeriesMatch(ctx, m.Key); err != nil || !ok || saved != expected {
		t.Fatal("lock lost", saved, err)
	}
	locked = false
	edit.Before = expected
	b, err = json.Marshal(edit)
	if err != nil {
		t.Fatal(err)
	}
	request(t, a, "PUT", endpoint, string(b), 200)
	request(t, a, "DELETE", endpoint, "", 200)
	if _, ok, err = a.db.SeriesMatch(ctx, alias.Key); err != nil || ok {
		t.Fatal("stale alias", err)
	}
}
