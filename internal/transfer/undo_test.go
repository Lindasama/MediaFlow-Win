package transfer

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"mediaflow/internal/database"
)

func TestUndoBundle(t *testing.T) {
	for _, scenario := range []string{"shared", "empty", "edited", "commit failure", "source path"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			e, in := fixture(t, true)
			sub := filepath.Join(filepath.Dir(in.source), "Show.S00E01.zh.srt")
			put(t, sub, []byte("subtitle"))
			result, err := e.run(ctx, in, 9, nil, nil, RetryDelay)
			if err != nil {
				t.Fatal(err)
			}
			files := result.manifest
			if len(files) != 6 {
				t.Fatalf("incomplete publication: %+v", files)
			}
			r := database.Record{ID: 1, Source: in.source, Target: result.Target, Title: in.meta.Title, MediaType: "tv", Size: 9, Episode: 1, Status: database.Completed}
			lib, err := e.library(r)
			if err != nil || lib != result.Library {
				t.Fatal(lib, err)
			}
			for i := range files {
				files[i].Owners = []int64{1}
			}
			poster := filepath.Join(lib, "poster.jpg")
			other := filepath.Join(lib, "notes.txt")
			switch scenario {
			case "shared":
				put(t, other, []byte("keep"))
				for i := range files {
					if files[i].Path == poster {
						files[i].Owners = append(files[i].Owners, 2)
					}
				}
			case "edited":
				put(t, poster, []byte("external edit"))
			case "source path":
				files[1].Path = sub
			}
			called := false
			err = e.removeBundle(ctx, nil, r, lib, files, func() error {
				called = true
				if scenario == "commit failure" {
					return errors.New("simulated database failure")
				}
				return nil
			})
			ok := scenario == "shared" || scenario == "empty"
			if (err == nil) != ok || called != (ok || scenario == "commit failure") {
				t.Fatal("unexpected undo", called, err)
			}
			for _, path := range result.Files {
				missing(t, path+".undo")
				if !ok || (scenario == "shared" && path == poster) {
					read(t, path)
				} else {
					missing(t, path)
				}
			}
			if scenario == "empty" {
				missing(t, lib)
			}
			if scenario == "shared" {
				missing(t, filepath.Dir(r.Target))
				if string(read(t, other)) != "keep" {
					t.Fatal("unrelated file changed")
				}
			}
			if string(read(t, in.source)) != "new-video" || string(read(t, sub)) != "subtitle" {
				t.Fatal("source changed")
			}
		})
	}
}
