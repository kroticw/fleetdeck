package server

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/executor"
)

func TestSessionRequestsAreListedAndAnsweredExplicitly(t *testing.T) {
	d, _ := testDeps()
	var answered []codexruntime.Answer
	d.SessionRequests = func(_ context.Context, id string) ([]codexruntime.PendingRequest, error) {
		if id != "codex:x" {
			return nil, executor.ErrUnsupported
		}
		return []codexruntime.PendingRequest{{Token: "tok", Kind: "command", Command: "ls"}}, nil
	}
	d.RespondRequest = func(_ context.Context, _ string, a codexruntime.Answer) error {
		answered = append(answered, a)
		if a.Token == "stale" {
			return executor.ErrConflict
		}
		if a.Token == "lost" {
			return codexruntime.ErrReplyUnknown
		}
		return nil
	}
	rec := do(d, http.MethodGet, "/api/sessions/codex:x/requests", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"command":"ls"`) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(d, http.MethodGet, "/api/sessions/abc12345/requests", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("claude session: %d", rec.Code)
	}
	if rec := do(d, http.MethodPost, "/api/sessions/codex:x/requests/respond", `{"token":"tok","decision":"accept"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("answer: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(d, http.MethodPost, "/api/sessions/codex:x/requests/respond", `{"token":"stale","decision":"accept"}`); rec.Code != http.StatusConflict {
		t.Fatalf("stale: %d", rec.Code)
	}
	rec = do(d, http.MethodPost, "/api/sessions/codex:x/requests/respond", `{"token":"lost","decision":"accept"}`)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "do not answer again") {
		t.Fatalf("lost: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(d, http.MethodPost, "/api/sessions/codex:x/requests/respond", `{"token":"tok","rpc":"raw"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown fields must be refused: %d", rec.Code)
	}
	if len(answered) != 3 || answered[0].Decision != "accept" {
		t.Fatalf("answers %+v", answered)
	}
}

func TestAPanelToldToHandOverSaysSo(t *testing.T) {
	d, _ := testDeps()
	told := 0
	d.HandOver = func() { told++ }
	if rec := do(d, http.MethodPost, "/api/handover", `{}`); rec.Code != http.StatusNoContent || told != 1 {
		t.Fatalf("handover: %d told=%d", rec.Code, told)
	}
	d.HandOver = nil
	if rec := do(d, http.MethodPost, "/api/handover", `{}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handover: %d", rec.Code)
	}
}

func TestManagedConversation(t *testing.T) {
	for _, key := range []string{"abcdef12", "codex:01a1a6d4-90a4-70f3-9130-a59ec873d0ba", "junie:01a1a6d4-90a4-70f3-9130-a59ec873d0ba", "antigravity:01a1a6d4-90a4-70f3-9130-a59ec873d0ba"} {
		t.Run(key, func(t *testing.T) { checkConversation(t, key) })
	}
}

func checkConversation(t *testing.T, key string) {
	pid := 12
	d, _ := testDeps()
	d.OperatorPID = 12
	d.TeamPID = func(context.Context, string, string) int { return pid }
	d.Conversation = func(_ context.Context, id, _ string) (executor.HistoryPage, error) {
		if id != key {
			t.Fatal(id)
		}
		return executor.HistoryPage{Entries: []executor.Entry{{Role: "assistant", Text: "hello"}}}, nil
	}
	var sent, interrupted int
	d.SendToSession = func(_ context.Context, id, text string) error {
		if id != key || text != "next" {
			t.Fatal(id, text)
		}
		sent++
		return nil
	}
	d.InterruptTurn = func(_ context.Context, id string) error {
		if id != key {
			t.Fatal(id)
		}
		interrupted++
		return nil
	}
	for _, tc := range []struct {
		caller int
		body   string
		want   int
	}{
		{1, "", 403}, {1, `{"text":"next"}`, 403}, {12, "", 200}, {12, `{"text":"next"}`, 204}, {12, `{"interrupt":true}`, 204}, {12, `{"interrupt":true,"text":"next"}`, 400}} {
		pid = tc.caller
		method := "POST"
		if tc.body == "" {
			method = "GET"
		}
		req := httptest.NewRequest(method, "/api/sessions/"+key+"/conversation", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, &net.TCPAddr{Port: 1234}))
		rec := httptest.NewRecorder()
		New(d).ServeHTTP(rec, req)
		if rec.Code != tc.want || (tc.want == 200 && !strings.Contains(rec.Body.String(), "hello")) {
			t.Fatalf("%v: %d %s", tc, rec.Code, rec.Body.String())
		}
	}
	if sent != 1 || interrupted != 1 {
		t.Fatal(sent, interrupted)
	}
}

func TestConversationHeadCannotSendOrInterrupt(t *testing.T) {
	d, _ := testDeps()
	d.OperatorPID = 12
	d.TeamPID = func(context.Context, string, string) int { return 12 }
	d.Conversation = func(context.Context, string, string) (executor.HistoryPage, error) {
		return executor.HistoryPage{}, nil
	}
	writes := 0
	d.SendToSession = func(context.Context, string, string) error { writes++; return nil }
	d.InterruptTurn = func(context.Context, string) error { writes++; return nil }
	mux := New(d)
	for _, body := range []string{`{"text":"test"}`, `{"interrupt":true}`} {
		req := httptest.NewRequest(http.MethodHead, "/api/sessions/antigravity:01a1a6d4-90a4-70f3-9130-a59ec873d0ba/conversation", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, &net.TCPAddr{Port: 1234}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("HEAD status %d", rec.Code)
		}
	}
	if writes != 0 {
		t.Fatal("HEAD mutated conversation", writes)
	}
}

func TestChatSendUsesSelectedFleet(t *testing.T) {
	d, _ := testDeps()
	d.OperatorPID = 42
	d.TeamPID = func(context.Context, string, string) int { return 42 }
	d.Conversation = func(context.Context, string, string) (executor.HistoryPage, error) {
		return executor.HistoryPage{}, nil
	}
	sent := 0
	d.Fleet = func(name string) (FleetDeps, error) {
		if name != "work" {
			t.Fatal(name)
		}
		return FleetDeps{SendToSession: func(_ context.Context, id, msg string) error {
			if msg != "one\ntwo" || id != "abcdef12" {
				t.Fatal(id, msg)
			}
			sent++
			return nil
		}}, nil
	}
	req := httptest.NewRequest("POST", "/api/sessions/abcdef12/conversation?fleet=work", strings.NewReader(`{"text":"one\ntwo"}`))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, &net.TCPAddr{Port: 1234}))
	rec := httptest.NewRecorder()
	New(d).ServeHTTP(rec, req)
	if rec.Code != 204 || sent != 1 {
		t.Fatal(rec.Code, sent)
	}
}

func TestChatOlderPage(t *testing.T) {
	d, _ := testDeps()
	d.OperatorPID = 12
	d.TeamPID = func(context.Context, string, string) int { return 12 }
	d.Conversation = func(_ context.Context, id, cursor string) (executor.HistoryPage, error) {
		if id != "codex:01a1a6d4-90a4-70f3-9130-a59ec873d0ba" || cursor != "older+page" {
			t.Fatal(id, cursor)
		}
		return executor.HistoryPage{Entries: []executor.Entry{{Role: "assistant", Text: "earlier"}}, Next: "previous"}, nil
	}
	req := httptest.NewRequest("GET", "/api/sessions/codex:01a1a6d4-90a4-70f3-9130-a59ec873d0ba/conversation?cursor=older%2Bpage", nil)
	req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, &net.TCPAddr{Port: 1234}))
	rec := httptest.NewRecorder()
	New(d).ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "earlier") || !strings.Contains(rec.Body.String(), "previous") {
		t.Fatal(rec.Code, rec.Body)
	}
}

func TestChatControlsOwnerAndScope(t *testing.T) {
	d, _ := testDeps()
	d.OperatorPID = 18
	pid := 0
	d.TeamPID = func(context.Context, string, string) int { return pid }
	d.Conversation = func(context.Context, string, string) (executor.HistoryPage, error) {
		return executor.HistoryPage{}, nil
	}
	const key = "antigravity:01a1a6d4-90a4-70f3-9130-a59ec873d0ba"
	n := 0
	d.AntigravityChat = func(_ context.Context, k executor.Key, q executor.ChatAction) error {
		if string(k) != key || (q.Text == "" && q.Model == "" && len(q.Images) == 0) {
			t.Fatal("wrong session or empty action")
		}
		n++
		return nil
	}
	for _, tc := range []struct {
		id, body  string
		pid, code int
	}{
		{key, `{"model":"m"}`, 0, 403}, {key, `{"images":[{"data":"YQ=="}]}`, 8, 403},
		{"abcd12", `{"model":"m"}`, 18, 400}, {key, `{"model":"m","interrupt":true}`, 18, 400},
		{key, `{"model":"m"}`, 18, 204}, {key, `{"text":"/usage"}`, 18, 204},
		{key, `{"images":[{"mimeType":"image/png","data":"` + strings.Repeat("YQAA", 65536) + `"}]}`, 18, 204},
	} {
		pid = tc.pid
		req := httptest.NewRequest(http.MethodPost, "/api/sessions/"+tc.id+"/conversation", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, &net.TCPAddr{Port: 1234}))
		rec := httptest.NewRecorder()
		New(d).ServeHTTP(rec, req)
		if rec.Code != tc.code {
			t.Fatalf("got %d want %d", rec.Code, tc.code)
		}
	}
	if n != 3 {
		t.Fatal(n)
	}
}
