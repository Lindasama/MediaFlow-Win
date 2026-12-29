package qbittorrent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

const minVideoSize = 50 << 20

func video(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mkv", ".mp4", ".ts", ".avi", ".mov", ".iso":
		return true
	}
	return false
}

var (
	extraDir  = regexp.MustCompile(`(?i)^(?:extras?|bonus|bonus features|featurettes?|trailers?|samples?|映像特典|花絮|预告片|特典映像)$`)
	extraName = regexp.MustCompile(`(?i)(?:^|[ ._\[\]()-])(?:ncop|nced|pv|cm|trailer|sample|creditless|teaser)(?:[ ._-]*\d{1,3})?(?:v\d+)?(?:$|[ ._\[\]()-])|(?:^|[\[(_ -])(?:op|ed|menu)\d+(?:$|[ ._\[\]()-])|^(?:op|ed|menu)(?:$|[ ._-]*\d{1,3}$)|预告片|預告片|先行片|映像特典`)
)

func ExtraReason(path string) string {
	for _, dir := range strings.Split(filepath.ToSlash(filepath.Dir(path)), "/") {
		if extraDir.MatchString(strings.Trim(dir, " []【】")) {
			return "附加内容目录 · " + dir
		}
	}
	base := filepath.Base(path)
	if extraName.MatchString(strings.TrimSuffix(base, filepath.Ext(base))) {
		return "菜单、宣传片、片头片尾或样片"
	}
	return ""
}

func Scan(ctx context.Context, path string) ([]database.Source, error) {
	var files []database.Source
	err := Inspect(ctx, path, func(src database.Source, reason string) error {
		if reason == "" {
			files = append(files, src)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// Inspect shares the exact inclusion rules with automatic discovery.
// Sidecars are left for the transfer engine and never become queue entries.
func Inspect(ctx context.Context, path string, visit func(database.Source, string) error) error {
	native, err := parser.ReadPath(path)
	if err != nil {
		return err
	}
	return filepath.WalkDir(native, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if !d.Type().IsRegular() || !video(name) {
			return nil
		}
		clean, err := parser.Absolute(name)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		reason := ExtraReason(clean)
		if reason == "" && info.Size() <= minVideoSize {
			reason = "视频不超过 50 MiB"
		}
		return visit(database.Source{Path: clean, Size: info.Size()}, reason)
	})
}

// qBittorrent uses paths relative to the save directory. With a torrent
// subfolder the name may already contain the first component of %F.
func locate(content, root, name string, single bool) (string, error) {
	if name == "" || strings.Contains(name, "\\") || strings.HasPrefix(name, "/") || strings.Contains(name, ":") {
		return "", errors.New("invalid torrent filename")
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || parser.SanitizeName(part) != part {
			return "", errors.New("invalid torrent component")
		}
	}
	rel := filepath.FromSlash(name)
	if single {
		if !strings.EqualFold(filepath.Base(content), filepath.Base(rel)) {
			return "", errors.New("torrent filename mismatch")
		}
		return content, nil
	}
	for _, base := range []string{filepath.Dir(content), root, content} {
		if base == "" {
			continue
		}
		candidate := filepath.Join(base, rel)
		if parser.Within(content, candidate) && candidate != content {
			return candidate, nil
		}
	}
	return "", errors.New("file outside content directory")
}

func completedFiles(ctx context.Context, content, root string, entries []torrentFile) ([]database.Source, error) {
	return verifiedFiles(ctx, content, root, entries, false)
}

// Missing or incomplete individual videos do not invalidate their siblings.
// Unsafe paths, unexpected file types and cancellation reject the whole torrent.
func verifiedFiles(ctx context.Context, content, root string, entries []torrentFile, strict bool) ([]database.Source, error) {
	native, err := parser.ReadPath(content)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(native)
	if err != nil {
		return nil, err
	}
	var files []database.Source
	var warnings error
	skipped := 0
	warn := func(name, reason string) {
		skipped++
		if skipped <= 5 {
			warnings = errors.Join(warnings, fmt.Errorf("%s · %s", name, reason))
		}
	}
	for _, entry := range entries {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if entry.Progress != 1 || (entry.Priority != nil && *entry.Priority <= 0) || !video(entry.Name) {
			continue
		}
		path, err := locate(content, root, entry.Name, !info.IsDir())
		if err != nil {
			return nil, err
		}
		// In a WebUI poll, keep verified extras separate for explicit manual
		// selection. A notification can only return ordinary candidates.
		if !strict && ExtraReason(path) != "" {
			continue
		}
		native, err := parser.ReadPath(path)
		if errors.Is(err, os.ErrNotExist) {
			warn(entry.Name, "文件不存在")
			continue
		}
		if err != nil {
			return nil, err
		}
		stat, err := os.Stat(native)
		if errors.Is(err, os.ErrNotExist) {
			warn(entry.Name, "文件不存在")
			continue
		}
		if err != nil {
			return nil, err
		}
		if !stat.Mode().IsRegular() {
			return nil, fmt.Errorf("%s 不是普通视频文件", entry.Name)
		}
		if strict && (entry.Priority == nil || entry.Size == nil || *entry.Size <= 0) {
			warn(entry.Name, "WebUI 缺少有效文件大小或优先级")
			continue
		}
		if stat.Size() <= 0 || (entry.Size != nil && stat.Size() != *entry.Size) {
			warn(entry.Name, "文件为空或大小与下载记录不符")
			continue
		}
		files = append(files, database.Source{Path: path, Size: stat.Size()})
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if skipped > 5 {
		warnings = errors.Join(warnings, fmt.Errorf("另有 %d 个异常文件", skipped-5))
	}
	return files, warnings
}
