package transfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mediaflow/internal/parser"
)

type subtitle struct{ source, suffix string }

// A subtitle left outside the publication receipt can be picked up by a
// player even when the new release does not contain that language.
func checkTargetSubtitles(ctx context.Context, video string, planned map[string]bool) error {
	dir := filepath.Dir(video)
	native, err := parser.ReadPath(dir)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(native)
	if err != nil {
		return err
	}
	stem := strings.TrimSuffix(filepath.Base(video), filepath.Ext(video))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, ok := subtitleSuffix(stem, entry.Name()); !ok {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if !planned[strings.ToLower(path)] {
			return fmt.Errorf("%w: 存在未随新版提供的同名字幕 %s，请核对并单独备份后重试", ErrConflict, path)
		}
	}
	return nil
}

var languageTag = regexp.MustCompile(`(?i)^(?:[a-z]{2,3}(?:-[a-z]{2,8})?|forced|default|sdh|signs|简体|繁体|中文|双语|简中|繁中|简英|繁英)$`)

// Only exact stems or delimited language/variant tags match. In particular
// episode 01 must never pick up episode 010, even in a shared Subs folder.
func subtitleSuffix(stem, name string) (string, bool) {
	ext := filepath.Ext(name)
	switch strings.ToLower(ext) {
	case ".ass", ".srt", ".sup":
	default:
		return "", false
	}
	base := strings.TrimSuffix(name, ext)
	if strings.EqualFold(base, stem) {
		return strings.ToLower(ext), true
	}
	if len(base) <= len(stem)+1 || !strings.EqualFold(base[:len(stem)], stem) {
		return "", false
	}
	if !strings.ContainsRune(". _-", rune(base[len(stem)])) {
		return "", false
	}
	tags := strings.Trim(base[len(stem)+1:], " []()")
	tags = strings.ReplaceAll(tags, "_", "-")
	for _, tag := range strings.Split(tags, ".") {
		if !languageTag.MatchString(tag) {
			return "", false
		}
	}
	return "." + tags + strings.ToLower(ext), true
}

func subtitles(ctx context.Context, source string) ([]subtitle, error) {
	dir := filepath.Dir(source)
	stem := strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
	var out []subtitle
	seen := make(map[string]bool)
	for _, sub := range []string{"", "Subs", "Subtitles"} {
		folder := filepath.Join(dir, sub)
		native, err := parser.ReadPath(folder)
		if sub != "" && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		entries, err := os.ReadDir(native)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if err = ctx.Err(); err != nil {
				return nil, err
			}
			if !entry.Type().IsRegular() {
				continue
			}
			suffix, ok := subtitleSuffix(stem, entry.Name())
			if !ok {
				continue
			}
			key := strings.ToLower(suffix)
			if seen[key] {
				return nil, fmt.Errorf("multiple subtitles map to %s", suffix)
			}
			seen[key] = true
			out = append(out, subtitle{filepath.Join(folder, entry.Name()), suffix})
		}
	}
	return out, nil
}
