package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mediaflow/internal/cache"
	"mediaflow/internal/config"
	"mediaflow/internal/database"
	lib "mediaflow/internal/library"
	"mediaflow/internal/parser"
	"mediaflow/internal/scheduler"
	"mediaflow/internal/tmdb"
	"mediaflow/internal/transfer"
)

// Use the same disk responses in the console and scheduler. A cache miss must
// fail locally, even when this test runs on a machine with Internet access.
func seedPreviewSeries(t *testing.T, c config.Config) {
	t.Helper()
	disk := cache.New(c)
	expires := time.Now().Add(time.Hour)
	for key, data := range map[string]string{
		"/search/tv?language=zh-CN&query=Show": `{"results":[{"id":4,"original_name":"Show","first_air_date":"2020-02-01"}]}`,
		"/tv/4?append_to_response=credits%2Cimages&include_image_language=zh%2Cja%2Cen%2Cnull&language=zh-CN": `{"id":4,"name":"星旅","original_name":"Show","first_air_date":"2020-02-01","genres":[{"id":16,"name":"动画"}],"poster_path":"/cover.jpg","backdrop_path":"/bg.jpg","status":"Returning Series"}`,
		"/tv/4/season/1?language=zh-CN": `{"season_number":1,"episodes":[{"id":41,"name":"出发","season_number":1,"episode_number":1},{"id":42,"name":"途中","season_number":1,"episode_number":2},{"id":43,"name":"抵达","season_number":1,"episode_number":3}]}`,
	} {
		disk.Put(key, []byte(data), expires)
	}
	for key, rect := range map[string]image.Rectangle{
		"art:tmdb:poster-original:https://image.tmdb.org/t/p/original/cover.jpg": image.Rect(0, 0, 20, 30),
		"art:tmdb:false:https://image.tmdb.org/t/p/original/bg.jpg":              image.Rect(0, 0, 32, 18),
	} {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, image.NewGray(rect), nil); err != nil {
			t.Fatal(err)
		}
		disk.Put(key, buf.Bytes(), expires)
	}
}

func TestWebUIPreviewToLibraryAndUndo(t *testing.T) {
	testWebUIPipeline(t, false)
}

func TestMissingLibraryFolderRepair(t *testing.T) {
	testWebUIPipeline(t, true)
}

func testWebUIPipeline(t *testing.T, repair bool) {
	base := testApp(t)
	root, library := t.TempDir(), t.TempDir()
	native := func(path string) string {
		t.Helper()
		p, err := parser.Native(path)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	pack := filepath.Join(root, "Pack")
	if err := os.Mkdir(native(pack), 0700); err != nil {
		t.Fatal(err)
	}
	fixtures := map[string]string{
		"Show.S01E01.mkv":    "part1",
		"Show.S01E02.mkv":    "part2",
		"Show.S01E03.mkv":    "part3",
		"Show.S01E01.zh.srt": "字幕一",
	}
	for name, content := range fixtures {
		if err := os.WriteFile(native(filepath.Join(pack, name)), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var omitSecond atomic.Bool
	var publishing atomic.Bool
	var queries atomic.Int32
	updates := make(chan string, 1)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "session", Path: "/"})
			w.WriteHeader(204)
		case "/api/v2/torrents/info":
			// Only the independent calendar may inspect unfinished downloads,
			// and only after this test has released the publication queue.
			if r.Method == "GET" && r.URL.RawQuery == "filter=all" && publishing.Load() {
				if _, err := fmt.Fprint(w, `[{"name":"星旅.S01E03.mkv","state":"downloading","progress":0.64,"content_path":"/downloads/星旅.S01E03.mkv"}]`); err != nil {
					t.Error(err)
				}
				return
			}
			if r.Method != "GET" || r.URL.Query().Get("filter") != "completed" {
				t.Error("expected completed downloads only")
			}
			if _, err := fmt.Fprint(w, `[{"hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","name":"Pack","state":"stoppedUP","progress":1,"category":"","content_path":"/downloads/Pack"}]`); err != nil {
				t.Error(err)
			}
		case "/api/v2/torrents/files":
			queries.Add(1)
			var files []map[string]any
			for i := 1; i <= 3; i++ {
				priority := 1
				if i == 2 && omitSecond.Load() {
					priority = 0
				}
				files = append(files, map[string]any{"name": fmt.Sprintf("Pack/Show.S01E%02d.mkv", i), "priority": priority, "size": 5, "progress": 1})
			}
			if err := json.NewEncoder(w).Encode(files); err != nil {
				t.Error(err)
			}
		case "/emby/Library/VirtualFolders":
			if err := json.NewEncoder(w).Encode([]map[string][]string{{"Locations": {library}}}); err != nil {
				t.Error(err)
			}
		case "/emby/Environment/DirectoryContents":
			if r.URL.Query().Get("Path") != library {
				t.Error("wrong Emby library")
			}
			if err := json.NewEncoder(w).Encode([]string{}); err != nil {
				t.Error(err)
			}
		case "/emby/Library/Media/Updated":
			var body struct {
				Updates []struct{ Path, UpdateType string }
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.Method != "POST" || r.Header.Get("X-Emby-Token") != "local-emby" || len(body.Updates) != 1 || body.Updates[0].UpdateType != "Created" {
				t.Error("wrong Emby batch", body, err)
				w.WriteHeader(400)
				return
			}
			select {
			case updates <- body.Updates[0].Path:
			default:
				t.Error("duplicate refresh")
			}
			w.WriteHeader(204)
		default:
			t.Error("unexpected external request", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer remote.Close()
	c := base.cfg
	c.Hybrid, c.AppDir = true, base.dir
	c.SourcePaths, c.TargetType, c.LocalRoot = []string{root}, "local", library
	c.QBURL, c.QBMode, c.QBRemoteRoot = remote.URL, "webui_preview", "/downloads"
	c.QBUsername, c.QBPassword = "test", "sample"
	c.EmbyURL, c.EmbyKey = remote.URL, "local-emby"
	if repair {
		c.EmbyURL, c.EmbyKey = "", ""
	}
	c.Proxy, c.TMDBKey, c.Fallbacks, c.BangumiAliases = remote.URL, "local-tmdb", []string{}, false
	if err := c.Validate(base.dir); err != nil {
		t.Fatal(err)
	}
	seedPreviewSeries(t, c)
	// Seed the read-only calendar cache separately from the scraper. Block
	// any outbound request through the same strict local proxy as before.
	now := time.Now()
	next := now.Add(time.Hour)
	cached, err := json.Marshal(map[string]any{
		"Checked": now, "Due": next, "Airing": true,
		"Events": []lib.CalendarSlot{{Airing: tmdb.Airing{Episode: 3, Date: next.In(tmdb.Beijing).Format(time.DateOnly), At: next.Unix()}, Source: "AniList"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = base.db.SaveSettings(context.Background(), map[string]string{"airing:v1:tmdb:4:1": string(cached)}); err != nil {
		t.Fatal(err)
	}
	q, err := scheduler.New(c, base.db)
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(base.dir, c, base.db, q)
	if err != nil {
		t.Fatal(err)
	}
	defer a.CloseScans()
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	q.Pause(true)
	go func() { stopped <- q.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	}()

	run := func(req scanRequest) scanState {
		t.Helper()
		result := jobResult(t, a, startJob(t, a, req))
		if result.Error != "" {
			t.Fatal(req.Action, result.Error)
		}
		return result
	}
	plan := run(scanRequest{Action: "scan"}).Plan
	if plan == nil || plan.Count != 3 {
		t.Fatal(plan)
	}
	req := scanRequest{Action: "inspect", Version: plan.Version, Selected: []int{2, 1}}
	result := run(req)
	if result.Plan == nil || result.Current != 2 || queries.Load() != 1 {
		t.Fatal(result, queries.Load())
	}
	req.Action = "submit"
	req.Checks = map[int]string{}
	targets := map[int]string{}
	for _, item := range result.Plan.Items {
		if item.Ref == 3 {
			if item.Detail != nil {
				t.Fatal("unselected item inspected")
			}
			continue
		}
		d := item.Detail
		if d == nil || d.Action != "new" || d.Episode != item.Ref || len(d.Check) != 64 || !strings.HasPrefix(d.Target, filepath.Join(library, "Anime", "Serial")+string(filepath.Separator)) {
			t.Fatal(item.Path, d)
		}
		if d.Episode == 1 && d.Subtitles != 1 {
			t.Fatal("subtitle missing", d)
		}
		req.Checks[item.Ref] = d.Check
		targets[item.Ref] = d.Target
	}
	// A change in the remote file selection must invalidate the whole submission.
	omitSecond.Store(true)
	stale := jobResult(t, a, startJob(t, a, req))
	if stale.Error == "" || stale.Detected != 0 || queries.Load() != 2 {
		t.Fatal(stale, queries.Load())
	}
	if rows, err := base.db.Pending(ctx); err != nil || len(rows) != 0 {
		t.Fatal("accidental enqueue", rows, err)
	}
	if series, err := base.db.SeriesList(ctx); err != nil || len(series) != 0 {
		t.Fatal("preview learned series", series, err)
	}
	if files, err := os.ReadDir(native(library)); err != nil || len(files) != 0 {
		t.Fatal("preview wrote to library", files, err)
	}

	omitSecond.Store(false)
	if accepted := run(req); accepted.Detected != 2 {
		t.Fatal(accepted)
	}
	if rows, err := base.db.Pending(ctx); err != nil || len(rows) != 2 {
		t.Fatal("paused queue", rows, err)
	}
	if got := request(t, a, "GET", "/api/seasons?calendar=1", "", 200); strings.TrimSpace(got) != `{"items":[]}` {
		t.Fatal("unpublished season appeared in calendar", got)
	}
	publishing.Store(true)
	request(t, a, "POST", "/api/queue", `{"paused":false}`, 200)
	history := func() []database.Record {
		t.Helper()
		var page struct{ Items []database.Record }
		if err := json.Unmarshal([]byte(request(t, a, "GET", "/api/records?view=history", "", 200)), &page); err != nil {
			t.Fatal(err)
		}
		return page.Items
	}
	var rows []database.Record
	deadline := time.Now().Add(15 * time.Second)
	for {
		rows = history()
		if len(rows) == 2 && rows[0].Status == database.Completed && rows[1].Status == database.Completed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("queue did not publish selection", rows)
		}
		time.Sleep(50 * time.Millisecond)
	}
	checkFile := func(path, want string) {
		t.Helper()
		data, err := os.ReadFile(native(path))
		if err != nil || len(data) == 0 || want != "" && string(data) != want {
			t.Fatal("unexpected file", path, err)
		}
	}
	records := map[int]string{}
	for _, r := range rows {
		if r.Target != targets[r.Episode] || !r.Undo || r.MetadataID != 4 {
			t.Fatal("destination differs from preview", r)
		}
		checkFile(r.Target, fixtures[filepath.Base(r.Source)])
		records[r.Episode] = fmt.Sprintf("/api/records/%d", r.ID)
	}
	show := filepath.Dir(filepath.Dir(targets[1]))
	episodeNFO := filepath.Join(filepath.Dir(targets[1]), "星旅 - S01E01.nfo")
	checkFile(episodeNFO, "")
	sub := strings.TrimSuffix(targets[1], ".mkv") + ".zh.srt"
	checkFile(sub, "字幕一")
	assertLibraryState(t, a, 2, 0)
	waitUntil := time.Now().Add(3 * time.Second)
	for {
		var cal struct{ Items []lib.CalendarSeason }
		raw := request(t, a, "GET", "/api/seasons?calendar=1", "", 200)
		if err := json.Unmarshal([]byte(raw), &cal); err != nil {
			t.Fatal(err)
		}
		if len(cal.Items) == 1 && cal.Items[0].Tracking == "online" {
			slots := cal.Items[0].Slots
			if len(slots) != 1 || slots[0].Episode != 3 || slots[0].At != next.Unix() || slots[0].Download != "下载中" || slots[0].Progress != 0.64 || strings.Contains(raw, ".mkv") {
				t.Fatal("incorrect schedule", raw)
			}
			break
		}
		if time.Now().After(waitUntil) {
			t.Fatal("calendar not activated after publication", raw)
		}
		time.Sleep(25 * time.Millisecond)
	}
	for _, kind := range []string{"history", "csv"} {
		exported := request(t, a, "GET", "/api/data/export?kind="+kind, "", 200)
		if strings.Count(exported, "COMPLETED") != 2 || strings.Contains(exported, ".mkv") || strings.Contains(exported, "local-tmdb") || strings.Contains(exported, "local-emby") {
			t.Fatal("unexpected history export", kind)
		}
	}
	if _, err := jpeg.Decode(strings.NewReader(request(t, a, "GET", records[1]+"/poster", "", 200))); err != nil {
		t.Fatal(err)
	}
	if repair {
		if filepath.Dir(show) != filepath.Join(library, "Anime", "Serial") || parser.Within(root, show) {
			t.Fatal("unexpected fixture")
		}
		if err := os.Rename(native(show), native(filepath.Join(t.TempDir(), "detached"))); err != nil {
			t.Fatal(err)
		}
		h, err := a.engine.CheckLibrary(ctx, a.db, nil)
		if err != nil || h.Counts["文件缺失"] != 8 {
			t.Fatal(h, err)
		}
		ids := []int64{}
		for _, f := range h.Items {
			if f.Video {
				ids = append(ids, f.RecordID)
			}
		}
		if len(ids) != 2 {
			t.Fatal(h)
		}
		err = a.engine.Recheck(ctx, a.db, database.SeasonKey{Provider: "tmdb", ID: 4, Season: 1}, func(context.Context, string, int, int) (tmdb.Broadcast, error) {
			return tmdb.Broadcast{Airing: true, Count: 3}, nil
		}, func(string) { t.Fatal("unexpected move") }, func() bool { return true })
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		seasons, err := q.Seasons(ctx)
		if err != nil || len(seasons) != 1 || len(seasons[0].RepairIDs) != 2 || len(seasons[0].LostVideos) != 2 || seasons[0].Collected != 0 || seasons[0].State != "issue" {
			t.Fatal(seasons, err)
		}
		do := func(a *App, action transfer.LibraryRequest, want int) scheduler.LibraryStatus {
			t.Helper()
			payload := func() string {
				body, err := json.Marshal(action)
				if err != nil {
					t.Fatal(err)
				}
				return string(body)
			}
			var plan transfer.LibraryPlan
			if err := json.Unmarshal([]byte(request(t, a, "POST", "/api/library/plan", payload(), 200)), &plan); err != nil || plan.FileCount != want {
				t.Fatal(plan, err)
			}
			action.Version = plan.Version
			request(t, a, "POST", "/api/library/jobs", payload(), 400)
			action.Confirm = true
			request(t, a, "POST", "/api/library/jobs", payload(), 202)
			stop := time.Now().Add(24 * time.Second)
			for time.Now().Before(stop) {
				var job scheduler.LibraryStatus
				if err := json.Unmarshal([]byte(request(t, a, "GET", "/api/library/jobs", "", 200)), &job); err != nil {
					t.Fatal(err)
				}
				if !job.Running {
					return job
				}
				time.Sleep(30 * time.Millisecond)
			}
			t.Fatal("library job timeout")
			return scheduler.LibraryStatus{}
		}
		omitSecond.Store(true)
		out := do(a, transfer.LibraryRequest{Action: "repair", IDs: ids}, 8)
		if out.Failed != 1 || !strings.Contains(out.Problem, "qBittorrent") {
			t.Fatal(out)
		}
		checkFile(targets[1], "part1")
		checkFile(sub, "字幕一")
		if _, err := os.Stat(native(targets[2])); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		omitSecond.Store(false)
		out = do(a, transfer.LibraryRequest{Action: "repair", IDs: ids}, 2)
		if out.Problem != "" || out.Current != 1 {
			t.Fatal(out)
		}
		assertLibraryState(t, a, 2, 0)
		if len(exclusionList(t, a)) != 0 {
			t.Fatal("repair created exclusions")
		}
		checkFile(targets[2], "part2")
		checkFile(episodeNFO, "")
		seasons, err = q.Seasons(ctx)
		if err != nil || len(seasons[0].RepairIDs) != 0 || seasons[0].Issue != "" {
			t.Fatal(seasons, err)
		}
		// Open a fresh scheduler, as after changing the quality preference.
		// Only the poster improves. Never send a WebUI or Emby request for an
		// image-only edit on this fixture with Emby disabled.
		hd := c
		hd.ArtQuality = "hd"
		var larger bytes.Buffer
		if err = jpeg.Encode(&larger, image.NewGray(image.Rect(0, 0, 780, 1170)), nil); err != nil {
			t.Fatal(err)
		}
		disk := cache.New(hd)
		expires := time.Now().Add(time.Hour)
		disk.Put("art:tmdb:poster-original:https://image.tmdb.org/t/p/w780/cover.jpg", larger.Bytes(), expires)
		var same bytes.Buffer
		if err = jpeg.Encode(&same, image.NewGray(image.Rect(0, 0, 32, 18)), nil); err != nil {
			t.Fatal(err)
		}
		disk.Put("art:tmdb:false:https://image.tmdb.org/t/p/w1280/bg.jpg", same.Bytes(), expires)
		hdQueue, err := scheduler.New(hd, base.db)
		if err != nil {
			t.Fatal(err)
		}
		hdApp, err := New(base.dir, hd, base.db, hdQueue)
		if err != nil {
			t.Fatal(err)
		}
		defer hdApp.CloseScans()
		out = do(hdApp, transfer.LibraryRequest{Action: transfer.UpgradeArt, IDs: ids[:1]}, 1)
		if out.Problem != "" || out.Current != 1 {
			t.Fatal(out)
		}
		for _, record := range records {
			if record == "" {
				continue
			}
			cover := request(t, hdApp, "GET", record+"/poster", "", 200)
			if !bytes.Equal([]byte(cover), larger.Bytes()) {
				t.Fatal("updated shared artwork not visible")
			}
		}
		assertLibraryState(t, a, 2, 0)
		n := 1
		out = do(a, transfer.LibraryRequest{Action: "undo", Provider: "tmdb", ID: 4, Season: &n}, 8)
		if out.Problem != "" || len(history()) != 0 || len(exclusionList(t, a)) != 2 {
			t.Fatal(out)
		}
		for name, content := range fixtures {
			checkFile(filepath.Join(pack, name), content)
		}
		return
	}
	select {
	case path := <-updates:
		if path != show {
			t.Fatal("wrong Emby refresh path", path, show)
		}
	case <-time.After(12 * time.Second):
		t.Fatal("missing Emby refresh")
	}
	request(t, a, "POST", records[1]+"/emby", "{}", 202)
	select {
	case path := <-updates:
		if path != targets[1] {
			t.Fatal("manual rerun should notify exact video", path)
		}
	case <-time.After(12 * time.Second):
		t.Fatal("missing manual refresh")
	}
	remaining := run(scanRequest{Action: "scan"}).Plan
	if remaining == nil || remaining.Count != 1 || len(remaining.Items) != 3 || remaining.Items[2].Ref != 1 {
		t.Fatal("duplicate discovery", remaining)
	}
	request(t, a, "POST", records[1]+"/undo", "{}", 200)
	request(t, a, "GET", records[1]+"/poster", "", 404)
	assertLibraryState(t, a, 1, 0)
	for _, path := range []string{targets[1], sub, episodeNFO} {
		if _, err := os.Stat(native(path)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("rollback", path, err)
		}
	}
	checkFile(targets[2], "part2")
	for _, file := range []string{"poster.jpg", "fanart.jpg", "tvshow.nfo"} {
		checkFile(filepath.Join(show, file), "")
	}
	// Simulate a separate editor modifying only the disposable library copy.
	if err := os.WriteFile(native(targets[2]), []byte("external edit"), 0600); err != nil {
		t.Fatal(err)
	}
	assertLibraryState(t, a, 1, 1)
	request(t, a, "POST", records[2]+"/undo", "{}", 409)
	checkFile(targets[2], "external edit")
	for name, content := range fixtures {
		checkFile(filepath.Join(pack, name), content)
	}
}

func assertLibraryState(t *testing.T, a *App, episodes, edits int) {
	t.Helper()
	var series struct{ Items []transfer.Season }
	if err := json.Unmarshal([]byte(request(t, a, "GET", "/api/seasons", "", 200)), &series); err != nil || len(series.Items) != 1 || series.Items[0].Collected != episodes || series.Items[0].Folders["Serial"] != episodes {
		t.Fatal("season tracking", series, err)
	}
	request(t, a, "POST", "/api/health", "{}", 202)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var state struct {
			Running bool
			Error   string
			Report  *transfer.Health
		}
		if err := json.Unmarshal([]byte(request(t, a, "GET", "/api/health", "", 200)), &state); err != nil {
			t.Fatal(err)
		}
		if state.Running {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		h := state.Report
		if state.Error != "" || h == nil || h.Scanned == 0 || h.Issues != edits || h.Counts["文件改动"] != edits {
			t.Fatal("library health", h, state.Error)
		}
		return
	}
	t.Fatal("library health check did not finish")
}
