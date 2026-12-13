package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
	"github.com/kroticw/fleetdeck/internal/server"
)

func TestFleetToolsCannotDispatchOutsideThePinnedFleet(t *testing.T) {
	_, cfg, _, _ := twoFleetPanel(t, "")
	f := cfg.FleetList()[0]
	key := "codex:01a1a6d4-90a4-70f3-9130-a59ec873d0ba"
	f.Orchestrator = key
	var started []string
	fd := server.FleetDeps{BoardDir: f.BoardPath, CreateCard: func(c board.NewCard) (string, error) { return board.CreateCard(f.BoardPath, c, time.Now()) }, StartWork: func(_ context.Context, w orchestrator.Work) (orchestrator.Result, error) {
		started = append(started, w.Card)
		return orchestrator.Result{OK: true}, nil
	}}
	call := codexruntime.FleetCall{Tool: "fleet_create_card", Arguments: json.RawMessage(`{"title":"Build","zone":"planned","repo":"src/test","executor":"codex"}`)}
	if _, err := fleetAction(t.Context(), f, key, fd, call); err != nil {
		t.Fatal(err)
	}
	cards, err := board.Scan(f.BoardPath)
	if err != nil || len(cards) != 1 || cards[0].Executor != "codex" {
		t.Fatal(err, len(cards))
	}
	call.Tool = "fleet_dispatch"
	call.Arguments, _ = json.Marshal(map[string]string{"id": cards[0].ID})
	if _, err = fleetAction(t.Context(), f, key, fd, call); err != nil {
		t.Fatal(err)
	}
	f.Orchestrator = "aaaa1234"
	if _, err = fleetAction(t.Context(), f, key, fd, call); err == nil {
		t.Fatal("revoked lead dispatched")
	}
	f.Orchestrator = key
	call.Arguments = json.RawMessage(`{"id":"../../other/cards/T-001.md","fleet":"B"}`)
	if _, err = fleetAction(t.Context(), f, key, fd, call); err == nil || len(started) != 1 || started[0] != cards[0].Path {
		t.Fatal("cross-fleet dispatch")
	}
}
