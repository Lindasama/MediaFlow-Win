package server

import (
	"encoding/hex"
	"errors"
	"net/http"
	"os"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

func (a *App) exclusions(w http.ResponseWriter, r *http.Request) {
	items, err := a.db.Exclusions(r.Context())
	if err != nil {
		fail(w, 500, err)
		return
	}
	respond(w, 200, object{"items": items})
}

func validateRestore(ids []string) error {
	if len(ids) < 1 || len(ids) > 500 {
		return errors.New("每次请选择 1 至 500 个文件")
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if len(id) != 64 || seen[id] {
			return database.ErrExclusionChanged
		}
		if _, err := hex.DecodeString(id); err != nil {
			return database.ErrExclusionChanged
		}
		seen[id] = true
	}
	return nil
}

func (a *App) restoreExclusions(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []string `json:"ids"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := validateRestore(req.IDs); err != nil {
		fail(w, 400, err)
		return
	}
	if err := a.db.RestoreExclusions(r.Context(), req.IDs); err != nil {
		fail(w, 409, err)
		return
	}
	respond(w, 200, object{"restored": len(req.IDs)})
}

// The source must still be readable and unchanged when an exception is used.
// In particular, never interpret a missing file or a new link as a filter.
func verifyRestoreSource(src database.Source) error {
	path, err := parser.ReadPath(src.Path)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() != src.Size {
		return errors.New("待恢复的源文件类型或大小已变化，请重新扫描")
	}
	return nil
}
