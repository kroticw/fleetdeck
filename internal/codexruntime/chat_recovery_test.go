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
