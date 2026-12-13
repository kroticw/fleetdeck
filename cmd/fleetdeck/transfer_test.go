package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/fleet"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
	"github.com/kroticw/fleetdeck/internal/review"
)

func TestCardTransferPreservesUncommittedWorkAndReview(t *testing.T) {
	dir := initRepo(t)
	git(t, dir, "commit", "--allow-empty", "--message", "test: empty tree")
	t.Setenv("HOME", filepath.Dir(dir))
	f := fleet.Fleet{Name: "own", BoardPath: t.TempDir()}
	path := filepath.Join(board.CardsDir(f.BoardPath), "T-001.md")
	comments := filepath.Join(review.Dir(f.BoardPath, "T-001"), "comments.json")
	work := filepath.Join(dir, "uncommitted")
	write := func(path, s string) {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(work, "private file body")
	raw := `{"version":1,"rev":7,"comments":[{"id":"a","round":1,"body":"open issue"},{"id":"b","round":0,"body":"draft only"},{"id":"c","round":1,"resolved":true,"body":"closed issue"}]}`
	write(comments, raw)
	for _, stage := range []string{"active", "review", "blocked"} {
		write(path, fmt.Sprintf("---\nid: T-001\nrepo: %q\nworktree: %q\nstage: %s\nprogress: 60\nexecutor: claude\nsession: aaaaaaaa\n---\n# Continue\n\n## Log\nconstraint A\npassword: hidden\n", filepath.Base(dir), dir, stage))
		for _, next := range []board.Owner{{Executor: "codex", Session: "codex:" + runtimeTestThread}, {Executor: "claude", Session: "bbbbbbbb"}} {
			owner, err := board.ReadOwner(path)
			if err != nil {
				t.Fatal(err)
			}
			r := orchestrator.TransferRequest{Kind: "card", Card: path, ExpectedSession: owner.Session, Executor: next.Executor}
			var d orchestrator.Draft
			if err = cardDraft(t.Context(), f, r, executor.Session{CWD: dir}, &d); err != nil {
				t.Fatal(err)
			}
			text := transferText(d.Summary)
			for _, part := range []string{"constraint A", "open issue", "revision 7", "uncommitted", "HEAD:", stage} {
				if !strings.Contains(text, part) {
					t.Fatal("missing", part)
				}
			}
			for _, hidden := range []string{"draft only", "closed issue", "private file body", "hidden"} {
				if strings.Contains(text, hidden) {
					t.Fatal("leaked", hidden)
				}
			}
			if err = board.TransferOwner(path, d.Owner, next); err != nil {
				t.Fatal(err)
			}
			got, err := board.ParseCard(path)
			if err != nil || got.Stage != stage || got.Progress != 60 || got.Session != next.Session {
				t.Fatal("ownership changed task", err)
			}
			for p, want := range map[string]string{work: "private file body", comments: raw} {
				data, err := os.ReadFile(p)
				if err != nil || string(data) != want {
					t.Fatal("transfer changed evidence", err)
				}
			}
		}
	}
}

func TestTransferRefusesAnotherWorkersCheckout(t *testing.T) {
	root := t.TempDir()
	boardPath := filepath.Join(root, "board")
	if err := os.MkdirAll(board.CardsDir(boardPath), 0700); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(root, "work")
	if err := os.Mkdir(work, 0700); err != nil {
		t.Fatal(err)
	}
	realWork, err := filepath.EvalSymlinks(work)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(board.CardsDir(boardPath), "T-002.md")
	raw := fmt.Sprintf("---\nid: T-002\nstage: active\nworktree: %q\nsession: aaaa1234\n---\n", work)
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkWorktree([]fleet.Fleet{{BoardPath: boardPath}}, realWork, "bbbb1234", nil); err == nil {
		t.Fatal("already owned checkout")
	}
}

func TestRecoveryCanPreviewWithoutRepoAndOnlyReadsLinkedDocs(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	docs := filepath.Join(root, "docs")
	if err := os.Mkdir(docs, 0700); err != nil {
		t.Fatal(err)
	}
	card := filepath.Join(root, "T-001.md")
	for path, body := range map[string]string{
		card:                             "---\nid: T-001\nrepo: missing\nstage: review\nprogress: 80\nsession: aaaa1234\n---\n# Task\n## Log\nprogress made [[result]] [[escape]] [[../other]]",
		filepath.Join(docs, "result.md"): "saved notes\npassword: hidden", filepath.Join(root, "other.md"): "private",
	} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, "other.md"), filepath.Join(docs, "escape.md")); err != nil {
		t.Fatal(err)
	}
	f := fleet.Fleet{BoardPath: root, DocsPaths: []string{docs}}
	req := orchestrator.TransferRequest{Kind: "card", Card: card, ExpectedSession: "aaaa1234", Executor: "codex"}
	d := orchestrator.Draft{Recovery: "unknown"}
	if err := cardDraft(t.Context(), f, req, executor.Session{}, &d); err != nil {
		t.Fatal(err)
	}
	if !d.WorktreeBlocked || !strings.Contains(d.Summary, "progress made") || !strings.Contains(d.Summary, "saved notes") || strings.Contains(d.Summary, "private") || strings.Contains(d.Summary, "hidden") {
		t.Fatal(d)
	}
	req.ExpectedSession = "bbbb1234"
	if err := cardDraft(t.Context(), f, req, executor.Session{}, &d); err == nil {
		t.Fatal("read stale card")
	}
}

func TestRecoveryDoesNotTreatAnActiveOrUntrustedSourceAsGone(t *testing.T) {
	for _, activity := range []string{"working", "unknown", "idle"} {
		s, mode, err := recoverySource(executor.Session{Lifecycle: "live", Activity: activity}, nil, executor.Claude, "aaaa1234")
		if err != nil || mode != "" || s.Activity != activity {
			t.Fatal(s, mode, err)
		}
	}
	if _, _, err := recoverySource(executor.Session{}, executor.ErrConflict, executor.Claude, "aaaa1234"); err == nil {
		t.Fatal("identity conflict ignored")
	}
}
