package library

import (
	"time"

	"mediaflow/internal/tmdb"
)

// CalendarSeason omits file paths, repair information and the episode inventory.
type CalendarSeason struct {
	Provider string         `json:"provider"`
	ID       int            `json:"id"`
	Season   int            `json:"season"`
	Title    string         `json:"title"`
	PosterID int64          `json:"poster_id,omitempty"`
	Checked  int64          `json:"checked,omitempty"`
	Note     string         `json:"note,omitempty"`
	Stale    bool           `json:"stale,omitempty"`
	Tracking string         `json:"tracking,omitempty"`
	Slots    []CalendarSlot `json:"slots"`
}

type CalendarSlot struct {
	tmdb.Airing
	Collected  bool    `json:"collected"`
	Source     string  `json:"source,omitempty"`
	Estimated  bool    `json:"estimated,omitempty"`
	Changed    bool    `json:"changed,omitempty"`
	Platform   string  `json:"platform,omitempty"`
	PlatformAt int64   `json:"platform_at,omitempty"`
	Predicted  int64   `json:"predicted,omitempty"`
	Group      string  `json:"group,omitempty"`
	Samples    int     `json:"samples,omitempty"`
	Download   string  `json:"download,omitempty"`
	Progress   float64 `json:"progress,omitempty"`
}

// Following uses the same receipts as the library's Serial filter. A paused
// queue or disabled auto-archive setting does not mean the user stopped following.
func Following(rows []Season) []CalendarSeason {
	result := make([]CalendarSeason, 0)
	for _, s := range rows {
		if s.Folders["Serial"] == 0 || s.Season < 1 || (s.Broadcast != "连载中" && s.Broadcast != "大结局先行配信") {
			continue
		}
		show := CalendarSeason{Provider: s.Provider, ID: s.ID, Season: s.Season, Title: s.Title, PosterID: s.PosterID, Slots: []CalendarSlot{}}
		owned := make(map[int]bool)
		for _, ep := range s.Episodes {
			if !ep.Lost {
				owned[ep.Number] = true
			}
		}
		// Older snapshots contain only the next episode. TMDB can repeat
		// that same episode in both the series and season responses.
		dates := s.Schedule
		if len(dates) == 0 && s.Next > 0 {
			dates = []tmdb.Airing{{Episode: s.Next, Date: s.NextDate}}
		}
		seen := make(map[int]bool)
		for _, slot := range dates {
			if slot.Episode < 1 || slot.Episode > 9999 || seen[slot.Episode] || slot.At < 0 {
				continue
			}
			if _, err := time.Parse(time.DateOnly, slot.Date); err != nil {
				continue
			}
			seen[slot.Episode] = true
			show.Slots = append(show.Slots, CalendarSlot{Airing: slot, Collected: owned[slot.Episode]})
		}
		result = append(result, show)
	}
	return result
}
