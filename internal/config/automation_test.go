package config

import (
	"testing"
	"time"
)

func TestAutomationProfileAndPriorities(t *testing.T) {
	dir := t.TempDir()
	c, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	c.Hybrid = true
	c, err = c.Commit(dir)
	if err != nil {
		t.Fatal(err)
	}
	c.TargetType = "local"
	c.LocalRoot = t.TempDir()
	src := t.TempDir()
	web := t.TempDir()
	c.SourcePaths = []string{src}
	c.Targets = map[string]string{"WEBrip": web}
	c.Resume = true
	c.ReserveGB = 5
	c.AllowMissingArt = true
	c.GlobalSeries = true
	c.ArtProvider = "anilist"
	c.ArtQuality = "hd"
	c.ExtraArt = new(bool)
	c.BackupKeep = 5
	c.Rules = []Rule{{Enabled: true, Name: "夜间", Category: "tv", MinMB: 2, Action: "window", Start: 22, End: 6}, {Name: "确认", Pattern: "ova", Enabled: true, Action: "review"}}
	if _, err = c.Commit(dir); err != nil {
		t.Fatal(err)
	}
	next, err := Load(dir)
	if err != nil || !next.Resume || !next.AllowMissingArt || next.Targets["WEBrip"] != web || next.BackupKeep != 5 || next.ArtProvider != "anilist" {
		t.Fatal(err)
	}
	if next.ArtQuality != "hd" || next.ExtraArt == nil || *next.ExtraArt {
		t.Fatal("art settings lost")
	}
	bad := next
	bad.ArtQuality = "unavailable"
	if err = bad.Validate(dir); err == nil {
		t.Fatal("unknown art quality accepted")
	}
	r := next.MatchRule("OVA.mkv", "TV", 2<<20)
	date := time.Date(2026, 2, 1, 12, 0, 0, 0, time.Local)
	if r.Action != "window" || r.WaitUntil(date).Hour() != 22 || !r.WaitUntil(date.Add(-8*time.Hour)).IsZero() || !r.WaitUntil(date.Add(10*time.Hour)).IsZero() {
		t.Fatal(r)
	}
	if next.MatchRule("OVA.mkv", "tv", 100).Action != "review" {
		t.Fatal("priority")
	}
	next.Targets["Movies"] = src
	if err = next.Validate(dir); err == nil {
		t.Fatal("accepted source")
	}
}
