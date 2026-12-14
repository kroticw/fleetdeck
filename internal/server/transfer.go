package server

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
)

type TransferFunc func(context.Context, string, orchestrator.TransferRequest) (orchestrator.TransferView, error)

func (d Deps) handleTransfer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	d, ok := d.forFleet(w, r)
	if !ok {
		return
	}
	if d.Transfer == nil || d.BoardDir == "" {
		unavailable(w, "session transfer")
		return
	}
	id := r.PathValue("id")
	var req orchestrator.TransferRequest
	if r.Method == http.MethodPost && !decodeBodyLimit(w, r, &req, 128<<10) {
		return
	}
	if id == "" {
		if req.Kind == "card" {
			path, err := confineToBoard(d.BoardDir, req.Card)
			root, rootErr := filepath.EvalSymlinks(d.BoardDir)
			if err != nil || rootErr != nil || filepath.Dir(path) != board.CardsDir(root) || filepath.Ext(path) != ".md" {
				fail(w, http.StatusForbidden, "invalid card path")
				return
			}
			req.Card = path
		} else if req.Card != "" {
			fail(w, http.StatusBadRequest, "unexpected card")
			return
		}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Minute)
	defer cancel()
	v, err := d.Transfer(ctx, id, req)
	if errors.Is(err, executor.ErrConflict) && v.ID != "" {
		writeJSON(w, http.StatusConflict, v)
		return
	}
	if err != nil {
		code := http.StatusConflict
		if errors.Is(err, orchestrator.ErrBadRequest) {
			code = http.StatusBadRequest
		}
		if errors.Is(err, board.ErrStale) {
			code = http.StatusConflict
		}
		fail(w, code, err.Error())
		return
	}
	if v.State == "sent" {
		d.changed()
	}
	writeJSON(w, http.StatusOK, v)
}
