package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/antigravity"
	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/fleet"
	"github.com/kroticw/fleetdeck/internal/junie"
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
			if err = cardDraft(t.Context(), f, r, executor.Session{CWD: dir}, &d, ""); err != nil {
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
	if err := cardDraft(t.Context(), f, req, executor.Session{}, &d, ""); err != nil {
		t.Fatal(err)
	}
	if !d.WorktreeBlocked || !strings.Contains(d.Summary, "progress made") || !strings.Contains(d.Summary, "saved notes") || strings.Contains(d.Summary, "private") || strings.Contains(d.Summary, "hidden") {
		t.Fatal(d)
	}
	req.ExpectedSession = "bbbb1234"
	if err := cardDraft(t.Context(), f, req, executor.Session{}, &d, ""); err == nil {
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

func TestRecoveryUsesOriginalDirectoryWithoutGit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".codex")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	card := filepath.Join(home, "T-305.md")
	if err := os.WriteFile(card, []byte("---\nid: T-305\nstage: review\nprogress: 80\nsession: aaaa1234\nrepo: .codex\n---\n# Task\n"), 0600); err != nil {
		t.Fatal(err)
	}
	draft := func(cwd, stand string) orchestrator.Draft {
		d := orchestrator.Draft{Recovery: "unknown"}
		req := orchestrator.TransferRequest{Kind: "card", Card: card, ExpectedSession: "aaaa1234", Executor: "codex"}
		if err := cardDraft(t.Context(), fleet.Fleet{BoardPath: home}, req, executor.Session{CWD: cwd}, &d, stand); err != nil {
			t.Fatal(err)
		}
		return d
	}
	first := draft("", "")
	if first.WorktreeBlocked || first.Directory != dir || first.CWD != dir || !strings.Contains(first.Summary, dir) {
		t.Fatal(first)
	}
	if !draft(t.TempDir(), "").WorktreeBlocked {
		t.Fatal("mismatched source path")
	}
	t.Setenv("HOME", t.TempDir())
	if !draft("", "").WorktreeBlocked || !draft("", home).WorktreeBlocked {
		t.Fatal("implicit fallback")
	}
	if d := draft("", dir); d.Directory != dir || d.WorktreeBlocked {
		t.Fatal(d)
	}
	if err := os.Rename(dir, dir+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if d := draft("", dir); d.Revision == first.Revision {
		t.Fatal("directory replacement did not invalidate the draft")
	}
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if !draft("", dir).WorktreeBlocked {
		t.Fatal("damaged checkout accepted as plain directory")
	}
}

func TestJunieTransferRechecksModelAndWorkingDirectory(t *testing.T) {
	cfgPath, cfg, c, _ := twoFleetPanel(t, "")
	f := cfg.FleetList()[0]
	path := filepath.Join(board.CardsDir(f.BoardPath), "T-123.md")
	if err := os.WriteFile(path, []byte("---\nid: T-123\nstage: new\nexecutor: claude\nsession: \"\"\n---\n# Test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	o := runOpts{configPath: cfgPath}
	ops := transferOps(o, c, deadDaemon(t), f, nil, nil)
	q := orchestrator.TransferRequest{Kind: "card", Card: path, Executor: "junie"}
	before, err := ops.Inspect(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Junie.Model = "alternative"
	c.ApplySettings(cfg)
	after, err := ops.Inspect(t.Context(), q)
	if err != nil || before.Revision == after.Revision {
		t.Fatal("preview remained valid after changing model", err)
	}
	dir := t.TempDir()
	key := "junie:" + runtimeTestThread
	root := t.TempDir()
	row := executor.Session{Key: executor.Key(key), CWD: dir, Executor: executor.Junie}
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, runtimeTestThread+".json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, runtimeTestThread+".events"), []byte(`{"hook_event_name":"SessionStart","session_id":"s"}`), 0600); err != nil {
		t.Fatal(err)
	}
	o.junie = junie.New(t.Context(), root, "")
	if err = os.WriteFile(path, []byte("---\nid: T-123\nstage: active\nexecutor: junie\nsession: "+key+"\n---\n# Test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	resolve := transferWorkdir(o, reviewWorkdir(""))
	canonicalDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = checkWorktree([]fleet.Fleet{f}, canonicalDir, "other", func(card board.Card) (string, error) { return resolve(t.Context(), card) }); err == nil {
		t.Fatal("overlapping Junie checkout accepted")
	}
}

func TestDisabledAntigravityNeverInterruptsCodex(t *testing.T) {
	cfgPath, cfg, c, _ := twoFleetPanel(t, "")
	cfg.Antigravity.Enabled = true
	c.ApplySettings(cfg)
	f := cfg.FleetList()[0]
	const key = "codex:" + runtimeTestThread
	path := filepath.Join(board.CardsDir(f.BoardPath), "T-001.md")
	if err := os.WriteFile(path, []byte("---\nid: T-001\nstage: active\nexecutor: codex\nsession: "+key+"\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	cli := "/isolated/agy"
	o := runOpts{configPath: cfgPath, antigravity: antigravity.New(ctx, t.TempDir(), func() string { return cli }, func(executor.Role) (bool, string) { return c.Config().Antigravity.Enabled, "" })}
	store, err := codexruntime.OpenStore(o.runtimeDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	owner, err := store.Acquire(key)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if err = owner.Save(codexruntime.Record{Version: codexruntime.ProtocolVersion, Key: key, Role: executor.Worker, Board: filepath.Dir(filepath.Dir(path)), Card: path, CWD: t.TempDir(), Lifecycle: "live", PID: 123, ThreadID: runtimeTestThread, Nonce: "test-runtime-identity-32-bytes-long", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	source := executor.Adapter{ID: executor.Codex, List: func(context.Context) ([]executor.Session, error) {
		return []executor.Session{{Executor: executor.Codex, Key: key, Lifecycle: "live", Activity: "working"}}, nil
	}, Interrupt: func(context.Context, executor.Key) error { t.Fatal("unexpected interrupt"); return nil }}
	registry, err := executor.NewRegistry(source, o.antigravity.Adapter())
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	disableDuringLookup := false
	backend := transferBackend{registry: registry, rpc: func(_ context.Context, _ executor.Key, method string, _ any, out any) error {
		switch method {
		case "transfer.turn":
			if disableDuringLookup {
				cfg.Antigravity.Enabled = false
				c.ApplySettings(cfg)
			}
			*out.(*[]string) = []string{"active-turn"}
		case "transfer.interrupt":
			calls++
		default:
			t.Fatal(method)
		}
		return nil
	}}
	ops := backend.operations(o, c, deadDaemon(t), f, nil, nil)
	req := orchestrator.TransferRequest{Kind: "card", Card: path, ExpectedSession: key, Executor: "antigravity"}
	tr := orchestrator.NewTransfers(t.TempDir())
	view, err := tr.Do(ctx, f.Name, "", req, ops)
	if err != nil || view.State != "waiting" || !view.CanInterrupt {
		t.Fatal(view, err)
	}
	cfg.Antigravity.Enabled = false
	c.ApplySettings(cfg)
	_, err = tr.Do(ctx, f.Name, view.ID, orchestrator.TransferRequest{Action: "interrupt", Revision: view.Revision}, ops)
	if calls != 0 || !errors.Is(err, executor.ErrUnavailable) {
		t.Errorf("interrupts=%d err=%v", calls, err)
	}
	cfg.Antigravity.Enabled = true
	c.ApplySettings(cfg)
	disableDuringLookup = true
	_, err = tr.Do(ctx, f.Name, view.ID, orchestrator.TransferRequest{Action: "interrupt", Revision: view.Revision}, ops)
	if calls != 0 || !errors.Is(err, executor.ErrUnavailable) {
		t.Errorf("disabled while fetching turn: interrupts=%d err=%v", calls, err)
	}
	disableDuringLookup = false
	cfg.Antigravity.Enabled = true
	c.ApplySettings(cfg)
	cli = ""
	if draft, e := ops.Inspect(ctx, req); !errors.Is(e, executor.ErrUnavailable) || draft.CanInterrupt {
		t.Errorf("offered interrupt without agy: %+v %v", draft, e)
	}
}

func TestAntigravityCheckoutClaimUsesCanonicalSessionKey(t *testing.T) {
	ctx := t.Context()
	_, cfg, _, _ := twoFleetPanel(t, "")
	f := cfg.FleetList()[0]
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	session := executor.Session{Key: "antigravity:" + runtimeTestThread, NativeID: "native", CWD: dir, Executor: executor.Antigravity}
	data, err := json.Marshal(map[string]any{"Session": session})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, runtimeTestThread+".json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(board.CardsDir(f.BoardPath), "T-002.md")
	if err = os.WriteFile(path, []byte("---\nid: T-002\nstage: active\nexecutor: antigravity\nsession: antigravity:"+strings.ToUpper(runtimeTestThread)+"\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	resolve := transferWorkdir(runOpts{antigravity: antigravity.New(ctx, root, nil, nil)}, reviewWorkdir(""))
	lookup := func(card board.Card) (string, error) { return resolve(ctx, card) }
	if err = checkWorktree([]fleet.Fleet{f}, t.TempDir(), "other", lookup); err != nil {
		t.Fatal(err)
	}
	if err = checkWorktree([]fleet.Fleet{f}, dir, "other", lookup); err == nil {
		t.Fatal("accepted worktree occupied by uppercase Antigravity key")
	}
}
