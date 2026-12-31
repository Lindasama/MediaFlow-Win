package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/emby"
)

func (a *App) checkEmby(w http.ResponseWriter, r *http.Request) {
	var input struct {
		URL     string            `json:"emby_url"`
		Key     string            `json:"emby_api_key"`
		Prefix  string            `json:"emby_path_prefix"`
		Target  string            `json:"target_type"`
		NAS     string            `json:"nas_unc_root"`
		Local   string            `json:"local_root"`
		Layout  string            `json:"library_layout"`
		Targets map[string]string `json:"library_targets"`
	}
	if !decode(w, r, &input) {
		return
	}
	if _, loaded := a.diagnosing.LoadOrStore("emby", true); loaded {
		fail(w, 409, errors.New("正在检查 Emby，请稍后再试"))
		return
	}
	defer a.diagnosing.Delete("emby")
	cfg := config.Config{EmbyURL: strings.TrimSpace(input.URL), EmbyKey: input.Key, EmbyPathPrefix: strings.TrimSpace(input.Prefix), TargetType: input.Target, NASRoot: input.NAS, LocalRoot: input.Local, Layout: input.Layout, Targets: input.Targets}
	if cfg.Destination() == "" || cfg.EmbyURL == "" || strings.TrimSpace(input.Key) == "" {
		fail(w, 400, errors.New("请填写媒体库目标、Emby 服务地址和 API Key"))
		return
	}
	c, err := emby.New(cfg)
	if err != nil {
		fail(w, 400, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	locations, err := c.Diagnose(ctx)
	if err != nil {
		fail(w, 502, err)
		return
	}
	respond(w, 200, object{"locations": locations})
}

func (a *App) refreshEmby(w http.ResponseWriter, r *http.Request) {
	id := recordID(w, r)
	if id == 0 {
		return
	}
	var in struct{}
	if !decode(w, r, &in) {
		return
	}
	if err := a.queue.RefreshEmby(r.Context(), id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 404, errors.New("入库记录不存在"))
			return
		}
		fail(w, 409, err)
		return
	}
	respond(w, 202, object{"queued": true})
}
