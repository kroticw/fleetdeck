package codexruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
)

func TestOversizedHistoryShrinksWithoutReconnectingControl(t *testing.T) {
	f := newServiceFixture(t, nativeThread)
	f.native.historyPage = func(limit int, cursor string) map[string]any {
		if cursor != "before" {
			t.Errorf("lost cursor: %q", cursor)
		}
		if limit > 3 {
			return map[string]any{"data": []any{}, "padding": strings.Repeat("x", 9<<20)}
		}
		return map[string]any{"data": []any{map[string]any{"items": []any{agent("ready", "")}}}, "nextCursor": "continued"}
	}
	served := f.run(t)
	c := f.awaitLive(t, served)
	var h History
	err := c.Call(t.Context(), "history", map[string]any{"limit": 10, "cursor": "before"}, &h)
	if err != nil || len(h.Entries) != 1 || h.Entries[0].Text != "ready" || h.Next != "continued" {
		t.Fatalf("history %v rows=%d cursor=%q", err, len(h.Entries), h.Next)
	}
	var st Status
	if err := c.Call(t.Context(), "status", nil, &st); err != nil || !st.Native || !st.Terminal {
		t.Fatalf("control lost: %v %v", err, st.Native)
	}
	f.native.mu.Lock()
	defer f.native.mu.Unlock()
	if len(f.native.resumes) != 1 || f.native.conns < 3 {
		t.Errorf("unexpected connections %d resumes %d", f.native.conns, len(f.native.resumes))
	}
}

func TestSingleOversizedTurnReportsSizeWithoutLosingControl(t *testing.T) {
	f := newServiceFixture(t, nativeThread)
	f.native.historyPage = func(_ int, _ string) map[string]any {
		return map[string]any{"data": []any{}, "padding": strings.Repeat("x", 9<<20)}
	}
	c := f.awaitLive(t, f.run(t))
	var h History
	if err := c.Call(t.Context(), "history", map[string]int{"limit": 1}, &h); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("history error: %v", err)
	}
	var status Status
	if err := c.Call(t.Context(), "status", nil, &status); err != nil || !status.Native {
		t.Fatal("history failure closed control", err)
	}
}

func TestChatAllowsSixMiBWithoutGrowingOtherFrames(t *testing.T) {
	f := newServiceFixture(t, nativeThread)
	c := f.awaitLive(t, f.run(t))
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 6<<20)
	copy(data, buf.Bytes())
	action := executor.ChatAction{ClientID: testOperation, Images: []executor.ChatImage{{MIME: "image/png", Data: data}}}
	if err := c.Call(t.Context(), "chat.action", action, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.native.seen(), "turn/start") {
		t.Fatal("image never reached Codex")
	}
	action.Images[0].Data = append(data, 0)
	if err := c.Call(t.Context(), "chat.action", action, nil); err == nil {
		t.Fatal("extra byte accepted")
	}
	if err := c.Call(t.Context(), "status", action, nil); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatal("non-chat frame limit changed", err)
	}
}

func TestLargeImagePayloadPassesNativeEncoding(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"input": buildCodexInputs("", []executor.ChatImage{{MIME: "image/png", Data: make([]byte, 6<<20)}})})
	if _, err := encodeNative(nativeMessage{Method: "turn/start", Params: raw}); err != nil {
		t.Fatal(err)
	}
	if _, err := encodeNative(nativeMessage{Method: "initialize", Params: raw}); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatal("oversize initialization accepted")
	}
}

func TestChatLiveDoesNotReadHistory(t *testing.T) {
	f := newServiceFixture(t, nativeThread)
	c := f.awaitLive(t, f.run(t))
	for range 3 {
		var h History
		if err := c.Call(context.Background(), "chat.live", nil, &h); err != nil || h.Controls == nil {
			t.Fatal("live state", err)
		}
	}
	if slices.Contains(f.native.seen(), "thread/turns/list") {
		t.Fatal("live poll read the transcript")
	}
}

func TestRuntimeAdvertisesChatProtocol(t *testing.T) {
	f := newServiceFixture(t, nativeThread)
	c := f.awaitLive(t, f.run(t))
	var hello struct{ ChatVersion int }
	if err := c.Call(t.Context(), "hello", nil, &hello); err != nil || hello.ChatVersion < 1 {
		t.Fatal("missing chat capability", err)
	}
}

func TestUpgradeDefersBusyOrUnobservableSessions(t *testing.T) {
	for _, state := range []string{"working", "waiting", "disconnected", "pending", "active", "idle"} {
		t.Run(state, func(t *testing.T) {
			r := runtimeRecord()
			r.Lifecycle = "live"
			r.ThreadID = nativeThread
			var stopped atomic.Int32
			socket := protocolListener(t, r, func(_ context.Context, method string, _ json.RawMessage) (any, error) {
				switch method {
				case "status":
					s := Status{ThreadID: nativeThread, Lifecycle: "live", Terminal: true, Native: state != "disconnected", Activity: "idle", NeedsHuman: executor.No}
					if state == "working" {
						s.Activity = "working"
					}
					if state == "waiting" {
						s.NeedsHuman = executor.Yes
					}
					return s, nil
				case "requests":
					if state == "pending" {
						return []PendingRequest{{Token: "prompt"}}, nil
					}
					return []PendingRequest{}, nil
				case "transfer.turn":
					if state == "active" {
						return []string{"running"}, nil
					}
					return []string{}, nil
				case "shutdown":
					stopped.Add(1)
					return struct{}{}, nil
				default:
					t.Errorf("unexpected method %s", method)
					return nil, executor.ErrUnsupported
				}
			})
			c := Client{Socket: socket, Record: r}
			ok, err := c.retireIfIdle(t.Context())
			if err != nil || ok != (state == "idle") || (stopped.Load() == 1) != ok {
				t.Fatalf("retired=%t stops=%d err=%v", ok, stopped.Load(), err)
			}
		})
	}
}

func TestRuntimeUpgradePreservesThreadAndKey(t *testing.T) {
	spec := spawnFixture(t)
	key, c, err := Start(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	stopRuntime(t, spec.StateDir, key)
	if _, err := c.UpgradeIdle(t.Context(), spec); !errors.Is(err, executor.ErrConflict) {
		t.Fatal("current runtime replaced", err)
	}
	c.ChatVersion = 0
	next, err := c.UpgradeIdle(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if next.Record.ThreadID != c.Record.ThreadID || next.Record.Key != key || next.Record.PID == c.Record.PID || next.ChatVersion == 0 {
		t.Fatal("runtime did not keep its thread under the original key")
	}
}

func TestLegacyClientOnlySendsPlainTextOnce(t *testing.T) {
	r := runtimeRecord()
	var sent atomic.Int32
	socket := protocolListener(t, r, func(_ context.Context, method string, params json.RawMessage) (any, error) {
		if method != "send" {
			t.Errorf("legacy method %s", method)
			return nil, executor.ErrUnsupported
		}
		var body struct{ OperationID, Text string }
		if json.Unmarshal(params, &body) != nil || body.OperationID != testOperation || body.Text != "hello" {
			t.Error("operation changed")
		}
		sent.Add(1)
		return executor.Receipt{State: executor.Accepted}, nil
	})
	c := Client{Socket: socket, Record: r}
	if err := c.Chat(t.Context(), executor.ChatAction{Text: "hello", ClientID: testOperation}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []executor.ChatAction{{Text: "x", Mode: "steer"}, {Model: "m"}, {Text: "hi", Images: []executor.ChatImage{{}}}} {
		if !errors.Is(c.Chat(t.Context(), q), ErrLegacyChat) {
			t.Error("old runtime accepted incompatible action")
		}
	}
	if sent.Load() != 1 {
		t.Fatal("duplicate request")
	}
}

func TestChatRejectedTurnIsNotRecordedAsSent(t *testing.T) {
	f := newServiceFixture(t, nativeThread)
	f.native.rejectStart = true
	c := f.awaitLive(t, f.run(t))
	err := c.Call(t.Context(), "chat.action", executor.ChatAction{Text: "test", ClientID: testOperation}, nil)
	if !errors.Is(err, executor.ErrConflict) {
		t.Fatal("rejection hidden", err)
	}
	var live History
	if err := c.Call(t.Context(), "chat.live", nil, &live); err != nil || len(live.Entries) != 0 {
		t.Error("failed submission appeared in history", err)
	}
}

func TestOversizedLiveTurnKeepsControls(t *testing.T) {
	r := runtimeRecord()
	socket := protocolListener(t, r, func(context.Context, string, json.RawMessage) (any, error) {
		return History{Controls: &executor.ChatControls{Working: true, CanInterrupt: true}, Entries: []executor.Entry{{Text: strings.Repeat("x", maxFrameSize)}}}, nil
	})
	c := Client{Record: r, Socket: socket}
	var h History
	if err := c.Call(t.Context(), "chat.live", nil, &h); err != nil || h.Controls == nil || !h.Controls.Working || !h.Controls.CanInterrupt || h.Controls.HistoryWarning == "" {
		t.Fatal("live size failure blocked controls", err)
	}
}

func TestHistoryUsesReceiptWhenNativeEchoHasNoClientID(t *testing.T) {
	turns := []map[string]any{{"id": "turn", "items": []any{map[string]any{"id": "other", "type": "userMessage", "content": []any{}}, agent("reply", "final_answer")}}}
	c := historyNative(t, turns, false)
	page, err := readHistoryForRecord(t.Context(), c, Record{ThreadID: nativeThread, Operations: map[string]Operation{
		"client-op": {TurnID: "turn", Receipt: executor.Accepted},
	}}, "", 10, nil)
	if err != nil || len(page.Entries) != 2 || page.Entries[0].ID != "chat:client-op" {
		t.Fatalf("%v %+v", err, page)
	}
}

func TestObserverWakesChatOnProviderOutput(t *testing.T) {
	var obs observer
	watch := obs.watchChat()
	defer func() { _ = watch.Close() }()
	obs.handle(notify(t, "turn/started", map[string]any{"turn": map[string]any{"id": "t1"}}))
	select {
	case <-watch.changed:
	default:
		t.Fatal("missing turn signal")
	}
	obs.handle(notify(t, "item/agentMessage/delta", map[string]any{"itemId": "a", "delta": "first"}))
	select {
	case <-watch.changed:
	default:
		t.Fatal("missing fragment signal")
	}
	_, entries, _ := obs.chatState()
	if len(entries) != 1 || entries[0].Text != "first" {
		t.Fatal("observer did not publish provider text")
	}
}
func TestChatOnlyUsesPublishedReasoningSummaries(t *testing.T) {
	var obs observer
	obs.handle(notify(t, "item/reasoning/textDelta", map[string]any{"itemId": "a", "delta": "private"}))
	obs.handle(notify(t, "item/reasoning/summaryTextDelta", map[string]any{"itemId": "a", "delta": "summary"}))
	_, entries, _ := obs.chatState()
	if len(entries) != 1 || entries[0].Text != "summary" {
		t.Fatal("unexpected summary")
	}
}

func TestChatWatchStreamsActivityWithoutTerminalOrHistory(t *testing.T) {
	f := newServiceFixture(t, nativeThread)
	c := f.awaitLive(t, f.run(t))
	c, err := Connect(t.Context(), f.dir, c.Record.Key)
	if err != nil || !c.ChatWatch {
		t.Fatal("watch capability missing", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	wake := make(chan struct{}, 8)
	stopped := make(chan error, 1)
	go func() {
		stopped <- c.WatchChat(ctx, func() {
			select {
			case wake <- struct{}{}:
			default:
			}
		})
	}()
	wait := func() {
		t.Helper()
		select {
		case <-wake:
		case err := <-stopped:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	wait()
	for i, part := range []string{"one", " two"} {
		f.native.push <- map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{"threadId": nativeThread, "itemId": "answer", "delta": part}}
		wait()
		var page History
		if err := c.Call(ctx, "chat.live", nil, &page); err != nil || len(page.Entries) != 1 || page.Entries[0].Text != []string{"one", "one two"}[i] {
			t.Fatalf("missing fragment %d, %v", i, err)
		}
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("watch did not stop")
	}
	if slices.Contains(f.native.seen(), "thread/turns/list") {
		t.Fatal("watch read history")
	}
}

func TestInterruptedMessageSurvivesIdleAndRuntimeRestart(t *testing.T) {
	f := newServiceFixture(t, nativeThread)
	f.native.historyPage = func(_ int, _ string) map[string]any {
		return map[string]any{"data": []any{
			map[string]any{"id": "t2", "status": "completed", "items": []any{agent("later", "final_answer")}},
			map[string]any{"id": "t1", "status": "interrupted", "items": []any{user("question")}},
		}}
	}
	served := f.run(t)
	c := f.awaitLive(t, served)
	send := func(method string, p map[string]any) {
		p["threadId"] = nativeThread
		f.native.push <- map[string]any{"method": method, "params": p}
	}
	send("turn/started", map[string]any{"turn": map[string]any{"id": "t1"}})
	send("item/reasoning/summaryTextDelta", map[string]any{"itemId": "s", "delta": "summary"})
	for _, part := range []string{"first ", "второй"} {
		send("item/agentMessage/delta", map[string]any{"turnId": "t1", "itemId": "a", "delta": part})
	}
	send("thread/status/changed", map[string]any{"status": map[string]any{"type": "idle"}})
	send("turn/completed", map[string]any{"turn": map[string]any{"id": "t1", "status": "interrupted"}})
	send("thread/status/changed", map[string]any{"status": map[string]any{"type": "idle"}})
	check := func(c Client) {
		t.Helper()
		var h History
		deadline := time.Now().Add(time.Second)
		for {
			h = History{}
			if err := c.Call(t.Context(), "history", map[string]any{"limit": 5}, &h); err != nil {
				t.Fatal(err)
			}
			if len(h.Entries) == 3 && h.Entries[0].Text == "question" && h.Entries[1].Text == "first второй" && h.Entries[1].Delivery == "interrupted" && !h.Entries[1].Streaming && h.Entries[2].Text == "later" {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("missing interrupted answer: %+v", h.Entries)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	check(c)
	if err := c.Call(t.Context(), "shutdown", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := awaitServed(t, served); err != nil {
		t.Fatal(err)
	}
	if thread := <-f.launched; thread != nativeThread {
		t.Fatal("wrong initial thread")
	}
	check(f.awaitLive(t, f.run(t)))
}

func TestIdleAfterReconnectReleasesAStaleTurn(t *testing.T) {
	var o observer
	o.set(threadStatus{Type: "active"})
	o.handle(notify(t, "turn/started", map[string]any{"turn": map[string]any{"id": "t"}}))
	o.handle(notify(t, "item/agentMessage/delta", map[string]any{"itemId": "a", "delta": "partial"}))
	before, _, _ := o.chatState()
	o.lost()
	o.set(threadStatus{Type: "idle"})
	ctrl, rows, id := o.chatState()
	if before.Started == 0 || ctrl.Working || ctrl.Started != 0 || len(rows) != 0 || id != "" {
		t.Fatal("stale busy state after reconnect")
	}
}

func TestPrivateFragmentNeverShadowsNativeAnswer(t *testing.T) {
	s := testStore(t)
	o, err := s.Acquire(testRuntimeKey)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = o.Close() }()
	r := runtimeRecord()
	r.ThreadID = nativeThread
	e := executor.Entry{ID: "a", Role: "assistant", Text: "draft token=fixture-value", Streaming: true}
	if err := o.savePartial(r.ThreadID, "turn", e); err != nil {
		t.Fatal(err)
	}
	part, ok := s.Partial(r, "turn")
	if !ok || part.Streaming || part.Text != "draft [redacted]" {
		t.Fatal("unsafe reply")
	}
	if _, ok = s.Partial(r, "other"); ok {
		t.Fatal("foreign turn")
	}
	other := r
	other.ThreadID = "other"
	if _, ok = s.Partial(other, "turn"); ok {
		t.Fatal("foreign thread")
	}
	full := executor.Entry{ID: "a", Role: "assistant", Text: "full answer"}
	if merged := mergePartial([]executor.Entry{full}, 0, part); len(merged) != 1 || merged[0].Text != full.Text {
		t.Fatal("replaced native answer")
	}
}

func TestHistoryDuringTurnPrefersReceivedTextOverStaleProviderRow(t *testing.T) {
	f := newServiceFixture(t, nativeThread)
	f.native.historyPage = func(_ int, _ string) map[string]any {
		return map[string]any{"data": []any{map[string]any{"id": "t", "status": "inProgress", "items": []any{map[string]any{"id": "a", "type": "agentMessage", "text": "first"}}}}}
	}
	c := f.awaitLive(t, f.run(t))
	for _, m := range []map[string]any{
		{"method": "turn/started", "params": map[string]any{"threadId": nativeThread, "turn": map[string]any{"id": "t"}}},
		{"method": "item/agentMessage/delta", "params": map[string]any{"threadId": nativeThread, "turnId": "t", "itemId": "a", "delta": "first second"}},
	} {
		f.native.push <- m
	}
	deadline := time.Now().Add(time.Second)
	for {
		var h History
		if err := c.Call(t.Context(), "history", map[string]any{"limit": 1}, &h); err != nil {
			t.Fatal(err)
		}
		if len(h.Entries) == 1 && h.Entries[0].Text == "first second" && h.Entries[0].Streaming && h.Controls.Started != 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("reopening chat returned a stale provider snapshot")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestMCPDetailsRequireExplicitLookupForTheMatchingItem(t *testing.T) {
	f := newServiceFixture(t, nativeThread)
	f.native.historyPage = func(_ int, _ string) map[string]any {
		return map[string]any{"data": []any{map[string]any{"id": "t", "status": "completed", "items": []any{map[string]any{
			"type": "mcpToolCall", "id": "call", "tool": "lookup", "server": "notes", "status": "completed",
			"arguments": map[string]any{"query": "look for me", "password": "forbidden"},
			"result":    map[string]any{"content": []any{map[string]any{"type": "text", "text": "located"}}},
		}}}}}
	}
	c := f.awaitLive(t, f.run(t))
	var h History
	if err := c.Call(t.Context(), "history", map[string]any{"limit": 1}, &h); err != nil {
		t.Fatal(err)
	}
	if len(h.Entries) != 1 || h.Entries[0].Tool == nil || !h.Entries[0].Tool.HasFullOutput {
		t.Fatal("tool cannot be inspected")
	}
	frame, err := json.Marshal(h)
	if err != nil || bytes.Contains(frame, []byte("look for me")) || bytes.Contains(frame, []byte("located")) {
		t.Fatal("payload in replayable chat frame")
	}
	var text string
	if err := c.Call(t.Context(), "tool.output", "unrelated", &text); err == nil || text != "" {
		t.Fatal("cross-item lookup")
	}
	if err := c.Call(t.Context(), "tool.output", "call", &text); err != nil || !strings.Contains(text, "look for me") || !strings.Contains(text, "located") || strings.Contains(text, "forbidden") {
		t.Fatal("bad inspection response", err)
	}
}
