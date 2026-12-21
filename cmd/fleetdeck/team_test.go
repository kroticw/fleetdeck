package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/team"
)

func TestHelperTextAndStatusArePreserved(t *testing.T) {
	text := "  a  b\n   c\n"
	got, err := readSubtask(strings.NewReader(text))
	if err != nil || got != text {
		t.Fatalf("%q %v", got, err)
	}
	if _, err = readSubtask(strings.NewReader(strings.Repeat("a", 8192) + "\nextra")); err == nil {
		t.Fatal("silently truncated")
	}
	if !strings.Contains(helperPrompt("read", text), `"  a  b\n   c\n"`) {
		t.Fatal("lost task layout")
	}
	state, msg := team.FinalAnswer(helperAnswer("FLEETDECK_FAILED password field missing"))
	if state != "failed" || msg != "[redacted]" {
		t.Fatal(state, msg)
	}
}
func TestTeamCallerUsesConnectionOwner(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native client identity on macOS")
	}
	ch := make(chan int, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		ch <- teamClientPID(r.Context(), r.RemoteAddr, r.Context().Value(http.LocalAddrContextKey).(interface{ String() string }).String())
	}))
	defer srv.Close()
	res, err := srv.Client().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if got := <-ch; got != os.Getpid() {
		t.Fatalf("got pid %d", got)
	}
	if got := teamClientPID(context.Background(), "wrong", "bad"); got != 0 {
		t.Fatal(got)
	}
}

func TestTeamAgentRejectsDifferentProcessEvenWithCorrectSessionKey(t *testing.T) {
	tm, err := team.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	reg, err := executor.NewRegistry(executor.Adapter{ID: executor.Claude, List: func(context.Context) ([]executor.Session, error) {
		return []executor.Session{{Key: "abcdef", Lifecycle: "live", PID: os.Getpid()}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	can := teamAgent(tm, "board", reg)
	q := team.Request{Action: "delegate", Owner: "abcdef"}
	if !can(t.Context(), os.Getpid(), q) || can(t.Context(), os.Getppid(), q) || can(t.Context(), 0, q) {
		t.Fatal("caller not bound to process")
	}
}

func TestCodexHelperContextRefusedAfterHandoff(t *testing.T) {
	m, err := team.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := board.Card{Session: "first", ID: "card", Stage: "active", Body: "private"}
	svc := team.Services{Card: func() (board.Card, error) { return c, nil },
		Checkout: func(context.Context, board.Card, string) (string, string, error) { return "tree", "", nil },
		Start:    func(context.Context, string, string, string) (string, error) { return "codex:helper", nil }}
	call := func(ctx context.Context, q team.Request) (team.Reply, error) { return m.Do(ctx, "board", svc, q) }
	if err = m.Initialize("board", c.ID, []string{"codex"}); err != nil {
		t.Fatal(err)
	}
	row, err := call(t.Context(), team.Request{Owner: c.Session, Action: "delegate", Provider: "codex", Text: "test"})
	if err != nil {
		t.Fatal(err)
	}
	id := row.Jobs[0].ID
	get := func() (team.Reply, error) {
		return teamTool(t.Context(), call, c, id, codexruntime.FleetCall{Tool: "team_context", Arguments: []byte("{}")})
	}
	if v, e := get(); e != nil || v.Text != c.Body {
		t.Fatal(v, e)
	}
	c.Session = "other"
	if v, e := get(); e == nil || v.Text != "" {
		t.Fatal("stale helper received context")
	}
}
