package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"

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
