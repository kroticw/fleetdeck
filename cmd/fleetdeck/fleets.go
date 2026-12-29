package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/config"
	"github.com/kroticw/fleetdeck/internal/daemon"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/fleet"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
	"github.com/kroticw/fleetdeck/internal/server"
)

// The installed panel and the shared-session view refer to the same
// working order. An independent dev panel must never replace that file.
func (o runOpts) devBriefDir(binary string) string {
	if o.shareSessions || o.owner == 0 || o.port == 0 || !inDevApp(binary) {
		return ""
	}
	return filepath.Dir(o.configPath)
}

var errSharedLead = errors.New("change the orchestrator in the main Fleetdeck window when sharing sessions")

// newFleets is server.Deps.Fleet: for a fleet named in a request, its board,
// documentation, card start, orchestrator pin and orchestrator wizard.
//
// The fleets are the collector's, read on every request: the ones the panel
// started with and every fleet made from the start page since
// (liveFleets.add). A fleet written into the file any other way — init
// --fleet from a terminal, an edit by hand — is served after a restart, which
// init says. Each fleet's wizard is made once, the first time its fleet is
// asked for, because an appointer holds the one-at-a-time lock that keeps two
// appointments of the same fleet from racing.
func newFleets(o runOpts, dc *daemon.Client, collector *Collector) func(name string) (server.FleetDeps, error) {
	var mu sync.Mutex
	wizards := map[string]*orchestrator.Appointer{}
	wizardOf := func(f fleet.Fleet) *orchestrator.Appointer {
		mu.Lock()
		defer mu.Unlock()
		if wizards[f.Name] == nil {
			wizards[f.Name] = fleetAppointer(o, f, dc, collector)
		}
		return wizards[f.Name]
	}
	// One per fleet for the reason the wizard is: a dispatcher holds the
	// one-at-a-time lock that keeps two hands from starting two sessions for
	// one card.
	dispatchers := map[string]*orchestrator.Dispatcher{}
	dispatcherOf := func(f fleet.Fleet) *orchestrator.Dispatcher {
		mu.Lock()
		defer mu.Unlock()
		if dispatchers[f.Name] == nil {
			dispatchers[f.Name] = fleetDispatcher(o, fleetConfig(collector.Config(), f), dc, func() config.Workers { return collector.Config().Workers })
			if o.teams != nil {
				dispatchers[f.Name].TeamBrief = func(id, key string) string { return o.teamBrief(f.Name, id, key) }
			}
		}
		return dispatchers[f.Name]
	}
	return func(name string) (server.FleetDeps, error) {
		f, err := fleet.Select(collector.Config().FleetList(), name)
		if err != nil {
			return server.FleetDeps{}, err
		}
		wizard := wizardOf(f)
		fd := server.FleetDeps{
			BoardDir:  f.BoardPath,
			DocsRoots: f.DocsPaths,
			SetOrchestratorSession: func(id string) error {
				if o.teams != nil && o.teams.IsHelper(id) {
					return server.ErrOrchestratorTaken
				}
				if o.shareSessions {
					return errSharedLead
				}
				if o.transfers != nil {
					o.transfers.Gate.Lock()
					defer o.transfers.Gate.Unlock()
					current, e := fleet.Select(collector.Config().FleetList(), f.Name)
					if e != nil {
						return e
					}
					if current.Orchestrator == id {
						return nil
					}
					if current.Orchestrator != "" && (id != "" || o.transfers.Reserved(current.Orchestrator)) {
						return server.ErrOrchestratorTaken
					}
					if id != "" {
						if o.transfers.Retired(id) || o.transfers.Reserved(id) {
							return server.ErrOrchestratorTaken
						}
						if e = wizard.Vet(id); e != nil {
							return e
						}
					}
				}
				return pinOrchestrator(o.configPath, collector, f.Name, id)
			},
			OrchestratorPreview: wizard.Preview,
			Appoint: func(ctx context.Context, r orchestrator.Request) (orchestrator.Result, error) {
				if o.shareSessions {
					return orchestrator.Result{}, errSharedLead
				}
				if o.transfers != nil {
					if !o.transfers.Gate.TryLock() {
						return orchestrator.Result{}, orchestrator.ErrBusy
					}
					defer o.transfers.Gate.Unlock()
					if r.Session != "" && (o.transfers.Reserved(r.Session) || o.transfers.Retired(r.Session)) {
						return orchestrator.Result{}, orchestrator.ErrBusy
					}
				}
				current, err := fleet.Select(collector.Config().FleetList(), f.Name)
				if err != nil {
					return orchestrator.Result{}, err
				}
				if !r.New && r.Session != "" && r.Session != current.Orchestrator {
					if e := wizard.Vet(r.Session); e != nil {
						return orchestrator.Result{Session: r.Session, Steps: []orchestrator.Step{{Name: "session", Error: e.Error()}}}, nil
					}
				}
				if current.Orchestrator != "" {
					return orchestrator.Result{}, fmt.Errorf("%w: use the transfer preview to replace an orchestrator", orchestrator.ErrBusy)
				}
				return wizard.Appoint(ctx, r)
			},
			// The ordinary send, not the first-message one: what goes through
			// here is addressed to a session that has been working for a while
			// (server.Deps.SendToSession).
			SendToSession: sendVia(executors(o, fleetConfig(collector.Config(), f), orchestrator.Claude{Send: dc.SendText})),
			ReviewWorkdir: fleetReviewWorkdir(dispatcherOf(f).Executors, reviewWorkdir(jobStoreDir, o.runtimeDir())),
		}
		// Left nil without a board, as deps leaves the first fleet's: the route
		// then says this fleet has no board instead of writing somewhere else.
		if o.teams != nil && f.BoardPath != "" {
			fd.Team = teamServices(o, collector, f, dispatcherOf(f))
			fd.TeamAgent = teamAgent(o.teams, f.BoardPath, dispatcherOf(f).Executors)
		}
		if o.transfers != nil && f.BoardPath != "" {
			fd.Transfer = func(ctx context.Context, id string, r orchestrator.TransferRequest) (orchestrator.TransferView, error) {
				if o.shareSessions {
					main, err := o.useMainTransfer(f, id, r)
					if err != nil {
						return orchestrator.TransferView{}, err
					}
					if main {
						return o.primary.transfer(ctx, f.Name, id, r)
					}
				}
				return o.transfers.Do(ctx, f.Name, id, r, transferOps(o, collector, dc, f, wizard, dispatcherOf(f)))
			}
			fd.Previous = func(key string) []string {
				if o.shareSessions {
					return primaryTransfers().Previous(f.Name, key)
				}
				return o.transfers.Previous(f.Name, key)
			}
		}
		if f.BoardPath != "" {
			boardDir := f.BoardPath
			fd.CreateCard = func(card board.NewCard) (string, error) {
				// default_executor applies to new cards only, in every fleet.
				if card.Executor == "" {
					card.Executor = string(collector.Config().DefaultExecutor)
				}
				defaults := collector.Config().Helpers.Allowed
				path, err := createCard(boardDir, card, time.Now())
				if o.teams != nil && len(defaults) > 0 && path != "" {
					created, e := board.ParseCard(path)
					if e == nil {
						e = o.teams.Initialize(boardDir, created.ID, defaults)
					}
					if e != nil {
						return path, fmt.Errorf("%w: helper permissions: %w", server.ErrCardWrittenNotCommitted, e)
					}
				}
				return path, err
			}
			// Left nil where the panel starts no sessions (a stand given no
			// claude): the snapshot then tells the page not to offer a start.
			if d := dispatcherOf(f); startsAny(d.Executors) {
				fd.StartWork = d.Dispatch
			}
			// Made per request rather than kept: a cleaner holds nothing
			// between cleanups. Wired with the board and not beside it, since
			// the cleanup's third step writes the board's archive.
			cfg := collector.Config()
			if c := fleetCleaner(o, cfg, boardDir, dc, projectsDir(claudeDirOf(cfg))); c != nil {
				fd.CleanupSession = c.Cleanup
			}
		}
		if o.transfers != nil {
			guardFleet(o, &fd)
		}
		return fd, nil
	}
}

// fleetAppointer is the orchestrator wizard of one fleet: its board and
// documentation, the configuration file, and that fleet's pin. An existing
// session is vetted first, so another fleet's orchestrator is refused before
// it is handed this fleet's working order.
func fleetAppointer(o runOpts, f fleet.Fleet, dc *daemon.Client, collector *Collector) *orchestrator.Appointer {
	a := appointer(o, fleetConfig(collector.Config(), f), dc, collector)
	a.Paths.BriefFile = collector.devBrief(f)
	a.Pin = func(short string) error {
		return pinOrchestrator(o.configPath, collector, f.Name, short)
	}
	a.Vet = func(short string) error {
		if o.teams != nil && o.teams.IsHelper(short) {
			return server.ErrOrchestratorTaken
		}
		if err := vetPin(collector.Config(), f.Name, short); err != nil {
			return err
		}
		if err := checkClaims(collector.Config().FleetList(), short, "", ""); err != nil {
			return server.ErrOrchestratorTaken
		}
		if strings.HasPrefix(short, "codex:") {
			store, e := codexruntime.OpenStore(o.runtimeDir())
			if e != nil {
				return e
			}
			defer func() { _ = store.Close() }()
			record, e := store.Read(short)
			root, pe := filepath.EvalSymlinks(f.BoardPath)
			if e != nil || pe != nil || record.Role != executor.Orchestrator || record.Board != root {
				return server.ErrOrchestratorTaken
			}
		} else if !isClaude(short) {
			adapter, _, e := a.Executors.ForKey(short)
			if e != nil || adapter.List == nil {
				return server.ErrOrchestratorTaken
			}
			sessions, e := adapter.List(context.Background())
			if e != nil {
				return e
			}
			found := false
			for _, s := range sessions {
				if string(s.Key) == short && s.Lifecycle == "live" && s.Role != string(executor.Worker) && s.Role != string(executor.Helper) {
					found = true
					break
				}
			}
			if !found {
				return server.ErrOrchestratorTaken
			}
		}
		return nil
	}
	return a
}

// fleetConfig is the whole configuration seen as one fleet's: its board and its docs
// in place of the top-level ones, and no fleet list, so a wizard reads this fleet
// wherever it would have read the first. Everything else stays — the installation
// sessions are started in above all, which belongs to the panel rather than to any one
// fleet and which a configuration built from a board alone silently dropped.
func fleetConfig(cfg config.Config, f fleet.Fleet) config.Config {
	cfg.BoardPath = f.BoardPath
	cfg.DocsPaths = f.DocsPaths
	cfg.Name = f.Name
	cfg.OrchestratorSession = f.Orchestrator
	cfg.Fleets = nil
	return cfg
}

// pinOrchestrator pins, or given an empty id unpins, the orchestrator of the
// fleet named name, persisting it before the running collector reports it. A
// session that is another fleet's orchestrator is refused before anything is
// written. The top-level fleet keeps its own key and its own surgical write
// (setOrchestratorSession); a listed fleet's entry is rewritten in place.
func pinOrchestrator(configPath string, collector *Collector, name, id string) error {
	cfg := collector.Config()
	if err := vetPin(cfg, name, id); err != nil {
		return err
	}
	if name == cfg.FleetList()[0].Name {
		return setOrchestratorSession(configPath, collector, id)
	}
	if err := config.SetFleetOrchestrator(configPath, name, id); err != nil {
		return err
	}
	// Found: name was resolved from the collector's fleets (newFleets), the
	// same list SetFleetOrchestrator edits.
	collector.SetFleetOrchestrator(name, id)
	return nil
}

// vetPin refuses id as the orchestrator of the fleet named name when the
// configuration would then not load — which, for a configuration that loads
// now, means id already leads another fleet. It wraps
// server.ErrOrchestratorTaken, which the pin route answers with 409.
func vetPin(cfg config.Config, name, id string) error {
	next := cfg
	next.Fleets = slices.Clone(cfg.Fleets)
	switch {
	case name == cfg.FleetList()[0].Name:
		next.OrchestratorSession = id
	default:
		for i := range next.Fleets {
			if next.Fleets[i].Name == name {
				next.Fleets[i].Orchestrator = id
			}
		}
	}
	if err := config.ValidateFleets(next); err != nil {
		return fmt.Errorf("%w: %v", server.ErrOrchestratorTaken, err)
	}
	return nil
}

func switchLead(path string, c *Collector, name, expected, next string) error {
	cfg := c.Config()
	if err := vetPin(cfg, name, next); err != nil {
		return err
	}
	if err := config.ReplaceLead(path, name, expected, next); err != nil {
		return err
	}
	if name == cfg.FleetList()[0].Name {
		c.SetOrchestratorSession(next)
	} else {
		c.SetFleetOrchestrator(name, next)
	}
	return nil
}

// The main panel can bind a new owner before it knows whether the message
// arrived. Both windows must keep that owner reserved until reconciliation.
func (o runOpts) transferBlocks(key string) bool {
	if o.transfers != nil && (o.transfers.Reserved(key) || o.transfers.Retired(key)) {
		return true
	}
	if !o.shareSessions {
		return false
	}
	dir := filepath.Join(filepath.Dir(config.DefaultPath()), "transfers")
	return orchestrator.CheckSession(dir, key) != nil
}

type gateHeld struct{}

func beginCardEdit(o runOpts) func(context.Context, string) (context.Context, func(), error) {
	t := o.transfers
	return func(ctx context.Context, path string) (context.Context, func(), error) {
		if !t.Gate.TryRLock() {
			return ctx, nil, orchestrator.ErrBusy
		}
		if owner, e := board.ReadOwner(path); e == nil && owner.Session != "" && o.transferBlocks(owner.Session) {
			t.Gate.RUnlock()
			return ctx, nil, orchestrator.ErrBusy
		}
		return context.WithValue(ctx, gateHeld{}, t), t.Gate.RUnlock, nil
	}
}

func guardFleet(o runOpts, fd *server.FleetDeps) {
	t := o.transfers
	if send := fd.SendToSession; send != nil {
		fd.SendToSession = func(ctx context.Context, key, text string) error {
			if ctx.Value(gateHeld{}) != t {
				if !t.Gate.TryRLock() {
					return executor.ErrConflict
				}
				defer t.Gate.RUnlock()
			}
			if o.transferBlocks(key) {
				return executor.ErrConflict
			}
			return send(ctx, key, text)
		}
	}
	if start := fd.StartWork; start != nil {
		fd.StartWork = func(ctx context.Context, w orchestrator.Work) (orchestrator.Result, error) {
			if ctx.Value(gateHeld{}) != t {
				if !t.Gate.TryRLock() {
					return orchestrator.Result{}, orchestrator.ErrBusy
				}
				defer t.Gate.RUnlock()
			}
			return start(ctx, w)
		}
	}
	if cleanup := fd.CleanupSession; cleanup != nil {
		fd.CleanupSession = func(ctx context.Context, a orchestrator.Accepted) (orchestrator.Result, error) {
			if ctx.Value(gateHeld{}) != t {
				if !t.Gate.TryRLock() {
					return orchestrator.Result{}, orchestrator.ErrBusy
				}
				defer t.Gate.RUnlock()
			}
			if o.transferBlocks(a.Session) {
				return orchestrator.Result{}, orchestrator.ErrBusy
			}
			return cleanup(ctx, a)
		}
	}
}
