package junie

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/executor"
)

func TestUnavailableDoesNotStartAnotherModel(t *testing.T) {
	dir := t.TempDir()
	cli := filepath.Join(dir, "junie")
	if err := os.WriteFile(cli, []byte(`#!/bin/sh
if [ "$1" = list-models ]; then echo '{"models":[{"id":"mix.lite"},{"id":"other","default":true}]}'; exit 0; fi
touch launched
`), 0700); err != nil {
		t.Fatal(err)
	}
	m := New(t.Context(), dir, cli)
	_, err := m.Adapter().Start(t.Context(), executor.StartRequest{Role: executor.Worker, CWD: dir})
	if !errors.Is(err, executor.ErrUnavailable) {
		t.Fatalf("fallback: %v", err)
	}
	if _, err = os.Stat(filepath.Join(dir, "launched")); !os.IsNotExist(err) {
		t.Fatal("ran wrong model")
	}
}

func TestStoppedSessionAfterReopen(t *testing.T) {
	dir := t.TempDir()
	m := New(context.Background(), dir, "junie")
	k := executor.Key("junie:01a1a6d4-90a4-70f3-9130-a59ec873d0ba")
	if err := m.save(executor.Session{Key: k, Executor: executor.Junie, CWD: dir, Name: "worker"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.path(k, "events"), []byte(`{"hook_event_name":"SessionStart","session_id":"session-example"}
{"hook_event_name":"UserPromptSubmit","session_id":"session-example","prompt":"question"}
{"hook_event_name":"Stop","session_id":"session-example","last_assistant_message":"29"}
`), 0600); err != nil {
		t.Fatal(err)
	}
	a := New(t.Context(), dir, "junie").Adapter()
	rows, err := a.List(t.Context())
	if err != nil || len(rows) != 1 || rows[0].Lifecycle != "stopped" || rows[0].NativeID != "session-example" {
		t.Fatalf("%+v %v", rows, err)
	}
	said, err := a.LastWords(t.Context(), k)
	if err != nil || said.Words != "29" {
		t.Fatalf("%+v %v", said, err)
	}
}

func TestJunieModelAndEffortFollowRole(t *testing.T) {
	dir := t.TempDir()
	cli := filepath.Join(dir, "junie")
	if err := os.WriteFile(cli, []byte(`#!/bin/sh
echo '{"models":[{"id":"junie-lite","displayName":"Junie Lite","efforts":["high"]},{"id":"premium","displayName":"Other","efforts":["low"]}]}'
`), 0700); err != nil {
		t.Fatal(err)
	}
	m := New(t.Context(), dir, cli)
	m.Options = func(role executor.Role) Options {
		if role == executor.Helper {
			return Options{Effort: "high"}
		}
		return Options{Model: "premium", Effort: "low"}
	}
	for _, role := range []executor.Role{executor.Worker, executor.Helper} {
		s, err := m.Adapter().Start(t.Context(), executor.StartRequest{Role: role, CWD: dir})
		if err != nil {
			t.Fatal(err)
		}
		args := strings.Join(m.get(s.Key).args, " ")
		want := "--model premium --effort low"
		if role == executor.Helper {
			want = "--model junie-lite --effort high"
		}
		if !strings.Contains(args, want) {
			t.Errorf("%s: %s", role, args)
		}
		stored, _, err := m.read(s.Key)
		if err != nil || stored.Model.Value != s.Model.Value || stored.Effort != s.Effort {
			t.Fatal("lost selection", err)
		}
	}
	m.Options = func(executor.Role) Options { return Options{Model: "junie-lite", Effort: "low"} }
	if _, err := m.Adapter().Start(t.Context(), executor.StartRequest{Role: executor.Helper, CWD: dir}); err == nil {
		t.Fatal("unsupported effort")
	}
}

func TestJunieProjectRebindChangesNativeSession(t *testing.T) {
	dir := t.TempDir()
	m := New(t.Context(), dir, "junie")
	k := executor.Key("junie:01a1a6d4-90a4-70f3-9130-a59ec873d0ba")
	if err := m.save(executor.Session{Key: k, Executor: executor.Junie, Role: "helper", CWD: dir}); err != nil {
		t.Fatal(err)
	}
	events := `{"hook_event_name":"SessionStart","source":"startup","session_id":"one"}
{"hook_event_name":"UserPromptSubmit","session_id":"one","prompt":"stale"}
{"hook_event_name":"SessionStart","source":"clear","session_id":"two"}
{"hook_event_name":"Stop","session_id":"one","last_assistant_message":"stale"}
`
	write := func() {
		if err := os.WriteFile(m.path(k, "events"), []byte(events), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	s, h, e := m.read(k)
	if e != nil || s.NativeID != "two" || len(h) != 0 {
		t.Fatal(s.NativeID, h, e)
	}
	events += `{"hook_event_name":"UserPromptSubmit","session_id":"two","prompt":"task"}
{"hook_event_name":"Stop","session_id":"two","last_assistant_message":"12"}
`
	write()
	s, h, e = m.read(k)
	if e != nil || s.NativeID != "two" || len(h) != 2 || h[1].Text != "12" {
		t.Fatal(s.NativeID, h, e)
	}
}

func TestResendAfterClearUsesSameTerminalOnlyOnce(t *testing.T) {
	dir := t.TempDir()
	cli := filepath.Join(dir, "junie")
	if err := os.WriteFile(cli, []byte(`#!/bin/sh
if [ "$1" = list-models ]; then echo '{"models":[{"id":"junie-lite","displayName":"Junie Lite"}]}';exit 0;fi
printf '%s\n' '{"hook_event_name":"SessionStart","source":"startup","session_id":"first"}' '{"hook_event_name":"SessionStart","source":"clear","session_id":"second"}' '{"hook_event_name":"UserPromptSubmit","session_id":"first","prompt":"original task"}' >> "$EVENT_FILE"
printf 'Create a new project for me   Junie Lite'
IFS= read -r line
printf '%s\n' "$line" > received
echo '{"hook_event_name":"UserPromptSubmit","session_id":"second","prompt":"original task"}' >> "$EVENT_FILE"
IFS= read -r line
`), 0700); err != nil {
		t.Fatal(err)
	}
	m := New(t.Context(), dir, cli)
	a := m.Adapter()
	s, err := a.Start(t.Context(), executor.StartRequest{Role: executor.Helper, CWD: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Stop(t.Context(), s.Key) }()
	t.Setenv("EVENT_FILE", m.path(s.Key, "events"))
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if _, e := a.Send(ctx, s.Key, executor.Message{Text: "original task", First: true}); !errors.Is(e, executor.ErrDeliveryUnknown) {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(dir, "received")); !os.IsNotExist(e) {
		t.Fatal("automatic retry")
	}
	if e := m.Resend(t.Context(), s.Key); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(dir, "received"))
	if e != nil || !strings.Contains(string(b), "original task") {
		t.Fatalf("%q %v", b, e)
	}
	if e = m.Resend(t.Context(), s.Key); !errors.Is(e, executor.ErrConflict) {
		t.Fatalf("duplicate: %v", e)
	}
}

func TestTrustIsScopedToManagedHelpers(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "participants", "trees", "example")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	m := New(t.Context(), filepath.Join(root, "junie"), "junie")
	for _, tc := range []struct {
		mode   string
		role   executor.Role
		resume bool
		dir    string
		want   bool
	}{
		{"", executor.Helper, false, dir, true}, {"empty", executor.Helper, false, dir, true}, {"ask", executor.Helper, false, dir, false},
		{"empty", executor.Helper, true, dir, false}, {"all", executor.Helper, true, dir, true}, {"all", executor.Worker, false, dir, false},
		{"all", executor.Helper, false, t.TempDir(), false}, {"bad", executor.Helper, false, dir, false},
	} {
		if got := m.trustProject(tc.mode, tc.role, tc.resume, tc.dir); got != tc.want {
			t.Errorf("%+v: got %v", tc, got)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, ".junie"), 0700); err != nil {
		t.Fatal(err)
	}
	if m.trustProject("empty", executor.Helper, false, dir) {
		t.Fatal("trusted a folder with project config")
	}
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: elsewhere"), 0600); err != nil {
		t.Fatal(err)
	}
	if m.trustProject("empty", executor.Helper, false, dir) || !m.trustProject("all", executor.Helper, false, dir) {
		t.Fatal("wrong worktree policy")
	}
	link := filepath.Join(filepath.Dir(dir), "alias")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	if m.trustProject("all", executor.Helper, false, link) {
		t.Fatal("trusted a symlink")
	}
}

func TestTrustIsDecidedAtDeliveryAndNotInheritedFromShell(t *testing.T) {
	for _, tc := range []struct {
		mode           string
		populate, want bool
	}{
		{"empty", false, true}, {"empty", true, false}, {"ask", false, false}, {"all", true, true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "participants", "trees", "job")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			cli := filepath.Join(root, "junie-cli")
			if err := os.WriteFile(cli, []byte(`#!/bin/sh
if [ "$1" = list-models ]; then echo '{"models":[{"id":"junie-lite"}]}'; exit 0; fi
printf '%s\n' "${JUNIE_TRUST_PROJECT:-absent}" "$@" > "$CHECK"
echo '{"hook_event_name":"SessionStart","session_id":"test"}' >> "$EVENT_FILE"
echo '{"hook_event_name":"UserPromptSubmit","session_id":"test","prompt":"task"}' >> "$EVENT_FILE"
IFS= read -r line
`), 0700); err != nil {
				t.Fatal(err)
			}
			m := New(t.Context(), filepath.Join(root, "junie"), cli)
			m.Options = func(executor.Role) Options { return Options{Trust: tc.mode} }
			a := m.Adapter()
			s, err := a.Start(t.Context(), executor.StartRequest{Role: executor.Helper, CWD: dir})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = a.Stop(t.Context(), s.Key) }()
			if tc.populate {
				if err = os.Mkdir(filepath.Join(dir, ".junie"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("JUNIE_TRUST_PROJECT", "true")
			t.Setenv("CHECK", filepath.Join(root, "args"))
			t.Setenv("EVENT_FILE", m.path(s.Key, "events"))
			if _, err = a.Send(t.Context(), s.Key, executor.Message{First: true, Text: "task"}); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(filepath.Join(root, "args"))
			if err != nil || !strings.HasPrefix(string(b), "absent\n") || strings.Contains(string(b), "--trust-project\n") != tc.want {
				t.Fatalf("%s %v", b, err)
			}
		})
	}
}

func TestIncompleteSessionDoesNotHideLaterRecords(t *testing.T) {
	dir := t.TempDir()
	m := New(t.Context(), dir, "junie")
	first := executor.Key("junie:01000000-0000-4000-8000-000000000000")
	second := executor.Key("junie:02000000-0000-4000-8000-000000000000")
	for _, k := range []executor.Key{first, second} {
		if err := m.save(executor.Session{Key: k, Executor: executor.Junie, CWD: dir}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(m.path(second, "events"), []byte(`{"hook_event_name":"SessionStart","session_id":"second"}`), 0600); err != nil {
		t.Fatal(err)
	}
	sessions, err := m.list(t.Context())
	if err != nil || len(sessions) != 2 || sessions[0].Lifecycle != "dead" || sessions[1].NativeID != "second" {
		t.Fatal(sessions, err)
	}
}

func TestLiveHelperSurvivesUnreadableJournal(t *testing.T) {
	dir := t.TempDir()
	m := New(t.Context(), dir, "junie")
	key := executor.Key("junie:01000000-0000-4000-8000-000000000000")
	if err := m.save(executor.Session{Key: key, Executor: executor.Junie, CWD: dir}); err != nil {
		t.Fatal(err)
	}
	term, err := codexruntime.StartInteractive(t.Context(), []string{"/bin/cat"}, os.Environ(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	w := &worker{started: make(chan struct{}), terminal: term}
	close(w.started)
	m.live[key] = w
	rows, err := m.list(t.Context())
	if err != nil || len(rows) != 1 || rows[0].Lifecycle != "live" || rows[0].NeedsHuman != executor.Yes || rows[0].Reason == "" || rows[0].PID != term.PID() {
		t.Fatal(rows, err)
	}
	if err = m.stop(t.Context(), key); err != nil {
		t.Fatal(err)
	}
}

func TestChatFollowUpAndHistory(t *testing.T) {
	dir := t.TempDir()
	cli := filepath.Join(dir, "junie")
	if err := os.WriteFile(cli, []byte(`#!/bin/sh
if [ "$1" = list-models ]; then echo '{"models":[{"id":"junie-lite","displayName":"Junie Lite"}]}';exit 0;fi
printf '%s\n' '{"hook_event_name":"SessionStart","session_id":"chat"}' '{"hook_event_name":"UserPromptSubmit","session_id":"chat","prompt":"start"}' '{"hook_event_name":"Stop","session_id":"chat","last_assistant_message":"ready"}' >> "$EVENT_FILE"
printf 'Type your prompt   Junie Lite'
IFS= read -r line
case "$line" in *followup*) ;; *) exit 1;; esac
printf '%s\n' '{"hook_event_name":"UserPromptSubmit","session_id":"chat","prompt":"followup"}' '{"hook_event_name":"Stop","session_id":"chat","last_assistant_message":"finished"}' >> "$EVENT_FILE"
IFS= read -r line
`), 0700); err != nil {
		t.Fatal(err)
	}
	m := New(t.Context(), dir, cli)
	a := m.Adapter()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	s, err := a.Start(ctx, executor.StartRequest{Role: executor.Worker, CWD: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Stop(t.Context(), s.Key) }()
	t.Setenv("EVENT_FILE", m.path(s.Key, "events"))
	for i, text := range []string{"start", "followup"} {
		r, e := a.Send(ctx, s.Key, executor.Message{OperationID: text, Text: text, First: i == 0})
		if e != nil || r.State != executor.Accepted {
			t.Fatal(i, r, e)
		}
	}
	entries, err := a.History(ctx, s.Key)
	if err != nil || len(entries) != 4 || entries[2].Text != "followup" || entries[3].Text != "finished" {
		t.Fatal(entries, err)
	}
}
