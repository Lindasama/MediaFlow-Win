package transfer

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/tmdb"
)

const RetryDelay = 10 * time.Minute

func prepared(p *tmdb.Prepared) (input, error) {
	if p == nil || p.Source() == "" || p.Directory() == "" {
		return input{}, errors.New("missing or released scrape result")
	}
	return input{source: p.Source(), category: p.SourceCategory, stage: p.Directory(), resolution: p.Parsed.Resolution, meta: p.Metadata, files: p.Files()}, nil
}

// Transfer runs a cancellable transfer without database state changes.
// Keep the prepared files alive until the call returns, including retries.
func (e *Engine) Transfer(ctx context.Context, p *tmdb.Prepared, report func(Progress)) (Result, error) {
	in, err := prepared(p)
	if err != nil {
		return Result{}, err
	}
	return e.run(ctx, in, 0, report, nil, RetryDelay)
}

// TransferRecord claims a scraped row and persists transitions. A nonempty
// Target always means the video was published, even if SQLite then failed.
func (e *Engine) TransferRecord(ctx context.Context, db *database.Store, id int64, p *tmdb.Prepared, report func(Progress)) (Result, error) {
	return e.transferRecord(ctx, db, id, p, report, RetryDelay)
}

// TryTransferRecord gives the scheduler ownership of the retry timer, so an
// occupied NAS file cannot monopolize a worker for ten minutes.
func (e *Engine) TryTransferRecord(ctx context.Context, db *database.Store, id int64, p *tmdb.Prepared, report func(Progress)) (Result, error) {
	return e.transferRecord(ctx, db, id, p, report, 0)
}

func (e *Engine) transferRecord(ctx context.Context, db *database.Store, id int64, p *tmdb.Prepared, report func(Progress), delay time.Duration) (Result, error) {
	if db == nil {
		return Result{}, errors.New("missing database")
	}
	in, err := prepared(p)
	if err != nil {
		return Result{}, err
	}
	m := in.meta
	library, _, _, err := e.names(in, "")
	if err != nil {
		return Result{}, err
	}
	// An airing series may be marked finished before its final download.
	// Without auto-archive keep this season together in Serial.
	if m.Episode != nil && m.Episode.Season > 0 && filepath.Dir(library) == filepath.Join("Anime", "WEBrip") {
		rows, err := db.PublishedEpisodes(ctx, database.SeasonKey{Provider: m.Provider, ID: m.ID, Season: m.Episode.Season})
		if err != nil {
			return Result{}, err
		}
		for _, r := range rows {
			if p, ok := e.publication(r); ok && p.group == "Serial" {
				in.keepSerial = true
				library, _, _, err = e.names(in, "")
				if err != nil {
					return Result{}, err
				}
				break
			}
		}
	}
	release, err := acquire(ctx, "record:"+library)
	if err != nil {
		return Result{}, err
	}
	defer release()
	identity := database.Identity{Type: m.MediaType, Title: m.Title, Provider: m.Provider, MetadataID: m.ID}
	if m.Episode != nil {
		identity.Season = m.Episode.Season
		identity.Episode = m.Episode.Number
	}
	size, err := db.ClaimTransfer(ctx, id, in.source, identity)
	if err != nil {
		return Result{}, err
	}
	state := database.Transferring
	verify := func() error {
		if err := db.Transition(ctx, id, state, database.Verifying, ""); err != nil {
			return err
		}
		state = database.Verifying
		return nil
	}
	result, err := e.run(ctx, in, size, report, verify, delay)
	// Cancellation should not prevent the outcome from being persisted.
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err != nil {
		return result, errors.Join(err, db.Transition(finish, id, state, database.Failed, err.Error()))
	}
	if err = db.CompleteTransfer(finish, id, result.Target, result.manifest...); err != nil {
		return result, fmt.Errorf("published %s but could not record completion: %w", result.Target, err)
	}
	return result, nil
}

// Each locked task waits on its own timer. No transfer buffer, NAS handle,
// directory lock or SQLite transaction is held while the task is delayed.
func (e *Engine) run(ctx context.Context, in input, size int64, report func(Progress), verify func() error, delay time.Duration) (Result, error) {
	for {
		b, err := e.plan(ctx, in)
		if err != nil {
			return Result{}, err
		}
		if size == 0 {
			size = b.items[0].info.Size()
		}
		if b.items[0].info.Size() != size {
			return Result{}, errors.New("source size changed since discovery")
		}
		result, err := b.attempt(ctx, report, verify)
		if delay <= 0 || !errors.Is(err, ErrBusy) {
			return result, err
		}
		timer := time.NewTimer(delay)
		if report != nil {
			report(Progress{Status: database.Transferring, Target: b.video, Total: b.total, RetryAt: time.Now().Add(delay)})
		}
		select {
		case <-ctx.Done():
			timer.Stop()
			return Result{}, ctx.Err()
		case <-timer.C:
		}
	}
}
