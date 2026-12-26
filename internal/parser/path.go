// Package parser centralizes Windows-safe names and filesystem paths.
package parser

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

var unsafeChars = strings.NewReplacer(
	"\\", "＼", "/", "／", ":", "：", "*", "＊", "?", "？", "\"", "＂", "<", "＜", ">", "＞", "|", "｜",
)

// SanitizeName is for generated names. Never silently redirect a source lookup.
func SanitizeName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 32 {
			return '-'
		}
		return r
	}, unsafeChars.Replace(name))
	name = strings.TrimRight(limitUnits(name, 255), " .")
	if name == "" {
		return "-"
	}
	base, _, _ := strings.Cut(name, ".")
	base = strings.TrimRight(strings.ToUpper(base), " ")
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return strings.TrimRight(limitUnits("_"+name, 255), " .")
	}
	if strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT") {
		if suffix := base[3:]; utf8.RuneCountInString(suffix) == 1 && strings.ContainsAny(suffix, "123456789¹²³") {
			return strings.TrimRight(limitUnits("_"+name, 255), " .")
		}
	}
	return name
}

// Windows counts a supplementary character as two UTF-16 code units.
func limitUnits(name string, units int) string {
	for i, r := range name {
		units--
		if r > 0xffff {
			units--
		}
		if units < 0 {
			return name[:i]
		}
	}
	return name
}

// NameWithSuffix preserves the entire generated episode tag and extension.
func NameWithSuffix(title, suffix string) (string, error) {
	units := len(utf16.Encode([]rune(suffix)))
	if suffix == "" || SanitizeName(suffix) != suffix || units >= 255 {
		return "", errors.New("invalid filename suffix")
	}
	name := limitUnits(SanitizeName(title), 255-units) + suffix
	if SanitizeName(name) != name {
		return "", errors.New("invalid generated filename")
	}
	return name, nil
}

// StagedName leaves room for .part as well as .bak on a Windows share.
func StagedName(title, suffix string) (string, error) {
	name, err := NameWithSuffix(title, suffix+".part")
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(name, ".part"), nil
}

// EpisodeStem keeps the season and episode between two potentially long
// titles. Shorten a title only when the combined component exceeds 255 units.
func EpisodeStem(show, tag, episode, longestExtension string) (string, error) {
	show, episode = SanitizeName(show), SanitizeName(episode)
	available := 255 - len(utf16.Encode([]rune(tag+" - "+longestExtension+".part")))
	if available < 4 {
		return "", errors.New("episode filename suffix too long")
	}
	showUnits := len(utf16.Encode([]rune(show)))
	episode = limitUnits(episode, available-min(available/2, showUnits))
	name, err := StagedName(show, tag+" - "+strings.TrimRight(episode, " .")+longestExtension)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(name, longestExtension), nil
}

func checkParts(s string) error {
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == '\\' || r == '/' }) {
		if !utf8.ValidString(part) || SanitizeName(part) != part {
			return fmt.Errorf("invalid path component %q", part)
		}
	}
	return nil
}

// UNC requires an actual server and share, excluding device paths and mapped drives.
func UNC(s string) error {
	if !strings.HasPrefix(s, "\\\\") || strings.Contains(s, "/") {
		return errors.New("expected a UNC path")
	}
	parts := strings.Split(s[2:], "\\")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return errors.New("missing UNC server or share")
	}
	return checkParts(s)
}

// Absolute returns a stable, unprefixed path for fingerprints and comparisons.
func Absolute(path string) (string, error) {
	if runtime.GOOS == "windows" {
		path = filepath.FromSlash(path)
		if strings.HasPrefix(strings.ToUpper(path), "\\\\?\\UNC\\") {
			path = "\\\\" + path[8:]
		} else {
			path = strings.TrimPrefix(path, "\\\\?\\")
		}
		if strings.HasPrefix(path, "\\\\") {
			if err := UNC(path); err != nil {
				return "", err
			}
		} else if len(path) < 3 || path[1] != ':' || path[2] != '\\' || !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz", rune(path[0])) {
			return "", errors.New("expected an absolute drive or UNC path")
		}
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("expected an absolute path")
	}
	if err := checkParts(path[len(filepath.VolumeName(path)):]); err != nil {
		return "", err
	}
	return filepath.Clean(path), nil
}

func LocalRoot(path string) (string, error) {
	p, err := Absolute(path)
	if err != nil || strings.HasPrefix(p, `\\`) || filepath.Dir(p) == p {
		return "", errors.New("请选择本地磁盘上的绝对目录，不能使用共享路径或磁盘根目录")
	}
	return p, checkDrive(p)
}

func Native(path string) (string, error) {
	p, err := Absolute(path)
	if err != nil || runtime.GOOS != "windows" {
		return p, err
	}
	if strings.HasPrefix(p, "\\\\") {
		p = "\\\\?\\UNC\\" + p[2:]
	} else {
		p = "\\\\?\\" + p
	}
	if limitUnits(p, 32766) != p {
		return "", errors.New("extended Windows path too long")
	}
	return p, nil
}

func Within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

// AppFile rejects existing links and special files before opening local state
// for writing. The directory itself must also be outside any linked tree.
func AppFile(path string) (string, error) {
	native, err := Native(path)
	if err != nil {
		return "", err
	}
	if _, err = ReadPath(filepath.Dir(path)); err != nil {
		return "", err
	}
	info, err := os.Lstat(native)
	if errors.Is(err, os.ErrNotExist) {
		return native, nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("application file is not a regular file")
	}
	return native, nil
}

// ReadPath disallows symlinks and junctions, including those in parent directories.
func ReadPath(path string) (string, error) {
	return ReadPathOutside(path, nil)
}

// ReadPathOutside also checks directory identity when a share may expose
// the source directory under a different Windows path.
func ReadPathOutside(path string, protected os.FileInfo) (string, error) {
	clean, err := Absolute(path)
	if err != nil {
		return "", err
	}
	for p := clean; ; p = filepath.Dir(p) {
		native, err := Native(p)
		if err != nil {
			return "", err
		}
		info, err := os.Lstat(native)
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("source links are not allowed")
		}
		if protected != nil && os.SameFile(info, protected) {
			return "", errors.New("target resolves inside source directory")
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	return Native(clean)
}
