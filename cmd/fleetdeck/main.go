// Command fleetdeck serves the fleet control panel on the loopback interface.
//
// This is where every internal/ package meets: the daemon client, the board reader
// and writer, the transcript reader, the usage fetcher, the snapshot and its
// notification rules, the notifier, and the HTTP and WebSocket surface. None of them
// knows about any of the others; the wiring lives here and nowhere else.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/kroticw/fleetdeck/internal/orchestrator"

	"github.com/kroticw/fleetdeck/internal/executor"

	"github.com/kroticw/fleetdeck/internal/acp"
	"github.com/kroticw/fleetdeck/internal/antigravity"
	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/buildinfo"
	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/config"
	"github.com/kroticw/fleetdeck/internal/daemon"
	"github.com/kroticw/fleetdeck/internal/domains"
	"github.com/kroticw/fleetdeck/internal/fleet"
	"github.com/kroticw/fleetdeck/internal/jobs"
	"github.com/kroticw/fleetdeck/internal/junie"
	"github.com/kroticw/fleetdeck/internal/notify"
	"github.com/kroticw/fleetdeck/internal/server"
	"github.com/kroticw/fleetdeck/internal/state"
	"github.com/kroticw/fleetdeck/internal/team"
	"github.com/kroticw/fleetdeck/internal/usage"
	"github.com/kroticw/fleetdeck/internal/userenv"
	"github.com/kroticw/fleetdeck/internal/version"
)

const (
	// readHeaderTimeout bounds how long a client may take to send its request
	// headers. Without it a handful of connections dribbling one byte at a time
	// occupy the panel indefinitely.
	//
	// There is deliberately no ReadTimeout or WriteTimeout alongside it: both apply
	// to the whole connection, and the panel's /ws route is a WebSocket that is meant
	// to stay open for as long as the browser tab does. A write deadline set before
	// the handler runs survives the hijack the WebSocket performs, so a WriteTimeout
	// here would sever every live terminal at a fixed age. The handlers bound
	// themselves instead — the daemon client carries its own deadlines and
	// internal/board bounds every git invocation.
	readHeaderTimeout = 10 * time.Second

	// idleTimeout closes a kept-alive connection that has gone quiet between
	// requests. It does not apply to a connection the WebSocket has hijacked.
	idleTimeout = 2 * time.Minute

	// shutdownTimeout bounds the graceful shutdown. Past it the process stops
	// waiting for in-flight requests — a card write blocked on a signing passphrase
	// prompt with nobody at the keyboard must not keep the panel alive forever.
	shutdownTimeout = 5 * time.Second

	// usageTTL is how long the account limits are cached. Spec section 3.2: one
	// request serves every session rather than one request per session.
	usageTTL = time.Minute
)

// panel owns the collect-and-diff cycle and the snapshot the HTTP surface serves.
//
// The cycle has two callers — the poll ticker and the board watcher — so it is one
// function behind one mutex rather than a loop body copied into both. Two cycles
// running at once would each diff against a snapshot the other had already replaced,
// which either fires a banner twice or loses one entirely.
type panel struct {
	collect   func(context.Context) state.Snapshot
	banners   banner
	notifyCfg config.NotifyConfig
	// liveNotify, when set, is the notify section as the settings page last
	// left it, read each cycle instead of notifyCfg.
	liveNotify   func() config.NotifyConfig
	onNotifyFail func(error)

	// cycleMu serialises the cycle itself. snapMu guards only the published
	// snapshot, so an HTTP request never waits behind a collect that is part way
	// through reading a transcript from disk.
	cycleMu sync.Mutex
	snapMu  sync.RWMutex
	snap    state.Snapshot

	// published is told after every snapshot published, so open sockets push
	// it at once (server.Notifier). Nil tells nobody.
	published func()
}

func newPanel(collect func(context.Context) state.Snapshot, b banner, cfg config.NotifyConfig, onNotifyFail func(error)) *panel {
	return &panel{collect: collect, banners: b, notifyCfg: cfg, onNotifyFail: onNotifyFail}
}

// refresh runs one cycle: collect, publish, diff against what was published before,
// and deliver the result.
//
// It does nothing at all once ctx is done. The board watcher coalesces bursts through
// a timer, so its callback can still fire while the process is shutting down, and a
// cycle started then would be collecting from sources that are being torn down and
// raising banners about a fleet nobody is watching any more.
//
// A cycle whose ctx ends while it collects publishes and delivers nothing
// either: what it collected is half a fleet -- a keychain lookup cancelled
// reads as a failed sign-in -- and a banner sent then would fail with osascript
// cancelled too. The last whole snapshot stays.
func (p *panel) refresh(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	p.cycleMu.Lock()
	defer p.cycleMu.Unlock()
	if ctx.Err() != nil {
		return
	}

	next := p.collect(ctx)
	if ctx.Err() != nil {
		return
	}

	p.snapMu.Lock()
	prev := p.snap
	p.snap = next
	p.snapMu.Unlock()
	if p.published != nil {
		p.published()
	}

	notifyCfg := p.notifyCfg
	if p.liveNotify != nil {
		notifyCfg = p.liveNotify()
	}
	fire, cleared := state.Diff(prev, next, notifyCfg.SilenceAfter)
	deliver(ctx, p.banners, notifyCfg, fire, cleared, p.onNotifyFail)
}

// snapshot is what server.Deps.Snapshot hands out: the last cycle's result, already
// assembled, never a fresh poll of the daemon.
func (p *panel) snapshot() state.Snapshot {
	p.snapMu.RLock()
	defer p.snapMu.RUnlock()
	return p.snap
}

// One buffered signal covers writes and watch events from every fleet.
// Producers never wait for a slow collect or notification.
type refreshSignal chan struct{}

func (s refreshSignal) request() {
	select {
	case s <- struct{}{}:
	default:
	}
}

// poll runs refresh once, then on ticks and changes until ctx is done.
//
// The first run is before the ticker rather than on its first tick: otherwise the
// panel serves an empty snapshot with a zero At for a whole poll interval after
// startup, and the browser cannot tell that from a fleet with nothing running.
func poll(ctx context.Context, interval time.Duration, changes refreshSignal, refresh func(context.Context)) {
	refresh(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// A tick and a write buffered during the same collect need
			// only one pass. A later signal will remain for the next one.
			select {
			case <-changes:
			default:
			}
		case <-changes:
			select {
			case <-ticker.C:
			default:
			}
		}
		if ctx.Err() != nil {
			return
		}
		refresh(ctx)
	}
}

// watchBoard watches the cards subdirectory using the collector's scan cache
// so an edit made by an agent or in the operator's own editor reaches the panel
// when it happens rather than up to a poll interval later (spec section 5: the
// board is ordinary markdown that anything may edit). This must watch the same
// directory the collector scans, or a card edit would wake
// the panel to re-scan a directory with nothing new in it.
//
// A board that cannot be watched — unconfigured, missing, removed while running —
// does not take the panel down. It is reported once and the panel goes on polling,
// the same way an unreachable daemon does not stop the board from being served.
func (c *Collector) watchBoard(ctx context.Context, boardDir string, onChange func()) {
	if boardDir == "" {
		return
	}
	if err := c.cardScan.Watch(ctx, boardDir, onChange); err != nil {
		log.Printf("board watch: %v (the panel keeps running; board edits will be picked up by the next poll)", err)
	}
}

// setCardField is server.Deps.SetCardField: write one field of one card, then record
// it in the board's git history.
//
// The two steps have three distinct outcomes and the server answers each one
// differently, so this function must not flatten them into a single error:
//
//   - the write itself failed — returned as it is, and the server maps it onto a
//     status code from what internal/board said;
//   - the write succeeded and there was nothing to commit, because the card already
//     held the value — board.ErrNothingToCommit passes through unwrapped, and the
//     server answers an ordinary success;
//   - the write succeeded and the commit did not happen — wrapped in
//     server.ErrFieldWrittenNotCommitted, which the server answers as a success that
//     says the commit is missing. Reported as a plain failure this is the one that
//     does damage: the operator redoes an edit that already took effect, and a
//     progress field applied twice moves somewhere nobody asked for.
//
// With the panel's commit queues running (boardQueues), the commit is queued
// instead and the write answers as soon as the field is in the file (T-161).
func setCardField(path, field, value string, expect *string) error {
	if err := board.SetField(path, field, value, expect); err != nil {
		return err
	}
	if boardQueues != nil {
		boardDir, rel := cardInBoard(path)
		boardQueues.of(boardDir).SetField(rel, field, value)
		return nil
	}
	msg := fmt.Sprintf("chore(board): set %s to %s", field, value)
	err := board.Commit(filepath.Dir(path), filepath.Base(path), msg)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, board.ErrNothingToCommit):
		return err
	default:
		return fmt.Errorf("%w: %w", server.ErrFieldWrittenNotCommitted, err)
	}
}

// setCardFields is setCardField for fields written to a card in one write (a
// dispatch's session and stage): one queued job, and one commit naming them all.
func setCardFields(path string, writes []board.FieldWrite) error {
	if err := board.SetFields(path, writes); err != nil {
		return err
	}
	if boardQueues != nil {
		boardDir, rel := cardInBoard(path)
		boardQueues.of(boardDir).SetFields(rel, writes)
		return nil
	}
	parts := make([]string, len(writes))
	for i, w := range writes {
		parts[i] = w.Field + " to " + w.Value
	}
	err := board.Commit(filepath.Dir(path), filepath.Base(path), "chore(board): set "+strings.Join(parts, ", "))
	switch {
	case err == nil:
		return nil
	case errors.Is(err, board.ErrNothingToCommit):
		return err
	default:
		return fmt.Errorf("%w: %w", server.ErrFieldWrittenNotCommitted, err)
	}
}

// createCard is server.Deps.CreateCard: start a card on the board, then record it
// in the board's git history — the same two steps as setCardField, with the same
// rule for the second: once the file exists, a commit that did not happen is
// wrapped in server.ErrCardWrittenNotCommitted and returned with the path, so the
// operator is not invited to create the card a second time.
func createCard(boardDir string, card board.NewCard, now time.Time) (string, error) {
	path, err := board.CreateCard(boardDir, card, now)
	if err != nil {
		return "", err
	}
	if boardQueues != nil {
		paths, err := board.CardPaths(boardDir, path)
		if err != nil {
			return path, fmt.Errorf("%w: %w", server.ErrCardWrittenNotCommitted, err)
		}
		boardQueues.of(boardDir).AddCard(filepath.Base(path), paths...)
		return path, nil
	}
	msg := "chore(board): add card " + filepath.Base(path)
	if err := board.CommitCard(boardDir, path, msg); err != nil {
		return path, fmt.Errorf("%w: %w", server.ErrCardWrittenNotCommitted, err)
	}
	return path, nil
}

// pickDirectory is server.Deps.PickDirectory: the Finder's folder dialog on
// macOS, and nil anywhere else, where there is no osascript to show one.
func pickDirectory() func(ctx context.Context, prompt string) (string, error) {
	home, err := os.UserHomeDir()
	if runtime.GOOS != "darwin" || err != nil {
		return nil
	}
	return server.ChooseFolder(home, func(ctx context.Context, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, "/usr/bin/osascript", args...).CombinedOutput()
	})
}

// setOrchestratorSession is server.Deps.SetOrchestratorSession: pin, or
// given an empty string unpin, the session shown in the orchestrator
// column, persisting the choice before the running collector reports it.
//
// A configured board may have no orchestrator section until the first
// appointment. Check the current pin while inserting it. Without a board
// only an existing field can be edited. Save is for a missing file only.
func setOrchestratorSession(configPath string, collector *Collector, id string) error {
	next := collector.Config()
	var err error
	if next.BoardPath != "" {
		err = config.ReplaceLead(configPath, next.FleetList()[0].Name, next.OrchestratorSession, id)
	} else {
		err = config.SetField(configPath, "orchestrator.session", id)
	}
	if errors.Is(err, fs.ErrNotExist) {
		next.OrchestratorSession = id
		err = config.Save(configPath, next)
	}
	if err != nil {
		return err
	}
	collector.SetOrchestratorSession(id)
	return nil
}

// setSessionLabel is server.Deps.SetSessionLabel: write, or given an empty
// label remove, the operator's own name for one session, persisting the
// choice before the running collector reports it next.
//
// The write goes through config.SetSessionLabel first — the surgical,
// comment-preserving path setOrchestratorSession uses for its own key,
// extended to a dynamically-keyed map — falling back to a full config.Save
// only when the file does not exist at all, for the same reason
// setOrchestratorSession does: nothing hand-written to lose on a config
// nobody has created yet. Any other failure (a malformed sessionID, a
// newline in the label, a config missing the session_labels section
// entirely) is returned as it is, never silently upgraded to a full rewrite
// that would destroy exactly the comments SetSessionLabel exists to
// protect.
func setSessionLabel(configPath string, collector *Collector, sessionID, label string) error {
	err := config.SetSessionLabel(configPath, sessionID, label)
	if errors.Is(err, fs.ErrNotExist) {
		// next.SessionLabels is collector.Config()'s own clone, not the
		// live map c.cfg.SessionLabels — mutating it here is safe and
		// touches nothing another goroutine can also be touching.
		next := collector.Config()
		if label == "" {
			delete(next.SessionLabels, sessionID)
		} else {
			if next.SessionLabels == nil {
				next.SessionLabels = map[string]string{}
			}
			next.SessionLabels[sessionID] = label
		}
		err = config.Save(configPath, next)
	}
	if err != nil {
		return err
	}
	collector.SetSessionLabel(sessionID, label)
	return nil
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		if err := mcpCommand(os.Args[2:]); err != nil {
			log.Fatalf("fleetdeck mcp: %v", err)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "team" {
		if err := teamCommand(os.Args[2:]); err != nil {
			log.Fatalf("fleetdeck team: %v", err)
		}
		return
	}
	// The subcommand is read before any flag is defined or parsed: `fleetdeck init`
	// has flags of its own (--board, --force) and none of the panel's, and
	// flag.Parse would reject them as unknown before init ever ran. Without a
	// subcommand the panel starts exactly as it always has.
	if len(os.Args) > 1 && os.Args[1] == "init" {
		if err := initCommand(os.Args[2:]); err != nil {
			log.Fatalf("fleetdeck init: %v", err)
		}
		return
	}

	// `fleetdeck runtime` owns one Codex session; it must never reach the
	// panel's flags, configuration checks or HTTP port.
	if len(os.Args) > 1 && os.Args[1] == "runtime" {
		if err := runtimeCommand(os.Args[2:]); err != nil {
			log.Fatalf("fleetdeck runtime: %v", err)
		}
		return
	}

	// `fleetdeck version` is read here for the same reason, and answered by the same
	// function as the --version flag below.
	if len(os.Args) > 1 && os.Args[1] == "version" {
		runVersion(os.Stdout)
		return
	}

	configPath := flag.String("config", config.DefaultPath(), "path to the configuration file")
	shareSessions := flag.Bool("dev-share-sessions", false, "use the operator's Codex sessions from a dev panel")
	showVersion := flag.Bool("version", false, "print the version and exit")
	standSocket := flag.String("stand-socket", "", "fixed daemon control-socket path for an isolated test stand: given, this panel connects ONLY to this socket and never discovers the real fleet daemon (see internal/daemon.New); required for a panel run anywhere a live fleet daemon might otherwise be found")
	ownerPID := flag.Int("owner-pid", 0, "the fleetdeck window that started this panel, as its parent: the panel stops when that process is gone")
	port := flag.Int("port", 0, "port to listen on instead of server.port; for a test stand, which must not take the operator's port even before it has a configuration")
	standClaude := flag.String("stand-claude", "", "the claude an isolated test stand starts sessions with; only with -stand-socket, and without it a stand starts no sessions at all, because a real claude reaches the real fleet daemon whatever socket the panel reads")
	flag.Parse()

	// -stand-socket is the one flag whose mere presence changes what this
	// panel is allowed to touch, so an accidentally empty value (a script
	// templating an unset variable into `-stand-socket=`) must not be read
	// as "flag not given" and fall through to discovering the real daemon —
	// see checkStandSocket and daemonClient's own docs for why that
	// fallback does not otherwise exist as code to reach.
	standSocketGiven, standClaudeGiven := false, false
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "stand-socket":
			standSocketGiven = true
		case "stand-claude":
			standClaudeGiven = true
		}
	})
	if err := checkStandSocket(standSocketGiven, *standSocket); err != nil {
		log.Fatalf("fleetdeck: %v", err)
	}
	if err := checkStandClaude(standSocketGiven, standClaudeGiven, *standClaude); err != nil {
		log.Fatalf("fleetdeck: %v", err)
	}

	if *showVersion {
		runVersion(os.Stdout)
		return
	}

	// Opened from the Dock or relaunched by an update, the panel has launchd's
	// PATH; the git, gpg and claude it runs are found on the operator's own.
	userenv.Start()

	if err := runWith(runOpts{configPath: *configPath, standSocket: *standSocket, standClaude: *standClaude, shareSessions: *shareSessions, owner: *ownerPID, port: *port}); err != nil {
		log.Fatalf("fleetdeck: %v", err)
	}
}

// projectsDir is where the installation rooted at claudeDir keeps session
// transcripts.
func projectsDir(claudeDir string) string {
	if claudeDir == "" {
		return ""
	}
	return filepath.Join(claudeDir, "projects")
}

// claudeDirOf is the installation this configuration drives: the one it names, or the
// default one when it names none. Every path the panel reads out of Claude Code — the
// control key, the daemon's socket, the job store, the transcripts — hangs off this
// one directory, so they can never end up describing two different installations.
func claudeDirOf(cfg config.Config) string {
	return claudeDirUnder(cfg, "")
}

// claudeDirUnder is claudeDirOf against a named home rather than this process's own,
// for init: its steps run against a temporary home in the tests, and a default read
// from the real one would write this machine's own settings from a test.
func claudeDirUnder(cfg config.Config, home string) string {
	if cfg.Agent.ConfigDir != "" {
		return cfg.Agent.ConfigDir
	}
	if home == "" {
		return daemon.DefaultConfigDir()
	}
	return filepath.Join(home, ".claude")
}

// run assembles the panel and serves it until a signal arrives.
//
// Only two things can stop it from starting: a configuration file that exists and
// does not parse, and a port it cannot listen on. Everything else degrades — a daemon
// that is not running, a board that is not there, a usage endpoint that has changed
// shape — because a panel that refuses to start when one source is down is a panel
// that cannot be used to find out which source is down. (main's own flag parsing
// adds a third, earlier one — an empty -stand-socket — before configPath even
// reaches here.)
//
// owner is the PID of the window that started the panel, or 0. With an owner,
// the panel shuts down the same way it does on SIGTERM once that process is
// gone (see owner.go).
func run(configPath, standSocket string, owner int) error {
	return runWith(runOpts{configPath: configPath, standSocket: standSocket, owner: owner})
}

// runOpts is what the command line hands the panel.
type runOpts struct {
	views                   *sessionViews
	bridge                  *chatBridge
	teamConnect             func(context.Context, string, executor.Key) (codexruntime.Record, teamRPC, error)
	teams                   *team.Manager
	teamPort                int
	teamExe                 string
	antigravity             *antigravity.Manager
	junie                   *junie.Manager
	configPath, standSocket string
	shareSessions           bool
	primary                 *sharedPanel
	// standClaude is the claude a stand starts sessions with; see
	// sessionStarter.
	standClaude string
	// owner is the window that started the panel, or 0.
	owner int
	// port, when not 0, is listened on instead of server.port. A panel with no
	// configuration file has no server.port of its own but the default, and a
	// test stand must not take the default: it belongs to the operator's panel.
	port int
	// watchStarted lets the stand count watches without replacing the collector's watcher.
	watchStarted func(boardDir string)
	// live is the configuration as the settings page last left it; nil is
	// the one the panel started with, which is all a test or a subcommand has.
	live      func() config.Config
	transfers *orchestrator.Transfers
}

// runWith is run with every option, serving until a signal arrives.
func runWith(o runOpts) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return serve(ctx, o)
}

// serve is the panel: it assembles everything and serves until ctx is done.
//
// A panel with no configuration file starts in setup: it listens, serves the
// setup page, and once a workspace and a configuration naming it have been made
// (setupWorkspace), it loads that configuration and becomes the panel on the
// same listener, without a restart — the window watching it sees no gap. A
// panel that has a configuration never offers setup.
func serve(parent context.Context, o runOpts) error {
	if o.shareSessions {
		devPath := filepath.Join(filepath.Dir(config.DefaultPath()), "dev", fmt.Sprint(o.port), "config.yaml")
		if o.standSocket != "" || o.port <= 0 || o.configPath != devPath {
			return errors.New("shared sessions require a separate dev configuration and no stand socket")
		}
		o.primary = installedPanel()
	}
	if o.owner != 0 {
		if err := checkOwner(o.owner); err != nil {
			return err
		}
	}
	firstRun, cfg, err := loadConfig(o.configPath)
	if err != nil {
		return err
	}

	ctx, stop := context.WithCancel(parent)
	defer stop()
	if o.owner != 0 {
		gone := ownerGone(o.owner)
		go func() {
			select {
			case <-gone:
				log.Printf("fleetdeck: the window that started this panel (pid %d) is gone; shutting down with it", o.owner)
				stop()
			case <-ctx.Done():
			}
		}()
	}

	port := cfg.ServerPort
	if o.port != 0 {
		port = o.port
	}
	// Bind before announcing anything: a bare fmt.Sprintf("127.0.0.1:%d", ...)
	// printed ahead of ListenAndServe made a failed start look like a running
	// panel — the log carried the success line and then an unrelated-looking
	// bind error, right next to whichever process actually holds the port
	// (most often another panel: the one the fleetdeck window started from
	// inside its app bundle, or one started from a terminal). ln.Addr() is
	// used for the log line rather than the address that was asked for so
	// that server.port: 0 — "let the OS choose" — reports the port it
	// actually got, not literally "0".
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return bindError(addr, err, portHolder(context.Background(), addr), readBuild())
		}
		return fmt.Errorf("bind %s: %w", addr, err)
	}

	var handler switchHandler
	quiet := &quietConns{}
	srv := &http.Server{
		Handler:           &handler,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		ConnState:         quiet.track,
	}
	serveErr := make(chan error, 1)
	startServing := func(what string) {
		go func() {
			log.Print(servingLine(version.String(), what, ln.Addr().String(), buildinfo.Executable()))
			serveErr <- srv.Serve(ln)
		}()
	}

	if firstRun {
		ready := make(chan struct{})
		handler.set(server.NewSetup(setupDeps(o.configPath, ready)))
		startServing("waiting to be set up")
		select {
		case <-ready:
		case err := <-serveErr:
			return err
		case <-ctx.Done():
			return shutdown(srv, quiet)
		}
		if cfg, err = config.Load(o.configPath); err != nil {
			_ = shutdown(srv, quiet)
			return err
		}
		log.Printf("fleetdeck: set up with the board at %s", cfg.BoardPath)
	}

	claudeDir := claudeDirOf(cfg)
	// The job store is a package-level variable so a test can point it at a store it
	// built; here is where the configured installation's own store replaces the
	// default one, before anything reads it.
	jobStoreDir = jobs.DirIn(claudeDir)

	dc := daemonClient(o.standSocket, claudeDir)
	// Without a running daemon the panel starts one, and owns it: closing the
	// panel puts it out. One found running is left alone.
	// In the background: the window waits seconds for the panel to answer,
	// and a daemon may take longer to come up.
	ownedc := make(chan *ownedDaemon, 1)
	// o by value: o.live is set below, while this runs.
	go func(o runOpts) {
		owned, err := ensureDaemon(ctx, o, cfg.Agent, dc.ListSessions)
		if err != nil {
			log.Printf("fleetdeck: no Claude Code daemon: %v", err)
		} else if owned != nil && owned.exited == nil {
			log.Print("fleetdeck: took over the Claude Code daemon the panel before this one started")
		} else if owned != nil {
			log.Print("fleetdeck: started the Claude Code daemon; it stops when this panel does")
		}
		ownedc <- owned
	}(o)
	// A panel being replaced by an update leaves its daemon, and the record
	// of it, to the panel after it; only a close puts the daemon out.
	var handedOver atomic.Bool
	defer func() {
		owned := <-ownedc
		if handedOver.Load() && owned != nil {
			log.Print("fleetdeck: left the Claude Code daemon to the panel replacing this one")
			return
		}
		owned.Stop()
	}()
	uf := usage.NewFetcher(usage.KeychainToken, usage.Endpoint, usageTTL)
	collector := NewCollector(cfg, dc, uf, projectsDir(claudeDir))
	collector.codexState = o.runtimeDir()
	binary, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate panel for orchestrator brief: %w", err)
	}
	collector.devBriefDir = o.devBriefDir(binary)
	o.views = loadSessionViews(filepath.Dir(codexStateDir(o.configPath)))
	collector.views = o.views
	o.bridge = newChatBridge(ctx, o, collector.Config)
	if o.bridge.clauderaw != nil {
		o.bridge.clauderaw.OnChange = o.bridge.notifySessionChanged
		collector.clauderaw = o.bridge.clauderaw
	}
	if o.standSocket == "" && !o.shareSessions {
		o.junie = junie.New(ctx, filepath.Join(filepath.Dir(codexStateDir(o.configPath)), "junie"), junie.Executable())
		o.junie.Options = func(role executor.Role) junie.Options {
			current := collector.Config()
			choice := junie.Options{Disabled: !current.Junie.Active(), Model: current.Junie.Model, Effort: current.Junie.Effort}
			if role == executor.Helper {
				choice.Model, choice.Effort = current.Helpers.Junie.Model, current.Helpers.Junie.Effort
				choice.Trust = current.JunieHelperTrust()
			}
			return choice
		}
		o.junie.ChatMode = func() bool { return collector.Config().UI.SessionView() == "chat" }
		o.junie.OnChange = o.bridge.notifySessionChanged
		o.junie.ReadOnly = func(k executor.Key) bool { return o.teams != nil && o.teams.IsReadOnlySession(string(k)) }
		o.junie.MCPServers = func(k executor.Key, r executor.Role) []acp.MCPServer {
			return o.bridge.mcpServersFor(collector, o.teams, k, r)
		}
		collector.junie = o.junie
		o.antigravity = antigravity.New(ctx, filepath.Join(filepath.Dir(codexStateDir(o.configPath)), "antigravity"), antigravity.Executable, func(role executor.Role) (bool, string) {
			current := collector.Config()
			model := current.Antigravity.Model
			if role == executor.Helper && current.Helpers.Antigravity.Model != "" {
				model = current.Helpers.Antigravity.Model
			}
			return current.Antigravity.Enabled, model
		})
		o.antigravity.TerminalMode = func() bool { return collector.Config().UI.ExecutorView == "terminal" }
		o.antigravity.OnChange = o.bridge.notifySessionChanged
		o.antigravity.ReadOnly = func(k executor.Key) bool { return o.teams != nil && o.teams.IsReadOnlySession(string(k)) }
		o.antigravity.MCPServers = func(k executor.Key, r executor.Role) []acp.MCPServer {
			return o.bridge.mcpServersFor(collector, o.teams, k, r)
		}
		collector.antigravity = o.antigravity
		o.teamPort = ln.Addr().(*net.TCPAddr).Port
		o.teamExe = binary
		o.teams, err = team.Open(filepath.Join(filepath.Dir(codexStateDir(o.configPath)), "participants"))
		if err != nil {
			return err
		}
	}
	// Domains live beside the configuration file, in a file the panel owns.
	if collector.domains, err = domains.Open(domainsPath(o.configPath), homeDir); err != nil {
		return err
	}
	o.live = collector.Config

	p := newPanel(
		collector.Collect,
		notify.New(notify.OSAScriptSend),
		cfg.Notify,
		func(err error) { log.Printf("notify: %v", err) },
	)
	p.liveNotify = func() config.NotifyConfig { return collector.Config().Notify }

	watch := func(ctx context.Context, root string, refresh func()) {
		if o.watchStarted != nil {
			o.watchStarted(root)
		}
		collector.watchBoard(ctx, root, refresh)
	}
	changes := make(refreshSignal, 1)
	live := &liveFleets{ctx: ctx, collector: collector, watch: watch, refresh: p.refresh, changes: changes}
	o.transfers = orchestrator.NewTransfers(filepath.Join(filepath.Dir(o.configPath), "transfers"))
	d := deps(p, dc, collector, cfg, o)
	if o.teams != nil {
		d.TeamView = o.teams.View
		d.HelperAssignment = o.teams.Assignment
	}
	// Shared dev windows have an owner even with team automation disabled.
	d.TeamPID, d.OperatorPID = teamClientPID, o.owner
	d.External = externalCodex(o, collector, false)
	d.CodexLibrary = externalCodex(o, collector, true)
	d.BeginEdit = beginCardEdit(o)

	// A write answers once its file is written, its commit queued (T-161), and
	// every socket hears of it at once rather than at its next tick. The queues
	// outlive ctx by the few seconds shutdown gives them to finish.
	updates := server.NewNotifier()
	p.published = func() {
		updates.Notify()
		if o.bridge != nil {
			o.bridge.observeSnapshot(ctx, p.snapshot(), d)
		}
	}
	queuesCtx, stopQueues := context.WithCancel(context.WithoutCancel(ctx))
	boardQueues = newCommitQueues(queuesCtx, updates.Notify)
	// However serve ends — a shutdown or a server that failed — what is queued
	// gets queueDrain to be committed first.
	//
	// shortcut: a handler still running after a shutdown that timed out can
	// queue a commit after the drain, which is then never made (the file stays
	// written); the process exits right after, so it is left at that.
	defer func() {
		drainQueues()
		stopQueues()
		boardQueues = nil
	}()
	d.QueuedCommits, d.CommitState, d.RetryCommits = true, boardQueues.state, boardQueues.retry
	d.Updates, d.Changed = updates, changes.request
	d.CreateFleet = fleetMaker(o.configPath, live.add)
	d.Domains = collector.domains
	// Stopped with the claude sessions are started with; nil on a stand given
	// none, and then a fleet with running sessions is not deleted.
	home, _ := os.UserHomeDir()
	d.DeleteFleet = fleetDeleter(o.configPath, live, p.snapshot, p.refresh, sessionStopper(o, cfg), home)
	// Every fleet's board, docs, pin and wizard, the first fleet's also in
	// d's own fields, so a request naming no fleet is served as before. Made
	// before anything below is started, so there is nothing to stop if it fails.
	d.Fleet = newFleets(o, dc, collector)
	first, err := d.Fleet("")
	if err != nil {
		return err
	}
	d.OrchestratorPreview, d.Appoint, d.SetOrchestratorSession, d.StartWork = first.OrchestratorPreview, first.Appoint, first.SetOrchestratorSession, first.StartWork
	d.SendToSession, d.CleanupSession = first.SendToSession, first.CleanupSession
	d.ReviewWorkdir = first.ReviewWorkdir
	if o.bridge != nil {
		regForChat := executors(o, cfg, orchestrator.Claude{
			List:    dc.ListSessions,
			History: claudeHistory(projectsDir(claudeDirOf(cfg)), dc.ListSessions),
			Resume:  d.ResumeSession,
		})
		wireChatDeps(ctx, o, dc, collector, regForChat, &d)
	}
	var wg sync.WaitGroup
	if o.canUpgradeCodex(cfg) {
		wg.Go(func() { o.upgradeCodex(ctx, collector.Config) })
	}
	d.HandOver = func() { handedOver.Store(true) }
	if pollTools := wireFleetAutomation(ctx, o, collector, &d); pollTools != nil {
		wg.Go(pollTools)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		poll(ctx, cfg.DaemonPollInterval, changes, p.refresh)
	}()
	// Every fleet's board is watched, not only the first: a card moved on any
	// of them raises its banner at once rather than at the next poll.
	for _, f := range cfg.FleetList() {
		live.watchBoard(f)
	}
	if d.Build != nil {
		// Which window this panel belongs to, for a window that finds it answering.
		d.Build.Owner = o.owner
	}
	handler.set(server.New(d))
	if !firstRun {
		startServing("listening")
	}

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			stop()
			wg.Wait()
			live.wait()
			return err
		}
	case <-ctx.Done():
		log.Print("fleetdeck: shutting down")
	}

	// Stop the ticker and the watcher first, so nothing starts a fresh cycle while
	// the server is draining.
	stop()
	wg.Wait()
	live.wait()
	return shutdown(srv, quiet)
}

// A shared dev panel has a separate pin and transfer journal. Only the main
// panel should wake the lead or claim a background command.
func wireFleetAutomation(ctx context.Context, o runOpts, collector *Collector, d *server.Deps) func() {
	if o.shareSessions {
		return nil
	}
	waker := &orchestratorWaker{
		fleets: func() []fleet.Fleet { return collector.Config().FleetList() },
		listed: d.SessionListed,
		resume: d.ResumeSession,
		every:  2 * time.Minute,
	}
	d.FleetOpened = func(name string) {
		if err := waker.wake(context.WithoutCancel(ctx), name); err != nil {
			log.Printf("fleetdeck: %v", err)
		}
	}

	return func() { serveFleetTools(ctx, o, collector, *d) }
}

// queueDrain is how long a panel shutting down waits for its board commits.
const queueDrain = 5 * time.Second

// drainQueues gives the board's queued commits queueDrain to be made.
func drainQueues() {
	if boardQueues == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), queueDrain)
	defer cancel()
	boardQueues.wait(ctx)
}

// servingLine is the log line a panel starts serving with. It names the binary
// serving, not only the version and the address: one update starts two panels
// of the same version on the same address, first from the staged bundle and
// then from the canonical one, and without the path the two starts read as
// two crashes (docs/engineering/window-and-panel.md).
func servingLine(ver, what, addr, exe string) string {
	line := fmt.Sprintf("fleetdeck %s %s on http://%s", ver, what, addr)
	if exe != "" {
		line += " from " + exe
	}
	return line
}

func shutdown(srv *http.Server, quiet *quietConns) error {
	// A connection that has asked for nothing is not work to wait for (conns.go).
	quiet.closeAll()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}

// loadConfig reads the configuration file. firstRun is true when there is no
// file at all: that, and only that, is a panel that has never been set up. A
// file that exists and does not parse is an error, as it always was — never a
// reason to offer setup over somebody's configuration.
func loadConfig(path string) (firstRun bool, cfg config.Config, err error) {
	switch _, statErr := os.Stat(path); {
	case errors.Is(statErr, fs.ErrNotExist):
		return true, config.Default(), nil
	case statErr != nil:
		return false, config.Config{}, fmt.Errorf("read config %s: %w", path, statErr)
	}
	cfg, err = config.Load(path)
	return false, cfg, err
}

// switchHandler is the listener's one handler, replaced once: the setup surface
// first, the panel after it.
type switchHandler struct {
	h atomic.Pointer[http.Handler]
}

func (s *switchHandler) set(h http.Handler) { s.h.Store(&h) }

func (s *switchHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := s.h.Load()
	if h == nil {
		http.Error(w, "fleetdeck is starting", http.StatusServiceUnavailable)
		return
	}
	(*h).ServeHTTP(w, r)
}

// setupDeps is the setup surface's one write: `fleetdeck init --workspace`,
// the same steps and the same report, against the configuration file this
// panel was told to read. ready is closed once a configuration and a board
// exist, and a second setup is refused from then on.
func setupDeps(configPath string, ready chan struct{}) server.SetupDeps {
	home, _ := os.UserHomeDir()
	binary, _ := os.Executable()
	var mu sync.Mutex
	done := false
	return server.SetupDeps{
		DefaultWorkspace: filepath.Join(home, defaultWorkspaceName),
		Setup: func(path string) ([]server.SetupStep, bool, error) {
			mu.Lock()
			defer mu.Unlock()
			if done {
				return nil, false, errors.New("this panel is already set up")
			}
			root, err := workspacePath(path, home)
			if err != nil {
				return nil, false, err
			}
			steps := initSteps(initEnv{home: home, binary: binary, workspace: root, config: configPath})
			out := reportedSteps(steps)
			// The configuration is what the panel runs on, and it is written only
			// over a board that exists (saveNewConfig), so its step alone says
			// whether the panel can run. The statusline and the permissions are
			// reported, and a refusal there does not keep the panel from running.
			ok := steps[0].err == nil
			if ok {
				done = true
				close(ready)
			}
			return out, ok, nil
		},
	}
}

// reportedSteps is how a sequence of writes reaches a page: the steps
// `fleetdeck init` prints, each with what it did or why it was refused. The
// setup surface and the start page report the same way because they perform
// the same writes.
func reportedSteps(steps []initStep) []server.SetupStep {
	out := make([]server.SetupStep, 0, len(steps))
	for _, s := range steps {
		step := server.SetupStep{Name: s.name, Note: s.note, Detail: s.detail}
		if s.err != nil {
			step.Error = s.err.Error()
		}
		out = append(out, step)
	}
	return out
}

// Steps whose refusal does not keep a fleet from existing: the statusline is
// Claude Code's, and the permission is what lets sessions write in the new
// folder. Both are reported; neither decides.
var fleetStepsThatDoNotDecide = map[string]bool{"statusline": true, "permissions": true}

// fleetMade reports whether the fleet is there, from the steps that made it.
//
// Every deciding step has to have succeeded, not only the one named "config".
// fleetSteps reports the configuration as kept — no error — when the fleet was
// already listed, and it decides that before it looks at whether the board step
// failed. So a fleet already in the configuration whose folder cannot be read
// leaves a config step with no error beside a board step with one, and reading
// only the config step would tell the operator "the fleet is made" directly
// above a line saying its workspace could not be.
func fleetMade(steps []initStep) bool {
	decided := false
	for _, s := range steps {
		if fleetStepsThatDoNotDecide[s.name] {
			continue
		}
		if s.err != nil {
			return false
		}
		decided = true
	}
	return decided
}

// fleetMaker is the start page's one write: `fleetdeck init --fleet`, the same
// steps and the same report, against the configuration file this panel reads
// — and then one step init does not have: serve, which puts the fleet into
// this running panel, so it is worked in at once.
//
// Serialised, because two of these at once would each read the configuration,
// each append a fleet to what they read, and the second would write over the
// first. The wizard's own write is on the setup surface, which no longer
// exists by the time this one can be reached.
func fleetMaker(configPath string, serve func(fleet.Fleet) error) func(name, path string) ([]server.SetupStep, bool, error) {
	home, _ := os.UserHomeDir()
	binary, _ := os.Executable()
	var mu sync.Mutex
	return func(name, path string) ([]server.SetupStep, bool, error) {
		mu.Lock()
		defer mu.Unlock()
		named := strings.TrimSpace(name)
		if named == "" {
			return nil, false, errors.New("name the fleet")
		}
		root, err := workspacePath(path, home)
		if err != nil {
			return nil, false, err
		}
		steps := fleetSteps(configPath, initEnv{home: home, binary: binary, workspace: root, config: configPath, fleet: named})
		if fleetMade(steps) {
			steps = servedSteps(steps, panelStep(configPath, named, serve))
		}
		return reportedSteps(steps), fleetMade(steps), nil
	}
}

// panelStep puts the fleet named name, as the configuration file now has it,
// into the running panel. Read back from the file rather than taken from what
// init planned, so what is served is what the next start would serve too.
//
// A fleet the running panel cannot take is said as a failed step, with the one
// thing that brings it in: the configuration is read whole at the next start.
// The fleet is in the file by then, so "made" would be half true, and the page
// would show a fleet that answers 404.
func panelStep(configPath, name string, serve func(fleet.Fleet) error) initStep {
	s := initStep{name: "panel"}
	cfg, err := config.Load(configPath)
	if err != nil {
		s.err = fmt.Errorf("fleet %s is in %s, but the file does not load now, so this panel does not serve it: %w; restart the panel once it loads", name, configPath, err)
		return s
	}
	f, err := fleet.Select(cfg.FleetList(), name)
	if err != nil {
		s.err = fmt.Errorf("fleet %s is not in %s after it was added: %w; restart the panel to read the file again", name, configPath, err)
		return s
	}
	if err := serve(f); err != nil {
		s.err = fmt.Errorf("fleet %s is in %s, but this panel cannot serve it: %w; restart the panel to read the file again", name, configPath, err)
		return s
	}
	s.note = fmt.Sprintf("fleet %s is served now", name)
	return s
}

// servedSteps is steps with the panel step last. Last, because it is taken
// last: init's statusline and permission are written before the panel takes
// the fleet, and the page reads a refused step as the end of what was done.
// The configuration step's detail is for a terminal — a running panel shows a
// fleet init added after a restart — and the panel step answers that here.
func servedSteps(steps []initStep, panel initStep) []initStep {
	out := make([]initStep, 0, len(steps)+1)
	for _, s := range steps {
		if s.name == "config" {
			s.detail = ""
		}
		out = append(out, s)
	}
	return append(out, panel)
}

// liveFleets starts what the panel runs for each fleet — a watch of its board
// — for the fleets it starts with and for every fleet made while it runs.
//
// A fleet is added to the collector first, and it alone decides whether the
// fleet is new, so a fleet made twice is watched once. The panel refreshes
// before add returns: the page that made the fleet may open it straight away,
// and a snapshot a poll behind would not know it.
//
// No watch is started once ctx is done. mu is what makes that hold against
// wait, which holds it while it waits: a watch started before wait takes mu is
// one wg.Wait waits for, and one after sees ctx done. A watch never takes mu,
// so nothing it waits for is waiting on it.
type liveFleets struct {
	ctx       context.Context
	collector *Collector
	watch     func(ctx context.Context, boardDir string, onChange func())
	refresh   func(context.Context)
	changes   refreshSignal

	mu sync.Mutex
	wg sync.WaitGroup
	// cancels ends one fleet's watch, by name, when the fleet is deleted.
	cancels map[string]context.CancelFunc
}

// watchBoard starts the watch of f's board.
func (l *liveFleets) watchBoard(f fleet.Fleet) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.start(f)
}

// start is watchBoard with mu held. Whether the panel is stopping is add's to
// check, under the same lock.
func (l *liveFleets) start(f fleet.Fleet) {
	ctx, cancel := context.WithCancel(l.ctx)
	if l.cancels == nil {
		l.cancels = map[string]context.CancelFunc{}
	}
	l.cancels[f.Name] = cancel
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		l.watch(ctx, f.BoardPath, func() {
			if ctx.Err() == nil {
				l.changes.request()
			}
		})
	}()
}

// remove stops serving the fleet named name: its board watch ends and the
// collector drops it from every snapshot. False when no such fleet was served.
func (l *liveFleets) remove(name string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if cancel := l.cancels[name]; cancel != nil {
		cancel()
		delete(l.cancels, name)
	}
	return l.collector.RemoveFleet(name)
}

// add serves f from now on: in the collector, the fleets a request can name
// and every snapshot, with its board watched. A fleet already served on the
// same board is kept as it is.
func (l *liveFleets) add(f fleet.Fleet) error {
	l.mu.Lock()
	if l.ctx.Err() != nil {
		l.mu.Unlock()
		return errors.New("the panel is shutting down")
	}
	added, err := l.collector.AddFleet(f)
	if err != nil {
		l.mu.Unlock()
		return err
	}
	if added {
		l.start(f)
	}
	l.mu.Unlock()
	if added {
		l.refresh(l.ctx)
	}
	return nil
}

// wait waits for every watch, once ctx is done.
func (l *liveFleets) wait() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.wg.Wait()
}

// workspacePath is the path the setup page sent, made absolute: "~" and "~/..."
// against home. Anything else relative is refused — it would be relative to
// wherever the panel was started, which the person choosing cannot see.
func workspacePath(path, home string) (string, error) {
	path = strings.TrimSpace(path)
	switch {
	case path == "":
		return "", errors.New("name a folder for the workspace")
	case path == "~":
		return home, nil
	case strings.HasPrefix(path, "~/"):
		return filepath.Join(home, path[2:]), nil
	case !filepath.IsAbs(path):
		return "", fmt.Errorf("%q is not a full path: give one starting with / or ~/", path)
	}
	return filepath.Clean(path), nil
}

// checkStandSocket refuses an explicitly empty -stand-socket, which a script
// templating an unset variable into `-stand-socket=` would otherwise produce
// silently. given comes from flag.Visit, not from value == "", because the
// bug this guards against is specifically "the flag was passed, but with
// nothing in it" — "not passed at all" is the ordinary, unconfigured case
// every real panel runs as, and must stay silent.
func checkStandSocket(given bool, value string) error {
	if given && value == "" {
		return errors.New("-stand-socket was given empty; refusing to start rather than silently discover the real fleet daemon instead")
	}
	return nil
}

// daemonClient returns the client this panel talks to the daemon through.
//
// standSocket == "" (every real operator's panel, unconditionally) is
// daemon.Discover: it resolves the real, uid-scoped daemon socket and
// re-resolves it across restarts (spec section 7), because the daemon's
// socket directory name is not stable across them and a client bound to
// today's path would keep failing once the daemon comes back under a new
// one.
//
// standSocket != "" is a test stand run somewhere a live fleet daemon might
// otherwise be found (see docs/en/configuration.md's "Running an isolated
// stand" section for the one command that sets this up correctly). It never
// calls Discover or daemon.SocketPath at all: daemon.New binds to exactly
// this path for the client's whole lifetime and never re-resolves, so there
// is no code shared between the two branches below for a "not found at this
// path, try the default instead" fallback to live in. THAT absence is the
// actual guarantee against a stand ending up on the real fleet daemon — not
// a runtime check that could itself have a bug, but a code path that does
// not exist to be reached.
//
// Cost, stated here rather than only in a PR description because it is the
// kind of thing someone finds by hitting it, not by reading about it first:
// a client from daemon.New does not notice the daemon behind standSocket
// restarting under a new socket, unlike Discover. A one-shot acceptance
// stand never runs long enough to care; a long-lived test fleet built on
// this flag would need restarting alongside its daemon.
func daemonClient(standSocket, claudeDir string) *daemon.Client {
	key := func() (string, error) { return daemon.ControlKeyIn(claudeDir) }
	if standSocket == "" {
		return daemon.DiscoverIn(claudeDir, key)
	}
	log.Printf("fleetdeck: daemon discovery disabled — bound to %s (-stand-socket), the real fleet daemon is not reachable from this panel", standSocket)
	return daemon.New(standSocket, key)
}

// listedAlive reports whether short is in the daemon's list and not dying. A dying
// session is being stopped: the daemon marks it so about a second before its
// terminal stream ends, which is exactly when the bridge asks.
func listedAlive(sessions []daemon.Session, short string) bool {
	for _, s := range sessions {
		if s.Short == short {
			return !s.Dying
		}
	}
	return false
}

// deps is the whole contract between this program and the HTTP surface. Every entry
// is a function internal/server calls and none of them reaches back here.
func deps(p *panel, dc *daemon.Client, collector *Collector, cfg config.Config, o runOpts) server.Deps {
	configPath := o.configPath
	settingsOf := &settingsStore{o: o, collector: collector}
	// Left nil without a board: the route then answers that this panel has no
	// board, instead of creating cards relative to wherever the panel started.
	var create func(board.NewCard) (string, error)
	if cfg.BoardPath != "" {
		create = func(card board.NewCard) (string, error) {
			// default_executor applies to new cards only; one chosen in the form wins.
			if card.Executor == "" {
				card.Executor = string(collector.Config().DefaultExecutor)
			}
			return createCard(cfg.BoardPath, card, time.Now())
		}
	}
	home, _ := os.UserHomeDir()
	claudeResume := resumeSession(resumeDeps{
		jobStore: jobStoreDir,
		projects: projectsDir(claudeDirOf(cfg)),
		listed:   func(lctx context.Context) ([]daemon.Session, error) { return dc.ListSessions(lctx) },
		resume:   func(rctx context.Context, spec daemon.ResumeSpec) error { return dc.Resume(rctx, spec) },
	})
	// Every session operation below goes through the session's executor.
	reg := executors(o, cfg, orchestrator.Claude{
		List:    dc.ListSessions,
		History: claudeHistory(projectsDir(claudeDirOf(cfg)), dc.ListSessions),
		Resume:  claudeResume,
		// Returned through a local: a nil *daemon.Attachment put straight
		// into the interface would be a non-nil Terminal holding nothing.
		Attach: func(actx context.Context, session string, cols, rows int) (executor.Terminal, error) {
			a, err := dc.Attach(actx, session, cols, rows)
			if err != nil {
				return nil, err
			}
			return a, nil
		},
	})
	return server.Deps{
		Snapshot: p.snapshot,
		// Resuming reads the job store and the transcripts on every press
		// rather than off the snapshot: the button in front of the operator
		// was drawn from a reading that may be hours old, and a working
		// directory deleted since then is exactly the case this must not
		// dispatch into. See resume.go.
		ResumeSession: func(key string) error {
			if o.transfers != nil {
				if !o.transfers.Gate.TryRLock() {
					return executor.ErrConflict
				}
				defer o.transfers.Gate.RUnlock()
			}
			if o.transferBlocks(key) {
				return executor.ErrConflict
			}
			if o.shareSessions {
				return o.primary.resume(key)
			}
			return resumeVia(reg)(key)
		},
		// Returned through a local, not directly: a nil *daemon.Attachment put straight
		// into the interface would be a non-nil Terminal holding nothing.
		Attach: func(actx context.Context, session string, cols, rows int) (server.Terminal, error) {
			a, key, err := reg.ForKey(session)
			if err != nil {
				return nil, err
			}
			if a.ID == executor.Antigravity {
				if o.transfers != nil {
					if !o.transfers.Gate.TryRLock() {
						return nil, executor.ErrConflict
					}
					defer o.transfers.Gate.RUnlock()
				}
				if o.transferBlocks(string(key)) {
					return nil, executor.ErrConflict
				}
			}
			if a.OpenTerminal == nil {
				return nil, executor.ErrUnsupported
			}
			t, err := a.OpenTerminal(actx, key, cols, rows)
			if err != nil {
				return nil, err
			}
			return t, nil
		},
		AntigravityChat: func(ctx context.Context, key executor.Key, q executor.ChatAction) error {
			if o.antigravity == nil {
				return executor.ErrUnsupported
			}
			if o.transfers != nil {
				if !o.transfers.Gate.TryRLock() {
					return executor.ErrConflict
				}
				defer o.transfers.Gate.RUnlock()
			}
			if o.transferBlocks(string(key)) {
				return executor.ErrConflict
			}
			return o.antigravity.Chat(ctx, key, q)
		},
		Conversation: func(ctx context.Context, session, cursor string) (executor.HistoryPage, error) {
			a, k, err := reg.ForKey(session)
			if err != nil {
				return executor.HistoryPage{}, executor.ErrUnsupported
			}
			return conversationPage(ctx, a, k, cursor)
		},
		InterruptTurn: func(ctx context.Context, session string) error {
			a, k, err := reg.ForKey(session)
			if err != nil || a.Interrupt == nil {
				return executor.ErrUnsupported
			}
			if o.transferBlocks(string(k)) {
				return executor.ErrConflict
			}
			return a.Interrupt(ctx, k)
		},
		SessionRequests: func(rctx context.Context, session string) ([]executor.PendingRequest, error) {
			a, key, err := reg.ForKey(session)
			if err != nil {
				return nil, err
			}
			if a.Requests == nil {
				return nil, executor.ErrUnsupported
			}
			return a.Requests(rctx, key)
		},
		RespondRequest: func(rctx context.Context, session string, answer executor.Answer) error {
			a, key, err := reg.ForKey(session)
			if err != nil {
				return err
			}
			if a.Respond == nil {
				return executor.ErrUnsupported
			}
			return a.Respond(rctx, key, answer)
		},
		// Asked of the daemon itself, never of p.snapshot: the bridge asks the moment
		// a stream ends, and the snapshot can be a whole poll behind that moment.
		SessionListed: func(lctx context.Context, session string) (bool, error) {
			if !isClaude(session) {
				a, _, err := reg.ForKey(session)
				if err != nil {
					return false, err
				}
				return listedAlive(liveRows(lctx, a), session), nil
			}
			sessions, err := dc.ListSessions(lctx)
			if err != nil {
				return false, err
			}
			return listedAlive(sessions, session), nil
		},
		// New with every process and kept nowhere else: the page asks for it each time
		// it opens a terminal, so a restart — which ends every open terminal anyway —
		// is all it takes to replace it. rand.Text carries at least 128 random bits.
		TerminalToken: rand.Text(),

		SetCardField:  setCardField,
		CreateCard:    create,
		PickDirectory: pickDirectory(),
		// Without this the server has nothing to confine a card write to and answers
		// every one of them 503 — deliberately, since the path arrives from the
		// browser and internal/board will rewrite a frontmatter line in any file
		// that has one.
		BoardDir: cfg.BoardPath,
		// Where a card's repo is looked for, as the dispatcher looks for it.
		Home: home,

		// The other end of the docs.paths configuration key: the directories the
		// operator listed are what the documentation section reads, and the only
		// directories a document request may resolve into. Left unwired, the key
		// would be parsed, validated and read by nobody.
		DocsRoots: cfg.DocsPaths,

		// This is the other end of cmd/fleetdeck-status: the reporter posts to
		// /api/status, the server hands it here, and Collect prefers it over the
		// transcript estimate.
		PutStatus: collector.PutStatus,

		SetOrchestratorSession: func(id string) error {
			if o.shareSessions {
				return errSharedLead
			}
			return setOrchestratorSession(configPath, collector, id)
		},
		SetSessionLabel: func(sessionID, label string) error {
			return setSessionLabel(configPath, collector, sessionID, label)
		},
		Settings:      settingsOf.page,
		WriteSettings: settingsOf.write,

		// Which build this is: stamped on every snapshot, so the app can tell
		// which panel answers it and when that panel has been replaced.
		Build: readBuild(),
	}
}

// readBuild fingerprints the running binary.
func readBuild() *buildinfo.Fingerprint {
	f := buildinfo.Read()
	return &f
}
