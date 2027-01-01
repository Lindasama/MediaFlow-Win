package tmdb

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Download only a fixed public catalogue, never a URL supplied by a title.
// Bangumi Data uses the same proxy and retry policy as Bangumi.
func (c *Client) CalendarData(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://cdn.jsdelivr.net/npm/bangumi-data@0.3/dist/data.json", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	return c.fetch(req, "bangumi", "Bangumi Data", 24<<20)
}

const scheduleQuery = `query RinSortSchedule($id:Int!, $now:Int!){
 Media(id:$id,type:ANIME){
  id status episodes format
  airingSchedule(notYetAired:true,perPage:25){nodes{episode airingAt}}
 }
 Page(perPage:12){airingSchedules(mediaId:$id,airingAt_lesser:$now,sort:TIME_DESC){episode airingAt}}
}`

type aniSlot struct {
	Episode  int
	AiringAt int64
}

// Include the last broadcasts for estimating delays without querying each
// episode individually. Release statistics never participate in scraping.
func (c *Client) CalendarAniList(ctx context.Context, id int, now time.Time) (Broadcast, error) {
	var result struct {
		Data struct {
			Media struct {
				ID, Episodes   int
				Status, Format string
				AiringSchedule struct{ Nodes []aniSlot }
			}
			Page struct{ AiringSchedules []aniSlot }
		}
	}
	if id < 1 || id > 2147483647 {
		return Broadcast{}, errors.New("无效的 AniList 编号")
	}
	body := map[string]any{"query": scheduleQuery, "variables": map[string]any{"id": id, "now": now.Unix()}}
	if err := c.animeJSON(context.WithValue(ctx, refreshBroadcastKey{}, true), "anilist", c.anilist, body, &result); err != nil {
		return Broadcast{}, err
	}
	m := result.Data.Media
	if m.ID != id || m.Format == "MOVIE" || m.Episodes < 0 || m.Episodes > 9999 {
		return Broadcast{}, errors.New("AniList 条目与追番记录不符")
	}
	b := Broadcast{Count: m.Episodes, Airing: m.Status == "RELEASING" || m.Status == "NOT_YET_RELEASED", Ended: m.Status == "FINISHED"}
	if !b.Airing && !b.Ended && m.Status != "HIATUS" && m.Status != "CANCELLED" {
		return Broadcast{}, errors.New("AniList 未提供有效的放送状态")
	}
	b.Hiatus = m.Status == "HIATUS"
	b.Ended = b.Ended || m.Status == "CANCELLED"
	for _, e := range append(m.AiringSchedule.Nodes, result.Data.Page.AiringSchedules...) {
		if e.Episode <= 0 || e.Episode > 9999 || e.AiringAt <= 0 || e.AiringAt > 2147483647 || b.Count > 0 && e.Episode > b.Count {
			continue
		}
		date := time.Unix(e.AiringAt, 0).In(Beijing).Format(time.DateOnly)
		b.Schedule = append(b.Schedule, Airing{Episode: e.Episode, At: e.AiringAt, Date: date})
		if e.AiringAt <= now.Unix() {
			b.Aired = max(b.Aired, e.Episode)
		} else if b.Next == 0 || b.Next > e.Episode {
			b.Next, b.NextDate = e.Episode, date
		}
	}
	return b, nil
}

// A fixed offset keeps current schedules independent of the Windows host's
// time zone, even without a system IANA time zone database.
var Beijing = time.FixedZone("UTC+8", 8*60*60)
