package transfer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mediaflow/internal/database"
)

const embyShow = `<?xml version="1.0" encoding="utf-8"?>
<tvshow><actor><tmdbid>9999</tmdbid></actor>
<tmdbid>18</tmdbid><uniqueid type="tmdb">18</uniqueid></tvshow>`

func TestExternalMetadataAfterEmbyRefresh(t *testing.T) {
	ctx := context.Background()
	x := libraryFixture(t)
	first := x.publish(1, 1, "WEB-DL", true)
	third := x.publish(1, 3, "WEB-DL", true)
	lib := filepath.Dir(filepath.Dir(first.Target))
	nfo, poster := filepath.Join(lib, "tvshow.nfo"), filepath.Join(lib, "poster.jpg")
	put(t, nfo, []byte(embyShow))
	put(t, poster, []byte("Emby poster"))
	in, _ := x.prepare(1, 2, "WEB-DL", true)
	before, err := x.e.preview(ctx, x.db, in, 9)
	if err != nil || before.Action != "new" || !slices.Equal(before.Preserves, []string{nfo, poster}) ||
		len(before.Replaces) != 1 || filepath.Base(before.Replaces[0]) != "fanart.jpg" || before.Subtitles != 1 {
		t.Fatal(before, err)
	}
	filesFor := func(id int64, owns bool) {
		t.Helper()
		files, err := x.db.Files(ctx, id)
		if err != nil || len(files) < 4 {
			t.Fatal(files, err)
		}
		for _, path := range []string{nfo, poster} {
			if slices.ContainsFunc(files, func(f database.PublishedFile) bool { return f.Path == path }) != owns {
				t.Fatal("incorrect external ownership", id, files)
			}
		}
	}
	filesFor(first.ID, true)
	put(t, nfo, []byte(embyShow+"\n"))
	preview, err := x.e.preview(ctx, x.db, in, 9)
	if err != nil || preview.Check == before.Check {
		t.Fatal("preview did not recheck preserved files", preview, err)
	}
	res, err := x.e.publishRecord(ctx, x.db, x.id, in, nil, 0)
	if err != nil || res.CleanupErr != nil || x.record(x.id).Status != database.Completed {
		t.Fatal(res, err)
	}
	var total int64
	for _, f := range res.manifest {
		total += f.Size
	}
	if total != preview.Bytes || string(read(t, res.Target)) != "new-video" {
		t.Fatal(total, preview.Bytes)
	}
	for _, id := range []int64{first.ID, third.ID, x.id} {
		filesFor(id, false)
		if err := x.e.Undo(ctx, x.db, id); err != nil {
			t.Fatal(err)
		}
	}
	if string(read(t, nfo)) != embyShow+"\n" || string(read(t, poster)) != "Emby poster" {
		t.Fatal("external metadata modified or removed")
	}
}

func TestExternalMetadataBeforeFirstVideo(t *testing.T) {
	ctx := context.Background()
	for _, tv := range []bool{false, true} {
		e, in := fixture(t, tv)
		in.meta.Provider = "tmdb"
		b := planForTest(t, e, in)
		nfo := filepath.Join(b.library, in.files[0])
		text := `<movie><uniqueid type="TMDB">18</uniqueid></movie>`
		if tv {
			text = embyShow
		}
		put(t, nfo, []byte(text))
		put(t, filepath.Join(b.library, "fanart.jpg"), []byte("external fanart"))
		c := claimFixture(t, testStore(t), in, 1)
		res, err := b.attempt(ctx, nil, c)
		if err != nil || res.CleanupErr != nil || string(read(t, nfo)) != text || len(b.preserved) != 2 {
			t.Fatal(res, err)
		}
		if err = e.Undo(ctx, c.db, 1); err != nil {
			t.Fatal(err)
		}
		if string(read(t, nfo)) != text || string(read(t, filepath.Join(b.library, "fanart.jpg"))) != "external fanart" {
			t.Fatal("unexpected takeover")
		}
	}
}

func TestExternalNFOIdentityRequired(t *testing.T) {
	for _, doc := range []string{
		`<tvshow><actor><tmdbid>18</tmdbid></actor></tvshow>`,
		`<tvshow><tmdbid>19</tmdbid></tvshow>`,
		`<tvshow><tmdbid>18</tmdbid><uniqueid type="tmdb">123</uniqueid></tvshow>`,
		`<tvshow><uniqueid type="anilist">18</uniqueid></tvshow>`,
		`<movie><tmdbid>18</tmdbid></movie>`,
		`<tvshow><tmdbid>18</tmdbid>`, embyShow + "<tvshow/>", "",
	} {
		ctx := context.Background()
		x := libraryFixture(t)
		in, _ := x.prepare(1, 2, "WEB", true)
		b := planForTest(t, x.e, in)
		path := filepath.Join(b.library, "tvshow.nfo")
		put(t, path, []byte(doc))
		if _, err := x.e.preview(ctx, x.db, in, 9); !errors.Is(err, ErrConflict) {
			t.Fatal("unsafe preview", doc, err)
		}
		_, err := x.e.publishRecord(ctx, x.db, x.id, in, nil, 0)
		if !errors.Is(err, ErrConflict) || x.record(x.id).Status != database.ManualReview || string(read(t, path)) != doc {
			t.Fatal("unsafe publication", doc, err)
		}
		missing(t, b.video)
	}
}

func TestExternalMetadataChangesDuringCopy(t *testing.T) {
	ctx := context.Background()
	x := libraryFixture(t)
	first := x.publish(1, 1, "WEB-DL", true)
	in, _ := x.prepare(1, 2, "WEB-DL", true)
	b := planForTest(t, x.e, in)
	path := filepath.Join(b.library, "tvshow.nfo")
	put(t, path, []byte(embyShow))
	wrong := strings.ReplaceAll(embyShow, ">18<", ">19<")
	_, err := x.e.publishRecord(ctx, x.db, x.id, in, func(p Progress) {
		if p.Status == database.Verifying {
			put(t, path, []byte(wrong))
		}
	}, 0)
	if !errors.Is(err, ErrConflict) || string(read(t, path)) != wrong {
		t.Fatal("changed NFO not protected", err)
	}
	files, err := x.db.Files(ctx, first.ID)
	if err != nil || !slices.ContainsFunc(files, func(f database.PublishedFile) bool { return f.Path == path }) {
		t.Fatal("old receipt changed on failure", files, err)
	}
	missing(t, b.video)
	missing(t, b.video+".part")
}

func TestOrphanPartIsNeverAdopted(t *testing.T) {
	x := libraryFixture(t)
	x.e.resume = true
	in, _ := x.prepare(1, 4, "WEB-DL", true)
	b := planForTest(t, x.e, in)
	put(t, b.video+".part", read(t, in.source))
	_, err := x.e.publishRecord(context.Background(), x.db, x.id, in, nil, 0)
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "断点未登记") || strings.Contains(err.Error(), "sql:") {
		t.Fatal(err)
	}
	if _, err = os.Stat(native(t, b.video+".part")); err != nil {
		t.Fatal(err)
	}
	missing(t, b.video)
}
