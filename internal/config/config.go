// Package config manages the local bootstrap file shared by the server and notify.
package config

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"mediaflow/internal/parser"
)

const DefaultPort = 8080
const Filename = "config.json"

type Config struct {
	AllowMissingArt bool              `json:"allow_missing_art,omitempty"`
	BackupKeep      int               `json:"backup_keep,omitempty"`
	BackupDays      int               `json:"backup_days,omitempty"`
	GlobalSeries    bool              `json:"global_series,omitempty"`
	TitleProvider   string            `json:"title_provider,omitempty"`
	ArtQuality      string            `json:"art_quality,omitempty"`
	ExtraArt        *bool             `json:"extra_art,omitempty"`
	ArtProvider     string            `json:"art_provider,omitempty"`
	PlotProvider    string            `json:"plot_provider,omitempty"`
	Resume          bool              `json:"resume_transfers,omitempty"`
	ReserveGB       int               `json:"reserve_gb,omitempty"`
	Targets         map[string]string `json:"library_targets,omitempty"`
	Rules           []Rule            `json:"organize_rules,omitempty"`
	Tray            bool              `json:"tray,omitempty"`
	Hybrid          bool              `json:"-"`
	Revision        string            `json:"-"`
	ConfigHash      string            `json:"-"`
	Protect         bool              `json:"protect_credentials"`
	RootIDs         []string          `json:"root_ids"`
	Aliases         []Alias           `json:"aliases"`
	CacheMB         int               `json:"cache_mb"`
	BackupHours     int               `json:"backup_hours"`
	SharePath       string            `json:"share_path"`
	ShareMode       string            `json:"share_mode"`
	// AppDir is supplied by the running service, never by an HTTP or JSON client.
	AppDir          string            `json:"-"`
	Port            int               `json:"port"`
	LANEnabled      bool              `json:"lan_enabled"`
	LANKey          string            `json:"lan_key,omitempty"`
	DataAllowlist   []string          `json:"data_allowlist,omitempty"`
	AnimeDownloads  bool              `json:"anime_downloads"`
	SourcePaths     []string          `json:"source_paths"`
	NASRoot         string            `json:"nas_unc_root"`
	TargetType      string            `json:"target_type"`
	Layout          string            `json:"library_layout"`
	AutoArchive     bool              `json:"auto_archive"`
	AutoUpgradeBD   bool              `json:"auto_upgrade_bd"`
	AutoRepair      bool              `json:"auto_repair"`
	RetentionDays   int               `json:"version_retention_days"`
	LocalRoot       string            `json:"local_root"`
	Provider        string            `json:"metadata_provider"`
	Fallbacks       []string          `json:"metadata_fallbacks"`
	SeriesMemory    bool              `json:"series_memory"`
	BangumiAliases  bool              `json:"bangumi_aliases"`
	Token           string            `json:"webhook_token"`
	Categories      []string          `json:"categories"`
	QBURL           string            `json:"qb_url"`
	QBMode          string            `json:"qb_mode"`
	QBRemoteRoot    string            `json:"qb_remote_root"`
	QBMappings      []Mapping         `json:"qb_mappings"`
	QBFullScan      bool              `json:"qb_full_scan"`
	QBUsername      string            `json:"qb_username"`
	QBPassword      string            `json:"qb_password"`
	TMDBKey         string            `json:"tmdb_api_key"`
	Proxy           string            `json:"proxy"`
	ProviderProxies map[string]string `json:"provider_proxies"`
	NetworkRetries  *int              `json:"network_retries,omitempty"`
	EmbyURL         string            `json:"emby_url"`
	EmbyKey         string            `json:"emby_api_key"`
	EmbyPathPrefix  string            `json:"emby_path_prefix"`
	Replacements    map[string]string `json:"regex_replacements"`
	ScanMinutes     int               `json:"scan_interval_minutes"`
}

func defaults() Config {
	return Config{ArtQuality: "original", Port: DefaultPort, AnimeDownloads: true, TargetType: "nas", Layout: "categorized", QBMode: "directory", Provider: "tmdb", Fallbacks: []string{"bangumi", "anilist", "tmdb"}, SeriesMemory: true, BangumiAliases: true, SourcePaths: []string{}, Categories: []string{"movies", "tv", "电影", "剧集"}, Replacements: map[string]string{}, ScanMinutes: 30}
}

func (c Config) WebUI() bool { return c.QBMode == "webui_auto" || c.QBMode == "webui_preview" }

func (c Config) ListenAddress() string {
	if c.LANEnabled {
		return fmt.Sprintf("0.0.0.0:%d", c.Port)
	}
	return fmt.Sprintf("127.0.0.1:%d", c.Port)
}

func (c Config) Destination() string {
	if c.TargetType == "local" {
		return c.LocalRoot
	}
	return c.NASRoot
}

func (c Config) LibraryRoot() (string, error) {
	switch c.TargetType {
	case "", "nas":
		if err := parser.UNC(c.NASRoot); err != nil {
			return "", fmt.Errorf("nas_unc_root: %w", err)
		}
	case "local":
		return parser.LocalRoot(c.LocalRoot)
	default:
		return "", errors.New("目标类型必须为 nas 或 local")
	}
	return parser.Absolute(c.NASRoot)
}

func (c Config) MetadataReady() bool {
	return len(c.MetadataOrder()) > 0
}

func (c Config) MetadataOrder() []string {
	primary := c.Provider
	if primary == "" {
		primary = "tmdb"
	}
	seen := map[string]bool{}
	var order []string
	for _, p := range append([]string{primary}, c.Fallbacks...) {
		if seen[p] || !ValidProvider(p) || p == "tmdb" && strings.TrimSpace(c.TMDBKey) == "" {
			continue
		}
		seen[p] = true
		order = append(order, p)
	}
	return order
}

func (c Config) Validate(dir string) error {
	if err := c.validateAutomation(dir); err != nil {
		return err
	}
	if err := c.validateStorage(dir); err != nil {
		return err
	}
	if _, err := c.DataNetworks(); err != nil {
		return err
	}
	if c.RetentionDays < 0 || c.RetentionDays > 3650 {
		return errors.New("旧版保留天数应为 0 到 3650")
	}
	if c.Layout != "" && c.Layout != "legacy" && c.Layout != "categorized" && c.Layout != "merged" {
		return errors.New("未知的媒体库分类方式")
	}
	if !c.WebUI() && c.QBMode != "" && c.QBMode != "directory" {
		return errors.New("未知的任务获取方式")
	}
	if err := c.ValidateMappings(); err != nil {
		return err
	}
	if c.WebUI() {
		if c.QBURL == "" || strings.TrimSpace(c.QBUsername) == "" || c.QBPassword == "" || len(c.SourcePaths) == 0 {
			return errors.New("使用 WebUI 获取任务需要填写地址、账号、密码和可读取的下载源目录")
		}
		if c.QBRemoteRoot != "" && len(c.QBMappings) == 0 {
			if _, err := parser.MapDownload(c.QBRemoteRoot, c.QBRemoteRoot, c.SourcePaths[0]); err != nil {
				return fmt.Errorf("qBittorrent 下载根目录无效: %w", err)
			}
		}
	}
	if c.LANEnabled {
		key, err := hex.DecodeString(c.LANKey)
		legacy := err == nil && len(key) == 16
		cost, err := bcrypt.Cost([]byte(c.LANKey))
		if (!legacy && (err != nil || cost < 10 || cost > 14)) || c.LANKey == c.Token {
			return errors.New("局域网访问需要有效的管理员密码，请在本机控制台设置")
		}
	}
	if c.Port < 1 || c.Port > 65535 {
		return errors.New("port must be in 1..65535")
	}
	if c.ScanMinutes < 1 || c.ScanMinutes > int((1<<63-1)/time.Minute) {
		return errors.New("invalid scan interval")
	}
	if strings.TrimSpace(c.Token) == "" || strings.ContainsAny(c.Token, "\"\r\n\x00") {
		return errors.New("invalid webhook_token")
	}
	if c.TMDBKey != "" && (strings.TrimSpace(c.TMDBKey) == "" || strings.ContainsAny(c.TMDBKey, "\r\n")) {
		return errors.New("invalid tmdb_api_key")
	}
	for _, cat := range c.Categories {
		if strings.TrimSpace(cat) == "" {
			return errors.New("empty category")
		}
	}
	if c.Provider != "" && !ValidProvider(c.Provider) {
		return errors.New("未知的元数据来源")
	}
	seen := map[string]bool{}
	for _, p := range c.Fallbacks {
		if !ValidProvider(p) || seen[p] {
			return errors.New("备用刮削来源无效或重复")
		}
		seen[p] = true
	}
	if c.TargetType != "" && c.TargetType != "local" && c.TargetType != "nas" {
		return errors.New("未知的整理目标")
	}
	var local string
	if c.LocalRoot != "" {
		p, err := parser.LocalRoot(c.LocalRoot)
		if err != nil {
			return err
		}
		local = p
	}
	if c.NASRoot != "" {
		if err := parser.UNC(c.NASRoot); err != nil {
			return fmt.Errorf("nas_unc_root: %w", err)
		}
	}
	for _, root := range c.SourcePaths {
		p, err := parser.Absolute(root)
		if err != nil {
			return fmt.Errorf("source_paths: %w", err)
		}
		if parser.Within(p, dir) {
			return errors.New("application directory must be outside the source tree")
		}
		if local != "" && SourceConflict(local, p) {
			return errors.New("本地媒体库与下载源目录不能重叠")
		}
		if c.NASRoot != "" && SourceConflict(c.NASRoot, p) {
			return errors.New("source and NAS directories overlap")
		}
	}
	if (c.QBUsername == "") != (c.QBPassword == "") || (c.QBUsername != "" && c.QBURL == "") {
		return errors.New("incomplete qBittorrent credentials")
	}
	if (c.EmbyURL == "") != (c.EmbyKey == "") || strings.ContainsAny(c.EmbyKey, "\r\n") || (c.EmbyKey != "" && strings.TrimSpace(c.EmbyKey) == "") {
		return errors.New("provide both emby_url and a valid emby_api_key")
	}
	if c.EmbyPathPrefix != "" {
		if _, err := parser.Absolute(c.EmbyPathPrefix); err != nil {
			return fmt.Errorf("emby_path_prefix: %w", err)
		}
	}
	if err := c.ValidateNetwork(); err != nil {
		return err
	}
	for field, raw := range map[string]string{"qb_url": c.QBURL, "emby_url": c.EmbyURL} {
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil ||
			(u.Scheme != "http" && u.Scheme != "https") {
			return fmt.Errorf("invalid %s", field)
		}
	}
	for pattern := range c.Replacements {
		if _, err := regexp.Compile(pattern); err != nil {
			return fmt.Errorf("regex_replacements: %w", err)
		}
	}
	return nil
}

func ValidProvider(p string) bool { return p == "tmdb" || p == "bangumi" || p == "anilist" }

func Load(dir string) (Config, error) {
	c := defaults()
	path, err := parser.AppFile(filepath.Join(dir, Filename))
	if err != nil {
		return c, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	var version struct {
		Schema int `json:"schema_version"`
	}
	if err = json.Unmarshal(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), &version); err != nil {
		return c, err
	}
	if version.Schema != 0 {
		return loadProfile(dir, data)
	}
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&c); err != nil {
		return c, err
	}
	if err = dec.Decode(new(any)); err != io.EOF {
		return c, errors.New("unexpected content after configuration")
	}
	for i, root := range c.SourcePaths {
		c.SourcePaths[i], err = parser.Absolute(root)
		if err != nil {
			return c, fmt.Errorf("source_paths: %w", err)
		}
	}
	return c, c.Validate(dir)
}

// Only the main service may initialize configuration. The CLI is read-only.
func LoadOrCreate(dir string) (Config, error) {
	c, err := Load(dir)
	if !errors.Is(err, os.ErrNotExist) {
		return c, err
	}
	var secret [32]byte
	if _, err = rand.Read(secret[:]); err != nil {
		return c, err
	}
	c.Token = hex.EncodeToString(secret[:])
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return c, err
	}
	path, err := parser.AppFile(filepath.Join(dir, Filename))
	if err != nil {
		return c, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return c, err
	}
	_, writeErr := f.Write(append(data, '\n'))
	return c, errors.Join(writeErr, f.Close())
}

// Values stores scalars as text and preserves arrays and dictionaries as JSON.
func (c Config) Values() (map[string]string, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	values := make(map[string]string, len(fields))
	for key, data := range fields {
		value := string(data)
		if data[0] == '"' {
			if err = json.Unmarshal(data, &value); err != nil {
				return nil, err
			}
		}
		values[key] = value
	}
	return values, nil
}
