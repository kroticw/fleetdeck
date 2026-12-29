package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/config"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/fleet"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
	"github.com/kroticw/fleetdeck/internal/server"
	"github.com/kroticw/fleetdeck/internal/team"
	"github.com/kroticw/fleetdeck/internal/workspace"
)

// A listed fleet's wizard starts sessions with the same installation as the rest of
// the panel. It used to be handed a configuration built out of the fleet's board and
// docs alone, which left agent.command unset — so appointing an orchestrator for a
// listed fleet ran the plain claude on PATH and put the session in another
// installation's fleet, where the panel then waited a minute for a session it could
// never see.
func TestAListedFleetKeepsTheConfiguredAgent(t *testing.T) {
	cfg := config.Default()
	cfg.BoardPath = "/top/board"
	cfg.DocsPaths = []string{"/top/docs"}
	cfg.Agent = config.AgentConfig{Command: []string{"/opt/wrapper", "run", "claude"}, ConfigDir: "/installation/.claude"}
	cfg.Fleets = []fleet.Fleet{{Name: "second", BoardPath: "/second/board"}}

	got := fleetConfig(cfg, fleet.Fleet{Name: "second", BoardPath: "/second/board", DocsPaths: []string{"/second/docs"}})

	if strings.Join(got.Agent.Command, " ") != "/opt/wrapper run claude" || got.Agent.ConfigDir != "/installation/.claude" {
		t.Fatalf("the fleet's configuration lost the agent: %+v", got.Agent)
	}
	if got.BoardPath != "/second/board" || strings.Join(got.DocsPaths, " ") != "/second/docs" {
		t.Fatalf("board and docs = %q, %q; want the fleet's own", got.BoardPath, got.DocsPaths)
	}
	// The fleet list belongs to the whole configuration, not to one fleet's wizard:
	// carrying it would make this fleet's own entry a second fleet beside itself.
	if len(got.Fleets) != 0 {
		t.Fatalf("the fleet's configuration carries %d other fleets", len(got.Fleets))
	}
}

// twoFleetPanel is a configuration file with two fleets made the way init
// makes them — workspaces with git boards — and a collector over it. A card
// started on either board is committed, so git gets a home of its own: an
// identity, and neither the machine's configuration nor its signing key.
//
//	A: top-level, orchestrator a0000001      B: listed, orchestrator b0000001
func twoFleetPanel(t *testing.T, jobs string) (cfgPath string, cfg config.Config, c *Collector, roots [2]string) {
	t.Helper()
	isolateHome(t)
	dir := t.TempDir()
	for i, name := range []string{"A", "B"} {
		roots[i] = filepath.Join(dir, name)
		if _, err := workspace.Create(roots[i], workspace.Options{}); err != nil {
			t.Fatal(err)
		}
	}
	cfgPath = filepath.Join(dir, "config.yaml")
	base := config.Default()
	base.Name = "A"
	base.BoardPath = workspace.BoardDir(roots[0])
	base.DocsPaths = []string{workspace.DocsDir(roots[0])}
	base.OrchestratorSession = "a0000001"
	if err := config.Save(cfgPath, base); err != nil {
		t.Fatal(err)
	}
	if err := config.AddFleet(cfgPath, fleet.Fleet{Name: "B", BoardPath: workspace.BoardDir(roots[1]), DocsPaths: []string{workspace.DocsDir(roots[1])}, Orchestrator: "b0000001"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	dc := deadDaemon(t)
	if jobs != "" {
		dc = fakeDaemon(t, jobs)
	}
	return cfgPath, cfg, NewCollector(cfg, dc, nil, t.TempDir()), roots
}

func TestPinningAListedFleetsOrchestratorWritesThatFleet(t *testing.T) {
	cfgPath, _, c, _ := twoFleetPanel(t, "")
	if err := pinOrchestrator(cfgPath, c, "B", "cafe0001"); err != nil {
		t.Fatalf("pin B: %v", err)
	}
	onDisk, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := onDisk.FleetList(); got[1].Orchestrator != "cafe0001" || got[0].Orchestrator != "a0000001" {
		t.Fatalf("on disk after pinning B: %+v", got)
	}
	if got := c.Config().FleetList(); got[1].Orchestrator != "cafe0001" {
		t.Fatalf("the running collector did not take the pin: %+v", got)
	}
}

func TestPinningTheFirstFleetStillGoesThroughItsOwnKey(t *testing.T) {
	cfgPath, _, c, _ := twoFleetPanel(t, "")
	if err := pinOrchestrator(cfgPath, c, "A", "cafe0002"); err != nil {
		t.Fatalf("pin A: %v", err)
	}
	onDisk, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if onDisk.OrchestratorSession != "cafe0002" || onDisk.FleetList()[1].Orchestrator != "b0000001" {
		t.Fatalf("on disk after pinning A: %+v", onDisk.FleetList())
	}
}

func TestPinningAnotherFleetsOrchestratorIsRefusedBeforeAnythingIsWritten(t *testing.T) {
	// Through the first fleet's own key too: that write checks only that the
	// file still parses, so without this a panel could write a configuration
	// its next start refuses.
	for _, tc := range []struct{ fleet, id string }{{"B", "a0000001"}, {"A", "b0000001"}} {
		cfgPath, _, c, _ := twoFleetPanel(t, "")
		before, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		err = pinOrchestrator(cfgPath, c, tc.fleet, tc.id)
		if !errors.Is(err, server.ErrOrchestratorTaken) {
			t.Fatalf("pin %s to %s: err = %v, want ErrOrchestratorTaken", tc.fleet, tc.id, err)
		}
		after, _ := os.ReadFile(cfgPath)
		if !bytes.Equal(before, after) {
			t.Fatalf("a refused pin changed the file:\n%s", after)
		}
		if _, err := config.Load(cfgPath); err != nil {
			t.Fatalf("the file no longer loads: %v", err)
		}
	}
}

func TestUnpinningAFleetIsAlwaysAllowed(t *testing.T) {
	cfgPath, _, c, _ := twoFleetPanel(t, "")
	if err := pinOrchestrator(cfgPath, c, "B", ""); err != nil {
		t.Fatalf("unpin B: %v", err)
	}
	if got := c.Config().FleetList()[1].Orchestrator; got != "" {
		t.Fatalf("B still pins %q", got)
	}
}

func TestEachFleetHasItsOwnBoardDocsAndWizard(t *testing.T) {
	cfgPath, _, c, roots := twoFleetPanel(t, "")
	resolve := newFleets(runOpts{configPath: cfgPath}, deadDaemon(t), c)
	b, err := resolve("B")
	if err != nil {
		t.Fatalf("Fleet(B): %v", err)
	}
	if b.BoardDir != workspace.BoardDir(roots[1]) || len(b.DocsRoots) != 1 || b.DocsRoots[0] != workspace.DocsDir(roots[1]) {
		t.Fatalf("B's board %q docs %q", b.BoardDir, b.DocsRoots)
	}
	path, err := b.CreateCard(board.NewCard{Title: "a task of B", Zone: "planned"})
	if err != nil {
		t.Fatalf("CreateCard on B: %v", err)
	}
	if !strings.HasPrefix(path, workspace.BoardDir(roots[1])) {
		t.Fatalf("B's card went to %s", path)
	}
	preview, err := b.OrchestratorPreview("en")
	if err != nil {
		t.Fatal(err)
	}
	if preview.Workspace != roots[1] || !strings.HasPrefix(preview.Path, workspace.DocsDir(roots[1])) {
		t.Fatalf("B's wizard would work in %q and write %q", preview.Workspace, preview.Path)
	}
	first, err := resolve("")
	if err != nil || first.BoardDir != workspace.BoardDir(roots[0]) {
		t.Fatalf("Fleet(\"\") = %q, %v, want the first fleet", first.BoardDir, err)
	}
	if _, err := resolve("C"); !errors.Is(err, fleet.ErrUnknown) {
		t.Fatalf("Fleet(C): err = %v, want fleet.ErrUnknown", err)
	}
}

func TestAFleetsWizardPinsThatFleet(t *testing.T) {
	// The last step of an appointment: B's wizard pins B's orchestrator and
	// leaves the first fleet's where it was.
	cfgPath, _, c, _ := twoFleetPanel(t, "")
	b := fleetAppointer(runOpts{configPath: cfgPath}, c.Config().FleetList()[1], deadDaemon(t), c)
	if err := b.Pin("cafe0005"); err != nil {
		t.Fatalf("B's wizard pin: %v", err)
	}
	onDisk, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := onDisk.FleetList(); got[0].Orchestrator != "a0000001" || got[1].Orchestrator != "cafe0005" {
		t.Fatalf("after B's wizard pinned: %+v", got)
	}
}

func TestVetPinLeavesItsArgumentAlone(t *testing.T) {
	_, cfg, _, _ := twoFleetPanel(t, "")
	if err := vetPin(cfg, "B", "cafe0006"); err != nil {
		t.Fatal(err)
	}
	if got := cfg.FleetList()[1].Orchestrator; got != "b0000001" {
		t.Fatalf("vetPin wrote the pin it was asked about into its caller's configuration: %q", got)
	}
}

// A card is handed to a session only by a panel that starts sessions: a stand
// given no claude must not offer the start, since it would fail, and a panel
// that looks claude up offers it for every fleet with a board.
func TestAFleetOffersAStartOnlyWhereThePanelStartsSessions(t *testing.T) {
	cfgPath, _, c, _ := twoFleetPanel(t, "")
	stand, err := newFleets(runOpts{configPath: cfgPath, standSocket: "/tmp/no.sock"}, deadDaemon(t), c)("B")
	if err != nil {
		t.Fatal(err)
	}
	if stand.StartWork != nil {
		t.Fatal("a stand given no claude offered to start a worker")
	}
	panel, err := newFleets(runOpts{configPath: cfgPath}, deadDaemon(t), c)("B")
	if err != nil {
		t.Fatal(err)
	}
	if panel.StartWork == nil {
		t.Fatal("a panel that starts sessions did not offer to start a worker for a fleet with a board")
	}
}

func TestAFleetsWizardRefusesAnotherFleetsOrchestrator(t *testing.T) {
	cfgPath, _, c, roots := twoFleetPanel(t, `{"short":"a0000001"},{"short":"b0000001"}`)
	resolve := newFleets(runOpts{configPath: cfgPath}, fakeDaemon(t, `{"short":"a0000001"},{"short":"b0000001"}`), c)
	b, err := resolve("B")
	if err != nil {
		t.Fatal(err)
	}
	res, err := b.Appoint(context.Background(), orchestrator.Request{Session: "a0000001", Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || len(res.Steps) != 1 || !strings.Contains(res.Steps[0].Error, "already the orchestrator") {
		t.Fatalf("B's wizard appointing A's orchestrator: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(workspace.DocsDir(roots[1]), "orchestrator.md")); err == nil {
		t.Fatal("B's working order was written for a session it will not appoint")
	}
}

func TestTransferWithinSecondFleetPreservesFirst(t *testing.T) {
	path, _, c, _ := twoFleetPanel(t, `{"short":"a0000001"},{"short":"b0000001"}`)
	if err := switchLead(path, c, "B", "wrong", "c0000001"); err == nil {
		t.Fatal("stale pin replaced")
	}
	if err := switchLead(path, c, "B", "b0000001", "c0000001"); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil || cfg.FleetList()[0].Orchestrator != "a0000001" || cfg.FleetList()[1].Orchestrator != "c0000001" {
		t.Fatal("wrong fleet changed", err)
	}
}

func TestCodexWizardPinsBeforeSendingWithoutClaudeOrOrchestratorSection(t *testing.T) {
	root := t.TempDir()
	boardDir := filepath.Join(root, "obsidian", "board")
	if err := os.MkdirAll(filepath.Join(boardDir, "docs"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "config.yaml")
	raw := "board:\n  path: " + boardDir + "\nexecutors:\n  codex:\n    enabled: true\n    home: " + root + "/codex\n"
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	dc := deadDaemon(t)
	collector := NewCollector(cfg, dc, nil, t.TempDir())
	wizard := fleetAppointer(runOpts{configPath: path, standSocket: filepath.Join(root, "stand.sock")}, cfg.FleetList()[0], dc, collector)
	const key = "codex:12345678-1234-4123-8123-123456789abc"
	sent := 0
	wizard.Executors, err = executor.NewRegistry(executor.Adapter{ID: executor.Codex,
		Start: func(_ context.Context, req executor.StartRequest) (executor.Session, error) {
			if req.Role != executor.Orchestrator || req.CWD != boardDir {
				t.Fatalf("unexpected start: %+v", req)
			}
			return executor.Session{Key: key}, nil
		},
		Send: func(_ context.Context, dest executor.Key, msg executor.Message) (executor.Receipt, error) {
			onDisk, e := config.Load(path)
			if e != nil || onDisk.OrchestratorSession != key || collector.Config().OrchestratorSession != key {
				t.Fatalf("message before durable pin: %v", e)
			}
			if dest != key || !msg.First || !strings.Contains(msg.Text, orchestrator.BriefPath(wizard.Paths)) {
				t.Fatal("wrong message")
			}
			sent++
			return executor.Receipt{State: executor.Accepted}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := wizard.Appoint(t.Context(), orchestrator.Request{New: true, Executor: "codex", Lang: "ru"})
	if err != nil || !res.OK || sent != 1 {
		t.Fatalf("appointment %+v, sends %d, error %v", res, sent, err)
	}
}

func TestSharedDevCannotChangeTheLeadOrConfirmAPreviousTransfer(t *testing.T) {
	path, _, c, _ := twoFleetPanel(t, "")
	o := runOpts{configPath: path, shareSessions: true, transfers: orchestrator.NewTransfers(t.TempDir())}
	f, err := newFleets(o, deadDaemon(t), c)("B")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.SetOrchestratorSession(""); !errors.Is(err, errSharedLead) {
		t.Errorf("unpin: %v", err)
	}
	if _, err := f.Appoint(t.Context(), orchestrator.Request{New: true}); !errors.Is(err, errSharedLead) {
		t.Errorf("appoint: %v", err)
	}
	req := orchestrator.TransferRequest{Kind: "orchestrator", ExpectedSession: "b0000001", Executor: "codex"}
	if _, err := f.Transfer(t.Context(), "", req); !errors.Is(err, errSharedLead) {
		t.Errorf("preview: %v", err)
	}
	ops := orchestrator.TransferOps{Inspect: func(context.Context, orchestrator.TransferRequest) (orchestrator.Draft, error) {
		return orchestrator.Draft{Activity: "idle", Revision: "previous"}, nil
	}}
	v, err := o.transfers.Do(t.Context(), "B", "", req, ops)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Transfer(t.Context(), v.ID, orchestrator.TransferRequest{Action: "confirm", Revision: v.Revision, Summary: "handoff"}); !errors.Is(err, errSharedLead) {
		t.Errorf("previous confirmation: %v", err)
	}
	if got := c.Config().FleetList()[1].Orchestrator; got != "b0000001" {
		t.Fatalf("pin changed: %q", got)
	}
}

func TestSharedDevCannotResumeASessionRetiredByTheMainPanel(t *testing.T) {
	path, cfg, c, _ := twoFleetPanel(t, "")
	o := runOpts{configPath: path, shareSessions: true, transfers: orchestrator.NewTransfers(t.TempDir())}
	d := deps(nil, deadDaemon(t), c, cfg, o)
	dir := filepath.Join(filepath.Dir(config.DefaultPath()), "transfers")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"stopping", "sent", "reviewed"} {
		text := `{"Request":{"expectedSession":"b0000001"},"View":{"operationId":"main","state":"` + state + `"}}`
		if err := os.WriteFile(filepath.Join(dir, "main.json"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		if err := d.ResumeSession("b0000001"); !errors.Is(err, executor.ErrConflict) {
			t.Errorf("%s: resume returned %v", state, err)
		}
	}
}

func TestNewCardHelperDefaultsDoNotRewriteExistingCards(t *testing.T) {
	path, cfg, c, _ := twoFleetPanel(t, "")
	tm, err := team.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	resolve := newFleets(runOpts{configPath: path, teams: tm}, deadDaemon(t), c)
	fd, err := resolve("B")
	if err != nil {
		t.Fatal(err)
	}
	makeCard := func(name string) string {
		t.Helper()
		p, e := fd.CreateCard(board.NewCard{Title: name, Zone: "planned"})
		if e != nil {
			t.Fatal(e)
		}
		row, e := board.ParseCard(p)
		if e != nil {
			t.Fatal(e)
		}
		return row.ID
	}
	old := makeCard("Before")
	cfg.Helpers.Allowed = []string{"junie"}
	c.ApplySettings(cfg)
	fresh := makeCard("During")
	cfg.Helpers.Allowed = nil
	c.ApplySettings(cfg)
	last := makeCard("After")
	if len(tm.View(fd.BoardDir, old).Allowed) != 0 || len(tm.View(fd.BoardDir, last).Allowed) != 0 || strings.Join(tm.View(fd.BoardDir, fresh).Allowed, ",") != "junie" {
		t.Fatal("defaults changed an existing card")
	}
}

func TestRecordedClaudeHelperCannotBecomeOrchestrator(t *testing.T) {
	path, cfg, c, _ := twoFleetPanel(t, "")
	dir := t.TempDir()
	tm, err := team.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	f := cfg.FleetList()[0]
	if err = tm.Initialize(f.BoardPath, "test", []string{"claude"}); err != nil {
		t.Fatal(err)
	}
	svc := team.Services{Card: func() (board.Card, error) { return board.Card{ID: "test", Session: "123456", Stage: "active"}, nil },
		Checkout: func(context.Context, board.Card, string) (string, string, error) { return "test", "base", nil },
		Start:    func(context.Context, string, string, string) (string, error) { return "aa223344", nil }}
	if _, err = tm.Do(t.Context(), f.BoardPath, svc, team.Request{Owner: "123456", Action: "delegate", Text: "check", Provider: "claude"}); err != nil {
		t.Fatal(err)
	}
	tm, err = team.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	o := runOpts{configPath: path, teams: tm}
	dc := fakeDaemon(t, `{"short":"aa223344","state":"idle"}`)
	w := fleetAppointer(o, f, dc, c)
	if err = w.Vet("aa223344"); !errors.Is(err, server.ErrOrchestratorTaken) {
		t.Fatal(err)
	}
	fd, err := newFleets(o, dc, c)(f.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err = fd.SetOrchestratorSession("aa223344"); !errors.Is(err, server.ErrOrchestratorTaken) {
		t.Fatal(err)
	}
	got, err := fd.Appoint(t.Context(), orchestrator.Request{Session: "aa223344"})
	if err != nil || got.OK || len(got.Steps) != 1 {
		t.Fatal(got, err)
	}
	ops := transferOps(o, c, dc, f, w, nil)
	if _, err = ops.Inspect(t.Context(), orchestrator.TransferRequest{Kind: "orchestrator", Executor: "claude", ExpectedSession: f.Orchestrator, TargetSession: "aa223344"}); !errors.Is(err, executor.ErrConflict) {
		t.Fatal(err)
	}
}

func TestDevBriefIsPrivatePerFleetAndSharedByWizardAndSnapshot(t *testing.T) {
	path, cfg, c, _ := twoFleetPanel(t, "")
	base := filepath.Dir(path)
	binary := filepath.Join(base, "fleetdeck-dev.app", "Contents", "MacOS", "fleetdeck")
	o := runOpts{configPath: path, owner: 1234, port: 7818}
	c.devBriefDir = o.devBriefDir(binary)
	if c.devBriefDir != base {
		t.Fatal("missing dev brief directory")
	}
	shared := o
	shared.shareSessions = true
	if shared.devBriefDir(binary) != "" || o.devBriefDir("/Applications/fleetdeck.app/Contents/MacOS/fleetdeck") != "" {
		t.Fatal("non-isolated brief moved")
	}
	seen := map[string]bool{}
	for _, f := range cfg.FleetList() {
		mainBrief := filepath.Join(f.DocsPaths[0], "orchestrator.md")
		if err := os.WriteFile(mainBrief, []byte("main panel"), 0600); err != nil {
			t.Fatal(err)
		}
		w := fleetAppointer(o, f, deadDaemon(t), c)
		p, err := w.Preview("en")
		if err != nil || filepath.Dir(p.Path) != base || seen[p.Path] || !strings.Contains(p.Brief, f.DocsPaths[0]) || !strings.Contains(p.Brief, path) || !strings.Contains(p.Message, p.Path) {
			t.Fatalf("wrong brief for %s: %q %v", f.Name, p.Path, err)
		}
		seen[p.Path] = true
		if err := orchestrator.WriteBrief(p.Path, []byte(p.Brief)); err != nil {
			t.Fatal(err)
		}
		if raw, err := os.ReadFile(mainBrief); err != nil || string(raw) != "main panel" {
			t.Fatal("operator brief changed")
		}
	}
	snap := c.Collect(t.Context())
	if len(snap.Boards) != 2 {
		t.Fatal("missing fleet")
	}
	for _, b := range snap.Boards {
		if !seen[b.BriefPath] || b.BriefMissing || b.BriefForeign {
			t.Fatal("snapshot and wizard disagree", b.BriefPath)
		}
		delete(seen, b.BriefPath)
	}
}
