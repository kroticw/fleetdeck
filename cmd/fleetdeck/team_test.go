package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/config"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/fleet"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
	"github.com/kroticw/fleetdeck/internal/review"
	"github.com/kroticw/fleetdeck/internal/server"
	"github.com/kroticw/fleetdeck/internal/state"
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
	replies := make(chan codexruntime.FleetReply, 1)
	bind := func(context.Context, string, executor.Key) (codexruntime.Record, teamRPC, error) {
		return codexruntime.Record{Role: executor.Helper}, func(_ context.Context, method string, in, out any) error {
			switch method {
			case "fleet.claim":
				*out.(*codexruntime.FleetCall) = codexruntime.FleetCall{Token: "call", Tool: "team_context", Arguments: []byte("{}")}
			case "fleet.reply":
				replies <- in.(codexruntime.FleetReply)
			}
			return nil
		}, nil
	}
	deps := server.Deps{Snapshot: func() state.Snapshot {
		var s state.SessionView
		s.Short, s.Lifecycle = "codex:helper", "live"
		return state.Snapshot{Sessions: []state.SessionView{s}, Boards: []state.FleetBoard{{Fleet: fleet.Fleet{BoardPath: "board"}, Cards: []board.Card{c}}}}
	}, Fleet: func(string) (server.FleetDeps, error) { return server.FleetDeps{BoardDir: "board", Team: call}, nil }}
	serveTeamCalls(t.Context(), runOpts{teams: m, teamConnect: bind}, deps)
	select {
	case reply := <-replies:
		if reply.OK || strings.Contains(reply.Text, c.Body) || reply.Token != "call" {
			t.Fatal(reply)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no reply to stale helper")
	}
}

func TestStoppedCodexHelperRecoversLocalAnswerWithoutResume(t *testing.T) {
	root := t.TempDir()
	f := fleet.Fleet{Name: "test", BoardPath: filepath.Join(root, "board")}
	if err := os.MkdirAll(board.CardsDir(f.BoardPath), 0700); err != nil {
		t.Fatal(err)
	}
	path, err := board.CreateCard(f.BoardPath, board.NewCard{Title: "test", Zone: "planned"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err = board.SetFields(path, []board.FieldWrite{{Field: "session", Value: "aabbccdd"}, {Field: "stage", Value: "active"}}); err != nil {
		t.Fatal(err)
	}
	card, err := board.ParseCard(path)
	if err != nil {
		t.Fatal(err)
	}
	key := executor.Key("codex:" + runtimeTestThread)
	cfg := config.Default()
	cfg.Codex.Home = filepath.Join(root, "home")
	dir := filepath.Join(cfg.Codex.Home, "sessions", "2026", "12", "21")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "rollout-date-"+runtimeTestThread+".jsonl")
	raw := "{\"type\":\"session_meta\",\"payload\":{\"id\":\"" + runtimeTestThread + "\",\"cwd\":\"/repo\",\"source\":\"cli\"}}\n" + `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"FLEETDECK_RESULT retained"}]}}` + "\n"
	if err = os.WriteFile(file, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	reg, err := executor.NewRegistry(executor.Adapter{ID: executor.Codex,
		List: func(context.Context) ([]executor.Session, error) {
			return []executor.Session{{Key: key, NativeID: runtimeTestThread, Lifecycle: "stopped"}}, nil
		},
		History: func(context.Context, executor.Key) ([]executor.Entry, error) { return nil, executor.ErrUnavailable }})
	if err != nil {
		t.Fatal(err)
	}
	tm, err := team.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = tm.Initialize(f.BoardPath, card.ID, []string{"codex"}); err != nil {
		t.Fatal(err)
	}
	svc := team.Services{Card: func() (board.Card, error) { return card, nil },
		Checkout: func(context.Context, board.Card, string) (string, string, error) { return "tree", "", nil },
		Start:    func(context.Context, string, string, string) (string, error) { return string(key), nil }}
	q := team.Request{Action: "delegate", Owner: card.Session, Provider: "codex", Text: "inspect", Card: card.ID}
	r, err := tm.Do(t.Context(), f.BoardPath, svc, q)
	if err != nil {
		t.Fatal(err)
	}
	q.Action, q.ID = "wait", r.Jobs[0].ID
	next := teamServices(runOpts{teams: tm}, NewCollector(cfg, nil, nil, ""), f, &orchestrator.Dispatcher{Executors: reg})
	got, err := next(t.Context(), q)
	if err != nil || got.Jobs[0].State != "completed" || got.Jobs[0].Result != "retained" {
		t.Fatal(got, err)
	}
}

func TestCodexReviewRequiresCurrentReviewer(t *testing.T) {
	lead := initRepo(t)
	path := filepath.Join(lead, "calc.py")
	if err := os.WriteFile(path, []byte("return left + right\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git(t, lead, "add", "--", "calc.py")
	git(t, lead, "commit", "--quiet", "--message", "seed")
	if err := os.WriteFile(path, []byte("return left - right\n"), 0600); err != nil {
		t.Fatal(err)
	}
	isolated := filepath.Join(t.TempDir(), "review")
	git(t, lead, "worktree", "add", "--detach", isolated, "HEAD")
	for _, tt := range []struct {
		role, stage string
		allow       bool
	}{
		{"implementer", "current", false}, {"reviewer", "transferred", false}, {"reviewer", "current", true},
	} {
		t.Run(tt.role+"/"+tt.stage, func(t *testing.T) {
			root := t.TempDir()
			m, err := team.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			c := board.Card{ID: "T-001", Session: "owner", Stage: "active"}
			const helper = "codex:00000000-0000-4000-8000-000000000001"
			var delivered []string
			svc := team.Services{
				Deliver: func(_ context.Context, session, _ string) error { delivered = append(delivered, session); return nil },
				Card:    func() (board.Card, error) { return c, nil },
				Checkout: func(context.Context, board.Card, string) (string, string, error) {
					return isolated, git(t, isolated, "rev-parse", "HEAD"), nil
				},
				Start: func(context.Context, string, string, string) (string, error) { return helper, nil },
			}
			call := func(ctx context.Context, q team.Request) (team.Reply, error) { return m.Do(ctx, root, svc, q) }
			if err = m.Initialize(root, c.ID, []string{"codex"}); err != nil {
				t.Fatal(err)
			}
			row, err := call(t.Context(), team.Request{Owner: c.Session, Action: "spawn", Provider: "codex", Role: tt.role, Text: "check"})
			if err != nil {
				t.Fatal(err)
			}
			prior := c
			if tt.stage == "transferred" {
				c.Session = "other"
			}
			replies := make(chan codexruntime.FleetReply, 1)
			request := codexruntime.FleetCall{Tool: "review_read_diff", Arguments: []byte(`{"path":"calc.py"}`)}
			bind := func(_ context.Context, _ string, key executor.Key) (codexruntime.Record, teamRPC, error) {
				if key != helper {
					return codexruntime.Record{}, nil, executor.ErrInvalidKey
				}
				return codexruntime.Record{Role: executor.Helper, Key: key}, func(_ context.Context, method string, in, out any) error {
					switch method {
					case "fleet.claim":
						*out.(*codexruntime.FleetCall) = request
					case "fleet.reply":
						replies <- in.(codexruntime.FleetReply)
					}
					return nil
				}, nil
			}
			deps := server.Deps{Fleet: func(string) (server.FleetDeps, error) {
				return server.FleetDeps{BoardDir: root, Team: call, ReviewWorkdir: func(context.Context, board.Card) (string, error) { return lead, nil }}, nil
			}}
			invoke := func() codexruntime.FleetReply {
				claimTeamCall(t.Context(), runOpts{teams: m, teamConnect: bind}, deps, "test", root, prior, helper, row.Jobs[0].ID)
				select {
				case reply := <-replies:
					return reply
				case <-time.After(2 * time.Second):
					t.Fatal("no reply")
					return codexruntime.FleetReply{}
				}
			}
			diff := invoke()
			if diff.OK != tt.allow || strings.Contains(diff.Text, "+return left - right") != tt.allow {
				t.Errorf("diff reply %v", diff)
			}
			request = codexruntime.FleetCall{Tool: "review_submit_findings", Arguments: []byte(`{"summary":"checked","verdict":"comment"}`)}
			reply := invoke()
			result, err := review.Load(review.Dir(root, c.ID))
			if err != nil || reply.OK != tt.allow || (len(result.Rounds) == 1) != tt.allow {
				t.Fatalf("reply=%v rounds=%d err=%v", reply, len(result.Rounds), err)
			}
			if len(delivered) != 0 {
				t.Errorf("submission triggered unsolicited delivery to %v", delivered)
			}
			if tt.allow && result.Rounds[0].Delivery != "pending" {
				t.Errorf("unexpected initial delivery: %q", result.Rounds[0].Delivery)
			}

		})
	}
}
