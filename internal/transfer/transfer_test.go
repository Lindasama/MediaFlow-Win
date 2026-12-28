package transfer

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/tmdb"
)

func native(t *testing.T, path string) string {
	t.Helper()
	n, err := parser.Native(path)
	if err != nil {
		t.Fatal(err)
	}
	return n
}
func put(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(native(t, filepath.Dir(path)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(native(t, path), data, 0600); err != nil {
		t.Fatal(err)
	}
}
func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(native(t, path))
	if err != nil {
		t.Fatal(err)
	}
	return data
}
func missing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(native(t, path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected path", path, err)
	}
}

// Use separate temporary directories for downloads, staging and the media library.
func fixture(t *testing.T, tv bool) (*Engine, input) {
	t.Helper()
	source, stage, root := t.TempDir(), t.TempDir(), t.TempDir()
	in := input{source: filepath.Join(source, "Sample.mkv"), resolution: "2160p", stage: stage,
		meta:  tmdb.Metadata{Title: "示例:测试", Year: 2024, MediaType: "movie", ID: 18},
		files: []string{"movie.nfo", "poster.jpg", "fanart.jpg"}}
	if tv {
		in.source = filepath.Join(source, "Show.S00E01.mp4")
		in.meta.MediaType = "tv"
		in.meta.Episode = &tmdb.Episode{Number: 1, Name: "特典/问答?"}
		in.files = []string{"tvshow.nfo", "示例：测试 - S00E01.nfo", "poster.jpg", "fanart.jpg"}
	}
	put(t, in.source, []byte("new-video"))
	for _, file := range in.files {
		put(t, filepath.Join(stage, file), []byte("new-"+file))
	}
	return &Engine{root: root, sources: []string{source}}, in
}

func planForTest(t *testing.T, e *Engine, in input) *bundle {
	t.Helper()
	b, err := e.plan(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMovieTransfer(t *testing.T) {
	e, in := fixture(t, false)
	e.root = filepath.Join(e.root, strings.Repeat("长", 125), strings.Repeat("路", 110))
	data := bytes.Repeat([]byte("1234"), (16<<20)/4+17)
	put(t, in.source, data)
	src := filepath.Dir(in.source)
	put(t, filepath.Join(src, "Sample.zh-CN.ass"), []byte("ass"))
	put(t, filepath.Join(src, "Subs", "Sample.en.forced.srt"), []byte("srt"))
	put(t, filepath.Join(src, "Subtitles", "sample.CHT.SUP"), []byte("sup"))
	put(t, filepath.Join(src, "Sample2.zh-CN.ass"), []byte("wrong"))
	b := planForTest(t, e, in)
	want := filepath.Join(e.root, "电影", "示例：测试 (2024)", "示例：测试 (2024) - [2160p].mkv")
	if b.video != want || len(b.items) != 7 {
		t.Fatal(b.video, len(b.items))
	}
	put(t, want, []byte("old"))
	put(t, filepath.Join(b.library, "poster.jpg"), []byte("old poster"))
	var first, last Progress
	var verifying bool
	result, err := e.run(context.Background(), in, int64(len(data)), func(p Progress) {
		if p.Status == database.Verifying {
			verifying = true
			missing(t, want)
			if string(read(t, want+".bak")) != "old" {
				t.Fatal("backup missing")
			}
			for _, item := range b.items {
				if _, err := os.Stat(item.target + ".part"); err != nil {
					t.Fatal(err)
				}
			}
		}
		if p.Bytes > 0 && first.Bytes == 0 {
			first = p
		}
		if p.Bytes < last.Bytes || p.Percent < last.Percent || p.Percent > 100 {
			t.Error("invalid progress", p)
		}
		last = p
	}, managedFixture(t, in, want, filepath.Join(b.library, "poster.jpg")), RetryDelay)
	if err != nil || result.CleanupErr != nil {
		t.Fatal(err, result.CleanupErr)
	}
	if !verifying || result.Target != want || first.Bytes != 16<<20 || first.MBps <= 0 || last.Percent != 100 || last.Bytes != b.total || last.Status != database.Completed {
		t.Fatal(first, last, result)
	}
	if !bytes.Equal(read(t, want), data) || !bytes.Equal(read(t, in.source), data) {
		t.Fatal("data mismatch")
	}
	stem := strings.TrimSuffix(want, ".mkv")
	for suffix, value := range map[string]string{".zh-CN.ass": "ass", ".en.forced.srt": "srt", ".CHT.sup": "sup"} {
		if string(read(t, stem+suffix)) != value {
			t.Fatal(suffix)
		}
	}
	for _, p := range result.Files {
		missing(t, p+".bak")
		missing(t, p+".part")
	}
	if string(read(t, filepath.Join(b.library, "poster.jpg"))) != "new-poster.jpg" {
		t.Fatal("poster not upgraded")
	}
}

func TestSpecialAndSubtitles(t *testing.T) {
	e, in := fixture(t, true)
	dir := filepath.Dir(in.source)
	put(t, filepath.Join(dir, "Show.S00E01.ass"), []byte("right"))
	put(t, filepath.Join(dir, "Show.S00E010.zh-CN.ass"), []byte("wrong"))
	put(t, filepath.Join(dir, "Subs", "Show.S00E02.ass"), []byte("wrong"))
	result, err := e.run(context.Background(), in, 0, nil, nil, RetryDelay)
	if err != nil {
		t.Fatal(err)
	}
	library := filepath.Join(e.root, "剧集", "示例：测试 (2024)")
	season := filepath.Join(library, "Season 00")
	want := filepath.Join(season, "示例：测试 - S00E01 - 特典／问答？.mp4")
	if result.Library != library || result.Target != want || len(result.Files) != 6 {
		t.Fatal(result)
	}
	if string(read(t, filepath.Join(season, in.files[1]))) != "new-"+in.files[1] || string(read(t, filepath.Join(library, "tvshow.nfo"))) != "new-tvshow.nfo" {
		t.Fatal("metadata placement")
	}
	if string(read(t, strings.TrimSuffix(want, ".mp4")+".ass")) != "right" {
		t.Fatal("subtitle")
	}
}

func TestRollback(t *testing.T) {
	for _, mode := range []string{"cancel", "verification", "metadata", "stale-part", "stale-backup"} {
		t.Run(mode, func(t *testing.T) {
			e, in := fixture(t, false)
			b := planForTest(t, e, in)
			put(t, b.video, []byte("old"))
			poster := filepath.Join(b.library, "poster.jpg")
			put(t, poster, []byte("old poster"))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var stale string
			switch mode {
			case "stale-part":
				stale = b.video + ".part"
			case "stale-backup":
				stale = b.video + ".bak"
			}
			if stale != "" {
				put(t, stale, []byte("preserve"))
			}
			result, err := e.run(ctx, in, 0, func(p Progress) {
				if mode == "cancel" && p.Bytes > 0 {
					cancel()
				}
				if p.Status == database.Verifying {
					switch mode {
					case "verification":
						put(t, b.video+".part", []byte("x"))
					case "metadata":
						put(t, filepath.Join(b.library, "fanart.jpg.part"), []byte("x"))
					}
				}
			}, managedFixture(t, in, b.video, poster), RetryDelay)
			if err == nil || result.Target != "" {
				t.Fatal("published on error")
			}
			if mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if stale != "" && string(read(t, stale)) != "preserve" {
				t.Fatal("clobbered unrelated file")
			}
			if string(read(t, b.video)) != "old" || string(read(t, poster)) != "old poster" || string(read(t, in.source)) != "new-video" {
				t.Fatal("rollback failed")
			}
			missing(t, filepath.Join(b.library, "movie.nfo"))
			for _, item := range b.items {
				for _, suffix := range []string{".bak", ".part"} {
					if stale == "" || item.target+suffix != native(t, stale) {
						missing(t, item.target+suffix)
					}
				}
			}
		})
	}
}

func TestSafety(t *testing.T) {
	for _, root := range []string{"", `Z:\Media`, `\\nas`, `\\nas\media\..\downloads`} {
		if _, err := New(config.Config{NASRoot: root}); err == nil {
			t.Fatal("invalid root", root)
		}
	}
	e, in := fixture(t, false)
	e.root = filepath.Join(filepath.Dir(in.source), "out")
	if _, err := e.plan(context.Background(), in); err == nil {
		t.Fatal("accepted source overlap")
	}
	missing(t, e.root)
	protected, err := os.Stat(native(t, filepath.Dir(in.source)))
	if err != nil {
		t.Fatal(err)
	}
	if err = ensureDirectory(e.root, protected); err == nil {
		t.Fatal("ignored protected directory identity")
	}
	missing(t, e.root)
	e.root = t.TempDir()
	if _, err := e.run(context.Background(), in, 99, nil, nil, RetryDelay); err == nil {
		t.Fatal("wrong source size")
	}
	in.files = append(in.files, "../escape")
	if _, err := e.plan(context.Background(), in); err == nil {
		t.Fatal("invalid sidecar accepted")
	}
	in.files = in.files[:3]
	put(t, filepath.Join(filepath.Dir(in.source), "Sample.en.srt"), []byte("one"))
	put(t, filepath.Join(filepath.Dir(in.source), "Subs", "Sample.EN.srt"), []byte("two"))
	if _, err := e.plan(context.Background(), in); err == nil {
		t.Fatal("subtitle conflict")
	}
	if RetryDelay != 10*time.Minute {
		t.Fatal("retry interval")
	}
}

func TestLongEpisodeTitles(t *testing.T) {
	e, in := fixture(t, true)
	in.meta.Title = strings.Repeat("剧📺", 110)
	in.meta.Episode.Name = strings.Repeat("集📺", 110)
	name, err := parser.StagedName(in.meta.Title, " - S00E01.nfo")
	if err != nil {
		t.Fatal(err)
	}
	in.files[1] = name
	put(t, filepath.Join(in.stage, name), []byte("long title"))
	put(t, filepath.Join(filepath.Dir(in.source), "Show.S00E01.zh-Hans.forced.srt"), []byte("subtitles"))
	r, err := e.run(context.Background(), in, 0, nil, nil, RetryDelay)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(r.Target, "�") || !strings.Contains(r.Target, " - S00E01 - ") {
		t.Fatal(r.Target)
	}
	for _, p := range r.Files {
		if _, err := parser.ReadPath(p); err != nil {
			t.Fatal(err)
		}
	}
}

func TestConcurrentEpisodes(t *testing.T) {
	e, in := fixture(t, true)
	two := in
	two.source = filepath.Join(filepath.Dir(in.source), "Show.S00E02.mp4")
	two.meta.Episode = &tmdb.Episode{Number: 2, Name: "花絮"}
	two.files = append([]string(nil), in.files...)
	two.files[1] = "示例：测试 - S00E02.nfo"
	put(t, two.source, []byte("second"))
	put(t, filepath.Join(in.stage, two.files[1]), []byte("second nfo"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 2)
	db := testStore(t)
	for i, job := range []input{in, two} {
		c := claimFixture(t, db, job, int64(i+1))
		go func(job input) {
			res, err := e.run(ctx, job, 0, nil, c, RetryDelay)
			done <- errors.Join(err, res.CleanupErr)
		}(job)
	}
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	for _, job := range []input{in, two} {
		b := planForTest(t, e, job)
		for _, item := range b.items {
			if !bytes.Equal(read(t, item.target), read(t, item.source)) {
				t.Fatal(item.target)
			}
			missing(t, item.target+".part")
			missing(t, item.target+".bak")
		}
	}
}
