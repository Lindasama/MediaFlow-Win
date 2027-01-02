package transfer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strings"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

func artFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".png":
		return true
	}
	return false
}

func supplementalFile(path string) bool {
	name := filepath.Base(path)
	return name == "logo.png" || strings.HasSuffix(name, "-thumb.jpg") || strings.HasPrefix(name, "season") && strings.HasSuffix(name, "-poster.jpg")
}

type Dimensions struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

func (d Dimensions) improves(old Dimensions) bool {
	return d.Width >= old.Width && d.Height >= old.Height && d != old
}

func readDimensions(path string) (dim Dimensions, err error) {
	native, err := parser.ReadPath(path)
	if err != nil {
		return dim, err
	}
	f, err := os.Open(native)
	if err != nil {
		return dim, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	cfg, _, err := image.DecodeConfig(io.LimitReader(f, 16<<20))
	if err != nil {
		return dim, err
	}
	return Dimensions{cfg.Width, cfg.Height}, nil
}

// An unchanged managed image is shared by new episodes without rewriting it.
// Keep the existing frame if either axis would shrink.
func keepExistingArt(current, staged string) (bool, error) {
	old, err := readDimensions(current)
	if errors.Is(err, image.ErrFormat) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	next, err := readDimensions(staged)
	if err != nil {
		return false, err
	}
	return !next.improves(old), nil
}

type ArtworkFinding struct {
	RecordID int64      `json:"record_id"`
	Path     string     `json:"path"`
	Current  Dimensions `json:"current"`
	Target   int        `json:"target_width"`
}

func (e *Engine) targetWidth(path string) int {
	if e.skipExtraArt && supplementalFile(path) {
		return 0
	}
	poster, fanart := config.ArtworkWidths(e.artQuality)
	// Original has no fixed dimensions. These are review thresholds, not
	// claimed provider sizes. A manual preview checks the real pixels.
	if poster == 0 {
		poster, fanart = 1000, 1920
	}
	name := filepath.Base(path)
	switch {
	case name == "poster.jpg" || strings.HasPrefix(name, "season") && strings.HasSuffix(name, "-poster.jpg"):
		return poster
	case name == "fanart.jpg":
		return fanart
	case strings.HasSuffix(name, "-thumb.jpg"):
		if e.artQuality == "compact" {
			return 300
		}
		return 1280
	}
	return 0
}

type ImageUpgrade struct {
	Path    string     `json:"path"`
	Before  Dimensions `json:"before"`
	After   Dimensions `json:"after"`
	Size    int        `json:"size"`
	Digest  string     `json:"digest"`
	content []byte
}

type FetchImages func(context.Context, database.Record, []string) (map[string][]byte, error)

// Preview one receipt at a time. Never accept filesystem paths or URLs
// supplied by the browser. The confirmation binds the exact downloaded bytes.
func (e *Engine) PlanArtwork(ctx context.Context, db *database.Store, req LibraryRequest, fetch FetchImages) (LibraryPlan, error) {
	var plan LibraryPlan
	if req.Action != UpgradeArt || fetch == nil {
		return plan, errors.New("无法预览图片升级")
	}
	rows, err := e.actionRecords(ctx, db, req)
	if err != nil {
		return plan, err
	}
	p := rows[0]
	if _, err = e.verifyPublication(ctx, db, &p); err != nil {
		return plan, err
	}
	line := LibraryItem{Record: p.r}
	line.root, err = e.scoped(p.lib).RootInfo()
	if err != nil {
		return plan, err
	}
	var names []string
	current := map[string]Dimensions{}
	for _, f := range p.files {
		limit := e.targetWidth(f.Path)
		if limit == 0 {
			continue
		}
		dim, err := readDimensions(f.Path)
		if err != nil {
			return plan, err
		}
		if dim.Width < limit {
			names = append(names, filepath.Base(f.Path))
			current[f.Path] = dim
		}
	}
	if len(names) == 0 {
		return plan, errors.New("该记录已没有低于当前画质参考宽度的图片，请重新体检")
	}
	candidates, err := fetch(ctx, p.r, names)
	if err != nil {
		return plan, err
	}
	for _, f := range p.files {
		old, ok := current[f.Path]
		if !ok {
			continue
		}
		raw := candidates[filepath.Base(f.Path)]
		if len(raw) == 0 {
			continue
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil || format != "jpeg" || len(raw) > 16<<20 || cfg.Width > 8192 || cfg.Height > 8192 || cfg.Width*cfg.Height > 16000000 {
			return plan, errors.New("候选图片无效或过大")
		}
		dim := Dimensions{cfg.Width, cfg.Height}
		if !dim.improves(old) {
			continue
		}
		line.Paths = append(line.Paths, f.Path)
		line.Images = append(line.Images, ImageUpgrade{Path: f.Path, Before: old, After: dim, Size: len(raw), Digest: fmt.Sprintf("%x", sha256.Sum256(raw)), content: raw})
	}
	if len(line.Paths) == 0 {
		return plan, errors.New("当前来源没有更高分辨率的图片，已保留原图")
	}
	plan.Items = []LibraryItem{line}
	plan.FileCount = len(line.Paths)
	plan.changes = []database.PublicationChange{{Record: p.r, Before: p.files}}
	raw, err := json.Marshal([]any{UpgradeArt, e.artQuality, plan.Items, p.files})
	if err != nil {
		return plan, err
	}
	plan.Version = fmt.Sprintf("%x", sha256.Sum256(raw))
	if req.Version != "" && req.Version != plan.Version {
		return LibraryPlan{}, errors.New("图片或入库清单已变化，请重新预览")
	}
	return plan, nil
}

func stageImage(ctx context.Context, t *fileTxn, native string, data []byte) (err error) {
	if err = ctx.Err(); err != nil {
		return err
	}
	f, err := os.OpenFile(native, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = t.stage(ctx, f); err != nil {
		return errors.Join(err, f.Close(), removeOwned(native))
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	n, err := f.Write(data)
	if err != nil {
		return err
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	return f.Sync()
}

func (e *Engine) ApplyArtwork(ctx context.Context, db *database.Store, req LibraryRequest, plan LibraryPlan) (err error) {
	if req.Action != UpgradeArt || !req.Confirm || req.Version == "" || plan.Version != req.Version || len(plan.changes) != 1 || len(plan.Items) != 1 {
		return errors.New("请先预览并确认图片升级")
	}
	rows, err := e.actionRecords(ctx, db, req)
	if err != nil {
		return err
	}
	p := rows[0]
	unlock, err := e.lockLibraries(ctx, rows)
	if err != nil {
		return err
	}
	defer unlock()
	line, ch := plan.Items[0], plan.changes[0]
	if p.r != ch.Record || len(line.Images) == 0 {
		return database.ErrOwnership
	}
	guard, err := e.verifyPublication(ctx, db, &p)
	if err != nil {
		return err
	}
	root, err := e.scoped(p.lib).RootInfo()
	if err != nil {
		return err
	}
	if !os.SameFile(line.root, root) {
		return errors.New("媒体库位置已变化")
	}
	prior := map[string]database.PublishedFile{}
	for _, f := range ch.Before {
		prior[f.Path] = f
	}
	required := e.reserve
	for _, img := range line.Images {
		if prior[img.Path].Path == "" || e.targetWidth(img.Path) == 0 || !img.After.improves(img.Before) || !allowedFile(p.r, p.lib, img.Path) {
			return database.ErrOwnership
		}
		if _, err = checkStamp(prior[img.Path], guard); err != nil {
			return err
		}
		for _, suffix := range []string{".part", ".bak", ".undo"} {
			native, err := parser.Native(img.Path + suffix)
			if err != nil {
				return err
			}
			if err = absent(native); err != nil {
				return err
			}
		}
		required += uint64(len(img.content))
	}
	free, err := e.scoped(p.lib).AvailableSpace()
	if err != nil {
		return err
	}
	if free < required {
		return ErrSpace
	}
	t, err := beginFiles(ctx, db, p.r, database.RepairFiles, p.lib)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, t.finish()) }()
	for _, img := range line.Images {
		old := prior[img.Path]
		target, err := checkStamp(old, guard)
		if err != nil {
			return err
		}
		if err = stageImage(ctx, t, target+".part", img.content); err != nil {
			return err
		}
		raw, err := parser.StateRead(img.Path+".part", 16<<20)
		if err != nil {
			return err
		}
		if !bytes.Equal(raw, img.content) {
			return errors.New("图片写入校验失败")
		}
		if _, err = jpeg.Decode(bytes.NewReader(raw)); err != nil {
			return fmt.Errorf("图片内容校验失败: %w", err)
		}
		st, err := os.Lstat(target + ".part")
		if err != nil {
			return err
		}
		next := database.PublishedFile{Path: img.Path, Size: st.Size(), Modified: st.ModTime().UnixNano()}
		if err = t.move(ctx, target, target+".bak", old.Size, old.Modified); err != nil {
			return err
		}
		if err = t.move(ctx, target+".part", target, next.Size, next.Modified); err != nil {
			return err
		}
		ch.After = append(ch.After, next)
	}
	t.committing = true
	if err = db.CommitRepair(ctx, ch); err != nil {
		return err
	}
	t.log.Committed = true
	return nil
}
