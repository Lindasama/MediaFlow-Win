package transfer

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/tmdb"
)

const RetryDelay = 10 * time.Minute

func prepared(p *tmdb.Prepared) (input, error) {
	if p == nil || p.Source() == "" || p.Directory() == "" {
		return input{}, errors.New("missing or released scrape result")
	}
	return input{pendingArt: p.PendingArt, source: p.Source(), category: p.SourceCategory, stage: p.Directory(), resolution: p.Parsed.Resolution, meta: p.Metadata, files: p.Files()}, nil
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
	return e.publishRecord(ctx, db, id, in, report, delay)
}

func (e *Engine) chooseLibrary(ctx context.Context, db *database.Store, in *input) (string, error) {
	m := in.meta
	library, _, _, err := e.names(*in, "")
	if err != nil {
		return "", err
	}
	// An airing series may be marked finished before its final download.
	// Without auto-archive keep this season together in Serial.
	if m.Episode != nil && m.Episode.Season > 0 && filepath.Dir(library) == filepath.Join("Anime", "WEBrip") {
		rows, err := db.PublishedEpisodes(ctx, database.SeasonKey{Provider: m.Provider, ID: m.ID, Season: m.Episode.Season})
		if err != nil {
			return "", err
		}
		for _, r := range rows {
			if p, ok := e.publication(r); ok && p.group == "Serial" {
				in.keepSerial = true
				library, _, _, err = e.names(*in, "")
				if err != nil {
					return "", err
				}
				break
			}
		}
	}
	return library, nil
}

func (e *Engine) publishRecord(ctx context.Context, db *database.Store, id int64, in input, report func(Progress), delay time.Duration) (Result, error) {
	m := in.meta
	if err := e.setRule(&in); err != nil {
		return Result{}, err
	}
	library, err := e.chooseLibrary(ctx, db, &in)
	if err != nil {
		return Result{}, err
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
	c := &claim{db: db, record: database.Record{
		ID: id, Source: in.source, Size: size, MediaType: m.MediaType, Title: m.Title,
		Provider: m.Provider, MetadataID: m.ID, Season: identity.Season, Episode: identity.Episode, Status: database.Transferring,
	}}
	result, err := e.run(ctx, in, size, report, c, delay)
	if err != nil {
		finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		status := database.Failed
		if errors.Is(err, ErrConflict) {
			status = database.ManualReview
		}
		if dbErr := db.Transition(finish, id, c.record.Status, status, err.Error()); dbErr != nil {
			return result, fmt.Errorf("记录传输结果失败 (%v): %w", err, dbErr)
		}
	}
	return result, err
}

type claim struct {
	db     *database.Store
	record database.Record
}

// One season may span Serial and WEBrip. A directory lock alone cannot
// serialize two releases whose titles, extensions or destinations differ.
func (e *Engine) attempt(ctx context.Context, b *bundle, report func(Progress), c *claim) (Result, error) {
	if c == nil || c.record.MediaType != "tv" || c.record.Season <= 0 || c.record.Episode <= 0 {
		return b.attempt(ctx, report, c)
	}
	r := c.record
	r.Target = b.video
	current, ok := e.animeEdition(r)
	if !ok {
		return b.attempt(ctx, report, c)
	}
	key := database.SeasonKey{Provider: r.Provider, ID: r.MetadataID, Season: r.Season}
	release, err := acquire(ctx, fmt.Sprintf("edition:%s:%d:%d:%d", key.Provider, key.ID, key.Season, r.Episode))
	if err != nil {
		return Result{}, err
	}
	defer release()
	if err := e.checkEdition(ctx, c.db, current); err != nil {
		return Result{}, err
	}
	return b.attempt(ctx, report, c)
}

func (e *Engine) checkEdition(ctx context.Context, db *database.Store, current publication) error {
	r := current.r
	key := database.SeasonKey{Provider: r.Provider, ID: r.MetadataID, Season: r.Season}
	rows, err := db.PublishedEpisodes(ctx, key)
	if err != nil {
		return err
	}
	for _, old := range rows {
		if old.ID == r.ID || old.Episode != r.Episode || strings.EqualFold(old.Target, r.Target) {
			continue
		}
		prior, ok := e.publication(old)
		if ok && (prior.group == "BDrip") == (current.group == "BDrip") {
			return fmt.Errorf("%w: S%02dE%02d 已有 %s，拟写入 %s。保留旧版可删除待确认任务，替换请先回滚旧记录再重试", ErrConflict, r.Season, r.Episode, old.Target, r.Target)
		}
	}
	return nil
}

// Each locked task waits on its own timer. No transfer buffer, NAS handle,
// directory lock or SQLite transaction is held while the task is delayed.
func (e *Engine) run(ctx context.Context, in input, size int64, report func(Progress), c *claim, delay time.Duration) (Result, error) {
	if err := e.setRule(&in); err != nil {
		return Result{}, err
	}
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
		result, err := e.attempt(ctx, b, report, c)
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
