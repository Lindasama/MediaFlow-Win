package schedule

import (
	"context"
	"os"
	"testing"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/tmdb"
)

// Only public fixtures. Never read the installed user's provider configuration.
func TestPublicCalendarLive(t *testing.T) {
	if os.Getenv("RINSORT_CALENDAR_LIVE") != "1" {
		t.Skip("set RINSORT_CALENDAR_LIVE=1 to check public schedules")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c, err := tmdb.NewLookup(config.Config{Provider: "anilist"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := c.CalendarData(ctx)
	if err != nil {
		t.Fatal(err)
	}
	idx, err := parseCatalogue(raw)
	if err != nil {
		t.Fatal(err)
	}
	cycles, linked := 0, 0
	for k, v := range idx {
		if v == nil || k.Provider != "bangumi" {
			continue
		}
		if !v.Broadcast.Start.IsZero() {
			cycles++
		}
		if v.IDs.AniList > 0 {
			linked++
		}
	}
	if cycles == 0 || linked == 0 {
		t.Fatal("missing recurrence or AniList links")
	}
	t.Logf("Bangumi titles with cycles %d, AniList links %d", cycles, linked)
	b, err := c.CalendarAniList(ctx, 21, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Schedule) == 0 {
		t.Fatal("empty AniList fixture")
	}
	t.Logf("AniList sample: %d past and future slots", len(b.Schedule))
}
