package server

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/fleet"
	"github.com/kroticw/fleetdeck/internal/state"
	"github.com/kroticw/fleetdeck/internal/team"
)

func TestCardSheetHasTeamWithoutBodies(t *testing.T) {
	d := Deps{BoardDir: "test", Snapshot: func() state.Snapshot { return state.Snapshot{Cards: []board.Card{{ID: "id", Body: "private-body"}}} },
		TeamView: func(dir, id string) team.Reply { return team.Reply{Jobs: []team.Job{{Result: dir + "-" + id}}} }}
	for _, q := range []struct {
		query string
		want  bool
	}{{"cards=heads&teams=1", true}, {"cards=heads", false}} {
		r := do(d, http.MethodGet, "/api/snapshot?"+q.query, "")
		if strings.Contains(r.Body.String(), "test-id") != q.want || strings.Contains(r.Body.String(), "private-body") {
			t.Fatalf("%s: %s", q.query, r.Body.String())
		}
	}
}

func TestCodexTeamCommandsRequireTheirNativeThread(t *testing.T) {
	d := Deps{BoardDir: "test", Team: func(context.Context, team.Request) (team.Reply, error) {
		t.Fatal("accepted HTTP delegation")
		return team.Reply{}, nil
	}}
	if resp := do(d, http.MethodPost, "/api/team", `{"action":"delegate","card":"id","owner":"codex:fake","provider":"junie","text":"task"}`); resp.Code != http.StatusForbidden {
		t.Fatal(resp.Code)
	}
}

func TestNewPanelRestoresOnlySelectedBoardTeam(t *testing.T) {
	dir := t.TempDir()
	card := board.Card{ID: "sample", Stage: "active", Session: "abcdef", Body: "check [[evidence]]"}
	m, err := team.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := team.Services{Card: func() (board.Card, error) { return card, nil },
		Checkout: func(context.Context, board.Card, string) (string, string, error) { return "tree", "head", nil },
		Start:    func(context.Context, string, string, string) (string, error) { return "child", nil },
		Status:   func(context.Context, string) (string, error) { return "idle", nil },
		Answer:   func(context.Context, string) (string, error) { return "FLEETDECK_RESULT verified", nil }}
	request := team.Request{Owner: card.Session, Card: card.ID, Provider: "junie", Action: "allow"}
	if _, err = m.Do(t.Context(), "one", svc, request); err != nil {
		t.Fatal(err)
	}
	request.Action, request.Text = "delegate", "test"
	out, err := m.Do(t.Context(), "one", svc, request)
	if err != nil {
		t.Fatal(err)
	}
	request.ID, request.Action = out.Jobs[0].ID, "wait"
	if _, err = m.Do(t.Context(), "one", svc, request); err != nil {
		t.Fatal(err)
	}
	reloaded, err := team.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	d := Deps{Snapshot: func() state.Snapshot { return state.Snapshot{Cards: []board.Card{card}} }, TeamView: reloaded.View}
	for _, boardName := range []string{"one", "two"} {
		d.BoardDir = boardName
		r := do(d, http.MethodGet, "/api/snapshot?cards=heads&teams=1", "")
		if strings.Contains(r.Body.String(), "verified") != (boardName == "one") {
			t.Fatal(r.Body.String())
		}
	}
}

func TestHelperSheetReceivesOnlyItsOwnJob(t *testing.T) {
	d := Deps{BoardDir: "board", Snapshot: func() state.Snapshot {
		return state.Snapshot{Cards: []board.Card{{ID: "task", Session: "owner", Path: "origin", Body: "not-for-heads"}}}
	},
		TeamView: func(string, string) team.Reply {
			return team.Reply{Jobs: []team.Job{{Session: "match", PendingDelivery: true}, {Session: "unrelated", Task: "private-other"}}}
		}}
	r := do(d, http.MethodGet, "/api/snapshot?cards=heads&participant=match", "")
	body := r.Body.String()
	if !strings.Contains(body, `"pendingDelivery":true`) || strings.Contains(body, "private-other") || strings.Contains(body, "not-for-heads") {
		t.Fatal(body)
	}
}

func TestTeamEndpointRequiresVerifiedCaller(t *testing.T) {
	d := Deps{BoardDir: "board", Team: func(context.Context, team.Request) (team.Reply, error) {
		t.Fatal("unauthorized request reached a helper")
		return team.Reply{}, nil
	}}
	for _, action := range []string{"allow", "deny", "delegate", "wait", "context", "stop", "retry", "resend", "stopWorker"} {
		r := do(d, http.MethodPost, "/api/team", `{"action":"`+action+`","card":"id","owner":"abc123","provider":"junie","text":"test"}`)
		if r.Code != http.StatusForbidden {
			t.Fatalf("%s: %d", action, r.Code)
		}
	}
}

func TestTeamOperatorAndAgentChannelsAreSeparate(t *testing.T) {
	pid := 123
	d := Deps{BoardDir: "test", OperatorPID: 123, TeamPID: func(context.Context, string, string) int { return pid },
		TeamAgent:     func(_ context.Context, pid int, q team.Request) bool { return pid == 456 && q.Owner == "abc123" },
		Team:          func(context.Context, team.Request) (team.Reply, error) { return team.Reply{}, nil },
		WriteSettings: func(context.Context, map[string]any) (any, error) { return nil, nil }}
	for _, tc := range []struct {
		caller int
		action string
		want   int
	}{
		{123, "allow", 200}, {456, "allow", 403}, {123, "delegate", 403}, {456, "delegate", 200}, {789, "delegate", 403},
		{123, "helpers.allowed", 200}, {456, "helpers.allowed", 403}, {789, "executors.junie.trust", 403},
	} {
		pid = tc.caller
		method, path, body := "POST", "/api/team", `{"owner":"abc123","card":"task","action":"`+tc.action+`"}`
		if strings.Contains(tc.action, ".") {
			method, path, body = "PATCH", "/api/settings", `{"`+tc.action+`":[]}`
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, &net.TCPAddr{Port: 1234}))
		rec := httptest.NewRecorder()
		New(d).ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%+v returned %d", tc, rec.Code)
		}
	}
}

func TestSessionListResumeUsesCurrentHelperPermissions(t *testing.T) {
	m, err := team.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Initialize("board", "card", []string{"junie"}); err != nil {
		t.Fatal(err)
	}
	starts, stops := 0, 0
	svc := team.Services{Card: func() (board.Card, error) { return board.Card{ID: "card", Session: "owner", Stage: "active"}, nil },
		Checkout: func(context.Context, board.Card, string) (string, string, error) { return "tree", "", nil },
		Start:    func(context.Context, string, string, string) (string, error) { return "child", nil },
		Stop:     func(context.Context, string) error { stops++; return nil }, Resume: func(context.Context, string) error { starts++; return nil }}
	call := func(ctx context.Context, q team.Request) (team.Reply, error) { return m.Do(ctx, "board", svc, q) }
	job, err := call(t.Context(), team.Request{Owner: "owner", Action: "delegate", Provider: "junie", Text: "test"})
	if err != nil {
		t.Fatal(err)
	}
	stop := func() {
		t.Helper()
		if _, err := call(t.Context(), team.Request{Owner: "owner", Action: "stop", ID: job.Jobs[0].ID}); err != nil {
			t.Fatal(err)
		}
	}
	stop()
	d := Deps{HelperAssignment: m.Assignment, OperatorPID: 123, TeamPID: func(context.Context, string, string) int { return 123 },
		Snapshot: func() state.Snapshot {
			return state.Snapshot{Boards: []state.FleetBoard{{Fleet: fleet.Fleet{Name: "test", BoardPath: "board"}}}}
		},
		Fleet:         func(string) (FleetDeps, error) { return FleetDeps{BoardDir: "board", Team: call}, nil },
		ResumeSession: func(string) error { t.Fatal("bypassed helper permissions"); return nil }}
	resume := func() int {
		req := httptest.NewRequest("POST", "/api/sessions/child/resume", strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, &net.TCPAddr{Port: 1234}))
		r := httptest.NewRecorder()
		New(d).ServeHTTP(r, req)
		return r.Code
	}
	if resume() != http.StatusNoContent {
		t.Fatal("authorized resume failed")
	}
	stop()
	if _, err = call(t.Context(), team.Request{Owner: "owner", Provider: "junie", Action: "deny"}); err != nil {
		t.Fatal(err)
	}
	if resume() != http.StatusConflict || starts != 1 || stops != 2 {
		t.Fatal(starts, stops)
	}
}

func TestOperatorWindowCanSpawnCrossReviewDiffAndIntegrate(t *testing.T) {
	var actions []string
	caller := 123
	d := Deps{
		BoardDir:    "board",
		OperatorPID: 123,
		TeamPID:     func(context.Context, string, string) int { return caller },
		Team: func(_ context.Context, q team.Request) (team.Reply, error) {
			actions = append(actions, q.Action)
			return team.Reply{}, nil
		},
	}
	post := func(body string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/team", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, &net.TCPAddr{Port: 1234}))
		rec := httptest.NewRecorder()
		New(d).ServeHTTP(rec, req)
		return rec.Code
	}
	for _, action := range []string{"spawn", "diff", "integrate", "resumeTeam", "send"} {
		if code := post(`{"action":"` + action + `","card":"T-001","owner":"codex:123","provider":"antigravity","role":"reviewer","text":"review"}`); code != http.StatusOK {
			t.Fatalf("operator action %s rejected with HTTP %d", action, code)
		}
	}
	// Non-operator process must still be rejected with 403.
	caller = 999
	if code := post(`{"action":"spawn","card":"T-001","owner":"codex:123","provider":"antigravity","role":"reviewer","text":"review"}`); code != http.StatusForbidden {
		t.Fatalf("foreign process got HTTP %d instead of 403", code)
	}
}
