package emby

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/parser"
)

type Location struct {
	Category string `json:"category"`
	Path     string `json:"path"`
	Root     string `json:"root,omitempty"`
	Problem  string `json:"problem,omitempty"`
}

type checkResult struct {
	retry bool
	err   error
}

func transient(code int) bool {
	return code == 408 || code == 429 || code >= 500
}

func responseError(code int) error {
	switch code {
	case 401, 403:
		return fmt.Errorf("Emby HTTP %d，请检查 API Key 及访问权限", code)
	case 404:
		return errors.New("Emby HTTP 404，请检查服务地址与反向代理路径")
	default:
		return fmt.Errorf("Emby HTTP %d", code)
	}
}

// Never return a raw URL or response body in a notification. Only public
// status information and the configured library path are useful to users.
func (c *Client) read(ctx context.Context, route string, dst any) (retry bool, err error) {
	base := strings.TrimSuffix(c.endpoint, "/Library/Media/Updated")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+route, nil)
	if err != nil {
		return false, errors.New("Emby 地址无效")
	}
	req.Header.Set("X-Emby-Token", c.token)
	req.Header.Set("Accept", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return true, errors.New("无法连接 Emby，请检查服务地址、网络及超时")
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	if res.StatusCode != http.StatusOK {
		return transient(res.StatusCode), responseError(res.StatusCode)
	}
	const limit = 8 << 20
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return true, errors.New("读取 Emby 响应失败")
	}
	if len(raw) > limit {
		return false, errors.New("Emby 目录响应过大")
	}
	if json.Unmarshal(raw, dst) != nil {
		return false, errors.New("Emby 返回格式异常，请检查服务地址与反向代理")
	}
	return false, nil
}

func (c *Client) locations(ctx context.Context) ([]string, bool, error) {
	var folders []struct{ Locations []string }
	retry, err := c.read(ctx, "/Library/VirtualFolders", &folders)
	if err != nil {
		return nil, retry, err
	}
	var roots []string
	for _, f := range folders {
		for _, v := range f.Locations {
			if p, e := parser.Absolute(v); e == nil {
				roots = append(roots, p)
			}
		}
	}
	if len(roots) == 0 {
		return nil, false, errors.New("Emby 未返回可匹配的 Windows 媒体库目录，请检查服务与路径映射")
	}
	return roots, false, nil
}

func containingRoot(roots []string, path string) string {
	longest := ""
	for _, r := range roots {
		if len(r) > len(longest) && parser.Within(r, path) {
			longest = r
		}
	}
	return longest
}

// The library database can retain entries when the SMB share is offline.
// Ask Emby itself to read each matching root once per batch.
func (c *Client) inspect(ctx context.Context, root string, checks map[string]checkResult) checkResult {
	if root == "" {
		return checkResult{err: errors.New("路径不在 Emby 已配置的媒体库内，请检查映射根目录")}
	}
	if v, ok := checks[root]; ok {
		return v
	}
	var entries []struct{}
	retry, err := c.read(ctx, "/Environment/DirectoryContents?IncludeFiles=false&IncludeDirectories=true&Path="+url.QueryEscape(root), &entries)
	if err == nil && entries == nil {
		err = errors.New("目录响应为空，无法确认共享可用")
	}
	if err != nil {
		err = fmt.Errorf("Emby 无法读取 %s（%w），请检查 NAS 连接和 Emby 服务账户的共享权限", root, err)
	}
	checks[root] = checkResult{retry, err}
	return checks[root]
}

// Diagnose only checks the configured collections. It never submits a refresh.
func (c *Client) Diagnose(ctx context.Context) ([]Location, error) {
	roots, _, err := c.locations(ctx)
	if err != nil {
		return nil, err
	}
	keys := config.Collections
	if c.layout == "legacy" {
		keys = []string{"电影", "剧集"}
	}
	out := make([]Location, 0, len(keys))
	checks := map[string]checkResult{}
	for _, k := range keys {
		if k == "AMovies" && c.layout == "merged" {
			continue
		}
		path := k
		if k == "Serial" || k == "BDrip" || k == "WEBrip" {
			path = filepath.Join("Anime", k)
		}
		home := c.targets[k]
		if home == "" {
			home = c.root
		}
		mapped, err := c.mappedPath(filepath.Join(home, path))
		if err != nil {
			return nil, err
		}
		row := Location{Category: k, Path: mapped, Root: containingRoot(roots, mapped)}
		if r := c.inspect(ctx, row.Root, checks); r.err != nil {
			row.Problem = r.err.Error()
		}
		out = append(out, row)
	}
	return out, nil
}

// Only retry an entire batch before submission. A bad mapping must not
// prevent other reachable libraries from receiving their updates.
func (c *Client) send(ctx context.Context, paths []string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	roots, retry, err := c.locations(ctx)
	if err != nil {
		return retry, err
	}
	checks := map[string]checkResult{}
	valid := make([]string, 0, len(paths))
	var first error
	for _, p := range paths {
		root := containingRoot(roots, p)
		if strings.EqualFold(root, p) {
			if first == nil {
				first = errors.New("拒绝刷新整个 Emby 媒体库")
			}
			continue
		}
		check := c.inspect(ctx, root, checks)
		if check.err != nil {
			retry = retry || check.retry
			if first == nil {
				first = fmt.Errorf("%s：%w", p, check.err)
			}
			continue
		}
		valid = append(valid, p)
	}
	if len(valid) == 0 {
		if first == nil {
			return false, errors.New("没有可刷新的 Emby 路径")
		}
		return retry, first
	}
	if again, postErr := c.post(ctx, valid); postErr != nil {
		return again, postErr
	}
	if first != nil {
		return false, fmt.Errorf("已提交 %d 项，另有 %d 项未提交。%w", len(valid), len(paths)-len(valid), first)
	}
	return false, nil
}
