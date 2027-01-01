package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
)

func (a *App) dashboard(w http.ResponseWriter, r *http.Request) {
	stats, err := a.db.Stats(r.Context())
	if err != nil {
		fail(w, 500, err)
		return
	}
	unread, last, err := a.db.Unread(r.Context())
	if err != nil {
		fail(w, 500, err)
		return
	}
	pendingArt, err := a.db.PendingArtCount(r.Context())
	if err != nil {
		fail(w, 500, err)
		return
	}
	respond(w, 200, object{"tray_status": a.trayInfo(), "pending_art": pendingArt, "auto_repair": a.cfg.AutoRepair, "library_job": a.queue.LibraryStatus(), "unread": unread, "last_event": last, "local": localConsole(r), "stats": stats, "progress": a.queue.Progress(), "paused": a.queue.Paused(), "metadata_order": a.cfg.MetadataOrder(),
		"qb_mode": a.cfg.QBMode, "qb_poll": a.queue.PollStatus(),
		"maintenance_warning": a.queue.MaintenanceWarning(),
		"configured":          a.engine != nil && a.cfg.MetadataReady(), "nas": a.cfg.NASRoot, "target_type": a.cfg.TargetType, "destination": a.cfg.Destination(), "provider": a.cfg.Provider, "metadata_ready": a.cfg.MetadataReady(), "emby": a.cfg.EmbyURL != "", "tmdb": a.cfg.TMDBKey != "", "scan_minutes": a.cfg.ScanMinutes})
}
func (a *App) seasons(w http.ResponseWriter, r *http.Request) {
	rows, err := a.queue.Seasons(r.Context())
	if err != nil {
		fail(w, 500, err)
		return
	}
	if r.URL.Query().Get("calendar") == "1" {
		respond(w, 200, object{"items": a.queue.Calendar(rows)})
		return
	}
	respond(w, 200, object{"items": rows, "calendar": a.queue.Calendar(rows), "archive": a.cfg.AutoArchive, "upgrade": a.cfg.AutoUpgradeBD, "paused": a.queue.Paused(), "legacy": a.cfg.Layout == "legacy"})
}

func (a *App) recheckSeason(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider string `json:"provider"`
		ID       int    `json:"id"`
		Season   int    `json:"season"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !config.ValidProvider(req.Provider) || req.ID <= 0 || req.ID > 2147483647 || req.Season < 1 || req.Season > 999 {
		fail(w, 400, errors.New("请指定有效的来源、条目和正片季号"))
		return
	}
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		fail(w, 500, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 110*time.Second)
	defer cancel()
	key := database.SeasonKey{Provider: req.Provider, ID: req.ID, Season: req.Season}
	if err := a.queue.Recheck(ctx, key); err != nil {
		fail(w, 409, err)
		return
	}
	respond(w, 200, object{"ok": true})
}

// The source overview exposes the configured routing, never the credentials.
// Avoid stat calls here: an unavailable share must not stall the console.
func (a *App) sources(w http.ResponseWriter, r *http.Request) {
	c := a.cfg
	respond(w, 200, object{"paths": c.SourcePaths, "mode": c.QBMode, "categories": c.Categories,
		"anime_downloads": c.AnimeDownloads, "mappings": c.QBMappings, "remote_root": c.QBRemoteRoot,
		"layout": c.Layout, "destination": c.Destination(), "targets": c.Targets, "rule_count": len(c.Rules)})
}
