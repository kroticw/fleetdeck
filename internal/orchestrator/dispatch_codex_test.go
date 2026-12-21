package orchestrator

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/kroticw/fleetdeck/internal/executor"
)

const codexKey = "codex:83879aa5-dc4b-40a3-a5af-613e0733e32a"

func codexCard(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Replace(workCard, "stage: new", "stage: new\nexecutor: codex", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func codexDispatcher(t *testing.T, f *fakeWorker, receipt executor.DeliveryState) (*Dispatcher, string, *[]string) {
	t.Helper()
	d, path := dispatcher(t, f)
	codexCard(t, path)
	var ops []string
	f.codex = &executor.Adapter{
		ID: executor.Codex,
		Start: func(_ context.Context, req executor.StartRequest) (executor.Session, error) {
			f.steps = append(f.steps, "codex-start:"+req.CWD+":"+req.Card+":"+req.Name)
			return executor.Session{Key: codexKey}, nil
		},
		Send: func(_ context.Context, key executor.Key, m executor.Message) (executor.Receipt, error) {
			f.steps = append(f.steps, "codex-send:"+string(key)+":"+m.Text)
			ops = append(ops, m.OperationID)
			return executor.Receipt{OperationID: m.OperationID, State: receipt}, nil
		},
	}
	d.Executors = f.registry()
	return d, path, &ops
}

func TestDispatchHandsACodexCardToCodexInTheSameOrder(t *testing.T) {
	f := newWorker()
	d, path, ops := codexDispatcher(t, f, executor.Accepted)
	res, err := d.Dispatch(context.Background(), Work{Card: path})
	if err != nil || !res.OK || res.Session != codexKey {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	want := []string{"codex-start:", "set:T-042-card.md:session=" + codexKey + ":was=", "set:T-042-card.md:stage=active:was=new", "codex-send:" + codexKey + ":"}
	if len(f.steps) != len(want) {
		t.Fatalf("steps %v", f.steps)
	}
	for i, prefix := range want {
		if !strings.HasPrefix(f.steps[i], prefix) {
			t.Fatalf("step %d = %q, want %q…", i, f.steps[i], prefix)
		}
	}
	if !strings.Contains(f.steps[0], ":"+path+":") || !strings.Contains(f.steps[3], CodexTask("", path)) {
		t.Fatalf("codex start or task lacks the card: %v", f.steps)
	}
	if len(*ops) != 1 || len((*ops)[0]) < 8 {
		t.Fatalf("the task needs one operation ID: %v", *ops)
	}
}

func TestDispatchNeverResendsAnUnconfirmedCodexTask(t *testing.T) {
	f := newWorker()
	d, path, ops := codexDispatcher(t, f, executor.DeliveryUnknown)
	res, err := d.Dispatch(context.Background(), Work{Card: path})
	if err != nil || res.OK || len(*ops) != 1 {
		t.Fatalf("res=%+v err=%v ops=%v", res, err, *ops)
	}
	last := res.Steps[len(res.Steps)-1]
	if last.Name != "task" || !strings.Contains(last.Error, "not confirmed") {
		t.Fatalf("unknown delivery step: %+v", last)
	}
}

func TestDispatchRefusesCodexWhenItIsNotConfigured(t *testing.T) {
	f := newWorker()
	d, path := dispatcher(t, f)
	codexCard(t, path)
	if _, err := d.Dispatch(context.Background(), Work{Card: path}); !errors.Is(err, ErrCannotStart) || len(f.steps) != 0 {
		t.Fatalf("err=%v steps=%v", err, f.steps)
	}
}

// Codex has no card-keeping skill (it is a Claude Code plugin), and a Codex
// agent left without it set its own card to done (T-216). Its task carries the
// rules that skill would have given it.
func TestACodexTaskCarriesTheCardKeepingRules(t *testing.T) {
	for _, lang := range []string{"en", "ru"} {
		text := CodexTask(lang, "/b/cards/T-042-card.md")
		for _, rule := range []string{"/b/cards/T-042-card.md", "stage: review", "done", "stage: blocked", "## Лог", "10/20/40/60/80/100"} {
			if !strings.Contains(text, rule) {
				t.Errorf("%s task lacks %q: %s", lang, rule, text)
			}
		}
		if strings.Contains(text, "\n") {
			t.Errorf("%s task is more than one line: %q", lang, text)
		}
	}
	if strings.Contains(Task("en", "/b/c.md"), "stage: review") {
		t.Fatal("the Claude task names the rules its skill already gives")
	}
}

// A round of review tells a Codex session how to answer, which for Claude the
// skill's review section does.
func TestACodexReviewRoundCarriesTheAnswersForm(t *testing.T) {
	for _, lang := range []string{"en", "ru"} {
		text := CodexReviewRound(lang, 2, "/b/reviews/T-057/comments.json", "/b/reviews/T-057/replies.md")
		for _, part := range []string{"2", "/b/reviews/T-057/comments.json", "/b/reviews/T-057/replies.md", "## c3", "status: fixed", "declined", "question", "/b/scripts/validate_review.py"} {
			if !strings.Contains(text, part) {
				t.Errorf("%s round lacks %q: %s", lang, part, text)
			}
		}
	}
}

func TestCodexAppointmentUsesBoardInsteadOfWorkerCard(t *testing.T) {
	f := &fleet{}
	a := appointer(f, workspace(t))
	var got executor.StartRequest
	var err error
	a.Executors, err = executor.NewRegistry(executor.Adapter{ID: executor.Codex,
		Start: func(_ context.Context, r executor.StartRequest) (executor.Session, error) {
			got = r
			return executor.Session{Key: codexKey}, nil
		},
		Send: func(_ context.Context, k executor.Key, m executor.Message) (executor.Receipt, error) {
			if k != codexKey || !strings.Contains(m.Text, BriefPath(a.Paths)) || m.OperationID == "" {
				t.Fatal("wrong brief routing")
			}
			return executor.Receipt{State: executor.Accepted}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.Appoint(t.Context(), Request{New: true, Executor: "codex"})
	if err != nil || !res.OK || f.pinned != codexKey || got.Card != "" || got.Board != a.Paths.Board || got.CWD != a.Paths.Board || got.Role != "orchestrator" {
		t.Fatalf("appointment %+v %+v %v", res, got, err)
	}
}

func TestJunieCannotLeadFleet(t *testing.T) {
	_, err := (&Appointer{}).Appoint(t.Context(), Request{New: true, Executor: "junie"})
	if !errors.Is(err, ErrBadRequest) {
		t.Fatal(err)
	}
	_, err = NewTransfers(t.TempDir()).Do(t.Context(), "fleet", "", TransferRequest{Kind: "orchestrator", Executor: "junie"}, TransferOps{})
	if !errors.Is(err, ErrBadRequest) {
		t.Fatal(err)
	}
}

func TestDispatchReleasesUnboundJunieReservation(t *testing.T) {
	f := newWorker()
	f.setErr = errors.New("stale assignment")
	d, path := dispatcher(t, f)
	if err := os.WriteFile(path, []byte(strings.Replace(workCard, "stage: new", "stage: new\nexecutor: junie", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	key := executor.Key(strings.Replace(codexKey, "codex:", "junie:", 1))
	stopped := false
	a := executor.Adapter{ID: executor.Junie,
		Start: func(context.Context, executor.StartRequest) (executor.Session, error) {
			return executor.Session{Key: key}, nil
		},
		Send: func(context.Context, executor.Key, executor.Message) (executor.Receipt, error) {
			t.Fatal("sent before binding")
			return executor.Receipt{}, nil
		},
		Stop: func(_ context.Context, k executor.Key) error { stopped = k == key; return nil }}
	var err error
	d.Executors, err = executor.NewRegistry(a)
	if err != nil {
		t.Fatal(err)
	}
	result, err := d.Dispatch(t.Context(), Work{Card: path})
	if err != nil || result.OK || !stopped {
		t.Fatal(result, err)
	}
}
