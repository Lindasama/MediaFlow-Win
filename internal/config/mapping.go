package config

import (
	"errors"
	"fmt"
	"strings"

	"mediaflow/internal/parser"
)

type Mapping struct {
	Remote string `json:"remote"`
	Local  string `json:"local"`
}

func remoteKey(path string) string {
	v := strings.TrimRight(strings.ReplaceAll(path, "\\", "/"), "/")
	if strings.HasPrefix(v, "//") || len(v) >= 2 && v[1] == ':' {
		return strings.ToLower(v)
	}
	return v
}

func (c Config) ValidateMappings() error {
	if len(c.QBMappings) > 64 {
		return errors.New("最多支持 64 组下载映射")
	}
	seen := map[string]bool{}
	for i, m := range c.QBMappings {
		key := remoteKey(m.Remote)
		if key == "" || seen[key] {
			return fmt.Errorf("第 %d 组远端路径为空或重复", i+1)
		}
		seen[key] = true
		local, err := parser.MapDownload(m.Remote, m.Remote, m.Local)
		if err != nil {
			return fmt.Errorf("第 %d 组映射: %w", i+1, err)
		}
		allowed := false
		for _, root := range c.SourcePaths {
			src, err := parser.Absolute(root)
			if err != nil {
				return err
			}
			if parser.Within(src, local) {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Errorf("第 %d 组映射目标必须在下载源目录内", i+1)
		}
	}
	return nil
}

// Match before expanding the suffix. Invalid names never fall back to a
// shorter, more permissive rule.
func (c Config) ResolveDownload(raw string) (string, string, error) {
	if len(c.SourcePaths) == 0 {
		return "", "", errors.New("未配置下载源目录")
	}
	if len(c.QBMappings) == 0 {
		path, err := parser.MapDownload(raw, c.QBRemoteRoot, c.SourcePaths[0])
		return path, c.QBRemoteRoot, err
	}
	path := remoteKey(raw)
	var chosen Mapping
	longest := 0
	for _, rule := range c.QBMappings {
		key := remoteKey(rule.Remote)
		if len(key) > longest && (path == key || strings.HasPrefix(path, key+"/")) {
			chosen = rule
			longest = len(key)
		}
	}
	if longest == 0 {
		return "", "", errors.New("未匹配下载目录映射")
	}
	result, err := parser.MapDownload(raw, chosen.Remote, chosen.Local)
	return result, chosen.Remote, err
}
