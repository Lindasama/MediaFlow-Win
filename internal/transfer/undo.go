package transfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/tmdb"
)

func (e *Engine) library(r database.Record) (string, error) {
	target, err := parser.Absolute(r.Target)
	if err != nil || !strings.EqualFold(target, r.Target) || !strings.EqualFold(filepath.Ext(target), filepath.Ext(r.Source)) {
		return "", errors.New("目标路径与源视频不匹配")
	}
	dir := filepath.Dir(r.Target)
	if r.MediaType == "tv" {
		dir = filepath.Dir(dir)
	}
	root := e.rootFor(dir)
	if !parser.Within(root, dir) || strings.EqualFold(root, dir) {
		return "", errors.New("目标不在当前媒体库下，请切换回原整理目标")
	}
	inCollection := func(names ...string) bool {
		for _, name := range names {
			if strings.EqualFold(filepath.Dir(dir), filepath.Join(root, filepath.FromSlash(name))) {
				return true
			}
		}
		return false
	}
	if r.MediaType == "movie" {
		if !inCollection("电影", "Movies", "AMovies") {
			return "", errors.New("电影目录不符")
		}
	} else if r.MediaType != "tv" || !inCollection("剧集", "Episodes", "Anime/BDrip", "Anime/Serial", "Anime/WEBrip") || !strings.EqualFold(filepath.Dir(r.Target), filepath.Join(dir, fmt.Sprintf("Season %02d", r.Season))) {
		return "", errors.New("剧集目录不符")
	}
	return dir, nil
}

func allowedFile(r database.Record, lib, path string) bool {
	if strings.EqualFold(path, r.Target) {
		return true
	}
	base := filepath.Base(path)
	if strings.EqualFold(filepath.Dir(path), lib) {
		switch base {
		case "poster.jpg", "fanart.jpg", "logo.png":
			return true
		case "movie.nfo":
			return r.MediaType == "movie"
		case "tvshow.nfo", tmdb.SeasonPosterName(r.Season):
			return r.MediaType == "tv"
		}
	}
	if !strings.EqualFold(filepath.Dir(path), filepath.Dir(r.Target)) {
		return false
	}
	if r.MediaType == "tv" {
		name, err := parser.StagedName(r.Title, fmt.Sprintf(" - S%02dE%02d.nfo", r.Season, r.Episode))
		if err == nil && base == name {
			return true
		}
	}
	stem := strings.TrimSuffix(filepath.Base(r.Target), filepath.Ext(r.Target))
	if r.MediaType == "tv" && base == stem+"-thumb.jpg" {
		return true
	}
	_, ok := subtitleSuffix(stem, base)
	return ok
}

// Undo quarantines only unchanged files with an exclusive publication receipt.
// If any move or database operation fails, restore the original names.
func (e *Engine) Undo(ctx context.Context, db *database.Store, id int64) (err error) {
	r, err := db.Record(ctx, id)
	if err != nil {
		return err
	}
	if r.Status != database.Completed || !r.Undo {
		return errors.New("无可验证的入库清单，已保留所有文件")
	}
	lib, err := e.library(r)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(e.rootFor(lib), lib)
	if err != nil {
		return err
	}
	unlock, err := acquire(ctx, "record:"+rel)
	if err != nil {
		return err
	}
	defer unlock()
	release, err := acquire(ctx, lib)
	if err != nil {
		return err
	}
	defer release()
	files, err := db.Files(ctx, id)
	if err != nil {
		return err
	}
	return e.removeBundle(ctx, db, r, lib, files, func() error { return db.Forget(ctx, id, r.Target) })
}

func (e *Engine) removeBundle(ctx context.Context, db *database.Store, r database.Record, lib string, files []database.PublishedFile, forget func() error) (err error) {
	if len(files) < 1 || !strings.EqualFold(files[0].Path, r.Target) || len(files[0].Owners) != 1 || files[0].Owners[0] != r.ID || files[0].Size != r.Size {
		return errors.New("视频已被替换，不能回滚")
	}
	src, err := parser.Absolute(r.Source)
	if err != nil {
		return err
	}
	if overlap(filepath.Dir(src), lib) {
		return errors.New("源目录与目标重叠")
	}
	parent, err := parser.ReadPath(filepath.Dir(src))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var protected os.FileInfo
	if err == nil {
		protected, err = os.Stat(parent)
		if err != nil {
			return err
		}
	}
	var owned []database.PublishedFile
	for _, f := range files {
		if len(f.Owners) > 1 {
			continue
		}
		path, err := parser.Absolute(f.Path)
		if err != nil || !parser.Within(lib, path) || !allowedFile(r, lib, path) {
			return errors.New("入库清单包含非目标文件")
		}
		native, err := parser.ReadPathOutside(path, protected)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		info, err := os.Lstat(native)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() != f.Size || info.ModTime().UnixNano() != f.Modified {
			return fmt.Errorf("文件已被修改，已停止回滚：%s", filepath.Base(path))
		}
		if _, err = parser.Native(path + ".undo"); err != nil {
			return err
		}
		if err = absent(native + ".undo"); err != nil {
			return err
		}
		f.Path = native
		owned = append(owned, f)
	}
	txn, err := beginFiles(ctx, db, r, database.RemoveFiles, lib)
	if err != nil {
		return err
	}
	defer func() {
		if !txn.log.Committed {
			err = errors.Join(err, txn.finish())
		}
	}()
	for _, f := range owned {
		if err = txn.move(ctx, f.Path, f.Path+".undo", f.Size, f.Modified); err != nil {
			return err
		}
	}
	txn.committing = true
	if err = forget(); err != nil {
		return err
	}
	txn.log.Committed = true
	err = txn.finish()
	if len(owned) > 0 {
		err = errors.Join(err, cleanEmpty(filepath.Dir(r.Target), lib, protected))
	}
	if err != nil {
		return fmt.Errorf("记录已重置，部分 .undo 文件或空目录清理失败：%w", err)
	}
	return nil
}

func cleanEmpty(start, lib string, protected os.FileInfo) (err error) {
	for dir := start; parser.Within(lib, dir); dir = filepath.Dir(dir) {
		native, e := parser.ReadPathOutside(dir, protected)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return errors.Join(err, e)
		}
		entries, e := os.ReadDir(native)
		if e != nil {
			return errors.Join(err, e)
		}
		if len(entries) != 0 {
			break
		}
		err = errors.Join(err, os.Remove(native))
	}
	return err
}

// RefreshVideo accepts only a current, published video. Never accept a
// client-provided filesystem path or a record for an archived edition.
func (e *Engine) RefreshVideo(ctx context.Context, db *database.Store, id int64) (string, error) {
	r, err := db.Record(ctx, id)
	if err != nil {
		return "", err
	}
	if r.Status != database.Completed || !r.Undo {
		return "", errors.New("仅支持有入库清单的有效视频")
	}
	if _, err = e.library(r); err != nil {
		return "", err
	}
	path, err := parser.ReadPath(r.Target)
	if err != nil {
		return "", fmt.Errorf("无法读取目标视频：%w", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() != r.Size {
		return "", errors.New("目标视频与入库记录不符，请先执行媒体库体检")
	}
	return r.Target, nil
}

func (e *Engine) Poster(ctx context.Context, db *database.Store, id int64) (*os.File, error) {
	r, err := db.Record(ctx, id)
	if err != nil {
		return nil, err
	}
	lib, err := e.library(r)
	if err != nil {
		return nil, err
	}
	if r.Status != database.Completed {
		return nil, os.ErrNotExist
	}
	path, err := parser.ReadPath(filepath.Join(lib, "poster.jpg"))
	if err != nil {
		return nil, err
	}
	return os.Open(path)
}
