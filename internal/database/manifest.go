package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Keep exact publication receipts in partitioned SQLite tables.
// Shared show artwork and NFOs retain all live owners and the newest file stamp.
type PublishedFile struct {
	Path           string
	Size, Modified int64
	Owners         []int64
}

func manifestKey(id int64) string { return "files:" + strconv.FormatInt(id, 10) }
func fileKey(path string) string  { return "published:" + strings.ToLower(path) }

func setJSON(ctx context.Context, tx *sql.Tx, key string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	err = upsert(ctx, tx, key, string(data))
	return err
}
func getJSON(ctx context.Context, tx *sql.Tx, key string, dest any) error {
	var data string
	if err := tx.QueryRowContext(ctx, "SELECT value FROM "+tableFor(key)+" WHERE key=?", key).Scan(&data); err != nil {
		return err
	}
	return json.Unmarshal([]byte(data), dest)
}
func remember(ctx context.Context, tx *sql.Tx, id int64, files []PublishedFile) error {
	if len(files) == 0 {
		return nil
	}
	var paths []string
	for i, f := range files {
		if f.Path == "" || f.Size <= 0 {
			return errors.New("invalid publication receipt")
		}
		key := fileKey(f.Path)
		var prev PublishedFile
		err := getJSON(ctx, tx, key, &prev)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		// Replacement of the same video invalidates the old undo action.
		if i == 0 {
			for _, owner := range prev.Owners {
				if err = detach(ctx, tx, owner); err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, "UPDATE media_records SET target_path=NULL,error_msg='已由同名新版替换' WHERE id=?", owner); err != nil {
					return err
				}
			}
			prev.Owners = nil
		}
		f.Owners = append(prev.Owners, id)
		if err = setJSON(ctx, tx, key, f); err != nil {
			return err
		}
		paths = append(paths, f.Path)
	}
	return setJSON(ctx, tx, manifestKey(id), paths)
}
func receipts(ctx context.Context, tx *sql.Tx, id int64) ([]PublishedFile, error) {
	var paths []string
	if err := getJSON(ctx, tx, manifestKey(id), &paths); err != nil {
		return nil, err
	}
	var files []PublishedFile
	for _, p := range paths {
		var f PublishedFile
		if err := getJSON(ctx, tx, fileKey(p), &f); err != nil {
			return nil, err
		}
		if !strings.EqualFold(p, f.Path) || !slices.Contains(f.Owners, id) {
			return nil, errors.New("文件归属已发生变化")
		}
		files = append(files, f)
	}
	return files, nil
}

// Release stale claims on a shared file that another application rewrote.
// This runs inside the new video's commit. Undo must never own that file.
func releaseExternal(ctx context.Context, tx *sql.Tx, id int64, target string, prior PublishedFile) error {
	r, err := readRecord(tx.QueryRowContext(ctx, recordSQL+"WHERE id=?", id))
	if err != nil {
		return err
	}
	lib, nfo := filepath.Dir(target), "movie.nfo"
	if r.MediaType == "tv" {
		lib, nfo = filepath.Dir(lib), "tvshow.nfo"
	}
	name := filepath.Base(prior.Path)
	season := fmt.Sprintf("season%02d-poster.jpg", r.Season)
	if r.Season == 0 {
		season = "season-specials-poster.jpg"
	}
	if !strings.EqualFold(filepath.Dir(prior.Path), lib) || (name != nfo && name != "poster.jpg" && name != "fanart.jpg" && name != "logo.png" && !(r.MediaType == "tv" && name == season)) {
		return ErrOwnership
	}
	key := fileKey(prior.Path)
	var current PublishedFile
	if err = getJSON(ctx, tx, key, &current); err != nil {
		return err
	}
	if current.Path != prior.Path || current.Size != prior.Size || current.Modified != prior.Modified ||
		len(current.Owners) == 0 || !slices.Equal(current.Owners, prior.Owners) {
		return ErrOwnership
	}
	for _, owner := range current.Owners {
		var paths []string
		if err = getJSON(ctx, tx, manifestKey(owner), &paths); err != nil {
			return err
		}
		pos := slices.IndexFunc(paths, func(path string) bool { return strings.EqualFold(path, prior.Path) })
		if pos <= 0 {
			return ErrOwnership
		}
		if err = setJSON(ctx, tx, manifestKey(owner), slices.Delete(paths, pos, pos+1)); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM file_owners WHERE key=?", key)
	return err
}

func detach(ctx context.Context, tx *sql.Tx, id int64) error {
	files, err := receipts(ctx, tx, id)
	if err != nil {
		return err
	}
	for _, f := range files {
		f.Owners = slices.DeleteFunc(f.Owners, func(o int64) bool { return o == id })
		if len(f.Owners) > 0 {
			err = setJSON(ctx, tx, fileKey(f.Path), f)
		} else {
			_, err = tx.ExecContext(ctx, "DELETE FROM file_owners WHERE key=?", fileKey(f.Path))
		}
		if err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM published_files WHERE key=?", manifestKey(id))
	return err
}

func (s *Store) Files(ctx context.Context, id int64) (files []PublishedFile, err error) {
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		var e error
		files, e = receipts(ctx, tx, id)
		return e
	})
	return files, err
}

func (s *Store) Forget(ctx context.Context, id int64, target string) error {
	return s.fileTransaction(ctx, id, RemoveFiles, func(tx *sql.Tx) error {
		return forgetRecord(ctx, tx, id, target, true)
	})
}

func forgetRecord(ctx context.Context, tx *sql.Tx, id int64, target string, exclude bool) error {
	if err := detach(ctx, tx, id); err != nil {
		return err
	}
	// Suppress the exact fingerprint on fallback scans. An explicit webhook
	// may discover it again, as may any new version with a different size.
	if exclude {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO scan_exclusions(key,value) SELECT 'undone:'||fingerprint,'1' FROM media_records WHERE id=?`, id); err != nil {
			return err
		}
	} else if _, err := tx.ExecContext(ctx, `DELETE FROM scan_exclusions WHERE key COLLATE media_path IN (SELECT 'undone:'||fingerprint FROM media_records WHERE id=?1 UNION ALL SELECT 'dismissed:'||fingerprint FROM media_records WHERE id=?1)`, id); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM media_records WHERE id=? AND status=? AND target_path=?", id, Completed, target)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	return nil
}
