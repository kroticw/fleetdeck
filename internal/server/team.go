package server

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/team"
)

type TeamFunc func(context.Context, team.Request) (team.Reply, error)

func (d Deps) callerPID(r *http.Request) int {
	local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok || d.TeamPID == nil {
		return 0
	}
	return d.TeamPID(r.Context(), r.RemoteAddr, local.String())
}

func (d Deps) handleTeam(w http.ResponseWriter, r *http.Request) {
	d, ok := d.forFleet(w, r)
	if !ok {
		return
	}
	if d.Team == nil || d.BoardDir == "" {
		unavailable(w, "card participants")
		return
	}
	var q team.Request
	if !decodeBodyLimit(w, r, &q, 64<<10) {
		return
	}
	if (q.Action == "delegate" || q.Action == "wait") && strings.HasPrefix(q.Owner, "codex:") {
		fail(w, http.StatusForbidden, "use the assigned Codex thread tools")
		return
	}
	if q.Card == "" || filepath.Base(q.Card) != q.Card {
		fail(w, http.StatusBadRequest, "invalid card ID")
		return
	}
	pid := d.callerPID(r)
	allowed := false
	switch q.Action {
	case "context", "delegate", "wait", "report", "ask":
		allowed = pid > 0 && d.TeamAgent != nil && d.TeamAgent(r.Context(), pid, q)
	case "send":
		allowed = pid > 0 && (pid == d.OperatorPID || (d.TeamAgent != nil && d.TeamAgent(r.Context(), pid, q)))
	case "allow", "deny", "stopWorker", "stop", "retry", "resend", "resume", "spawn", "diff", "integrate", "resumeTeam", "prune":
		allowed = pid > 0 && pid == d.OperatorPID
	}
	if !allowed {
		fail(w, http.StatusForbidden, "this action requires the owning window or assigned session")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	reply, err := d.Team(ctx, q)
	if err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	if q.Action != "context" && q.Action != "wait" && q.Action != "show" {
		d.changed()
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, reply)
}

// LinkedContext only returns paths the panel's document reader accepts.
// A helper can request a fresh list without receiving the owner's transcript.
func LinkedContext(c board.Card, roots []string) string {
	var paths []string
	if len(c.Links) > 0 {
		walkDocs(roots, func(_, path, rel string) {
			stem := strings.TrimSuffix(rel, filepath.Ext(rel))
			if slices.Contains(c.Links, stem) || slices.Contains(c.Links, filepath.Base(stem)) || slices.Contains(c.Links, rel) {
				paths = append(paths, path)
			}
		})
	}
	if len(paths) == 0 {
		return c.Body
	}
	return c.Body + "\n\nLinked files:\n" + strings.Join(paths, "\n")
}
