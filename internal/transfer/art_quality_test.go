package transfer

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"image/png"
	"path/filepath"
	"strings"
	"testing"

	"mediaflow/internal/database"
)

func artSample(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestArtworkReceiptsUpgradeAndUndo(t *testing.T) {
	ctx := context.Background()
	x := libraryFixture(t)
	small := artSample(t, 320, 480)
	put(t, filepath.Join(x.in.stage, "poster.jpg"), small)
	put(t, filepath.Join(x.in.stage, "fanart.jpg"), artSample(t, 1920, 1080))
	first := x.publish(1, 1, "WEB-DL", true)
	put(t, filepath.Join(x.in.stage, "poster.jpg"), artSample(t, 240, 360))
	second := x.publish(1, 2, "WEB-DL", true)
	path := filepath.Join(filepath.Dir(filepath.Dir(first.Target)), "poster.jpg")
	if !bytes.Equal(read(t, path), small) {
		t.Fatal("a new episode downgraded the poster")
	}
	h, err := x.e.CheckLibrary(ctx, x.db, nil)
	if err != nil || h.ArtCount != 1 || len(h.Artwork) != 1 || h.Artwork[0].Path != path {
		t.Fatal(h, err)
	}
	req := LibraryRequest{Action: UpgradeArt, IDs: []int64{first.ID}}
	data := artSample(t, 350, 470)
	fetch := func(_ context.Context, r database.Record, names []string) (map[string][]byte, error) {
		if r.ID != first.ID || len(names) != 1 || names[0] != "poster.jpg" {
			t.Fatal("unexpected candidate", r.ID, names)
		}
		return map[string][]byte{"poster.jpg": data}, nil
	}
	if _, err = x.e.PlanArtwork(ctx, x.db, req, fetch); err == nil {
		t.Fatal("shorter replacement offered")
	}
	data = artSample(t, 1200, 1800)
	plan, err := x.e.PlanArtwork(ctx, x.db, req, fetch)
	if err != nil || plan.FileCount != 1 || plan.Items[0].Images[0].After.Width != 1200 {
		t.Fatal(plan.FileCount, err)
	}
	if err = x.e.ApplyArtwork(ctx, x.db, req, plan); err == nil {
		t.Fatal("applied without confirmation")
	}
	req.Version, req.Confirm = plan.Version, true
	good := data
	// A corrupt cached JPEG may have a valid size header. Its staged
	// copy must be cleaned up without disturbing the current poster.
	broken := good[:len(good)-40]
	badReq := LibraryRequest{Action: UpgradeArt, IDs: req.IDs}
	data = broken
	bad, err := x.e.PlanArtwork(ctx, x.db, badReq, fetch)
	if err != nil {
		t.Fatal(err)
	}
	badReq.Confirm, badReq.Version = true, bad.Version
	if err = x.e.ApplyArtwork(ctx, x.db, badReq, bad); err == nil {
		t.Fatal("accepted truncated image")
	}
	missing(t, path+".part")
	missing(t, path+".bak")
	data = artSample(t, 1300, 1950)
	if _, err = x.e.PlanArtwork(ctx, x.db, req, fetch); err == nil {
		t.Fatal("accepted changed candidate")
	}
	if !bytes.Equal(read(t, path), small) {
		t.Fatal("preview wrote to the library")
	}
	data = good
	plan, err = x.e.PlanArtwork(ctx, x.db, req, fetch)
	if err != nil {
		t.Fatal(err)
	}
	if err = x.e.ApplyArtwork(ctx, x.db, req, plan); err != nil {
		t.Fatal(err)
	}
	missing(t, path+".bak")
	missing(t, path+".part")
	if !bytes.Equal(read(t, path), good) {
		t.Fatal("wrong image")
	}
	h, err = x.e.CheckLibrary(ctx, x.db, nil)
	if err != nil || h.ArtCount != 0 || h.Issues != h.Counts["空间不足"]+h.Counts["空间未知"] {
		t.Fatal(h, err)
	}
	if err = x.e.Undo(ctx, x.db, first.ID); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(read(t, path), good) {
		t.Fatal("removed shared poster")
	}
	if err = x.e.Undo(ctx, x.db, second.ID); err != nil {
		t.Fatal(err)
	}
	missing(t, path)
	if string(read(t, first.Source)) != "new-video" {
		t.Fatal("source changed")
	}
}

func TestArtworkUpgradeProtectsExternalChanges(t *testing.T) {
	ctx := context.Background()
	x := libraryFixture(t)
	put(t, filepath.Join(x.in.stage, "poster.jpg"), artSample(t, 300, 450))
	put(t, filepath.Join(x.in.stage, "fanart.jpg"), artSample(t, 1920, 1080))
	r := x.publish(1, 1, "WEB-DL", true)
	req := LibraryRequest{Action: UpgradeArt, IDs: []int64{r.ID}}
	fetch := func(context.Context, database.Record, []string) (map[string][]byte, error) {
		return map[string][]byte{"poster.jpg": artSample(t, 1200, 1800)}, nil
	}
	plan, err := x.e.PlanArtwork(ctx, x.db, req, fetch)
	if err != nil {
		t.Fatal(err)
	}
	req.Version, req.Confirm = plan.Version, true
	path := plan.Items[0].Images[0].Path
	external := artSample(t, 501, 750)
	put(t, path, external)
	if err = x.e.ApplyArtwork(ctx, x.db, req, plan); err == nil {
		t.Fatal("managed file was modified after preview")
	}
	h, err := x.e.CheckLibrary(ctx, x.db, nil)
	if err != nil || h.ArtCount != 0 || !bytes.Equal(read(t, path), external) {
		t.Fatal(h, err)
	}
}

func TestArtworkPreservesMissingSupplementsDuringReplacement(t *testing.T) {
	ctx := context.Background()
	e, in := fixture(t, true)
	b := planForTest(t, e, in)
	logo := filepath.Join(b.library, "logo.png")
	thumb := strings.TrimSuffix(b.video, filepath.Ext(b.video)) + "-thumb.jpg"
	put(t, b.video, []byte("previous"))
	put(t, logo, []byte("previous logo"))
	put(t, thumb, artSample(t, 320, 180))
	c := managedFixture(t, in, b.video, logo, thumb)
	if _, err := e.run(ctx, in, 0, nil, c, 0); err != nil {
		t.Fatal(err)
	}
	if string(read(t, logo)) != "previous logo" {
		t.Fatal("existing logo lost")
	}
	if err := e.Undo(ctx, c.db, 2); err != nil {
		t.Fatal(err)
	}
	missing(t, logo)
	missing(t, thumb)
}

func TestArtworkDoesNotAdoptExternalEpisodeThumbnail(t *testing.T) {
	ctx := context.Background()
	e, in := fixture(t, true)
	in.meta.Provider = "tmdb"
	in.files = append(in.files, "episode-thumb.jpg")
	put(t, filepath.Join(in.stage, "episode-thumb.jpg"), artSample(t, 320, 180))
	b := planForTest(t, e, in)
	thumb := strings.TrimSuffix(b.video, filepath.Ext(b.video)) + "-thumb.jpg"
	put(t, thumb, []byte("Emby frame"))
	put(t, filepath.Join(b.library, "tvshow.nfo"), []byte(embyShow))
	c := claimFixture(t, testStore(t), in, 1)
	if _, err := b.attempt(ctx, nil, c); err != nil {
		t.Fatal(err)
	}
	if err := e.Undo(ctx, c.db, 1); err != nil {
		t.Fatal(err)
	}
	if string(read(t, thumb)) != "Emby frame" {
		t.Fatal("existing thumbnail changed")
	}
}

func TestSupplementalArtworkPublication(t *testing.T) {
	ctx := context.Background()
	x := libraryFixture(t)
	in, m := x.prepare(1, 1, "WEB-DL", true)
	var logo bytes.Buffer
	if err := png.Encode(&logo, image.NewNRGBA(image.Rect(0, 0, 200, 50))); err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{"logo.png": logo.Bytes(), "season01-poster.jpg": artSample(t, 240, 360), "episode-thumb.jpg": artSample(t, 320, 180)} {
		in.files = append(in.files, name)
		put(t, filepath.Join(in.stage, name), raw)
	}
	if _, err := x.db.ClaimTransfer(ctx, 1, in.source, m); err != nil {
		t.Fatal(err)
	}
	if _, err := x.e.run(ctx, in, 9, nil, &claim{db: x.db, record: x.record(1)}, 0); err != nil {
		t.Fatal(err)
	}
	target := x.record(1).Target
	dir := filepath.Dir(filepath.Dir(target))
	files := []string{filepath.Join(dir, "logo.png"), filepath.Join(dir, "season01-poster.jpg"), strings.TrimSuffix(target, filepath.Ext(target)) + "-thumb.jpg"}
	for _, path := range files {
		if len(read(t, path)) == 0 {
			t.Fatal(path)
		}
	}
	if err := x.e.Undo(ctx, x.db, 1); err != nil {
		t.Fatal(err)
	}
	for _, path := range files {
		missing(t, path)
	}
}
