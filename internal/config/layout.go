package config

import (
	"path/filepath"
	"regexp"
	"strings"

	"mediaflow/internal/parser"
)

// A shared Media root may also contain Download. Keep sources disjoint
// from every output tree, including old libraries used by undo.
func SourceConflict(root, source string) bool {
	if parser.Within(source, root) {
		return true
	}
	for _, dir := range []string{"Anime", "AMovies", "Movies", "Episodes", "电影", "剧集"} {
		if parser.Within(filepath.Join(root, dir), source) {
			return true
		}
	}
	return false
}

var (
	discTag = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:bd(?:rip|remux)?|blu[- ]?ray|brrip)(?:$|[^a-z0-9])`)
	webTag  = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])web[- ._]?(?:rip|dl)(?:$|[^a-z0-9])`)
)

// Folder returns only fixed directory names, never a raw category from the WebUI.
func Folder(layout, source, category, kind string, animated bool) string {
	if layout == "" || layout == "legacy" {
		if kind == "movie" {
			return "电影"
		}
		return "剧集"
	}
	var group string
	parts := strings.Split(filepath.ToSlash(filepath.Dir(source)), "/")
	for i := len(parts) - 1; i >= 0; i-- {
		switch strings.ToLower(parts[i]) {
		case "bdrip":
			group = "BDrip"
		case "webrip":
			group = "WEBrip"
		case "serial":
			group = "Serial"
		case "anime", "amovies", "动漫", "动画":
			animated = true
		}
		if group != "" {
			break
		}
	}
	animated = animated || group != "" || strings.HasPrefix(strings.ToLower(filepath.Base(source)), "[ani]")
	category = strings.ToLower(strings.TrimSpace(category))
	switch category {
	case "ani-rss", "anime", "amovies", "动漫", "动画":
		animated = true
	case "bdrip", "webrip", "serial":
		animated = true
		if group == "" {
			group = map[string]string{"bdrip": "BDrip", "webrip": "WEBrip", "serial": "Serial"}[category]
		}
	}
	if kind == "movie" {
		if animated && layout != "merged" {
			return "AMovies"
		}
		return "Movies"
	}
	if !animated {
		return "Episodes"
	}
	if group == "" {
		switch {
		case discTag.MatchString(source):
			group = "BDrip"
		case webTag.MatchString(source):
			group = "WEBrip"
		default:
			group = "Serial"
		}
	}
	return filepath.Join("Anime", group)
}
