package transfer

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/emby"
	"mediaflow/internal/parser"
	"mediaflow/internal/tmdb"
)

// TestLiveEmbyFirstImport requires a disposable, empty TV library at
// ...\test\MediaFlow-<24 hex digits>\Anime\Serial with real-time monitoring off.
// The caller provisions and removes that library. Only the files published
// by this test's private database are eligible for rollback.
func TestLiveEmbyFirstImport(t *testing.T) {
	if os.Getenv("MEDIAFLOW_EMBY_FIRST_IMPORT") != "1" {
		t.Skip("opt-in SMB to Emby first import")
	}
	root, err := parser.Absolute(os.Getenv("MEDIAFLOW_EMBY_ROOT"))
	if err != nil || parser.UNC(root) != nil || !strings.EqualFold(filepath.Base(filepath.Dir(root)), "test") ||
		!regexp.MustCompile(`^MediaFlow-[0-9a-f]{24}$`).MatchString(filepath.Base(root)) {
		t.Fatal("expected an isolated SMB test directory")
	}
	serial := filepath.Join(root, "Anime", "Serial")
	dir, err := parser.ReadPath(serial)
	if err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("test library must be empty", err)
	}
	source, err := parser.Absolute(os.Getenv("MEDIAFLOW_EMBY_TEST_VIDEO"))
	if err != nil || parser.UNC(source) == nil || !strings.EqualFold(filepath.Base(source), "MediaFlow.S01E01.avi") {
		t.Fatal("provide a local MediaFlow.S01E01.avi test pattern")
	}
	hash := func(path string) [32]byte {
		t.Helper()
		p, err := parser.ReadPath(path)
		if err != nil {
			t.Fatal(err)
		}
		if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > 64<<20 {
			t.Fatal("expected a test clip of at most 64 MiB", err)
		}
		return sha256.Sum256(read(t, path))
	}
	original := hash(source)
	cfg := config.Config{TargetType: "nas", NASRoot: root, Layout: "categorized", SourcePaths: []string{filepath.Dir(source)},
		EmbyURL: os.Getenv("MEDIAFLOW_EMBY_URL"), EmbyKey: os.Getenv("MEDIAFLOW_EMBY_KEY")}
	engine, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	client, err := emby.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	// A real server may defer the scan for over 90 seconds after accepting it.
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	httpClient := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(route string, data any) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(cfg.EmbyURL, "/")+"/emby/"+route, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Emby-Token", cfg.EmbyKey)
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(data)
		closeErr := resp.Body.Close()
		if resp.StatusCode != http.StatusOK || err != nil || closeErr != nil {
			t.Fatal("Emby index query", resp.StatusCode, err, closeErr)
		}
	}
	var folders []struct {
		ItemID, CollectionType string
		Locations              []string
		LibraryOptions         struct{ EnableRealtimeMonitor *bool }
	}
	get("Library/VirtualFolders", &folders)
	var id string
	for _, f := range folders {
		if len(f.Locations) == 1 && strings.EqualFold(f.Locations[0], serial) && f.CollectionType == "tvshows" &&
			f.LibraryOptions.EnableRealtimeMonitor != nil && !*f.LibraryOptions.EnableRealtimeMonitor {
			id = f.ItemID
		}
	}
	if !regexp.MustCompile(`^[1-9][0-9]*$`).MatchString(id) {
		t.Fatal("isolated library unavailable or real-time monitoring enabled")
	}
	type item struct {
		ID, Path                       string
		IndexNumber, ParentIndexNumber int
		RunTimeTicks                   int64
	}
	episodes := func() []item {
		t.Helper()
		var reply struct {
			Items            []item
			TotalRecordCount int
		}
		get("Items?ParentId="+id+"&Recursive=true&IncludeItemTypes=Episode&Fields=Path&Limit=2&EnableImages=false", &reply)
		if reply.Items == nil || len(reply.Items) != reply.TotalRecordCount || reply.TotalRecordCount > 1 {
			t.Fatal("unexpected episode list")
		}
		return reply.Items
	}
	if len(episodes()) != 0 {
		t.Fatal("non-empty index")
	}
	title := parser.SanitizeName("MediaFlow Test " + strings.TrimPrefix(filepath.Base(root), "MediaFlow-"))
	in := input{
		source: source, stage: t.TempDir(), keepSerial: true,
		meta: tmdb.Metadata{
			Year: 2026, ID: 1, Title: title, Provider: "tmdb", Animation: true, MediaType: "tv",
			Episode: &tmdb.Episode{Season: 1, Number: 1, Name: "First Import"},
		},
		files:      []string{"tvshow.nfo", title + " - S01E01.nfo"},
		pendingArt: []string{"poster.jpg", "fanart.jpg"},
	}
	put(t, filepath.Join(in.stage, in.files[0]), []byte("<tvshow><title>"+title+"</title><year>2026</year><lockdata>true</lockdata></tvshow>"))
	put(t, filepath.Join(in.stage, in.files[1]), []byte("<episodedetails><title>First Import</title><season>1</season><episode>1</episode><lockdata>true</lockdata></episodedetails>"))
	db := testStore(t)
	planned := planForTest(t, engine, in)
	if filepath.Dir(planned.library) != serial || !parser.Within(planned.library, planned.video) || len(planned.items) != 3 {
		t.Fatal("unexpected files or destination")
	}
	result, err := engine.run(ctx, in, planned.items[0].info.Size(), nil, claimFixture(t, db, in, 1), 0)
	if result.Target == planned.video {
		t.Cleanup(func() {
			if err := engine.Undo(context.Background(), db, 1); err != nil {
				t.Error("rollback", err)
				return
			}
			missing(t, result.Library)
			if hash(source) != original {
				t.Error("source changed")
			}
			t.Log("rollback verified, source hash unchanged")
		})
	}
	if err != nil || result.CleanupErr != nil || result.Target != planned.video || result.Library != planned.library || hash(result.Target) != original {
		t.Fatal("SMB publication failed", err, result.CleanupErr)
	}
	for _, file := range result.Files {
		missing(t, file+".part")
	}
	t.Logf("published %d video bytes and two NFO files, SHA-256 matches", planned.items[0].info.Size())
	sent := make(chan error, 1)
	client.OnBatch = func(n int, err error) {
		if n != 1 {
			err = fmt.Errorf("submitted %d paths", n)
		}
		sent <- err
	}
	start := time.Now()
	if err := client.Enqueue(result.Library); err != nil {
		t.Fatal(err)
	}
	run, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- client.Run(run) }()
	time.Sleep(emby.DebounceWindow / 2)
	if len(episodes()) != 0 {
		t.Fatal("clip already indexed before notification")
	}
	t.Log("no episodes before transfer or during debounce")
	select {
	case err := <-sent:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	t.Log("one folder update accepted after", time.Since(start))
	for {
		if list := episodes(); len(list) == 1 {
			it := list[0]
			if it.ID == "" || !strings.EqualFold(it.Path, result.Target) || it.ParentIndexNumber != 1 || it.IndexNumber != 1 {
				t.Fatal("indexed episode does not match published file")
			}
			if it.RunTimeTicks > 0 {
				t.Logf("verified new S01E01, exact path, ID %s, duration %.2f seconds after %v", it.ID, float64(it.RunTimeTicks)/1e7, time.Since(start))
				return
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("new episode not indexed", ctx.Err())
		case <-time.After(time.Second):
		}
	}
}
