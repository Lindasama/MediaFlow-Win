package parser

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"
)

var remoteDrive = regexp.MustCompile(`^[a-zA-Z]:/`)

// MapDownload handles foreign Windows or container paths lexically. Validate
// each component before joining it to the locally accessible source root.
func MapDownload(raw, remote, local string) (string, error) {
	if remote == "" {
		return Absolute(raw)
	}
	root, err := Absolute(local)
	if err != nil {
		return "", err
	}
	raw = strings.TrimRight(strings.ReplaceAll(raw, "\\", "/"), "/")
	remote = strings.ReplaceAll(remote, "\\", "/")
	drive := remoteDrive.MatchString(remote)
	remote = strings.TrimRight(remote, "/")
	unc := strings.HasPrefix(remote, "//")
	win := unc || drive
	if remote == "" || !win && !strings.HasPrefix(remote, "/") || strings.ContainsRune(remote, 0) || unc && (strings.HasPrefix(remote, "///") || !strings.Contains(remote[2:], "/")) {
		return "", errors.New("请指定完整的远端下载目录")
	}
	for i, part := range strings.Split(strings.TrimLeft(remote, "/"), "/") {
		if part == "" || part == "." || part == ".." || win && !(drive && i == 0) && SanitizeName(part) != part {
			return "", errors.New("无效远端路径")
		}
	}
	if len(raw) < len(remote) || (raw[:len(remote)] != remote && !(win && strings.EqualFold(raw[:len(remote)], remote))) ||
		len(raw) > len(remote) && raw[len(remote)] != '/' {
		return "", errors.New("不在远端下载根目录下")
	}
	if len(raw) == len(remote) {
		return root, nil
	}
	rel := raw[len(remote)+1:]
	for _, part := range strings.Split(rel, "/") {
		if part == "" || SanitizeName(part) != part {
			return "", errors.New("无效的下载路径分量")
		}
	}
	mapped, err := Absolute(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil || !Within(root, mapped) {
		return "", errors.New("下载路径超出配置范围")
	}
	return mapped, nil
}
