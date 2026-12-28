package team

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kroticw/fleetdeck/internal/board"
)

func initTestRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	run("init")
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte("package app\n\nfunc Version() int { return 1 }\n"), 0644); err != nil {
		t.Fatal(err)
	}
	run("add", "app.go")
	run("-c", "commit.gpgsign=false", "commit", "-m", "initial")
	return repo
}

func TestTeamRolesHopBudgetDiffIntegrateAndSafePrune(t *testing.T) {
	leadRepo := initTestRepo(t)
	treeRoot := t.TempDir()
	storeDir := t.TempDir()

	card := board.Card{
		ID:       "T-050",
		Session:  "abcdef12",
		Stage:    "active",
		Executor: "claude",
		Worktree: leadRepo,
		Body:     "# Implement feature",
	}

	var delivered []string
	svc := Services{
		Card: func() (board.Card, error) { return card, nil },
		LeadWorkdir: func(context.Context, board.Card) (string, error) {
			return leadRepo, nil
		},
		Checkout: func(ctx context.Context, _ board.Card, id string) (string, string, error) {
			return Checkout(ctx, leadRepo, treeRoot, id)
		},
		Start: func(_ context.Context, provider, _, _ string) (string, error) {
			return provider + ":11111111-1111-1111-1111-111111111111", nil
		},
		Deliver: func(_ context.Context, sess, text string) error {
			delivered = append(delivered, sess+"|"+text)
			return nil
		},
		Stop: func(context.Context, string) error { return nil },
	}

	m, err := Open(storeDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Initialize("fleet", card.ID, []string{"codex", "antigravity", "junie"}); err != nil {
		t.Fatal(err)
	}

	// 1. Spawn implementer and read-only reviewer; verify handles and read-only session flag.
	implReply, err := m.Do(t.Context(), "fleet", svc, Request{
		Action:   "spawn",
		Card:     card.ID,
		Owner:    card.Session,
		Provider: "codex",
		Role:     "implementer",
		Text:     "write helper.go",
	})
	if err != nil || len(implReply.Jobs) != 1 || implReply.Jobs[0].Handle != "impl-1" {
		t.Fatalf("spawn implementer failed: %+v err=%v", implReply, err)
	}
	implJob := implReply.Jobs[0]
	if m.IsReadOnlySession(implJob.Session) {
		t.Fatal("implementer should not be read-only")
	}

	revReply, err := m.Do(t.Context(), "fleet", svc, Request{
		Action:   "spawn",
		Card:     card.ID,
		Owner:    card.Session,
		Provider: "antigravity",
		Role:     "reviewer",
		Text:     "audit security",
	})
	if err != nil || revReply.Jobs[0].Handle != "rev-1" {
		t.Fatalf("spawn reviewer failed: %+v err=%v", revReply, err)
	}
	revJob := revReply.Jobs[0]
	if !m.IsReadOnlySession(revJob.Session) {
		t.Fatal("reviewer must be marked read-only")
	}

	// 2. Enforce max_parallel = 3 budget.
	_, err = m.Do(t.Context(), "fleet", svc, Request{
		Action:   "spawn",
		Card:     card.ID,
		Owner:    card.Session,
		Provider: "junie",
		Role:     "tester",
		Text:     "add tests",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Do(t.Context(), "fleet", svc, Request{
		Action:   "spawn",
		Card:     card.ID,
		Owner:    card.Session,
		Provider: "codex",
		Text:     "fourth parallel helper",
	}); !errors.Is(err, ErrParallelBudgetExceeded) {
		t.Fatalf("expected ErrParallelBudgetExceeded, got %v", err)
	}

	// 3. Enforce max_autonomous_hops = 6 budget and operator reset.
	for i := range DefaultMaxAutonomousHops {
		_, sErr := m.Do(t.Context(), "fleet", svc, Request{
			Action: "send",
			Card:   card.ID,
			Owner:  card.Session,
			From:   "@lead",
			To:     "@impl-1",
			Text:   "ping",
		})
		if sErr != nil {
			t.Fatalf("hop %d failed early: %v", i, sErr)
		}
	}
	if _, err := m.Do(t.Context(), "fleet", svc, Request{
		Action: "send",
		Card:   card.ID,
		Owner:  card.Session,
		From:   "@lead",
		To:     "@impl-1",
		Text:   "over budget",
	}); !errors.Is(err, ErrHopBudgetExceeded) {
		t.Fatalf("expected ErrHopBudgetExceeded, got %v", err)
	}
	// Operator message resets hop budget and unpauses team!
	if _, err := m.Do(t.Context(), "fleet", svc, Request{
		Action: "send",
		Card:   card.ID,
		Owner:  card.Session,
		From:   "@operator",
		To:     "@team",
		Text:   "proceed with integration",
	}); err != nil {
		t.Fatalf("operator message failed to unpause team: %v", err)
	}
	if view := m.View("fleet", card.ID); view.Paused || view.AutonomousHops != 0 {
		t.Fatalf("expected unpaused team with 0 hops, got %+v", view)
	}

	// 4. Write untracked + modified file in impl-1 worktree, inspect diff, integrate into Lead, and prune!
	if err := os.WriteFile(filepath.Join(implJob.Worktree, "helper.go"), []byte("package app\n\nfunc Helper() string { return \"ok\" }\n"), 0644); err != nil {
		t.Fatal(err)
	}
	diffReply, err := m.Do(t.Context(), "fleet", svc, Request{
		Action: "diff",
		Card:   card.ID,
		Owner:  card.Session,
		ID:     "@impl-1",
	})
	if err != nil || diffReply.Diff == nil || diffReply.Diff.Clean || diffReply.Diff.Additions < 3 {
		t.Fatalf("diff failed: %+v err=%v", diffReply.Diff, err)
	}

	// Dirty unintegrated worktree is NOT deleted by non-forced prune!
	pruneBefore, err := m.PruneCardWorktrees(t.Context(), "fleet", card.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(pruneBefore.Text, implJob.Worktree) {
		t.Fatalf("expected dirty unintegrated worktree to be preserved, got %q", pruneBefore.Text)
	}
	if _, statErr := os.Stat(implJob.Worktree); statErr != nil {
		t.Fatalf("dirty unintegrated worktree was deleted: %v", statErr)
	}

	// Integrate impl-1 into leadRepo, verify helper.go lands in leadRepo, then prune cleans impl-1 too!
	if _, err := m.Do(t.Context(), "fleet", svc, Request{
		Action: "integrate",
		Card:   card.ID,
		Owner:  card.Session,
		ID:     "@impl-1",
	}); err != nil {
		t.Fatalf("integrate failed: %v", err)
	}
	gotHelper, err := os.ReadFile(filepath.Join(leadRepo, "helper.go"))
	if err != nil || !strings.Contains(string(gotHelper), "func Helper()") {
		t.Fatalf("integrated file missing from lead worktree: %q err=%v", gotHelper, err)
	}

	pruneAfter, err := m.PruneCardWorktrees(t.Context(), "fleet", card.ID, false)
	if err != nil || pruneAfter.Text != "" {
		t.Fatalf("expected all clean/integrated worktrees pruned, got text=%q err=%v", pruneAfter.Text, err)
	}
	if _, statErr := os.Stat(implJob.Worktree); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("integrated worktree should have been pruned, statErr=%v", statErr)
	}
}

func TestOnlyReviewReportsWaitForTheOperator(t *testing.T) {
	for _, role := range []string{"reviewer", "implementer", "tester", "researcher"} {
		for _, status := range []string{"completed", "failed"} {
			t.Run(role+"/"+status, func(t *testing.T) {
				m, err := Open(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				card := board.Card{ID: "sample", Session: "lead", Stage: "active"}
				if err := m.Initialize("board", card.ID, []string{"codex"}); err != nil {
					t.Fatal(err)
				}
				var sent []string
				svc := Services{
					Card:     func() (board.Card, error) { return card, nil },
					Checkout: func(context.Context, board.Card, string) (string, string, error) { return "tree", "", nil },
					Start:    func(context.Context, string, string, string) (string, error) { return "worker", nil },
					Deliver:  func(_ context.Context, target, body string) error { sent = append(sent, target+" "+body); return nil },
				}
				job, err := m.Do(t.Context(), "board", svc, Request{Action: "spawn", Card: card.ID, Owner: card.Session, Provider: "codex", Role: role, Text: "inspect"})
				if err != nil {
					t.Fatal(err)
				}
				_, err = m.Do(t.Context(), "board", svc, Request{Action: "report", Card: card.ID, ID: job.Jobs[0].ID, Status: status, Text: "sample result"})
				if err != nil {
					t.Fatal(err)
				}
				view := m.View("board", card.ID)
				if view.Jobs[0].State != status || view.Jobs[0].Result != "sample result" {
					t.Fatal("report missing from card")
				}
				if role == "reviewer" {
					if len(sent) != 0 {
						t.Errorf("review automatically sent: %v", sent)
					}
					for _, msg := range view.Messages {
						if msg.To == "@lead" && msg.Kind == "report" {
							t.Error("review queued for the lead without an operator press")
						}
					}
				} else if len(sent) != 1 || !strings.HasPrefix(sent[0], "lead ") || !strings.Contains(sent[0], "sample result") {
					t.Errorf("ordinary report missing: %v", sent)
				}
			})
		}
	}
}
