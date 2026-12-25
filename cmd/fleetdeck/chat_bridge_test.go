package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/daemon"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/mcpbridge"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
	"github.com/kroticw/fleetdeck/internal/review"
	"github.com/kroticw/fleetdeck/internal/server"
	"github.com/kroticw/fleetdeck/internal/team"
)

func TestStoppedClaudeHistoryResolvesViaJobStore(t *testing.T) {
	tmp := t.TempDir()
	jobsRoot := filepath.Join(tmp, "jobs")
	projectsRoot := filepath.Join(tmp, "projects")
	projSub := filepath.Join(projectsRoot, "test-proj")
	if err := os.MkdirAll(filepath.Join(jobsRoot, "abcdef12"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(projSub, 0700); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	sessionUUID := "11111111-2222-4333-8444-555555555555"
	transcriptPath := filepath.Join(projSub, sessionUUID+".jsonl")
	jsonl := `{"type":"user","message":{"role":"user","content":"hello from stopped session"}}` + "\n" +
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"persisted reply"}]}}` + "\n"
	if err := os.WriteFile(transcriptPath, []byte(jsonl), 0600); err != nil {
		t.Fatal(err)
	}
	jobJSON, _ := json.Marshal(map[string]any{
		"id":           "abcdef12",
		"sessionId":    sessionUUID,
		"cwd":          cwd,
		"name":         "T-001 Test",
		"state":        "idle",
		"linkScanPath": transcriptPath,
	})
	if err := os.WriteFile(filepath.Join(jobsRoot, "abcdef12", "state.json"), jobJSON, 0600); err != nil {
		t.Fatal(err)
	}

	prevJobDir := jobStoreDir
	jobStoreDir = jobsRoot
	defer func() { jobStoreDir = prevJobDir }()

	readHist := claudeHistory(projectsRoot, func(context.Context) ([]daemon.Session, error) {
		return nil, nil // Not running in daemon!
	})
	entries, err := readHist(t.Context(), "abcdef12")
	if err != nil {
		t.Fatalf("expected stopped session history, got err=%v", err)
	}
	if len(entries) != 2 || entries[0].Text != "hello from stopped session" || entries[1].Text != "persisted reply" {
		t.Fatalf("unexpected stopped history entries: %+v", entries)
	}
}

func TestChatBridgeMCPToolsForOrchestratorAndCrossReviewer(t *testing.T) {
	_, cfg, collector, _ := twoFleetPanel(t, "")
	f := cfg.FleetList()[0]
	orchKey := "junie:01a1a6d4-90a4-70f3-9130-a59ec873d0ba"
	collector.SetOrchestratorSession(orchKey)

	teams, err := team.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	o := runOpts{teams: teams}
	b := newChatBridge(t.Context(), o)

	d := server.Deps{
		Fleet: func(name string) (server.FleetDeps, error) {
			return server.FleetDeps{
				BoardDir: f.BoardPath,
				CreateCard: func(c board.NewCard) (string, error) {
					return board.CreateCard(f.BoardPath, c, time.Now())
				},
				StartWork: func(context.Context, orchestrator.Work) (orchestrator.Result, error) {
					return orchestrator.Result{OK: true, Session: "abcdef12"}, nil
				},
				Team: func(context.Context, team.Request) (team.Reply, error) {
					return team.Reply{Text: "reported"}, nil
				},
			}, nil
		},
	}

	orchGrant := mcpbridge.Grant{
		Fleet:      f.Name,
		BoardDir:   f.BoardPath,
		SessionKey: orchKey,
		Role:       executor.Orchestrator,
	}
	// Create base card T-001 and dependent card T-002 via MCP tools.
	_, err = b.handleMCPTool(t.Context(), o, collector, d, nil, orchGrant, "fleet_create_card",
		json.RawMessage(`{"title":"Base","zone":"planned","repo":"src/test","description":"step 1","executor":"claude"}`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = b.handleMCPTool(t.Context(), o, collector, d, nil, orchGrant, "fleet_create_card",
		json.RawMessage(`{"title":"Child","zone":"planned","repo":"src/test","description":"step 2","executor":"codex","depends_on":["T-001"]}`))
	if err != nil {
		t.Fatal(err)
	}
	statusRes, err := b.handleMCPTool(t.Context(), o, collector, d, nil, orchGrant, "fleet_status", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	rawStatus, _ := json.Marshal(statusRes)
	if !json.Valid(rawStatus) || len(rawStatus) < 20 {
		t.Fatalf("unexpected fleet_status: %s", rawStatus)
	}

	// Cross-model reviewer submits inline findings into reviews/T-001/comments.json.
	revGrant := mcpbridge.Grant{
		Fleet:      f.Name,
		BoardDir:   f.BoardPath,
		CardID:     "T-001",
		JobID:      "job-rev",
		Handle:     "rev-1",
		SessionKey: "antigravity:01a1a6d4-90a4-70f3-9130-a59ec873d0ba",
		Role:       executor.Helper,
		AgentRole:  "reviewer",
	}
	_, err = b.handleMCPTool(t.Context(), o, collector, d, nil, revGrant, "review_submit_findings",
		json.RawMessage(`{"verdict":"changes_requested","summary":"Missing mutex","comments":[{"file":"internal/app.go","line":42,"body":"Lock before reading map"}]}`))
	if err != nil {
		t.Fatalf("review_submit_findings failed: %v", err)
	}

	loaded, err := review.Load(review.Dir(f.BoardPath, "T-001"))
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Rounds) != 1 || loaded.Rounds[0].Author != "antigravity" || loaded.Rounds[0].AuthorHandle != "@rev-1" || len(loaded.Comments) != 1 {
		t.Fatalf("unexpected saved review: %+v", loaded)
	}
}
