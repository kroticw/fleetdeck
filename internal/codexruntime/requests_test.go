package codexruntime

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/kroticw/fleetdeck/internal/executor"
)

// requestNative sends the given server requests for the owned thread and
// forwards every client answer to answers.
func requestNative(t *testing.T, requests []map[string]any, answers chan<- nativeMessage) *nativeControl {
	t.Helper()
	// Requests for a thread not yet owned are dropped by design, so they are
	// sent only once the client owns it.
	owned := make(chan struct{})
	socket := nativeServer(t, func(ctx context.Context, conn *websocket.Conn) {
		select {
		case <-owned:
		case <-ctx.Done():
			return
		}
		for _, r := range requests {
			nativeWrite(ctx, t, conn, r)
		}
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var m nativeMessage
			if json.Unmarshal(raw, &m) == nil {
				answers <- m
			}
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	c, err := openNativeControl(ctx, socket, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	c.own(nativeThread)
	close(owned)
	return c
}

func awaitPending(t *testing.T, c *nativeControl, n int) []PendingRequest {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if got := pendingRequests(c); len(got) == n {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected %d pending requests, have %v", n, pendingRequests(c))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestPendingApprovalIsExposedSafelyAndAnsweredOnce(t *testing.T) {
	answers := make(chan nativeMessage, 4)
	c := requestNative(t, []map[string]any{{
		"id": 0, "method": "item/commandExecution/requestApproval",
		"params": map[string]any{"threadId": nativeThread, "turnId": "turn-1", "itemId": "item-1", "approvalId": "ap-1", "command": "ls -la", "cwd": "/repo", "reason": "list files", "startedAtMs": 1},
	}}, answers)
	pending := awaitPending(t, c, 1)
	r := pending[0]
	if r.Kind != "command" || r.Command != "ls -la" || r.CWD != "/repo" || r.Reason != "list files" || r.TurnID != "turn-1" || r.ItemID != "item-1" || r.Token == "" {
		t.Fatalf("request view: %+v", r)
	}
	ctx := context.Background()
	// A session-wide grant is never accepted from the panel.
	if err := respondRequest(ctx, c, Answer{Token: r.Token, Decision: "acceptForSession"}); !errors.Is(err, ErrInvalidFrame) {
		t.Fatalf("session grant: %v", err)
	}
	if err := respondRequest(ctx, c, Answer{Token: r.Token, Decision: "accept"}); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-answers:
		if string(m.ID) != "0" || string(m.Result) != `{"decision":"accept"}` {
			t.Fatalf("native answer: id=%s result=%s", m.ID, m.Result)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("answer never reached Codex")
	}
	if err := respondRequest(ctx, c, Answer{Token: r.Token, Decision: "decline"}); !errors.Is(err, executor.ErrConflict) {
		t.Fatalf("second answer to a resolved request: %v", err)
	}
}

func TestUserInputAnswersOnlyItsOwnQuestions(t *testing.T) {
	answers := make(chan nativeMessage, 4)
	c := requestNative(t, []map[string]any{{
		"id": "q-7", "method": "item/tool/requestUserInput",
		"params": map[string]any{"threadId": nativeThread, "turnId": "turn-2", "itemId": "item-2", "isBlocking": true, "questions": []map[string]any{
			{"id": "color", "header": "Color", "question": "Which color?", "options": []map[string]string{{"label": "red", "description": "warm"}}},
		}},
	}}, answers)
	r := awaitPending(t, c, 1)[0]
	if r.Kind != "userInput" || len(r.Questions) != 1 || r.Questions[0].ID != "color" || r.Questions[0].Options[0] != "red" {
		t.Fatalf("question view: %+v", r)
	}
	ctx := context.Background()
	if err := respondRequest(ctx, c, Answer{Token: r.Token, Answers: map[string][]string{"size": {"big"}}}); !errors.Is(err, ErrInvalidFrame) {
		t.Fatalf("answer to an unasked question: %v", err)
	}
	if err := respondRequest(ctx, c, Answer{Token: r.Token, Decision: "accept"}); !errors.Is(err, ErrInvalidFrame) {
		t.Fatalf("approval decision for a question: %v", err)
	}
	if err := respondRequest(ctx, c, Answer{Token: r.Token, Answers: map[string][]string{"color": {"red"}}}); err != nil {
		t.Fatal(err)
	}
	m := <-answers
	if string(m.ID) != `"q-7"` || string(m.Result) != `{"answers":{"color":{"answers":["red"]}}}` {
		t.Fatalf("native answer: id=%s result=%s", m.ID, m.Result)
	}
}

func TestUnknownRequestKindsWaitForAHumanButCannotBeAnswered(t *testing.T) {
	c := requestNative(t, []map[string]any{{
		"id": 3, "method": "item/permissions/requestApproval",
		"params": map[string]any{"threadId": nativeThread, "turnId": "turn-3", "itemId": "item-3"},
	}}, make(chan nativeMessage, 1))
	r := awaitPending(t, c, 1)[0]
	if r.Kind != "other" || r.Method != "item/permissions/requestApproval" {
		t.Fatalf("other view: %+v", r)
	}
	if err := respondRequest(context.Background(), c, Answer{Token: r.Token, Decision: "accept"}); !errors.Is(err, executor.ErrUnsupported) {
		t.Fatalf("answer to an unsupported request: %v", err)
	}
}

func TestFleetToolIsBoundToOneLeadAndClaimedOnce(t *testing.T) {
	answers := make(chan nativeMessage, 2)
	c := requestNative(t, []map[string]any{{"id": 0, "method": "item/tool/call", "params": map[string]any{"threadId": nativeThread, "turnId": "turn", "callId": "unique", "tool": "fleet_status", "arguments": map[string]string{}}}}, answers)
	r := runtimeRecord()
	r.Role, r.Card, r.ThreadID = executor.Orchestrator, "", nativeThread
	store := testStore(t)
	owner, err := store.Acquire(r.Key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close() }()
	s := &runtimeState{record: r, owner: owner}
	for range 100 {
		if len(c.pending()) > 0 {
			break
		}
		time.Sleep(time.Millisecond * 5)
	}
	call, err := claimFleet(c, s)
	if err != nil || call.Tool != "fleet_status" || len(pendingRequests(c)) != 0 {
		t.Fatal(call.Tool, err)
	}
	again, err := claimFleet(c, s)
	if err != nil || again.Tool != "" {
		t.Fatal("duplicate claim", err)
	}
	if err = replyFleet(t.Context(), c, FleetReply{Token: call.Token, Text: "ready", OK: true}); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-answers:
		if string(msg.ID) != "0" {
			t.Fatal("wrong request")
		}
	case <-time.After(time.Second):
		t.Fatal("missing tool response")
	}
}

func TestTeamToolRoleBoundary(t *testing.T) {
	for _, tt := range []struct {
		role    executor.Role
		tool    string
		allowed bool
	}{
		{executor.Worker, "team_delegate", true}, {executor.Worker, "team_result", true}, {executor.Worker, "fleet_dispatch", false},
		{executor.Helper, "team_context", true}, {executor.Helper, "team_delegate", false}, {executor.Orchestrator, "team_delegate", false},
	} {
		answers := make(chan nativeMessage, 2)
		c := requestNative(t, []map[string]any{{"id": 0, "method": "item/tool/call", "params": map[string]any{"threadId": nativeThread, "turnId": "turn", "callId": "unique", "tool": tt.tool, "arguments": map[string]string{}}}}, answers)
		r := runtimeRecord()
		r.Role, r.ThreadID = tt.role, nativeThread
		if r.Role != executor.Worker {
			r.Card = ""
		}
		if r.Role == executor.Helper {
			r.Board = ""
		}
		store := testStore(t)
		owner, err := store.Acquire(r.Key)
		if err != nil {
			t.Fatal(err)
		}
		for range 100 {
			if len(c.pending()) > 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		call, err := claimFleet(c, &runtimeState{record: r, owner: owner})
		_ = owner.Close()
		if (err == nil && call.Tool == tt.tool) != tt.allowed {
			t.Fatalf("%s %s: %v", tt.role, tt.tool, err)
		}
	}
}
