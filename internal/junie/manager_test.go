package junie

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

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
