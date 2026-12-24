package team

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/executor"
)

func TestConcurrentHelpersAndRestart(t *testing.T) {
	root := t.TempDir()
	var mu sync.Mutex
	dirs := map[string]bool{}
	card := board.Card{ID: "test", Session: "abcdef", Stage: "active", Repo: "repo", Body: "before"}
	svc := Services{
		Card: func() (board.Card, error) { return card, nil },
		Checkout: func(_ context.Context, _ board.Card, id string) (string, string, error) {
			return filepath.Join(root, id), "base", nil
		},
		Start: func(_ context.Context, provider, dir, task string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			if dirs[dir] || task == "" {
				return "", errors.New("shared directory or empty prompt")
			}
			dirs[dir] = true
			return provider + "-worker", nil
		},
		Stop: func(context.Context, string) error { return nil },
	}
	m, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	run := func(r Request) (Reply, error) { return m.Do(t.Context(), "fleet", svc, r) }
	q := Request{Action: "delegate", Owner: card.Session, Provider: "junie", Text: "review"}
	if _, err = run(q); err == nil {
		t.Fatal("implicit permission")
	}
	for _, p := range []string{"junie", "codex"} {
		if _, err = run(Request{Action: "allow", Owner: card.Session, Provider: p}); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for _, p := range []string{"junie", "codex"} {
		wg.Go(func() {
			r := q
			r.Provider = p
			if _, e := run(r); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	view, err := run(Request{Action: "show", Owner: card.Session})
	if err != nil || len(view.Jobs) != 2 || len(dirs) != 2 {
		t.Fatalf("%+v; %v", view, err)
	}
	one, two := view.Jobs[0], view.Jobs[1]
	nested := q
	nested.Owner = one.Session
	if _, err = run(nested); err == nil {
		t.Error("nested delegation accepted")
	}
	card.Body = "latest log [[artifact]]"
	got, err := run(Request{Action: "context", ID: one.ID})
	if err != nil || got.Text != card.Body {
		t.Fatalf("%+v %v", got, err)
	}
	svc.Status = func(context.Context, string) (string, error) { return "idle", nil }
	svc.Answer = func(context.Context, string) (string, error) { return "FLEETDECK_RESULT report", nil }
	if _, err = run(Request{Action: "wait", Owner: card.Session, ID: one.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err = run(Request{Action: "stop", Owner: card.Session, ID: two.ID}); err != nil {
		t.Fatal(err)
	}
	m, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	view, err = run(Request{Action: "show", Owner: card.Session})
	if err != nil || view.Jobs[0].Result != "report" || view.Jobs[1].State != "stopped" {
		t.Fatalf("%+v %v", view, err)
	}
	card.Session = "123456"
	if _, err = run(q); err == nil {
		t.Error("former owner still delegates")
	}
}

func TestWorktreeDoesNotCopyLocalEdits(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", out, err)
		}
	}
	git("init", "--initial-branch=test")
	file := filepath.Join(dir, "data")
	if err := os.WriteFile(file, []byte("base"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "data")
	git("-c", "user.name=Tester", "-c", "user.email=test@example.org", "commit", "--signoff", "--message", "test: fixture")
	if err := os.WriteFile(file, []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	path, base, err := Checkout(t.Context(), dir, t.TempDir(), "abc")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(path, "data"))
	if err != nil || string(b) != "base" || base == "" {
		t.Fatalf("%s %v", b, err)
	}
}

func TestFailureAndReopenDoNotLaunchAgain(t *testing.T) {
	dir := t.TempDir()
	m, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := board.Card{ID: "id", Session: "abcdef", Stage: "active"}
	count := 0
	svc := Services{
		Card:     func() (board.Card, error) { return c, nil },
		Checkout: func(context.Context, board.Card, string) (string, string, error) { return "checkout", "base", nil },
		Start:    func(context.Context, string, string, string) (string, error) { count++; return "junie-child", nil },
		Status:   func(context.Context, string) (string, error) { return "idle", nil },
		Answer:   func(context.Context, string) (string, error) { return "FLEETDECK_FAILED cannot read the fixture", nil },
	}
	q := Request{Owner: c.Session, Provider: "junie", Action: "allow"}
	if _, err = m.Do(t.Context(), "test", svc, q); err != nil {
		t.Fatal(err)
	}
	q.Action, q.Text = "delegate", "inspect"
	r, err := m.Do(t.Context(), "test", svc, q)
	if err != nil {
		t.Fatal(err)
	}
	m, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	q.ID, q.Action = r.Jobs[0].ID, "wait"
	got, err := m.Do(t.Context(), "test", svc, q)
	if err != nil || got.Jobs[0].Result != "cannot read the fixture" || got.Jobs[0].State != "failed" || count != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	q.Action = "deny"
	if _, err = m.Do(t.Context(), "test", svc, q); err != nil {
		t.Fatal(err)
	}
	q.Action = "delegate"
	if _, err = m.Do(t.Context(), "test", svc, q); err == nil || count != 1 {
		t.Fatal("denial did not take effect")
	}
}

func TestRejectHelperEvenIfItIsWrittenAsOwner(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := board.Card{ID: "example", Stage: "active", Session: "123456"}
	err = m.save(teamKey("fleet", c.ID), Reply{Allowed: []string{"junie"}, Jobs: []Job{{Session: c.Session}}})
	if err != nil {
		t.Fatal(err)
	}
	svc := Services{Card: func() (board.Card, error) { return c, nil }, Checkout: func(context.Context, board.Card, string) (string, string, error) {
		t.Fatal("helper acquired a worktree")
		return "", "", nil
	}, Start: func(context.Context, string, string, string) (string, error) { return "", nil }}
	if _, err = m.Do(t.Context(), "fleet", svc, Request{Action: "delegate", Owner: c.Session, Provider: "junie", Text: "loop"}); err == nil {
		t.Fatal("accepted cycle")
	}
}

func TestOnlyBoundWorkerCanBeStoppedFromCard(t *testing.T) {
	for _, provider := range []string{"junie", "antigravity"} {
		t.Run(provider, func(t *testing.T) {
			m, err := Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			c := board.Card{ID: "task", Stage: "active", Session: provider + ":01a1a6d4-90a4-70f3-9130-a59ec873d0ba", Executor: provider}
			var stopped []string
			svc := Services{Card: func() (board.Card, error) { return c, nil }, Stop: func(_ context.Context, key string) error { stopped = append(stopped, key); return nil }}
			q := Request{Owner: "stale", Action: "stopWorker"}
			if _, err = m.Do(t.Context(), "fleet", svc, q); err == nil {
				t.Fatal("stopped a stale assignment")
			}
			q.Owner = c.Session
			if _, err = m.Do(t.Context(), "fleet", svc, q); err != nil {
				t.Fatal(err)
			}
			if len(stopped) != 1 || stopped[0] != q.Owner {
				t.Fatal(stopped)
			}
		})
	}
}

func TestTextHelpersGetEmptyPrivateDirectories(t *testing.T) {
	home := t.TempDir()
	plain := filepath.Join(home, "notes")
	if err := os.Mkdir(plain, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plain, "note"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for i, src := range []string{home, plain} {
		path, base, err := Workspace(t.Context(), home, src, "", root, []string{"one", "two"}[i])
		if err != nil || base != "" || filepath.Dir(path) != root {
			t.Fatal(path, base, err)
		}
		if files, e := os.ReadDir(path); e != nil || len(files) != 0 {
			t.Fatal(files, e)
		}
	}
	if err := os.WriteFile(filepath.Join(plain, ".git"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Workspace(t.Context(), home, plain, "", root, "three"); err == nil {
		t.Fatal("ignored damaged checkout")
	}
}

func TestDefaultPermissionsAndRetry(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := board.Card{ID: "task", Stage: "active", Session: "abcdef"}
	if err = m.Initialize("fleet", c.ID, []string{"junie"}); err != nil {
		t.Fatal(err)
	}
	if err = m.Initialize("fleet", c.ID, []string{"codex"}); err != nil {
		t.Fatal(err)
	}
	count := 0
	svc := Services{Card: func() (board.Card, error) { return c, nil },
		Checkout: func(context.Context, board.Card, string) (string, string, error) {
			count++
			if count == 1 {
				return "", "", errors.New("no folder")
			}
			return "private", "", nil
		},
		Start: func(_ context.Context, provider, dir, task string) (string, error) {
			if provider != "junie" || task != "count" || dir != "private" {
				t.Fatal(provider, task)
			}
			return "child", nil
		}}
	if _, err = m.Do(t.Context(), "fleet", svc, Request{Owner: c.Session, Action: "delegate", Provider: "junie", Text: "count"}); err == nil {
		t.Fatal("expected start failure")
	}
	view := m.View("fleet", c.ID)
	if len(view.Jobs) != 1 {
		t.Fatal(view)
	}
	retry := Request{Owner: c.Session, Action: "retry", ID: view.Jobs[0].ID, Text: "substituted", Provider: "codex"}
	r, err := m.Do(t.Context(), "fleet", svc, retry)
	if err != nil || len(r.Jobs) != 1 || r.Jobs[0].Session != "child" {
		t.Fatal(r, err)
	}
	if _, err = m.Do(t.Context(), "fleet", svc, retry); err == nil || count != 2 {
		t.Fatal("duplicate retry")
	}
}

func TestFinalAnswerVariants(t *testing.T) {
	for _, sample := range []struct{ raw, state, text string }{
		{"FLEETDECK_RESULT: 5", "completed", "5"},
		{"FLEETDECK_RESULT: {\"Тыг\":1,\"тыгыдык\":2,\"туц\":2}", "completed", "{\"Тыг\":1,\"тыгыдык\":2,\"туц\":2}"},
		{"FLEETDECK_RESULT\nfirst\nsecond", "completed", "first\nsecond"},
		{"FLEETDECK_FAILED: unavailable", "failed", "unavailable"},
		{"FLEETDECK_RESULTED wrong", "", ""},
		{"FLEETDECK_RESULT:", "", ""},
		{"still working", "", ""},
	} {
		state, text := FinalAnswer(sample.raw)
		if state != sample.state || text != sample.text {
			t.Errorf("%q returned %q %q", sample.raw, state, text)
		}
	}
}

func TestUnconfirmedJunieDeliveryRequiresOperatorAction(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := board.Card{ID: "task", Session: "abc123", Stage: "active"}
	if err = m.Initialize("board", c.ID, []string{"junie"}); err != nil {
		t.Fatal(err)
	}
	count := 0
	svc := Services{
		Card:     func() (board.Card, error) { return c, nil },
		Checkout: func(context.Context, board.Card, string) (string, string, error) { return "private", "", nil },
		Start:    func(context.Context, string, string, string) (string, error) { return "junie:helper", nil },
		Send:     func(context.Context, string, string, string) error { return executor.ErrDeliveryUnknown },
		Status:   func(context.Context, string) (string, error) { return "idle", nil },
		Resend: func(_ context.Context, key string) error {
			if key != "junie:helper" {
				t.Fatal(key)
			}
			count++
			return nil
		},
	}
	q := Request{Owner: c.Session, Provider: "junie", Action: "delegate", Text: "task"}
	do := func() (Reply, error) { return m.Do(t.Context(), "board", svc, q) }
	r, e := do()
	if e != nil || len(r.Jobs) != 1 || !r.Jobs[0].PendingDelivery {
		t.Fatal(r, e)
	}
	q.ID, q.Action = r.Jobs[0].ID, "wait"
	r, e = do()
	if e != nil || count != 0 || r.Jobs[0].State != "waiting" {
		t.Fatal(r, e, count)
	}
	q.Action = "resend"
	if _, e = do(); e != nil || count != 1 {
		t.Fatal(e, count)
	}
	if _, e = do(); e == nil || count != 1 {
		t.Fatal("duplicate submission")
	}
}

func TestLateJunieSubmissionClearsWarningWithoutResending(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := board.Card{ID: "card", Session: "owner", Stage: "active"}
	row := Job{ID: "id", Owner: "owner", Session: "child", Provider: "junie", State: "running", PendingDelivery: true}
	if err = m.save(teamKey("board", c.ID), Reply{Allowed: []string{"junie"}, Jobs: []Job{row}}); err != nil {
		t.Fatal(err)
	}
	svc := Services{Card: func() (board.Card, error) { return c, nil },
		Status:    func(context.Context, string) (string, error) { return "idle", nil },
		Submitted: func(context.Context, string) (bool, error) { return true, nil },
		Answer:    func(context.Context, string) (string, error) { return "FLEETDECK_RESULT 12", nil },
		Resend:    func(context.Context, string) error { t.Fatal("sent twice"); return nil }}
	q := Request{Owner: "owner", ID: "id", Action: "wait"}
	r, err := m.Do(t.Context(), "board", svc, q)
	if err != nil || r.Jobs[0].PendingDelivery || r.Jobs[0].State != "completed" || r.Jobs[0].Result != "12" {
		t.Fatal(r, err)
	}
	q.Action = "resend"
	if _, err = m.Do(t.Context(), "board", svc, q); err == nil {
		t.Fatal("accepted a stale button")
	}
}

func TestFinalAnswerOutlivesHelperOrOriginalOwner(t *testing.T) {
	for _, status := range []string{"stopped", "dead", "idle"} {
		t.Run(status, func(t *testing.T) {
			dir := t.TempDir()
			m, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			c := board.Card{ID: "shared", Session: "old", Stage: "active"}
			row := Job{ID: "id", Owner: c.Session, Session: "child", Provider: "junie", State: "running"}
			if err = m.save(teamKey("board", c.ID), Reply{Jobs: []Job{row}}); err != nil {
				t.Fatal(err)
			}
			m, err = Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			svc := Services{Card: func() (board.Card, error) { return c, nil },
				Status: func(context.Context, string) (string, error) { return status, nil },
				Answer: func(context.Context, string) (string, error) { return "FLEETDECK_RESULT recovered", nil }}
			q := Request{Owner: "old", ID: row.ID, Action: "wait"}
			if status == "idle" {
				c.Session = "new"
				if _, err = m.Do(t.Context(), "board", svc, q); err == nil {
					t.Fatal("old owner can still read results")
				}
				q.Owner = c.Session
			}
			r, err := m.Do(t.Context(), "board", svc, q)
			if err != nil || r.Jobs[0].State != "completed" || r.Jobs[0].Result != "recovered" {
				t.Fatal(r, err)
			}
		})
	}
}

func TestStopHelperOnJournalFailureAfterStart(t *testing.T) {
	dir := t.TempDir()
	m, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Initialize("fleet", "id", []string{"junie"}); err != nil {
		t.Fatal(err)
	}
	stopped := ""
	svc := Services{Card: func() (board.Card, error) { return board.Card{ID: "id", Session: "owner", Stage: "active"}, nil },
		Checkout: func(context.Context, board.Card, string) (string, string, error) { return "private", "", nil },
		Start:    func(context.Context, string, string, string) (string, error) { m.path = dir; return "child", nil },
		Stop:     func(_ context.Context, key string) error { stopped = key; return nil },
		Send:     func(context.Context, string, string, string) error { t.Fatal("sent an untracked task"); return nil }}
	_, err = m.Do(t.Context(), "fleet", svc, Request{Action: "delegate", Owner: "owner", Provider: "junie", Text: "test"})
	if err == nil || stopped != "child" {
		t.Fatal(stopped, err)
	}
}

func TestStopResumeAndStopAgain(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	j := Job{ID: "job", Session: "helper", Owner: "owner", Provider: "junie", State: "running"}
	if err = m.save(teamKey("fleet", "card"), Reply{Allowed: []string{"junie"}, Jobs: []Job{j}}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	svc := Services{Card: func() (board.Card, error) { return board.Card{ID: "card", Session: "owner", Stage: "active"}, nil },
		Stop:   func(context.Context, string) error { calls++; return nil },
		Resume: func(context.Context, string) error { calls++; return nil }}
	for _, action := range []string{"stop", "resume", "stop"} {
		if _, err = m.Do(t.Context(), "fleet", svc, Request{Action: action, Owner: "owner", ID: "job"}); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 3 || m.View("fleet", "card").Jobs[0].State != "stopped" {
		t.Fatal(calls)
	}
}

func TestStoppedHistoryFailureCanRecover(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	j := Job{ID: "j", Provider: "junie", Owner: "a", Session: "s", State: "running"}
	if err = m.save(teamKey("board", "task"), Reply{Jobs: []Job{j}}); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	svc := Services{Card: func() (board.Card, error) { return board.Card{ID: "task", Session: "a", Stage: "active"}, nil },
		Status: func(context.Context, string) (string, error) { return "stopped", nil },
		Answer: func(context.Context, string) (string, error) {
			attempts++
			if attempts == 1 {
				return "", errors.New("read failed")
			}
			return "FLEETDECK_RESULT restored", nil
		}}
	q := Request{Owner: "a", ID: "j", Action: "wait"}
	first, err := m.Do(t.Context(), "board", svc, q)
	if err != nil || len(first.Jobs) != 1 || first.Jobs[0].State != "stopped" {
		t.Fatal(first, err)
	}
	got, err := m.Do(t.Context(), "board", svc, q)
	if err != nil || got.Jobs[0].Result != "restored" {
		t.Fatal(got, err)
	}
}

func TestCompletedSessionCanResumeAndStopWithoutLosingAnswer(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	j := Job{ID: "j", Provider: "junie", Owner: "a", Session: "s", State: "completed", Result: "answer"}
	if err = m.save(teamKey("board", "task"), Reply{Allowed: []string{"junie"}, Jobs: []Job{j}}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	svc := Services{Card: func() (board.Card, error) { return board.Card{ID: "task", Session: "a", Stage: "active"}, nil },
		Resume: func(context.Context, string) error { calls++; return nil }, Stop: func(context.Context, string) error {
			calls++
			reopened, e := Open(filepath.Dir(m.path))
			if e != nil || reopened.View("board", "task").Jobs[0].Result != "answer" {
				t.Fatal("lost completed answer during stop", e)
			}
			return nil
		}}
	for _, op := range []string{"resume", "stop"} {
		if _, e := m.Do(t.Context(), "board", svc, Request{Owner: "a", ID: "j", Action: op}); e != nil {
			t.Fatal(e)
		}
	}
	if calls != 2 || m.View("board", "task").Jobs[0].Result != "answer" {
		t.Fatal(calls)
	}
}

func TestRevokingAntigravityDuringStartupPreventsDelivery(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := board.Card{ID: "task", Stage: "active", Session: "abcdef"}
	ctx := t.Context()
	q := Request{Owner: c.Session, Action: "allow", Provider: "antigravity", Text: "read only"}
	var stopped, delivered bool
	svc := Services{Card: func() (board.Card, error) { return c, nil }, Checkout: func(context.Context, board.Card, string) (string, string, error) { return "tree", "head", nil },
		Stop: func(context.Context, string) error { stopped = true; return nil },
		Send: func(context.Context, string, string, string) error { delivered = true; return nil }}
	svc.Start = func(context.Context, string, string, string) (string, error) {
		deny := q
		deny.Action = "deny"
		if _, e := m.Do(ctx, "fleet", svc, deny); e != nil {
			t.Fatal(e)
		}
		return "antigravity:01a1a6d4-90a4-70f3-9130-a59ec873d0ba", nil
	}
	if _, err = m.Do(ctx, "fleet", svc, q); err != nil {
		t.Fatal(err)
	}
	q.Action = "delegate"
	_, err = m.Do(ctx, "fleet", svc, q)
	if !errors.Is(err, board.ErrStale) || delivered || !stopped {
		t.Fatalf("revoked during startup: delivered=%v, stopped=%v, err=%v", delivered, stopped, err)
	}
}
