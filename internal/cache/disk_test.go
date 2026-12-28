package cache

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/parser"
)

func TestTrimAndCorruption(t *testing.T) {
	c := config.Config{Hybrid: true, AppDir: t.TempDir(), CacheMB: 1}
	d := New(c)
	key := "/tv/42"
	d.Put(key, []byte("payload"), time.Now().Add(time.Hour))
	data, _ := New(c).Read(key)
	if string(data) != "payload" {
		t.Fatal("cache not reusable")
	}
	if err := parser.StateWrite(d.path(key), make([]byte, 48)); err != nil {
		t.Fatal(err)
	}
	if data, _ = d.Read(key); data != nil {
		t.Fatal("corrupt cache accepted")
	}
	other := filepath.Join(c.AppDir, "cache", "tmdb", "mine.json")
	if err := parser.StateWrite(other, []byte("user")); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"qb:mock", "art:test", "https://api.bgm.tv/test"} {
		d.Put(key, make([]byte, 600<<10), time.Now().Add(time.Hour))
	}
	stats, err := d.Inspect(true, false)
	if err != nil || stats.Files != 1 || stats.Bytes > stats.Limit {
		t.Fatal(stats, err)
	}
	stats, err = d.Inspect(true, true)
	if err != nil || stats.Files != 0 {
		t.Fatal(stats, err)
	}
	if _, err = os.Stat(other); err != nil {
		t.Fatal(err)
	}
}
