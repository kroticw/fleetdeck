package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/kroticw/fleetdeck/internal/chathub"
	"github.com/kroticw/fleetdeck/internal/executor"
)

func (d Deps) requireOperatorWindow(w http.ResponseWriter, r *http.Request) bool {
	if d.OperatorPID < 1 || d.callerPID(r) != d.OperatorPID {
		fail(w, http.StatusForbidden, "only the owning window can access this session surface")
		return false
	}
	return true
}

func (d Deps) enrichControlsWithQueue(session string, ctrl *executor.ChatControls) *executor.ChatControls {
	if d.SessionQueue == nil {
		return ctrl
	}
	items, paused := d.SessionQueue.Snapshot(session)
	if ctrl == nil {
		if len(items) == 0 && !paused {
			return nil
		}
		ctrl = &executor.ChatControls{CanQueue: true}
	} else {
		clone := *ctrl
		clone.CanQueue = true
		ctrl = &clone
	}
	ctrl.Queue = items
	ctrl.QueuePaused = paused
	return ctrl
}

func (d Deps) publishQueueUpdate(session string) {
	if d.ChatBroker == nil || d.SessionQueue == nil {
		return
	}
	items, paused := d.SessionQueue.Snapshot(session)
	if items == nil {
		items = []executor.QueuedItem{}
	}
	d.ChatBroker.Publish(chathub.SessionTopic(session), chathub.Event{
		Kind:    "queue_updated",
		Session: session,
		Queue:   items,
		Paused:  paused,
	})
}

// handleChatWS streams sequenced chat events (snapshot, text_delta, entry_upsert,
// requests_updated, controls_updated, queue_updated, view_changed) for one session.
func (d Deps) handleChatWS(w http.ResponseWriter, r *http.Request) {
	if d.ChatBroker == nil || d.Conversation == nil {
		unavailable(w, "session chat stream")
		return
	}
	if !originAllowed(r) {
		refuseForeignOrigin(w)
		return
	}
	if !d.requireOperatorWindow(w, r) {
		return
	}
	provider, key, err := executor.ParseKey(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid session key")
		return
	}
	id := string(key)
	var afterSeq uint64
	if rawAfter := r.URL.Query().Get("after"); rawAfter != "" {
		if parsed, pErr := strconv.ParseUint(rawAfter, 10, 64); pErr == nil {
			afterSeq = parsed
		}
	}

	replay, curSeq, needSnap, stream, cancelSub := d.ChatBroker.Subscribe(chathub.SessionTopic(id), afterSeq)
	defer cancelSub()

	buildSnap := func(seq uint64) (chathub.Event, string, error) {
		page, hErr := d.Conversation(r.Context(), id, "")
		if hErr != nil {
			return chathub.Event{}, "", hErr
		}
		var reqs []executor.PendingRequest
		if d.SessionRequests != nil {
			if pending, rErr := d.SessionRequests(r.Context(), id); rErr == nil {
				reqs = pending
			}
		}
		var queueItems []executor.QueuedItem
		var queuePaused bool
		if d.SessionQueue != nil {
			queueItems, queuePaused = d.SessionQueue.Snapshot(id)
		}
		ctrl := d.enrichControlsWithQueue(id, page.Controls)
		ev := chathub.Event{
			Seq:      seq,
			Kind:     "snapshot",
			Session:  id,
			Entries:  page.Entries,
			Next:     page.Next,
			Controls: ctrl,
			Requests: reqs,
			Queue:    queueItems,
			Paused:   queuePaused,
		}
		rawDigest, _ := json.Marshal(struct {
			Next string
			E    []executor.Entry          `json:"e"`
			W    bool                      `json:"w"`
			M    string                    `json:"m"`
			R    []executor.PendingRequest `json:"r"`
		}{Next: page.Next, E: page.Entries, W: ctrl != nil && ctrl.Working, M: func() string {
			if ctrl != nil {
				return ctrl.Model + ":" + ctrl.Effort
			}
			return ""
		}(), R: reqs})
		return ev, string(rawDigest), nil
	}

	var initial chathub.Event
	var lastDigest string
	// Live deltas are connection-local and cannot be replayed.
	incremental := provider == executor.Codex && d.CodexLive != nil
	if incremental {
		needSnap = true
	}
	if needSnap {
		var hErr error
		initial, lastDigest, hErr = buildSnap(curSeq)
		if hErr != nil {
			requestFailure(w, hErr)
			return
		}
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go readOnly(ctx, cancel, conn)

	writeEvent := func(ev chathub.Event) bool {
		wCtx, stop := context.WithTimeout(ctx, writeTimeout)
		defer stop()
		return wsjson.Write(wCtx, conn, ev) == nil
	}

	if needSnap {
		if !writeEvent(initial) {
			return
		}
	} else {
		for _, ev := range replay {
			if !writeEvent(ev) {
				return
			}
		}
	}

	// Poll external runtimes (e.g. codexruntime / daemon PTY) smoothly while a
	// client has this chat open, emitting a frame only when state or deltas change.
	liveTick := time.NewTicker(280 * time.Millisecond)
	defer liveTick.Stop()

	lastSeq := curSeq
	var liveDigest string
	wasWorking := initial.Controls != nil && initial.Controls.Working
	offline := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-liveTick.C:
			if incremental {
				live, liveErr := d.CodexLive(ctx, key)
				if liveErr != nil {
					if !offline && !writeEvent(chathub.Event{Kind: "offline", Seq: lastSeq, Session: id}) {
						return
					}
					if !offline {
						liveTick.Reset(2 * time.Second)
					}
					offline = true
					continue
				}
				working := live.Controls != nil && live.Controls.Working
				reload := offline || wasWorking && !working
				if offline {
					liveTick.Reset(280 * time.Millisecond)
				}
				offline, wasWorking = false, working
				if !reload {
					raw, _ := json.Marshal(live)
					if string(raw) != liveDigest {
						liveDigest = string(raw)
						if !writeEvent(chathub.Event{Kind: "live", Seq: lastSeq, Session: id, Controls: live.Controls, Entries: live.Entries}) {
							return
						}
					}
					continue
				}
				liveDigest, lastDigest = "", ""
			}
			snap, digest, sErr := buildSnap(lastSeq)
			if sErr != nil || digest == lastDigest {
				continue
			}
			lastDigest = digest
			if !writeEvent(snap) {
				return
			}
		case ev := <-stream:
			if ev.Seq <= lastSeq {
				continue
			}
			lastSeq = ev.Seq
			if ev.Kind == "refresh" {
				snap, digest, sErr := buildSnap(lastSeq)
				if sErr == nil {
					lastDigest = digest
					wasWorking = snap.Controls != nil && snap.Controls.Working
					liveDigest = ""
					if !writeEvent(snap) {
						return
					}
					continue
				}
			}
			if !writeEvent(ev) {
				return
			}
		}
	}
}

// handleTeamWS streams Card Team participant updates and multi-turn Team Bus events.
func (d Deps) handleTeamWS(w http.ResponseWriter, r *http.Request) {
	if d.ChatBroker == nil {
		unavailable(w, "card team stream")
		return
	}
	if !originAllowed(r) {
		refuseForeignOrigin(w)
		return
	}
	if !d.requireOperatorWindow(w, r) {
		return
	}
	fd, ok := d.forFleet(w, r)
	if !ok {
		return
	}
	cardID := r.PathValue("cardId")
	if cardID == "" {
		fail(w, http.StatusBadRequest, "missing card id")
		return
	}
	var afterSeq uint64
	if rawAfter := r.URL.Query().Get("after"); rawAfter != "" {
		if parsed, pErr := strconv.ParseUint(rawAfter, 10, 64); pErr == nil {
			afterSeq = parsed
		}
	}
	topic := chathub.TeamTopic(fd.BoardDir, cardID)
	replay, curSeq, needSnap, stream, cancelSub := d.ChatBroker.Subscribe(topic, afterSeq)
	defer cancelSub()

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go readOnly(ctx, cancel, conn)

	writeEvent := func(ev chathub.Event) bool {
		wCtx, stop := context.WithTimeout(ctx, writeTimeout)
		defer stop()
		return wsjson.Write(wCtx, conn, ev) == nil
	}

	if needSnap {
		var teamSnap any
		if d.TeamView != nil && fd.BoardDir != "" {
			teamSnap = d.TeamView(fd.BoardDir, cardID)
		}
		if !writeEvent(chathub.Event{
			Seq:    curSeq,
			Kind:   "snapshot",
			CardID: cardID,
			Team:   teamSnap,
		}) {
			return
		}
	} else {
		for _, ev := range replay {
			if !writeEvent(ev) {
				return
			}
		}
	}

	lastSeq := curSeq
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-stream:
			if ev.Seq <= lastSeq {
				continue
			}
			lastSeq = ev.Seq
			if !writeEvent(ev) {
				return
			}
		}
	}
}

// handleSwitchView transitions a session between native chat and PTY terminal views.
func (d Deps) handleSwitchView(w http.ResponseWriter, r *http.Request) {
	if d.SwitchSessionView == nil {
		unavailable(w, "switching session views")
		return
	}
	if !d.requireOperatorWindow(w, r) {
		return
	}
	_, key, err := executor.ParseKey(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid session key")
		return
	}
	var body struct {
		Mode      string `json:"mode"`
		Interrupt bool   `json:"interrupt"`
	}
	if !decodeBodyLimit(w, r, &body, 4<<10) {
		return
	}
	if body.Mode != "chat" && body.Mode != "terminal" {
		fail(w, http.StatusBadRequest, "mode must be chat or terminal")
		return
	}
	id := string(key)
	if err := d.SwitchSessionView(r.Context(), id, body.Mode, body.Interrupt); err != nil {
		switch {
		case errors.Is(err, executor.ErrConflict):
			fail(w, http.StatusConflict, "session has an active turn or pending approval; confirm interrupt to switch views")
		case errors.Is(err, executor.ErrNotResumable):
			fail(w, http.StatusConflict, "session cannot switch views until its first conversation ID is established")
		case errors.Is(err, executor.ErrUnsupported):
			fail(w, http.StatusBadRequest, "this session does not support switching views")
		default:
			requestFailure(w, err)
		}
		return
	}
	if d.ChatBroker != nil {
		d.ChatBroker.Publish(chathub.SessionTopic(id), chathub.Event{
			Kind:     "view_changed",
			Session:  id,
			ViewMode: body.Mode,
		})
	}
	d.changed()
	w.WriteHeader(http.StatusNoContent)
}

// handleSessionQueue mutates a session's follow-up message queue.
func (d Deps) handleSessionQueue(w http.ResponseWriter, r *http.Request) {
	if d.SessionQueue == nil {
		unavailable(w, "session queue")
		return
	}
	if !d.requireOperatorWindow(w, r) {
		return
	}
	provider, key, err := executor.ParseKey(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid session key")
		return
	}
	id := string(key)
	var body struct {
		Action   string               `json:"action"`
		ID       string               `json:"id,omitempty"`
		Text     string               `json:"text,omitempty"`
		ClientID string               `json:"clientId,omitempty"`
		Target   string               `json:"target,omitempty"`
		Mentions []string             `json:"mentions,omitempty"`
		Images   []executor.ChatImage `json:"images,omitempty"`
	}
	if !decodeBodyLimit(w, r, &body, 9<<20) {
		return
	}
	switch body.Action {
	case "enqueue":
		if provider == executor.Codex && executor.ValidateChatImages(body.Images) != nil {
			fail(w, http.StatusBadRequest, executor.ErrChatImages.Error())
			return
		}
		if _, err := d.SessionQueue.Enqueue(id, executor.ChatAction{
			ClientID: body.ClientID,
			Text:     body.Text,
			Target:   body.Target,
			Mentions: body.Mentions,
			Images:   body.Images,
		}); err != nil {
			if errors.Is(err, chathub.ErrQueueFull) {
				fail(w, http.StatusConflict, err.Error())
				return
			}
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
	case "remove":
		if err := d.SessionQueue.Remove(id, body.ID); err != nil {
			fail(w, http.StatusNotFound, err.Error())
			return
		}
	case "edit":
		if _, err := d.SessionQueue.Edit(id, body.ID, body.Text); err != nil {
			if errors.Is(err, chathub.ErrQueueItemGone) {
				fail(w, http.StatusNotFound, err.Error())
				return
			}
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
	case "pause":
		d.SessionQueue.Pause(id)
	case "resume":
		d.SessionQueue.Resume(id)
		if d.DrainSessionQueue != nil {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				d.DrainSessionQueue(ctx, id)
			}()
		}
	case "clear":
		d.SessionQueue.Clear(id)
	default:
		fail(w, http.StatusBadRequest, "unknown queue action")
		return
	}
	d.publishQueueUpdate(id)
	items, paused := d.SessionQueue.Snapshot(id)
	if items == nil {
		items = []executor.QueuedItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"queue":       items,
		"queuePaused": paused,
	})
}

// handleToolOutput fetches full redacted stdout/stderr of one tool call on demand.
func (d Deps) handleToolOutput(w http.ResponseWriter, r *http.Request) {
	if d.ToolOutput == nil {
		unavailable(w, "tool output inspection")
		return
	}
	if !d.requireOperatorWindow(w, r) {
		return
	}
	_, key, err := executor.ParseKey(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid session key")
		return
	}
	itemID := r.PathValue("itemId")
	if itemID == "" {
		fail(w, http.StatusBadRequest, "missing tool item id")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	out, err := d.ToolOutput(r.Context(), string(key), itemID)
	if err != nil {
		requestFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"output": out})
}

// handleSessionFiles searches tracked and untracked files in the session's worktree
// for @file autocomplete in the chat composer.
func (d Deps) handleSessionFiles(w http.ResponseWriter, r *http.Request) {
	if d.SessionFiles == nil {
		unavailable(w, "session file autocomplete")
		return
	}
	if !d.requireOperatorWindow(w, r) {
		return
	}
	_, key, err := executor.ParseKey(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid session key")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	files, err := d.SessionFiles(r.Context(), string(key), r.URL.Query().Get("q"))
	if err != nil {
		requestFailure(w, err)
		return
	}
	if files == nil {
		files = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}
