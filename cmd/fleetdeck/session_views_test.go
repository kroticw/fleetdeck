package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/state"
)

func TestViewFollowsLaunchNotWindow(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	pref := "terminal"
	current := func() string { return pref }
	views := loadSessionViews(dir)
	for _, id := range []executor.ID{executor.Claude, executor.Codex, executor.Junie} {
		pref = "terminal"
		row := state.SessionView{Lifecycle: state.LifecycleLive}
		row.Short = string(id)
		session := executor.Session{Key: executor.Key(row.Short)}
		adapter := executor.Adapter{ID: id, Start: func(context.Context, executor.StartRequest) (executor.Session, error) { return session, nil }, Resume: func(context.Context, executor.Key) (executor.Session, error) { return session, nil }}
		views.wrap(&adapter, current)
		if _, err := adapter.Start(t.Context(), executor.StartRequest{Role: executor.Worker}); err != nil {
			t.Fatal(err)
		}
		pref = "chat"
		row.PID = 12
		if mode := views.mode(row, pref); mode != "terminal" {
			t.Fatal(id, mode)
		}
		if mode := loadSessionViews(dir).mode(row, pref); mode != "terminal" {
			t.Fatal("panel restart", id, mode)
		}
		if _, err := adapter.Resume(t.Context(), session.Key); err != nil {
			t.Fatal(err)
		}
		pref = "terminal"
		row.PID = 13
		if mode := views.mode(row, pref); mode != "chat" {
			t.Fatal("resume", id, mode)
		}
	}
}
