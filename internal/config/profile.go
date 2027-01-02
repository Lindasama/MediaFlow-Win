package config

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mediaflow/internal/parser"
)

type Alias struct {
	Canonical string   `json:"canonical"`
	Names     []string `json:"names"`
	Enabled   bool     `json:"enabled"`
}

func aliasKey(name string) string {
	return strings.ToLower(parser.SimplifiedTitle(strings.Join(strings.Fields(name), " ")))
}
func (c Config) AliasIndex() (map[string]string, error) {
	index := map[string]string{}
	for _, a := range c.Aliases {
		if len(a.Names) == 0 || len(a.Names) > 64 {
			return nil, errors.New("每组请填写 1 到 64 个别名")
		}
		for _, name := range append([]string{a.Canonical}, a.Names...) {
			k := aliasKey(name)
			if k == "" || len(name) > 1024 || strings.ContainsAny(name, "\x00\r\n") {
				return nil, errors.New("全局别名格式无效")
			}
			if !a.Enabled {
				continue
			}
			if current, ok := index[k]; ok && current != a.Canonical {
				return nil, fmt.Errorf("全局别名冲突 %s", name)
			}
			index[k] = a.Canonical
		}
	}
	return index, nil
}
func Canonical(index map[string]string, name string) string {
	if v := index[aliasKey(name)]; v != "" {
		return v
	}
	return name
}

var idFormat = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var revisionFormat = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (c Config) validateStorage(dir string) error {
	if c.CacheMB < 0 || c.CacheMB > 32768 || c.BackupHours < 0 || c.BackupHours > 8760 {
		return errors.New("缓存上限为 32768 MiB，自动备份间隔为 0 到 8760 小时")
	}
	if len(c.RootIDs) != 0 && len(c.RootIDs) != len(c.SourcePaths) {
		return errors.New("每个下载目录须有对应编号")
	}
	ids := map[string]bool{}
	for _, id := range c.RootIDs {
		if ids[id] || !idFormat.MatchString(id) {
			return errors.New("下载目录编号重复或格式无效")
		}
		ids[id] = true
	}
	if _, err := c.AliasIndex(); err != nil {
		return err
	}
	if c.ShareMode != "" {
		share, err := parser.Absolute(c.SharePath)
		if err != nil || c.ShareMode != "publisher" && c.ShareMode != "subscriber" {
			return errors.New("请配置共享目录与发布或订阅角色")
		}
		if parser.Within(dir, share) || parser.Within(share, dir) {
			return errors.New("共享目录应独立于程序目录")
		}
		for _, root := range append(append([]string{}, c.SourcePaths...), c.LocalRoot, c.NASRoot) {
			if root != "" && (parser.Within(root, share) || parser.Within(share, root)) {
				return errors.New("共享目录应独立于下载和媒体库目录")
			}
		}
	}
	for _, root := range c.SourcePaths {
		clean, err := parser.Absolute(root)
		if err != nil {
			return err
		}
		root = clean
		if parser.Within(root, dir) {
			return errors.New("程序目录不能位于下载目录")
		}
		for _, name := range []string{"data", "cache", "backups", "MediaFlow.Backups", "logs", "exports", "updates"} {
			if parser.Within(filepath.Join(dir, name), root) {
				return errors.New("下载目录与程序数据目录重叠")
			}
		}
	}
	return nil
}

func (c *Config) EnsureIDs() {
	if len(c.RootIDs) == 0 {
		for i := range c.SourcePaths {
			c.RootIDs = append(c.RootIDs, fmt.Sprintf("download_%02d", i+1))
		}
	}
}

// Reordering download folders in the ordinary settings editor should not
// silently transfer an old directory's identity to a different path.
func (c *Config) AssignRoots(old Config) {
	old.EnsureIDs()
	used := map[string]bool{}
	for _, id := range old.RootIDs {
		used[id] = true
	}
	c.RootIDs = nil
	n := 1
	for _, path := range c.SourcePaths {
		id := ""
		for j, p := range old.SourcePaths {
			if strings.EqualFold(p, path) {
				id = old.RootIDs[j]
				break
			}
		}
		for id == "" {
			v := fmt.Sprintf("download_%02d", n)
			n++
			if !used[v] {
				id = v
				used[v] = true
			}
		}
		c.RootIDs = append(c.RootIDs, id)
	}
}

type profilePart struct {
	name   string
	fields []string
}

var parts = []profilePart{
	{"credentials", []string{"lan_key", "webhook_token", "qb_username", "qb_password", "tmdb_api_key", "proxy", "provider_proxies", "emby_api_key"}},
	{"mappings", []string{"source_paths", "root_ids", "library_targets", "qb_mappings", "qb_remote_root", "emby_path_prefix"}},
	{"rules", []string{"organize_rules", "regex_replacements", "categories", "anime_downloads", "library_layout"}},
	{"aliases", []string{"aliases"}},
	{"preferences", []string{"resume_transfers", "reserve_gb", "allow_missing_art", "global_series", "title_provider", "art_provider", "art_quality", "extra_art", "plot_provider", "tray", "auto_archive", "auto_upgrade_bd", "auto_repair", "network_retries", "version_retention_days", "series_memory", "bangumi_aliases", "metadata_provider", "metadata_fallbacks"}},
}

func optionalField(k string) bool {
	switch k {
	case "lan_key", "auto_repair", "network_retries", "provider_proxies", "library_targets", "organize_rules", "resume_transfers", "reserve_gb", "allow_missing_art", "global_series", "title_provider", "art_provider", "art_quality", "extra_art", "plot_provider", "tray":
		return true
	}
	return false
}

type partData struct {
	Schema    int                        `json:"schema_version"`
	Revision  string                     `json:"revision"`
	Values    map[string]json.RawMessage `json:"values,omitempty"`
	Protected []byte                     `json:"windows_protected,omitempty"`
}

// SealConfig also covers the transient recovery journal and local snapshots.
func (c Config) SealConfig() ([]byte, error) {
	raw, err := json.Marshal(c)
	if err != nil || !c.Protect {
		return raw, err
	}
	ciphertext, err := protectData(raw, true)
	if err != nil {
		return nil, err
	}
	return json.Marshal(partData{Schema: 2, Protected: ciphertext})
}
func OpenConfig(raw []byte) (Config, error) {
	var data partData
	var c Config
	if err := json.Unmarshal(raw, &data); err != nil {
		return c, err
	}
	if data.Protected != nil {
		plain, err := protectData(data.Protected, false)
		if err != nil {
			return c, err
		}
		raw = plain
	}
	return c, decodeJSON(raw, &c)
}

func decodeJSON(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte{239, 187, 191})))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("配置尾部存在额外数据")
	}
	return nil
}
func loadProfile(dir string, data []byte) (Config, error) {
	var c Config
	var base partData
	if err := decodeJSON(data, &base); err != nil {
		return c, err
	}
	if base.Schema != 2 || !revisionFormat.MatchString(base.Revision) || base.Values == nil || base.Protected != nil {
		return c, errors.New("不支持的配置格式或版本")
	}
	hash := sha256.New()
	hash.Write(data)
	for _, part := range parts {
		raw, err := parser.StateRead(filepath.Join(dir, "data", "profiles", base.Revision, part.name+".json"), 16<<20)
		if err != nil {
			return c, fmt.Errorf("缺少配置分片 %s: %v", part.name, err)
		}
		hash.Write(raw)
		var file partData
		if err = decodeJSON(raw, &file); err != nil {
			return c, fmt.Errorf("%s: %w", part.name, err)
		}
		if file.Revision != base.Revision || file.Schema != 2 {
			return c, fmt.Errorf("%s 版本不一致", part.name)
		}
		if file.Protected != nil {
			if part.name != "credentials" || file.Values != nil {
				return c, errors.New("受保护字段位置错误")
			}
			plain, err := protectData(file.Protected, false)
			if err != nil {
				return c, fmt.Errorf("无法使用当前 Windows 账户读取凭据: %w", err)
			}
			if err = decodeJSON(plain, &file.Values); err != nil {
				return c, err
			}
		}
		for _, k := range part.fields {
			v, ok := file.Values[k]
			if !ok && optionalField(k) && base.Values[k] == nil {
				continue
			}
			if !ok || base.Values[k] != nil {
				return c, fmt.Errorf("配置项缺失或重复 %s", k)
			}
			base.Values[k] = v
			delete(file.Values, k)
		}
		if len(file.Values) != 0 {
			return c, fmt.Errorf("无法识别 %s 中的配置项", part.name)
		}
	}
	merged, err := json.Marshal(base.Values)
	if err != nil {
		return c, err
	}
	if err = decodeJSON(merged, &c); err != nil {
		return c, err
	}
	c.Hybrid, c.Revision, c.ConfigHash = true, base.Revision, fmt.Sprintf("%x", hash.Sum(nil))
	if len(c.SourcePaths) != len(c.RootIDs) {
		return c, errors.New("下载目录编号缺失")
	}
	for i, p := range c.SourcePaths {
		path, e := parser.Absolute(p)
		if e != nil {
			return c, e
		}
		c.SourcePaths[i] = path
	}
	return c, c.Validate(dir)
}

// Publish an immutable generation before swapping a single pointer. A reader
// opening an old config (including notify) can still finish with that profile.
func (c Config) Commit(dir string) (Config, error) {
	if !c.Hybrid {
		return c, c.Save(dir)
	}
	c.EnsureIDs()
	if err := c.Validate(dir); err != nil {
		return c, err
	}
	if c.ConfigHash != "" {
		old, err := Load(dir)
		if err != nil {
			return c, err
		}
		if old.ConfigHash != c.ConfigHash {
			return c, errors.New("配置已在外部修改，请重新载入后再保存")
		}
	}
	var randID [16]byte
	if _, err := rand.Read(randID[:]); err != nil {
		return c, err
	}
	id := fmt.Sprintf("%x", randID)
	folder, err := parser.StateDir(dir, "data", "profiles", id)
	if err != nil {
		return c, err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return c, err
	}
	base := partData{Schema: 2, Revision: id}
	if err = json.Unmarshal(raw, &base.Values); err != nil {
		return c, err
	}
	for _, part := range parts {
		file := partData{Schema: 2, Revision: id, Values: map[string]json.RawMessage{}}
		for _, k := range part.fields {
			if v, ok := base.Values[k]; ok {
				file.Values[k] = v
				delete(base.Values, k)
			}
		}
		if part.name == "credentials" && c.Protect {
			plain, err := json.Marshal(file.Values)
			if err != nil {
				return c, err
			}
			file.Protected, err = protectData(plain, true)
			if err != nil {
				return c, err
			}
			file.Values = nil
		}
		buf, err := json.MarshalIndent(file, "", "  ")
		if err != nil {
			return c, err
		}
		if err = parser.StateWrite(filepath.Join(folder, part.name+".json"), buf); err != nil {
			return c, err
		}
	}
	root, err := json.MarshalIndent(base, "", "  ")
	if err != nil {
		return c, err
	}
	loaded, err := loadProfile(dir, root)
	if err != nil {
		return c, err
	}
	check, err := json.Marshal(loaded)
	if err != nil || !bytes.Equal(raw, check) {
		return c, errors.New("配置回读校验失败")
	}
	target := filepath.Join(dir, Filename)
	if c.ConfigHash != "" {
		old, err := parser.StateRead(target, 16<<20)
		if err != nil {
			return c, err
		}
		current, err := loadProfile(dir, old)
		if err != nil {
			return c, err
		}
		if current.ConfigHash != c.ConfigHash {
			return c, errors.New("写入期间配置发生变化")
		}
		if err = parser.StateWrite(target+".bak", old); err != nil {
			return c, err
		}
	}
	if err = parser.StateWrite(target, root); err != nil {
		return c, err
	}
	loaded.AppDir = dir
	return loaded, nil
}

func DatabasePath(dir string, hybrid bool) string {
	if hybrid {
		return filepath.Join(dir, "data", "mediaflow.db")
	}
	return filepath.Join(dir, "mediaflow.db")
}
func Exists(path string) (bool, error) {
	name, err := parser.AppFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	_, err = os.Stat(name)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
