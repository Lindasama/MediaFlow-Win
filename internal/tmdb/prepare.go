package tmdb

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"mediaflow/internal/parser"
)

// Prepared owns one isolated temporary directory. The caller releases it
// with Cleanup after transfer. Paths never depend on user-edited output fields.
type Prepared struct {
	SourceCategory string
	Parsed         parser.Filename
	Metadata       Metadata
	source         string
	directory      string
	files          []string
}

func (p *Prepared) Source() string    { return p.source }
func (p *Prepared) Directory() string { return p.directory }
func (p *Prepared) Files() []string   { return append([]string(nil), p.files...) }

func (p *Prepared) Cleanup() error {
	if p.directory == "" {
		return nil
	}
	dir, err := parser.ReadPath(p.directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var result error
	for _, name := range p.files {
		path, err := parser.AppFile(filepath.Join(p.directory, name))
		if err == nil {
			err = os.Remove(path)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			result = errors.Join(result, err)
		}
	}
	if result != nil {
		return result
	}
	if err = os.Remove(dir); err != nil {
		return err
	}
	p.directory = ""
	p.files = nil
	return nil
}

func (p *Prepared) write(name string, data []byte) error {
	path, err := parser.AppFile(filepath.Join(p.directory, name))
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	p.files = append(p.files, name)
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

func (c *Client) stagingRoot(candidate, sourceDir string, protected os.FileInfo) (string, error) {
	root, err := parser.LocalRoot(candidate)
	if err != nil {
		return "", err
	}
	if parser.Within(sourceDir, root) || (c.destination != "" && parser.Within(c.destination, root)) {
		return "", errors.New("临时目录不能位于下载目录或媒体库内")
	}
	for _, dir := range c.roots {
		if parser.Within(dir, root) {
			return "", errors.New("临时目录与配置的下载源重叠")
		}
	}
	return parser.ReadPathOutside(root, protected)
}

// Prefer the local directory that already holds the writable SQLite database.
// Never create a shared staging directory or change permissions on either root.
func (c *Client) createStage(source string, create func(string, string) (string, error)) (string, error) {
	sourceDir := filepath.Dir(source)
	parent, err := parser.ReadPath(sourceDir)
	if err != nil {
		return "", err
	}
	protected, err := os.Stat(parent)
	if err != nil {
		return "", err
	}
	var failures error
	for _, candidate := range []string{c.appDir, c.tempDir} {
		if candidate == "" {
			continue
		}
		root, err := c.stagingRoot(candidate, sourceDir, protected)
		if err == nil {
			var dir string
			dir, err = create(root, "MediaFlow-")
			if err == nil {
				return dir, nil
			}
		}
		failures = errors.Join(failures, fmt.Errorf("%s: %w", candidate, err))
	}
	if failures == nil {
		return "", errors.New("没有可用的本地临时目录")
	}
	return "", fmt.Errorf("无法创建刮削临时目录，请检查程序目录和系统临时目录的写入权限：%w", failures)
}

// Prepare never opens the source for writing. All responses are validated
// before the first sidecar is written, including both JPEG payloads.
func (c *Client) Prepare(ctx context.Context, source string, manual *Binding) (result *Prepared, err error) {
	clean, err := parser.Absolute(source)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := c.createStage(clean, os.MkdirTemp)
	if err != nil {
		return nil, err
	}
	p := &Prepared{source: clean, directory: dir}
	defer func() {
		if err != nil {
			err = errors.Join(err, p.Cleanup())
		}
	}()
	type file struct {
		name string
		data []byte
	}
	var images []file
	parsed, meta, err := c.resolveChecked(ctx, clean, manual, func(m Metadata) error {
		images = nil
		for _, art := range []struct{ name, link string }{{"poster.jpg", m.PosterURL}, {"fanart.jpg", m.FanartURL}} {
			if art.link == "" && m.Provider != "tmdb" {
				continue
			}
			data, err := c.artwork(ctx, art.link, art.name == "poster.jpg", m.Provider)
			if err != nil {
				return fmt.Errorf("%s: %w", art.name, err)
			}
			images = append(images, file{art.name, data})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	ReportPreview(ctx, "生成本地 NFO 与图片")
	main, err := c.encodeNFO(meta, nil)
	if err != nil {
		return nil, err
	}
	files := []file{{"movie.nfo", main}}
	if ep := meta.Episode; ep != nil {
		files[0].name = "tvshow.nfo"
		name, err := parser.StagedName(meta.Title, fmt.Sprintf(" - S%02dE%02d.nfo", ep.Season, ep.Number))
		if err != nil {
			return nil, err
		}
		data, err := c.encodeNFO(meta, ep)
		if err != nil {
			return nil, err
		}
		files = append(files, file{name, data})
	}
	files = append(files, images...)
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	p.Parsed, p.Metadata = parsed, meta
	for _, item := range files {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if err = p.write(item.name, item.data); err != nil {
			return nil, err
		}
	}
	return p, nil
}
