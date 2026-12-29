package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/config"
	"github.com/kroticw/fleetdeck/internal/daemon"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/mcpbridge"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
	"github.com/kroticw/fleetdeck/internal/review"
	"github.com/kroticw/fleetdeck/internal/server"
	"github.com/kroticw/fleetdeck/internal/state"
	"github.com/kroticw/fleetdeck/internal/team"
	"github.com/kroticw/fleetdeck/internal/transcript"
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
	b := newChatBridge(t.Context(), o, config.Default)

	d := server.Deps{
		Fleet: func(_ string) (server.FleetDeps, error) {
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
	_, err = b.handleMCPTool(t.Context(), o, collector, d, orchGrant, "fleet_create_card",
		json.RawMessage(`{"title":"Base","zone":"planned","repo":"src/test","description":"step 1","executor":"claude"}`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = b.handleMCPTool(t.Context(), o, collector, d, orchGrant, "fleet_create_card",
		json.RawMessage(`{"title":"Child","zone":"planned","repo":"src/test","description":"step 2","executor":"codex","depends_on":["T-001"]}`))
	if err != nil {
		t.Fatal(err)
	}
	statusRes, err := b.handleMCPTool(t.Context(), o, collector, d, orchGrant, "fleet_status", json.RawMessage(`{}`))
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
	_, err = b.handleMCPTool(t.Context(), o, collector, d, revGrant, "review_submit_findings",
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

func TestChatBridgeSlashCommandsAndSessionMeta(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/feat/chat-meta\n"), 0600); err != nil {
		t.Fatal(err)
	}

	cfg, _ := settingsFixture(t)
	collector := cfg.collector
	o := runOpts{standSocket: "stand"}
	b := newChatBridge(t.Context(), o, config.Default)
	o.bridge = b

	sessKey := "codex:01a1a6d4-90a4-70f3-9130-a59ec873d0ba"
	reg, err := executor.NewRegistry(executor.Adapter{
		ID: executor.Codex,
		HistoryPage: func(_ context.Context, _ executor.Key, _ string) (executor.HistoryPage, error) {
			return executor.HistoryPage{
				Controls: &executor.ChatControls{
					Model: "gpt-5.3-codex",
					Session: &executor.SessionMeta{
						CWD:            repo,
						Sandbox:        "workspace-write",
						PermissionMode: "never",
						MCPServers: []executor.MCPServerInfo{
							{Name: "hansard", Status: "bearer", Tools: 18},
							{Name: "figma", Status: "not_logged_in", Tools: 0},
						},
					},
				},
			}, nil
		},
		Chat: func(_ context.Context, _ executor.Key, _ executor.ChatAction) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}

	cost := 0.42
	d := server.Deps{
		Conversation: func(cCtx context.Context, id, cursor string) (executor.HistoryPage, error) {
			a, k, fErr := reg.ForKey(id)
			if fErr != nil {
				return executor.HistoryPage{}, fErr
			}
			return a.HistoryPage(cCtx, k, cursor)
		},
		Snapshot: func() state.Snapshot {
			return state.Snapshot{
				Sessions: []state.SessionView{{
					Session:   daemon.Session{Short: sessKey, CWD: repo, State: "idle"},
					Lifecycle: state.LifecycleLive,
					Context:   &transcript.Usage{Tokens: 33120, Window: 828000},
					CostUSD:   &cost,
				}},
			}
		},
	}
	wireChatDeps(t.Context(), o, nil, collector, reg, &d)

	page, err := d.Conversation(t.Context(), sessKey, "")
	if err != nil {
		t.Fatal(err)
	}
	if page.Controls == nil || page.Controls.Session == nil {
		t.Fatalf("missing enriched session metadata: %+v", page.Controls)
	}
	meta := page.Controls.Session
	if meta.GitBranch != "feat/chat-meta" || meta.ContextPercent != 4 || meta.ContextWindow != 828000 {
		t.Fatalf("unexpected session meta: %+v", meta)
	}
	if !slices.ContainsFunc(page.Controls.Commands, func(c executor.ChatCommand) bool { return c.Name == "mcp" && c.Local == "exec" }) {
		t.Fatalf("missing builtin /mcp command: %+v", page.Controls.Commands)
	}

	// Execute /mcp and /status without spending a model turn, then /clear.
	if err := d.SessionChat(t.Context(), "", executor.Key(sessKey), executor.ChatAction{Text: "/mcp"}); err != nil {
		t.Fatal(err)
	}
	if err := d.SessionChat(t.Context(), "", executor.Key(sessKey), executor.ChatAction{Text: "/status"}); err != nil {
		t.Fatal(err)
	}
	pageAfter, err := d.Conversation(t.Context(), sessKey, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(pageAfter.Entries) != 2 || !strings.Contains(pageAfter.Entries[0].Text, "hansard") || !strings.Contains(pageAfter.Entries[1].Text, "feat/chat-meta") {
		t.Fatalf("unexpected local notices: %+v", pageAfter.Entries)
	}
	if err := d.SessionChat(t.Context(), "", executor.Key(sessKey), executor.ChatAction{Text: "/clear"}); err != nil {
		t.Fatal(err)
	}
	pageCleared, err := d.Conversation(t.Context(), sessKey, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(pageCleared.Entries) != 0 {
		t.Fatalf("expected /clear to remove notices, got %+v", pageCleared.Entries)
	}
}

func TestCodexJournalContinuationKeepsItsOwnCursor(t *testing.T) {
	const thread = "01a1a6d4-90a4-70f3-9130-a59ec873d0ba"
	const session = "codex:01a1a6d4-90a4-70f3-9130-a59ec873d0bb"
	home := t.TempDir()
	dir := filepath.Join(home, "sessions", "2026", "12", "13")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data := `{"type":"session_meta","payload":{"id":"` + thread + `","cwd":"/repo","source":"vscode"}}` + "\n" +
		strings.Repeat(`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}}`+"\n", 32)
	if err := os.WriteFile(filepath.Join(dir, "rollout-date-"+thread+".jsonl"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	o := runOpts{configPath: filepath.Join(home, "config.yaml"), standSocket: "stand"}
	o.bridge = newChatBridge(t.Context(), o, config.Default)
	store, err := codexruntime.OpenStore(o.runtimeDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	owner, err := store.Acquire(session)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close() }()
	if err = owner.Save(codexruntime.Record{Key: session, Version: 1, PID: 1, Nonce: strings.Repeat("a", 40), CreatedAt: time.Now(), Role: executor.Standalone, CWD: home, ThreadID: thread, Lifecycle: "stopped"}); err != nil {
		t.Fatal(err)
	}
	reg, err := executor.NewRegistry(executor.Adapter{ID: executor.Codex})
	if err != nil {
		t.Fatal(err)
	}
	collector := &Collector{}
	collector.cfg.Codex.Home = home
	var native int
	d := server.Deps{Snapshot: func() state.Snapshot { return state.Snapshot{} }, Conversation: func(context.Context, string, string) (executor.HistoryPage, error) {
		native++
		return executor.HistoryPage{}, executor.ErrUnavailable
	}}
	wireChatDeps(t.Context(), o, nil, collector, reg, &d)
	h, err := d.Conversation(t.Context(), session, "")
	if err != nil || len(h.Entries) != 25 || !strings.HasPrefix(h.Next, "local:") {
		t.Fatal("page", err, h.Next, len(h.Entries))
	}
	older, err := d.Conversation(t.Context(), session, h.Next)
	if err != nil || len(older.Entries) != 7 || native != 1 {
		t.Fatal("continuation", err, len(older.Entries), native)
	}
	a, err := codexAdapter(o, collector.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if pending, err := a.Requests(t.Context(), session); err != nil || len(pending) != 0 {
		t.Errorf("stopped session has no live requests: %v", err)
	}
	if !h.Controls.Images {
		t.Error("resumable session cannot attach images")
	}
	if _, err = d.Conversation(t.Context(), session, "native-offset"); err == nil {
		t.Fatal("unrelated page substituted")
	}
}

func TestStoppedChatResumesBeforeDelivery(t *testing.T) {
	for _, provider := range []executor.ID{executor.Claude, executor.Codex, executor.Junie, executor.Antigravity} {
		for _, state := range []string{"stopped", "live", "failed", "missing", "dead"} {
			t.Run(string(provider)+"/"+state, func(t *testing.T) {
				key := executor.Key(string(provider) + ":01a1a6d4-90a4-70f3-9130-a59ec873d0ba")
				if provider == executor.Claude {
					key = "ab12cd34"
				}
				var calls []string
				lifecycle := state
				if state == "failed" || state == "missing" {
					lifecycle = "stopped"
				}
				reg, err := executor.NewRegistry(executor.Adapter{ID: provider,
					List: func(context.Context) ([]executor.Session, error) {
						return []executor.Session{{Key: key, Lifecycle: lifecycle}}, nil
					},
					SwitchView: func(_ context.Context, k executor.Key, mode string, interrupt bool) error {
						if k != key || mode != "chat" || interrupt {
							t.Fatal("incorrect view switch")
						}
						calls = append(calls, "chat")
						return nil
					},
					Chat: func(_ context.Context, k executor.Key, q executor.ChatAction) error {
						if k != key || q.Text != "hello" || q.ClientID != "one-message" {
							t.Fatal("changed message")
						}
						calls = append(calls, "send")
						return nil
					},
				})
				if err != nil {
					t.Fatal(err)
				}
				o := runOpts{standSocket: "stand"}
				o.bridge = newChatBridge(t.Context(), o, config.Default)
				d := server.Deps{}
				if state != "missing" {
					d.ResumeSession = func(id string) error {
						if id != string(key) {
							t.Fatal("wrong target")
						}
						calls = append(calls, "resume")
						if state == "failed" {
							return executor.ErrUnavailable
						}
						return nil
					}
				}
				wireChatDeps(t.Context(), o, nil, &Collector{}, reg, &d)
				err = d.SessionChat(t.Context(), "", key, executor.ChatAction{Text: "hello", ClientID: "one-message"})
				want := map[string]string{"live": "send", "stopped": "resume,send", "failed": "resume"}[state]
				if state == "stopped" && (provider == executor.Antigravity || provider == executor.Junie) {
					want = "resume,chat,send"
				}
				if strings.Join(calls, ",") != want || (err == nil) != (state == "live" || state == "stopped") {
					t.Fatalf("calls %v err %v", calls, err)
				}
			})
		}
	}
}

func TestChatCommandUsesLiveConfigBeforeFirstSession(t *testing.T) {
	cfg := config.Default()
	cfg.Agent.Command = []string{"/fixture/first", "--local"}
	current := func() config.Config { return cfg }
	resolve := chatCommand(current)
	if got := resolve(); !slices.Equal(got, cfg.Agent.Command) {
		t.Fatal("first command ignored")
	}
	cfg.Agent.Command = []string{"/fixture/second"}
	if got := resolve(); !slices.Equal(got, cfg.Agent.Command) {
		t.Fatal("changed command ignored")
	}
}

func TestLocalNoticesKeepTheirTurnAcrossRefreshAndPaging(t *testing.T) {
	const session = "codex:12345678-1234-4123-8123-123456789abc"
	b := newChatBridge(t.Context(), runOpts{shareSessions: true}, func() config.Config { return config.Default() })
	d := server.Deps{Snapshot: func() state.Snapshot { return state.Snapshot{} }}
	var rows []executor.Entry
	d.Conversation = func(_ context.Context, _ string, cursor string) (executor.HistoryPage, error) {
		p := executor.HistoryPage{Entries: slices.Clone(rows)}
		if len(rows) > 3 {
			if cursor == "" {
				p.Next = "older"
				p.Entries = p.Entries[2:]
			} else {
				p.Entries = p.Entries[:2]
			}
		}
		return p, nil
	}
	reg, err := executor.NewRegistry(executor.Adapter{ID: executor.Codex})
	if err != nil {
		t.Fatal(err)
	}
	c := NewCollector(config.Default(), nil, nil, t.TempDir())
	wireChatDeps(t.Context(), runOpts{bridge: b}, nil, c, reg, &d)
	issue := func(command string) {
		t.Helper()
		handled, err := b.tryHandleSlashCommand(t.Context(), session, executor.Key(session), executor.Adapter{ID: executor.Codex}, c, &d, &executor.ChatAction{Text: command})
		if err != nil || !handled {
			t.Fatalf("%s: %v", command, err)
		}
	}
	check := func(cursor string, want ...string) []executor.Entry {
		t.Helper()
		page, err := d.Conversation(t.Context(), session, cursor)
		var got []string
		for _, row := range page.Entries {
			got = append(got, row.Role)
		}
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v: %v", got, want, err)
		}
		return page.Entries
	}
	issue("/status")
	rows = []executor.Entry{{ID: "a", Role: "assistant"}}
	issue("/mcp")
	issue("/status")
	before := check("", "system", "assistant", "system", "system")
	rows = append(rows, executor.Entry{ID: "b", Role: "user"}, executor.Entry{ID: "c", Role: "assistant"})
	after := check("", "system", "assistant", "system", "system", "user", "assistant")
	for i, row := range before {
		if row.ID != after[i].ID {
			t.Fatal("changed notice identity")
		}
	}
	rows = append(rows, executor.Entry{ID: "d", Role: "user"})
	check("", "assistant", "user")
	check("older", "system", "assistant", "system", "system", "user")
	issue("/clear")
	check("older", "assistant", "user")
}
