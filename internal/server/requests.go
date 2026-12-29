package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/executor"
)

// handleSessionRequests lists what a session is waiting on: approvals and
// questions, as the runtime describes them, never raw JSON-RPC.
func (d Deps) handleSessionRequests(w http.ResponseWriter, r *http.Request) {
	if d.SessionRequests == nil {
		unavailable(w, "Codex")
		return
	}
	if d.OperatorPID > 0 && d.callerPID(r) != d.OperatorPID {
		if id, _, _ := executor.ParseKey(r.PathValue("id")); id == executor.Antigravity || id == executor.Junie {
			fail(w, http.StatusForbidden, "only the owning window can inspect session requests")
			return
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	list, err := d.SessionRequests(r.Context(), r.PathValue("id"))
	if err != nil {
		requestFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleRespondRequest answers one request with the operator's explicit
// choice. The body is only a token and the answer; nothing else is passed on.
func (d Deps) handleRespondRequest(w http.ResponseWriter, r *http.Request) {
	if d.RespondRequest == nil {
		unavailable(w, "Codex")
		return
	}
	if id, _, _ := executor.ParseKey(r.PathValue("id")); (id == executor.Antigravity || id == executor.Junie) && (d.OperatorPID < 1 || d.callerPID(r) != d.OperatorPID) {
		fail(w, http.StatusForbidden, "only the owning window can answer session requests")
		return
	}
	var a codexruntime.Answer
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&a); err != nil || a.Token == "" {
		fail(w, http.StatusBadRequest, "an answer needs a request token and a decision or answers")
		return
	}
	if err := d.RespondRequest(r.Context(), r.PathValue("id"), a); err != nil {
		requestFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func requestFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, executor.ErrUnsupported):
		fail(w, http.StatusNotFound, "this session has no requests to answer here")
	case errors.Is(err, executor.ErrConflict):
		fail(w, http.StatusConflict, "this request was already answered or replaced; reload the requests")
	case errors.Is(err, codexruntime.ErrInvalidFrame):
		fail(w, http.StatusBadRequest, "this answer does not fit the request")
	case errors.Is(err, codexruntime.ErrReplyUnknown):
		fail(w, http.StatusBadGateway, "the answer may have reached the session; do not answer again, reload the requests")
	default:
		fail(w, http.StatusBadGateway, err.Error())
	}
}

// handleHandOver is the window saying this panel is being replaced, not
// closed.
func (d Deps) handleHandOver(w http.ResponseWriter, _ *http.Request) {
	if d.HandOver == nil {
		unavailable(w, "a handover")
		return
	}
	d.HandOver()
	w.WriteHeader(http.StatusNoContent)
}

func (d Deps) handleConversation(w http.ResponseWriter, r *http.Request) {
	provider, key, parseErr := executor.ParseKey(r.PathValue("id"))
	id := string(key)
	if parseErr != nil || d.Conversation == nil {
		unavailable(w, "session chat")
		return
	}
	if d.OperatorPID < 1 || d.callerPID(r) != d.OperatorPID {
		fail(w, http.StatusForbidden, "only the owning window can access this conversation")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		query := r.URL.Query()
		page, err := d.Conversation(r.Context(), id, query.Get("cursor"))
		if err != nil {
			requestFailure(w, err)
			return
		}
		page.Controls = d.enrichControlsWithQueue(id, page.Controls)
		if query.Has("cursor") {
			writeJSON(w, http.StatusOK, page)
		} else {
			writeJSON(w, http.StatusOK, page.Entries)
		}
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, HEAD, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var q executor.ChatAction
	limit := int64(128 << 10)
	if provider == executor.Antigravity || d.SessionChat != nil {
		limit = 9 << 20 // 6 MiB expands to 8 MiB in base64, plus the envelope.
	}
	if !decodeBodyLimit(w, r, &q, limit) {
		return
	}
	if provider == executor.Codex && executor.ValidateChatImages(q.Images) != nil {
		fail(w, http.StatusBadRequest, executor.ErrChatImages.Error())
		return
	}
	rich := q.Model != "" || q.Effort != "" || q.Permission != "" || len(q.Images) > 0
	if rich && q.Interrupt {
		fail(w, http.StatusBadRequest, "invalid chat action")
		return
	}
	if rich && d.SessionChat == nil && (provider != executor.Antigravity || d.AntigravityChat == nil) {
		fail(w, http.StatusBadRequest, "invalid chat action")
		return
	}
	if q.Mode == "queue" && d.SessionQueue != nil && !q.Interrupt {
		if _, err := d.SessionQueue.Enqueue(id, q); err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		d.publishQueueUpdate(id)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var err error
	switch {
	case d.SessionChat != nil && !q.Interrupt:
		if _, ok := d.forFleet(w, r); !ok {
			return
		}
		err = d.SessionChat(r.Context(), r.URL.Query().Get(fleetParam), key, q)
		if errors.Is(err, executor.ErrUnsupported) {
			fail(w, http.StatusBadRequest, "this command, model or attachment is unavailable in this session")
			return
		}
	case provider == executor.Antigravity && !q.Interrupt && d.AntigravityChat != nil:
		if _, ok := d.forFleet(w, r); !ok {
			return
		}
		err = d.AntigravityChat(r.Context(), key, q)
		if errors.Is(err, executor.ErrUnsupported) {
			fail(w, http.StatusBadRequest, "this command, model or attachment is unavailable in this session")
			return
		}
	case q.Interrupt && q.Text == "" && d.InterruptTurn != nil:
		err = d.InterruptTurn(r.Context(), id)
	case !q.Interrupt && q.Text != "":
		fleet, ok := d.forFleet(w, r)
		if !ok {
			return
		}
		if fleet.SendToSession == nil {
			unavailable(w, "sending messages")
			return
		}
		err = fleet.SendToSession(r.Context(), id, q.Text)
	default:
		fail(w, http.StatusBadRequest, "expected a message or interruption")
		return
	}
	if err != nil {
		if errors.Is(err, executor.ErrConflict) {
			fail(w, http.StatusConflict, "the session is busy or this turn has ended")
			return
		}
		requestFailure(w, err)
		return
	}
	d.changed()
	w.WriteHeader(http.StatusNoContent)
}
