package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"mediaflow/internal/parser"
)

func (a *App) records(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, size := 1, 20
	var pageErr, sizeErr error
	if q.Has("page") {
		page, pageErr = strconv.Atoi(q.Get("page"))
	}
	if q.Has("size") {
		size, sizeErr = strconv.Atoi(q.Get("size"))
	}
	if pageErr != nil || sizeErr != nil || page < 1 || page > 1000000 || size < 1 || size > 100 {
		fail(w, 400, errors.New("分页参数错误"))
		return
	}
	list, total, err := a.db.Records(r.Context(), q.Get("view"), q.Get("status"), q.Get("q"), page, size)
	if err != nil {
		fail(w, 400, err)
		return
	}
	result := object{"items": list, "total": total}
	if q.Get("view") == "review" {
		hints := make(map[int64]object)
		for _, item := range list {
			f, err := parser.ParseAnimeFilename(item.Source, a.cfg.Replacements)
			if errors.Is(err, parser.ErrAmbiguous) {
				continue
			}
			if err != nil {
				fail(w, 422, err)
				return
			}
			hints[item.ID] = object{"title": f.Title, "type": f.MediaType, "season": f.Season, "episode": f.Episode}
		}
		result["hints"] = hints
	}
	respond(w, 200, result)
}

func (a *App) scan(w http.ResponseWriter, r *http.Request) {
	if len(a.cfg.SourcePaths) == 0 {
		fail(w, 409, errors.New("请先在系统设置中添加源目录"))
		return
	}
	var n int64
	var err error
	if r.URL.Query().Has("version") {
		p, planErr := a.plan(r.Context())
		if planErr != nil {
			fail(w, 422, planErr)
			return
		}
		if p.Version != r.URL.Query().Get("version") {
			fail(w, 409, errors.New("候选文件已变化，请关闭后重新预览"))
			return
		}
		n, err = a.db.DiscoverScan(r.Context(), p.files)
		if n > 0 {
			a.queue.Wake()
		}
	} else {
		n, err = a.queue.Scan(r.Context())
	}
	if err != nil {
		fail(w, 422, err)
		return
	}
	respond(w, 200, object{"detected": n})
}
func (a *App) pause(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Paused *bool `json:"paused"`
	}
	if !decode(w, r, &p) {
		return
	}
	if p.Paused == nil {
		fail(w, 400, errors.New("需要队列状态"))
		return
	}
	if !a.configured.TryLock() {
		fail(w, 409, errors.New("请等待维护操作结束"))
		return
	}
	defer a.configured.Unlock()
	select {
	case <-a.Changed:
		fail(w, 409, errors.New("服务正在重载"))
		return
	default:
	}
	a.queue.Pause(*p.Paused)
	respond(w, 200, object{"paused": a.queue.Paused()})
}
func (a *App) retry(w http.ResponseWriter, r *http.Request) {
	id := recordID(w, r)
	if id == 0 {
		return
	}
	if err := a.db.Retry(r.Context(), id); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			fail(w, 500, err)
			return
		}
		fail(w, 409, errors.New("只能重试失败任务或已识别但尚未入库的待确认任务。若有未完成的文件操作，请检查原媒体库后重启服务。"))
		return
	}
	a.queue.Wake()
	respond(w, 200, object{"ok": true})
}
