package scheduler

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"mediaflow/internal/transfer"
	"strings"
)

func (s *Scheduler) PlanLibrary(ctx context.Context, req transfer.LibraryRequest) (transfer.LibraryPlan, error) {
	if req.Action == transfer.UpgradeArt {
		return s.engine.PlanArtwork(ctx, s.db, req, s.fetchImages)
	}
	if req.Action != transfer.Rebind {
		return s.engine.PlanLibrary(ctx, s.db, req)
	}
	var plan transfer.LibraryPlan
	if err := req.Validate(); err != nil {
		return plan, err
	}
	old := req
	old.Action = transfer.UndoBatch
	old.Version = ""
	old.Confirm = false
	plan, err := s.engine.PlanLibrary(ctx, s.db, old)
	if err != nil {
		return plan, err
	}
	if len(plan.Items) > 500 {
		return plan, errors.New("重新整理每批最多 500 条")
	}
	selected := map[string]int64{}
	if s.cfg.WebUI() {
		poll, e := s.Sync(ctx, nil, true, false)
		if e != nil {
			return plan, e
		}
		for _, src := range append(poll.Files, poll.Filtered...) {
			selected[strings.ToLower(src.Path)] = src.Size
		}
	}
	seen := map[string]bool{}
	for i, line := range plan.Items {
		if line.MissingVideo || s.cfg.WebUI() && selected[strings.ToLower(line.Record.Source)] != line.Record.Size {
			return plan, errors.New("原视频缺失或下载未完成、未勾选")
		}
		path, e := s.engine.RebindItem(ctx, s.db, line, req, s.prepareRepair, false, nil)
		if e != nil {
			return plan, fmt.Errorf("任务 %d: %w", line.Record.ID, e)
		}
		if seen[strings.ToLower(path)] {
			return plan, errors.New("同一季多个版本指向同一新目标")
		}
		seen[strings.ToLower(path)] = true
		plan.Items[i].NextTarget = path
	}
	version := req.Version
	req.Version = ""
	req.Confirm = false
	raw, err := json.Marshal([]any{req, plan})
	if err != nil {
		return plan, err
	}
	plan.Version = fmt.Sprintf("%x", sha256.Sum256(raw))
	if version != "" && version != plan.Version {
		return plan, errors.New("重新整理计划已变化，请重新预览")
	}
	return plan, nil
}
