package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/kroticw/fleetdeck/internal/chathub"
	"github.com/kroticw/fleetdeck/internal/executor"
)

func TestChatWebSocketStreamsSnapshotAndDeltasForOperatorOnly(t *testing.T) {
	d, _ := testDeps()
	d.OperatorPID = 77
	caller := 77
	d.TeamPID = func(context.Context, string, string) int { return caller }
	d.ChatBroker = chathub.NewBroker()
	d.SessionQueue = chathub.NewQueueManager()
	d.Conversation = func(_ context.Context, _, _ string) (executor.HistoryPage, error) {
		return executor.HistoryPage{
			Next: "older", Controls: &executor.ChatControls{Model: "sonnet", ViewMode: "chat", CanSwitchView: true},
			Entries: []executor.Entry{{ID: "e1", Role: "assistant", Text: "initial"}},
		}, nil
	}

	srv := httptest.NewServer(New(d))
	defer srv.Close()

	// Non-operator PID is rejected with 403 before upgrade.
	caller = 99
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/sessions/abcdef12/chat"
	if _, resp, err := websocket.Dial(t.Context(), wsURL, nil); err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign process, got err=%v resp=%v", err, resp)
	}

	// Operator PID upgrades and receives initial snapshot followed by live delta.
	caller = 77
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()

	var snap chathub.Event
	if err := wsjson.Read(ctx, conn, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Next != "older" || snap.Kind != "snapshot" || len(snap.Entries) != 1 || snap.Controls == nil || snap.Controls.Model != "sonnet" {
		t.Fatalf("unexpected initial snapshot: %+v", snap)
	}

	d.ChatBroker.Publish(chathub.SessionTopic("abcdef12"), chathub.Event{
		Kind:   "text_delta",
		ItemID: "e2",
		Delta:  "streaming chunk",
	})
	var live chathub.Event
	if err := wsjson.Read(ctx, conn, &live); err != nil {
		t.Fatal(err)
	}
	if live.Kind != "text_delta" || live.Delta != "streaming chunk" || live.Seq != 1 {
		t.Fatalf("unexpected live ws event: %+v", live)
	}
}

func TestViewSwitchQueueToolOutputAndFileAutocompleteRoutes(t *testing.T) {
	d, _ := testDeps()
	d.OperatorPID = 55
	d.TeamPID = func(context.Context, string, string) int { return 55 }
	d.ChatBroker = chathub.NewBroker()
	d.SessionQueue = chathub.NewQueueManager()

	var switchedMode string
	d.SwitchSessionView = func(_ context.Context, id, mode string, interrupt bool) error {
		if id == "abcdef12" && !interrupt {
			return executor.ErrConflict
		}
		switchedMode = mode
		return nil
	}
	d.ToolOutput = func(_ context.Context, id, itemID string) (string, error) {
		return "full output for " + id + "/" + itemID, nil
	}
	d.SessionFiles = func(_ context.Context, _, q string) ([]string, error) {
		return []string{"internal/" + q + ".go"}, nil
	}

	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, &net.TCPAddr{Port: 1234}))
		rec := httptest.NewRecorder()
		New(d).ServeHTTP(rec, req)
		return rec
	}

	// 1. View switch conflict when busy without interrupt=true, then 204 with interrupt=true.
	if rec := call(http.MethodPost, "/api/sessions/abcdef12/view", `{"mode":"terminal"}`); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on busy view switch, got %d", rec.Code)
	}
	if rec := call(http.MethodPost, "/api/sessions/abcdef12/view", `{"mode":"terminal","interrupt":true}`); rec.Code != http.StatusNoContent || switchedMode != "terminal" {
		t.Fatalf("expected 204 view switch, got %d mode=%q", rec.Code, switchedMode)
	}

	if rec := call(http.MethodPost, "/api/sessions/codex:12345678-1234-1234-1234-123456789abc/queue", `{"action":"enqueue","text":"x","images":[{"mimeType":"image/png","data":"eA=="}]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid image queued: %d", rec.Code)
	}
	// 2. Queue enqueue, edit, pause, and remove.
	rec := call(http.MethodPost, "/api/sessions/abcdef12/queue", `{"action":"enqueue","clientId":"q1","text":"follow up"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "follow up") {
		t.Fatalf("enqueue failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodPost, "/api/sessions/abcdef12/queue", `{"action":"edit","id":"q1","text":"updated follow up"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "updated follow up") {
		t.Fatalf("edit failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodPost, "/api/sessions/abcdef12/queue", `{"action":"remove","id":"q1"}`)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "updated follow up") {
		t.Fatalf("remove failed: %d %s", rec.Code, rec.Body.String())
	}

	// 3. Tool output & file autocomplete.
	rec = call(http.MethodGet, "/api/sessions/abcdef12/conversation/items/tool-9/output", "")
	var outResp map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &outResp)
	if rec.Code != http.StatusOK || outResp["output"] != "full output for abcdef12/tool-9" {
		t.Fatalf("tool output failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodGet, "/api/sessions/abcdef12/files?q=server", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "internal/server.go") {
		t.Fatalf("files autocomplete failed: %d %s", rec.Code, rec.Body.String())
	}
}

func TestCodexStreamDoesNotPollHistory(t *testing.T) {
	d, _ := testDeps()
	d.OperatorPID = 77
	d.TeamPID = func(context.Context, string, string) int { return 77 }
	d.ChatBroker = chathub.NewBroker()
	var reads atomic.Int32
	d.Conversation = func(context.Context, string, string) (executor.HistoryPage, error) {
		reads.Add(1)
		return executor.HistoryPage{Next: "old", Controls: &executor.ChatControls{}}, nil
	}
	d.ChatLive = func(context.Context, executor.Key) (executor.HistoryPage, error) {
		return executor.HistoryPage{Entries: []executor.Entry{{ID: "answer", Text: "hello"}}, Controls: &executor.ChatControls{Working: true}}, nil
	}
	srv := httptest.NewServer(New(d))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/sessions/codex:12345678-1234-1234-1234-123456789abc/chat", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()
	for _, kind := range []string{"snapshot", "live"} {
		var ev chathub.Event
		if err := wsjson.Read(ctx, conn, &ev); err != nil || ev.Kind != kind {
			t.Fatalf("%v %+v", err, ev)
		}
		if kind == "live" && (len(ev.Entries) != 1 || ev.Entries[0].Text != "hello" || reads.Load() != 1) {
			t.Fatalf("history reads=%d live=%+v", reads.Load(), ev)
		}
	}
}

func TestChatSocketReplaysLastFragmentWithoutResending(t *testing.T) {
	d, _ := testDeps()
	d.OperatorPID = 77
	d.TeamPID = func(context.Context, string, string) int { return 77 }
	d.ChatBroker = chathub.NewBroker()
	d.Conversation = func(context.Context, string, string) (executor.HistoryPage, error) {
		return executor.HistoryPage{}, nil
	}
	var step atomic.Int32
	d.ChatLive = func(context.Context, executor.Key) (executor.HistoryPage, error) {
		text := "a"
		if step.Load() > 0 {
			text = "ab"
		}
		return executor.HistoryPage{Controls: &executor.ChatControls{Working: true}, Entries: []executor.Entry{{ID: "reply", Role: "assistant", Streaming: true, Text: text}}}, nil
	}
	srv := httptest.NewServer(New(d))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	topic := chathub.SessionTopic("abcdef12")
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/sessions/abcdef12/chat"
	open := func(suffix string) *websocket.Conn {
		conn, _, err := websocket.Dial(ctx, url+suffix, nil)
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}
	receive := func(c *websocket.Conn) chathub.Event {
		var ev chathub.Event
		if err := wsjson.Read(ctx, c, &ev); err != nil {
			t.Fatal(err)
		}
		return ev
	}
	first := open("")
	defer func() { _ = first.CloseNow() }()
	if receive(first).Kind != "snapshot" {
		t.Fatal("missing snapshot")
	}
	live := receive(first)
	if live.Seq != 1 || len(live.Entries) != 1 {
		t.Fatal("missing first entry")
	}
	step.Store(1)
	d.ChatBroker.Signal(topic)
	fragment := receive(first)
	if fragment.Seq != 2 || len(fragment.Updates) != 1 {
		t.Fatalf("missing live delta: %+v", fragment)
	}
	second := open("?after=1")
	defer func() { _ = second.CloseNow() }()
	replay := receive(second)
	if replay.Seq != 2 || len(replay.Updates) != 1 || replay.Updates[0].Offset != 1 {
		t.Fatalf("replay: %+v", replay)
	}
}
