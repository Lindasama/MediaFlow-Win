package transfer

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/tmdb"
)

// Preview describes the initial publication. Season maintenance is a separate
// operation and can move the publication after all episodes are verified.
type Preview struct {
	Root       string   `json:"root,omitempty"`
	Evidence   []string `json:"evidence,omitempty"`
	Confidence int      `json:"confidence,omitempty"`
	PendingArt []string `json:"pending_art,omitempty"`
	Provider   string   `json:"provider,omitempty"`
	MetadataID int      `json:"metadata_id,omitempty"`
	Title      string   `json:"title,omitempty"`
	Season     int      `json:"season,omitempty"`
	Episode    int      `json:"episode,omitempty"`
	Target     string   `json:"target,omitempty"`
	Bytes      int64    `json:"bytes,omitempty"`
	Subtitles  int      `json:"subtitles"`
	Replaces   []string `json:"replaces,omitempty"`
	Reused     []string `json:"reused_art,omitempty"`
	Preserves  []string `json:"preserves,omitempty"`
	Action     string   `json:"action"`
	Message    string   `json:"message,omitempty"`
	Check      string   `json:"check,omitempty"`
	Edition    string   `json:"edition,omitempty"`
}

// Validate existing parents without creating any of the missing directories.
func inspectDirectory(dir string, protected os.FileInfo) (bool, error) {
	for current := dir; ; current = filepath.Dir(current) {
		native, err := parser.ReadPathOutside(current, protected)
		if errors.Is(err, os.ErrNotExist) && current != filepath.Dir(current) {
			continue
		}
		if err != nil {
			return false, err
		}
		info, err := os.Stat(native)
		if err != nil {
			return false, err
		}
		if !info.IsDir() {
			return false, fmt.Errorf("%w: %s 不是目录", ErrConflict, current)
		}
		return current == dir, nil
	}
}

func (e *Engine) Preview(ctx context.Context, db *database.Store, src database.Source, p *tmdb.Prepared) (Preview, error) {
	in, err := prepared(p)
	if err != nil {
		return Preview{}, err
	}
	if !strings.EqualFold(in.source, src.Path) {
		return Preview{}, errors.New("预演与源文件不符")
	}
	in.category = src.Category
	out, err := e.preview(ctx, db, in, src.Size)
	out.Evidence, out.Confidence, out.PendingArt = p.Evidence, p.Confidence, p.PendingArt
	return out, err
}

func (e *Engine) preview(ctx context.Context, db *database.Store, in input, size int64) (Preview, error) {
	m := in.meta
	out := Preview{Provider: m.Provider, MetadataID: m.ID, Title: m.Title}
	r := database.Record{Source: in.source, Category: in.category, MediaType: m.MediaType, Provider: m.Provider, MetadataID: m.ID, Title: m.Title, Size: size}
	if m.Episode != nil {
		r.Season, r.Episode = m.Episode.Season, m.Episode.Number
		out.Season, out.Episode = r.Season, r.Episode
	}
	if err := e.setRule(&in); err != nil {
		return out, err
	}
	if _, err := e.chooseLibrary(ctx, db, &in); err != nil {
		return out, err
	}
	b, err := e.plan(ctx, in)
	if err != nil {
		return out, err
	}
	if b.items[0].info.Size() != size {
		return out, errors.New("源文件大小已变化，请重新扫描")
	}
	r.Target = b.video
	out.Root = e.rootFor(b.video)
	out.Target, out.Bytes, out.Subtitles = b.video, b.total, len(b.items)-1-len(in.files)
	if pub, ok := e.animeEdition(r); ok {
		out.Edition = fmt.Sprintf("%s:%d:%d:%d:%t", r.Provider, r.MetadataID, r.Season, r.Episode, pub.group == "BDrip")
		if err := e.checkEdition(ctx, db, pub); err != nil {
			return out, err
		}
	}
	parent, err := os.Stat(filepath.Dir(b.items[0].source))
	if err != nil {
		return out, err
	}
	exists, err := inspectDirectory(filepath.Dir(b.video), parent)
	if err != nil {
		return out, err
	}
	if err := b.checkFiles(ctx, &claim{db: db, record: r}, exists, true); err != nil {
		return out, err
	}
	out.Bytes = b.total
	for _, f := range b.reused {
		out.Reused = append(out.Reused, f.Path)
	}
	for _, existing := range b.preserved {
		out.Preserves = append(out.Preserves, existing.Path)
	}
	out.Action = "new"
	if b.items[0].prior.Path != "" {
		out.Action = "replace"
	}
	// Metadata files are regenerated in a random staging directory. Only
	// compare stable input stamps, destination names and prior receipts.
	type stamp struct {
		Target         string
		Size, Modified int64
		Prior          database.PublishedFile
	}
	var files []stamp
	for n, item := range b.items {
		f := stamp{Target: item.target, Size: item.info.Size(), Prior: item.prior}
		if n == 0 || n >= len(b.items)-out.Subtitles {
			f.Modified = item.info.ModTime().UnixNano()
		}
		files = append(files, f)
		if item.prior.Path != "" {
			out.Replaces = append(out.Replaces, item.prior.Path)
		}
	}
	data, err := json.Marshal([]any{out, files, b.preserved, b.superseded, b.reused})
	if err != nil {
		return out, err
	}
	out.Check = fmt.Sprintf("%x", sha256.Sum256(data))
	return out, nil
}
