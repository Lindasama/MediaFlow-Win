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
	discTag    = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:bd(?:rip|remux)?|blu[- ]?ray|brrip)(?:$|[^a-z0-9])`)
	webTag     = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])web[- ._]?(?:rip|dl)(?:$|[^a-z0-9])`)
	nonDiscTag = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:web(?:[- ._]?(?:rip|dl))?|hdtv|dvd(?:rip)?)(?:$|[^a-z0-9])`)
)

// ConfirmedDisc is deliberately stricter than folder selection. A download
// category or a parent directory alone is insufficient to retire another video.
func ConfirmedDisc(source, category string) bool {
	name := filepath.Base(source)
	return discTag.MatchString(name) && !nonDiscTag.MatchString(source) && !nonDiscTag.MatchString(category)
}

// Folder returns only fixed directory names, never a raw category from the WebUI.
func Folder(layout, source, category, kind string, animated bool) string {
	return InitialFolder(layout, source, category, kind, animated, false)
}

// Pending regular episodes stay together until the full season is verified.
func InitialFolder(layout, source, category, kind string, animated, pending bool) string {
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
	if discTag.MatchString(source) || category == "bdrip" {
		group = "BDrip"
	} else if pending && group != "BDrip" {
		group = "Serial"
	} else if group == "" && webTag.MatchString(source) {
		group = "WEBrip"
	} else if group == "" {
		group = "Serial"
	}
	return filepath.Join("Anime", group)
}
