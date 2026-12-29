package transfer

import (
	"context"
	"errors"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/tmdb"
	"path/filepath"
	"slices"
)

// Fill only missing artwork. Never overwrite a manually installed file or a newer publication.
func (e *Engine) FillArt(ctx context.Context, db *database.Store, j database.ArtJob, prepare PrepareRepair, refresh func(string)) (err error) {
	r, err := db.Record(ctx, j.ID)
	if err != nil {
		return err
	}
	lib, err := e.library(r)
	if err != nil {
		return err
	}
	if r.Status != database.Completed || !r.Undo || !slices.ContainsFunc(e.sources, func(root string) bool { return parser.Within(root, r.Source) }) {
		return database.ErrOwnership
	}
	p, err := prepare(ctx, r.Source, &tmdb.Binding{Retry: true, Provider: r.Provider, ID: r.MetadataID, MediaType: r.MediaType, Season: r.Season, Episode: r.Episode})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, p.Cleanup()) }()
	if p.Metadata.Provider != r.Provider || p.Metadata.ID != r.MetadataID {
		return database.ErrOwnership
	}
	unlock, err := e.lockLibraries(ctx, []publication{{lib: lib, r: r}})
	if err != nil {
		return err
	}
	defer unlock()
	pub := publication{lib: lib, r: r}
	guard, err := e.verifyPublication(ctx, db, &pub)
	if err != nil {
		return err
	}
	ch := database.PublicationChange{Record: r, Before: pub.files}
	b := bundle{library: lib}
	var remaining []string
	for _, name := range j.Names {
		if name != "poster.jpg" && name != "fanart.jpg" {
			return database.ErrOwnership
		}
		path := filepath.Join(lib, name)
		prior, e := db.PriorFile(ctx, path, r, true)
		if e != nil {
			return e
		}
		if prior.Path != "" {
			if _, e = checkStamp(prior, guard); e != nil {
				return e
			}
			ch.After = append(ch.After, prior)
			continue
		}
		if !slices.Contains(p.Files(), name) {
			remaining = append(remaining, name)
			continue
		}
		if e = b.add(filepath.Join(p.Directory(), name), path); e != nil {
			return e
		}
	}
	if len(ch.After)+len(b.items) == 0 {
		return nil
	}
	if e.reserve > 0 && b.total > 0 {
		available, err := e.scoped(lib).AvailableSpace()
		if err != nil {
			return err
		}
		if available < e.reserve+uint64(b.total) {
			return ErrSpace
		}
	}
	t, err := beginFiles(ctx, db, r, database.RepairFiles, lib)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, t.finish()) }()
	for _, i := range b.items {
		path, e := parser.Absolute(i.target)
		if e != nil {
			return e
		}
		if e = absent(i.target); e != nil {
			return e
		}
		if e = i.copyPart(ctx, make([]byte, min(i.info.Size(), bufferSize)), &meter{Progress: Progress{Total: i.info.Size()}}, t); e != nil {
			return e
		}
		if e = i.verify(); e != nil {
			return e
		}
		if e = i.publish(ctx, t); e != nil {
			return e
		}
		ch.After = append(ch.After, database.PublishedFile{Path: path, Size: i.info.Size(), Modified: i.modified})
	}
	t.committing = true
	if err = db.AttachArt(ctx, ch, remaining); err != nil {
		return err
	}
	t.log.Committed = true
	if len(b.items) > 0 {
		refresh(lib)
	}
	return nil
}
