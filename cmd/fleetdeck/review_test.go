package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/executor"

	"github.com/kroticw/fleetdeck/internal/board"
)

// jobStoreWith lays out a job store holding one session, "abc12345", whose
// state.json is the given body.
func jobStoreWith(t *testing.T, state string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "abc12345"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "abc12345", "state.json"), []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestTheCardsOwnWorktreeWins(t *testing.T) {
	t.Parallel()
	store := jobStoreWith(t, `{"cwd":"/launch","worktreePath":"/job/tree"}`)
	got, err := reviewWorkdir(store)(context.Background(), board.Card{Session: "abc12345", Worktree: "/card/tree"})
	if err != nil || got != "/card/tree" {
		t.Fatalf("%q, %v", got, err)
	}
}

func TestTheJobsWorktreeBeatsItsLaunchDirectory(t *testing.T) {
	t.Parallel()
	store := jobStoreWith(t, `{"cwd":"/launch","worktreePath":"/job/tree"}`)
	got, err := reviewWorkdir(store)(context.Background(), board.Card{Session: "abc12345"})
	if err != nil || got != "/job/tree" {
		t.Fatalf("%q, %v", got, err)
	}
}

func TestASessionThatNeverEnteredAWorktreeIsReadWhereItWasLaunched(t *testing.T) {
	t.Parallel()
	store := jobStoreWith(t, `{"cwd":"/launch"}`)
	got, err := reviewWorkdir(store)(context.Background(), board.Card{Session: "abc12345"})
	if err != nil || got != "/launch" {
		t.Fatalf("%q, %v", got, err)
	}
}

// A session the job store does not know, with no worktree field on its card,
// is told what is missing rather than read somewhere else.
func TestASessionTheJobStoreDoesNotKnowIsToldTheWorktreeFieldIsMissing(t *testing.T) {
	t.Parallel()
	store := jobStoreWith(t, `{"cwd":"/launch"}`)
	_, err := reviewWorkdir(store)(context.Background(), board.Card{Session: "ffff9999"})
	if err == nil || !strings.Contains(err.Error(), "worktree") {
		t.Fatalf("err = %v, want one naming the card's worktree field", err)
	}
	if strings.Contains(err.Error(), "transcript") {
		t.Fatalf("err = %v: a review reads a working tree, not a transcript", err)
	}
}

// A relative worktree would be resolved against the panel's own directory,
// which is nowhere the agent works.
func TestARelativeWorktreeOnTheCardIsRefused(t *testing.T) {
	t.Parallel()
	store := jobStoreWith(t, `{"cwd":"/launch"}`)
	_, err := reviewWorkdir(store)(context.Background(), board.Card{Session: "abc12345", Worktree: "work/tree"})
	if err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("err = %v, want one saying the worktree must be absolute", err)
	}
}

func TestCodexReviewUsesOnlyTheMatchingCardRuntime(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "runtime")
	store, err := codexruntime.OpenStore(state)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	key := executor.Key("codex:" + runtimeTestThread)
	owner, err := store.Acquire(key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close() }()
	path := filepath.Join(dir, "cards", "T-001.md")
	err = owner.Save(codexruntime.Record{Version: codexruntime.ProtocolVersion, Key: key, Role: executor.Worker, Board: dir, Card: path, CWD: "/tree", Lifecycle: "stopped", PID: 123, ThreadID: runtimeTestThread, Nonce: "test-runtime-identity-32-bytes-long", CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	get := reviewWorkdir("", state)
	got, err := get(t.Context(), board.Card{Session: string(key), Path: path})
	if err != nil || got != "/tree" {
		t.Fatal(got, err)
	}
	if _, err = get(t.Context(), board.Card{Session: string(key), Path: path + "2"}); err == nil {
		t.Fatal("other card")
	}
}

func TestReviewUsesJunieSessionWhenCardHasNoWorktree(t *testing.T) {
	const session = "junie:00000000-0000-4000-8000-000000000001"
	dir := t.TempDir()
	registry, err := executor.NewRegistry(executor.Adapter{ID: executor.Junie, List: func(context.Context) ([]executor.Session, error) {
		return []executor.Session{{Key: session, Role: string(executor.Worker), Lifecycle: "stopped", CWD: dir}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	resolve := fleetReviewWorkdir(registry, reviewWorkdir(""))
	got, err := resolve(t.Context(), board.Card{Session: session})
	if err != nil || got != dir {
		t.Fatalf("session directory %q: %v", got, err)
	}
	if _, err := resolve(t.Context(), board.Card{Session: session, Worktree: "relative"}); err == nil {
		t.Fatal("invalid explicit worktree must not fall back")
	}
}
