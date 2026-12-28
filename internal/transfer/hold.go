package transfer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

// Short non-video filenames keep held copies out of player scans and avoid
// extending an already long component. Never accept a storage path from HTTP.
func holdPath(lib string, id int64, i int) string {
	return filepath.Join(lib, ".mediaflow-versions", strconv.FormatInt(id, 10), strconv.Itoa(i)+".hold")
}

func originalHoldPath(op database.FileJournal, lib string, s database.FileStep) string {
	for i, original := range op.HoldPaths {
		held := holdPath(lib, op.Record.ID, i)
		shared := strings.EqualFold(filepath.Dir(original), lib)
		switch op.Kind {
		case database.StashFiles:
			if s.From == original && s.To == held || shared && (s.From == "" && s.To == held+".part" || s.From == held+".part" && s.To == held) {
				return original
			}
		case database.RestoreFiles:
			if s.From == held && (s.To == original || shared && s.To == held+".undo") {
				return original
			}
		case database.PurgeFiles:
			if s.From == held && s.To == held+".undo" {
				return original
			}
		}
	}
	return ""
}

func holdTxn(ctx context.Context, db *database.Store, p *publication, kind string, files []database.PublishedFile) (*fileTxn, error) {
	t, err := beginFiles(ctx, db, p.r, kind, p.lib)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		t.log.HoldPaths = append(t.log.HoldPaths, f.Path)
	}
	return t, nil
}

func (e *Engine) stash(ctx context.Context, db *database.Store, old, main *publication, protected os.FileInfo, policy string) (err error) {
	t, err := holdTxn(ctx, db, old, database.StashFiles, old.files)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, t.finish()) }()
	h := database.HeldEdition{Record: old.r, Original: old.files, SavedAt: time.Now().UTC(), Replacement: main.r.ID}
	if err = ensureDirectory(filepath.Dir(holdPath(old.lib, old.r.ID, 0)), protected); err != nil {
		return err
	}
	for i, f := range old.files {
		dest := holdPath(old.lib, old.r.ID, i)
		snapshot, moveErr := t.relocate(ctx, db, seasonOf(old.r), f, dest, false, len(f.Owners) > 1, protected)
		if moveErr != nil {
			return moveErr
		}
		if _, err = checkStamp(snapshot, protected); err != nil {
			return err
		}
		h.Stored = append(h.Stored, snapshot)
	}
	for _, f := range main.files {
		if _, err = checkStamp(f, nil); err != nil {
			return err
		}
	}
	t.committing = true
	err = db.StashEdition(ctx, h, policy)
	t.log.Committed = err == nil
	return err
}

func (e *Engine) releaseHold(ctx context.Context, db *database.Store, p publication, h database.HeldEdition, restore bool, main *publication) (err error) {
	protected, err := e.sourceGuard(&p)
	if err != nil {
		return err
	}
	planned := map[string]bool{}
	if len(h.Stored) == 0 || len(h.Stored) != len(h.Original) || h.Original[0].Path != p.r.Target || h.Stored[0].Size != p.r.Size {
		return errors.New("暂存视频与记录不符")
	}
	for i, f := range h.Stored {
		original := h.Original[i]
		clean, parseErr := parser.Absolute(original.Path)
		name := strings.ToLower(original.Path)
		if parseErr != nil || clean != original.Path || !parser.Within(p.lib, clean) || !allowedFile(p.r, p.lib, clean) || planned[name] || f.Path != holdPath(p.lib, p.r.ID, i) || f.Size != original.Size || f.Size <= 0 {
			return errors.New("暂存文件与原清单不符")
		}
		planned[name] = true
		if _, err = checkStamp(f, protected); err != nil {
			return err
		}
	}
	kind := database.PurgeFiles
	var files []database.PublishedFile
	if restore {
		kind = database.RestoreFiles
		files = make([]database.PublishedFile, len(h.Stored))
		if err = ensureDirectory(filepath.Dir(p.r.Target), protected); err != nil {
			return err
		}
		if err = checkTargetSubtitles(ctx, p.r.Target, planned); err != nil {
			return err
		}
	}
	t, err := holdTxn(ctx, db, &p, kind, h.Original)
	if err != nil {
		return err
	}
	defer func() {
		finishErr := t.finish()
		err = errors.Join(err, finishErr)
		if t.log.Committed && finishErr == nil {
			err = errors.Join(err, cleanEmpty(filepath.Dir(h.Stored[0].Path), p.lib, protected))
		}
	}()
	// Restore sidecars first. A live, verified copy of shared art takes precedence.
	for i := len(h.Stored) - 1; i >= 0; i-- {
		f := h.Stored[i]
		if restore {
			dest := h.Original[i].Path
			files[i], err = t.relocate(ctx, db, seasonOf(p.r), f, dest, strings.EqualFold(filepath.Dir(dest), p.lib), false, protected)
			if err != nil {
				return err
			}
			if _, err = checkStamp(files[i], protected); err != nil {
				return err
			}
		} else {
			from, stampErr := checkStamp(f, protected)
			if stampErr != nil {
				return stampErr
			}
			to, pathErr := parser.Native(f.Path + ".undo")
			if pathErr != nil {
				return pathErr
			}
			if err = t.move(ctx, from, to, f.Size, f.Modified); err != nil {
				return err
			}
		}
	}
	if main != nil {
		if _, err = e.verifyPublication(ctx, db, main); err != nil {
			return err
		}
	}
	t.committing = true
	err = db.ReleaseEdition(ctx, h, files, e.policyKey(p.r))
	t.log.Committed = err == nil
	return err
}
