package server

import (
	"context"
	"net/http"
	"time"
)

// External replies are private and deliberately carry no terminal capability.
func (d Deps) handleExternal(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	read := d.External
	if r.URL.Query().Get("scope") == "all" {
		read = d.CodexLibrary
	}
	if read == nil {
		unavailable(w, "external Codex sessions")
		return
	}
	if r.Method == http.MethodPost {
		fail(w, http.StatusConflict, "ownership_unverified")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	result, err := read(ctx, r.PathValue("ref"), r.URL.Query().Get("cursor"))
	if err != nil {
		fail(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}
