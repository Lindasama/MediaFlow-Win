package server

import (
	"errors"
	"log"
	"net/http"
	"strings"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
	"mediaflow/internal/transfer"
)

func (a *App) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	provider := q.Get("provider")
	if r.URL.Path == "/api/tmdb/search" {
		provider = "tmdb"
	}
	if provider == "" {
		provider = a.cfg.Provider
	}
	if provider == "tmdb" && a.cfg.TMDBKey == "" {
		fail(w, 409, errors.New("请先设置 TMDB API Key"))
		return
	}
	results, err := a.tmdb.SearchProvider(r.Context(), provider, q.Get("type"), q.Get("q"), q.Get("by_id") == "true")
	if err != nil {
		fail(w, 422, err)
		return
	}
	respond(w, 200, results)
}

// A temporary display name is parsed in memory and never used for file access.
func (a *App) parseReviewName(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &v) {
		return
	}
	v.Name = strings.TrimSpace(v.Name)
	if v.Name == "" || len(v.Name) > 4096 || strings.ContainsAny(v.Name, "/\\\x00\r\n") {
		fail(w, 400, errors.New("请填写单个文件名，不含目录"))
		return
	}
	f, err := parser.ParseAnimeFilename(v.Name, a.cfg.Replacements)
	if err != nil && !errors.Is(err, parser.ErrAmbiguous) {
		fail(w, 422, err)
		return
	}
	if err != nil || f.MediaType != "tv" || f.Episode < 1 {
		fail(w, 422, errors.New("没有识别到单集，请调整识别用文件名或直接填写目标季集"))
		return
	}
	respond(w, 200, object{"title": f.Title, "season": f.Season, "episode": f.Episode})
}

func (a *App) bind(w http.ResponseWriter, r *http.Request) {
	var b database.Binding
	if !decode(w, r, &b) {
		return
	}
	b.Replacements = a.cfg.Replacements
	if err := a.db.Bind(r.Context(), b); err != nil {
		fail(w, 409, err)
		return
	}
	a.queue.Wake()
	respond(w, 200, object{"bound": len(b.IDs)})
}

func (a *App) recognize(w http.ResponseWriter, r *http.Request) {
	var b struct {
		IDs []int64 `json:"ids"`
	}
	if !decode(w, r, &b) {
		return
	}
	if !a.cfg.MetadataReady() {
		fail(w, 409, errors.New("请先配置刮削来源"))
		return
	}
	if err := a.db.RequeueReview(r.Context(), b.IDs); err != nil {
		fail(w, 409, err)
		return
	}
	a.queue.Wake()
	respond(w, 200, object{"queued": len(b.IDs)})
}

func (a *App) dismiss(w http.ResponseWriter, r *http.Request) {
	var b struct {
		IDs []int64 `json:"ids"`
	}
	if !decode(w, r, &b) {
		return
	}
	if err := a.db.Dismiss(r.Context(), b.IDs); err != nil {
		fail(w, 409, err)
		return
	}
	respond(w, 200, object{"dismissed": len(b.IDs)})
}

func (a *App) undo(w http.ResponseWriter, r *http.Request) {
	id := recordID(w, r)
	if id == 0 {
		return
	}
	if a.engine == nil {
		fail(w, 409, errors.New("尚未配置整理目标"))
		return
	}
	if err := a.engine.Undo(r.Context(), a.db, id); err != nil {
		fail(w, 409, err)
		return
	}
	respond(w, 200, object{"ok": true})
}
func (a *App) poster(w http.ResponseWriter, r *http.Request) {
	id := recordID(w, r)
	if id == 0 {
		return
	}
	if a.engine == nil {
		http.NotFound(w, r)
		return
	}
	f, err := a.engine.Poster(r.Context(), a.db, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer func() {
		if e := f.Close(); e != nil {
			log.Print(e)
		}
	}()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16<<20 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeContent(w, r, "poster.jpg", info.ModTime(), f)
}

func (a *App) series(w http.ResponseWriter, r *http.Request) {
	list, err := a.db.SeriesList(r.Context())
	if err != nil {
		fail(w, 500, err)
		return
	}
	respond(w, 200, list)
}

func (a *App) forgetSeries(w http.ResponseWriter, r *http.Request) {
	if err := a.db.ForgetSeries(r.Context(), r.PathValue("key")); err != nil {
		fail(w, 409, err)
		return
	}
	respond(w, 200, object{"ok": true})
}

func (a *App) editSeries(w http.ResponseWriter, r *http.Request) {
	var v database.SeriesEdit
	if !decode(w, r, &v) {
		return
	}
	m, err := a.db.EditSeries(r.Context(), r.PathValue("key"), v)
	if err != nil {
		fail(w, 409, err)
		return
	}
	respond(w, 200, m)
}

func (a *App) editions(w http.ResponseWriter, r *http.Request) {
	rows := []transfer.EditionGroup{}
	if a.engine != nil {
		var err error
		rows, err = a.engine.Editions(r.Context(), a.db)
		if err != nil {
			fail(w, 500, err)
			return
		}
	}
	respond(w, 200, object{"items": rows, "retention": a.cfg.RetentionDays, "upgrade": a.cfg.AutoUpgradeBD})
}

func (a *App) changeEdition(w http.ResponseWriter, r *http.Request) {
	id := recordID(w, r)
	var v transfer.EditionAction
	if id == 0 || !decode(w, r, &v) {
		return
	}
	if err := a.queue.ChangeEdition(r.Context(), id, v); err != nil {
		fail(w, 409, err)
		return
	}
	respond(w, 200, object{"ok": true})
}
