// Package cache stores only rebuildable responses. Cache failures never turn
// a valid metadata response into a failed transfer.
package cache

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/parser"
)

type Disk struct {
	dir   string
	limit int64
}
type Stats struct {
	Bytes int64 `json:"bytes"`
	Files int   `json:"files"`
	Limit int64 `json:"limit"`
}

var mu sync.Mutex
var owned = regexp.MustCompile(`^mf-[a-f0-9]{64}\.bin$`)

const header = 40
const maxPayload = 32 << 20

func New(c config.Config) *Disk {
	if !c.Hybrid || c.AppDir == "" {
		return nil
	}
	mb := c.CacheMB
	if mb == 0 {
		mb = 512
	}
	return &Disk{c.AppDir, int64(mb) << 20}
}
func category(key string) string {
	switch {
	case strings.HasPrefix(key, "art:"):
		return "artwork"
	case strings.HasPrefix(key, "qb:"):
		return "qbittorrent"
	case strings.HasPrefix(key, "https://api.bgm.tv"):
		return "bangumi"
	case strings.HasPrefix(key, "https://graphql.anilist.co"):
		return "anilist"
	default:
		return "tmdb"
	}
}
func (d *Disk) path(key string) string {
	return filepath.Join(d.dir, "cache", category(key), fmt.Sprintf("mf-%x.bin", sha256.Sum256([]byte(key))))
}
func (d *Disk) Read(key string) ([]byte, time.Time) {
	if d == nil {
		return nil, time.Time{}
	}
	mu.Lock()
	defer mu.Unlock()
	raw, err := parser.StateRead(d.path(key), maxPayload+header)
	if err != nil || len(raw) <= header {
		return nil, time.Time{}
	}
	exp := time.Unix(int64(binary.LittleEndian.Uint64(raw[:8])), 0)
	sum := sha256.Sum256(raw[header:])
	if !bytes.Equal(raw[8:header], sum[:]) || !exp.After(time.Now()) || exp.After(time.Now().Add(8*24*time.Hour)) {
		return nil, time.Time{}
	}
	return raw[header:], exp
}
func (d *Disk) Put(key string, data []byte, exp time.Time) {
	if d == nil || len(data) == 0 || len(data) > maxPayload || int64(len(data)+header) > d.limit {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	if _, err := parser.StateDir(d.dir, "cache", category(key)); err != nil {
		log.Printf("缓存目录不可用: %v", err)
		return
	}
	raw := make([]byte, header, len(data)+header)
	binary.LittleEndian.PutUint64(raw[:8], uint64(exp.Unix()))
	sum := sha256.Sum256(data)
	copy(raw[8:], sum[:])
	if err := parser.StateWrite(d.path(key), append(raw, data...)); err != nil {
		log.Printf("写入缓存: %v", err)
	}
}
func removeFile(path string) error {
	file, err := parser.AppFile(path)
	if err == nil {
		err = os.Remove(file)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
func (d *Disk) Drop(key string) {
	if d == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	if err := removeFile(d.path(key)); err != nil {
		log.Printf("清除过期缓存: %v", err)
	}
}
func (d *Disk) Inspect(trim, clear bool) (stats Stats, err error) {
	if d == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	stats.Limit = d.limit
	type item struct {
		path    string
		size    int64
		at      time.Time
		expired bool
	}
	var files []item
	for _, kind := range []string{"artwork", "tmdb", "bangumi", "anilist", "qbittorrent"} {
		dir := filepath.Join(d.dir, "cache", kind)
		native, e := parser.ReadPath(dir)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return stats, e
		}
		entries, e := os.ReadDir(native)
		if e != nil {
			return stats, e
		}
		ttl := 6 * time.Hour
		if kind == "qbittorrent" {
			ttl = 2 * time.Hour
		} else if kind == "artwork" {
			ttl = 7 * 24 * time.Hour
		}
		for _, f := range entries {
			if !owned.MatchString(f.Name()) || !f.Type().IsRegular() {
				continue
			}
			info, e := f.Info()
			if e != nil {
				return stats, e
			}
			stats.Files++
			stats.Bytes += info.Size()
			files = append(files, item{filepath.Join(dir, f.Name()), info.Size(), info.ModTime(), time.Since(info.ModTime()) >= ttl})
		}
	}
	if trim || clear {
		sort.Slice(files, func(i, j int) bool {
			if files[i].expired != files[j].expired {
				return files[i].expired
			}
			return files[i].at.Before(files[j].at)
		})
		for _, v := range files {
			if !clear && stats.Bytes <= d.limit && !v.expired {
				break
			}
			if e := removeFile(v.path); e != nil {
				return stats, e
			}
			stats.Bytes -= v.size
			stats.Files--
		}
	}
	return stats, nil
}
