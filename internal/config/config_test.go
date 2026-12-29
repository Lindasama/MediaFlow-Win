package config

import (
	"path/filepath"
	"testing"
)

func TestConfig(t *testing.T) {
	dir := t.TempDir()
	c, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != DefaultPort || c.ScanMinutes != 30 || len(c.Token) != 64 {
		t.Fatal("invalid defaults")
	}
	again, err := LoadOrCreate(dir)
	if err != nil || again.Token != c.Token {
		t.Fatal("token changed", err)
	}
	if again.AutoArchive || again.AutoUpgradeBD || again.AutoRepair {
		t.Fatal("library automation must be opt-in")
	}
	for _, flags := range [][2]bool{{true, false}, {false, true}, {true, true}} {
		c.AutoArchive, c.AutoUpgradeBD = flags[0], flags[1]
		c.AutoRepair = flags[0] != flags[1]
		if err = c.Save(dir); err != nil {
			t.Fatal(err)
		}
		saved, err := Load(dir)
		if err != nil || saved.AutoArchive != flags[0] || saved.AutoUpgradeBD != flags[1] || saved.AutoRepair != c.AutoRepair {
			t.Fatal("library options did not round trip", err)
		}
	}
	c.SourcePaths = []string{filepath.Dir(dir)}
	if c.Validate(dir) == nil {
		t.Fatal("application under source allowed")
	}
	c.SourcePaths = []string{t.TempDir()}
	c.NASRoot = `Z:\Media`
	if c.Validate(dir) == nil {
		t.Fatal("drive letter accepted")
	}
	c.NASRoot = `\\192.168.1.100\Media`
	if err = c.Validate(dir); err != nil {
		t.Fatal(err)
	}
	v, err := c.Values()
	if err != nil || v["port"] != "8080" || v["webhook_token"] != c.Token || v["nas_unc_root"] != c.NASRoot {
		t.Fatal("unexpected settings", err)
	}
}
