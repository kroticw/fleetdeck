package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"

	"github.com/kroticw/fleetdeck/internal/antigravity"
	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/clauderaw"
	"github.com/kroticw/fleetdeck/internal/config"
	"github.com/kroticw/fleetdeck/internal/daemon"
	"github.com/kroticw/fleetdeck/internal/domains"
	"github.com/kroticw/fleetdeck/internal/fleet"
	"github.com/kroticw/fleetdeck/internal/jobs"
	"github.com/kroticw/fleetdeck/internal/junie"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
	"github.com/kroticw/fleetdeck/internal/server"
	"github.com/kroticw/fleetdeck/internal/state"
	"github.com/kroticw/fleetdeck/internal/transcript"
	"github.com/kroticw/fleetdeck/internal/usage"
	"github.com/kroticw/fleetdeck/internal/userenv"
)

// reportTTL is how long a statusline report is preferred over the transcript
// estimate before it expires.
//
// The reporter runs whenever Claude Code redraws a session's status line, so a
// working session produces a fresh report continuously. A report that has stopped
// arriving therefore means the reporter has stopped running — uninstalled, crashed,
// or a session that ended — and its last value is frozen while the transcript
// estimate is still moving. Showing that frozen number forever, marked as exact, is
// worse than an honest estimate, so a report older than this is dropped and the
// estimate takes over.
//
// The cost of the expiry is a genuinely idle session whose exact number was still
// correct being downgraded to an estimate. The panel marks it as one, which is true,
// and five minutes is long enough that no working session ever crosses it.
const reportTTL = 5 * time.Minute

// reportedPercentWindow is the denominator a statusline report is recorded against.
//
// The reporter measures an occupancy percentage, not a token count: Claude Code hands
// it context_window.used_percentage and nothing that would let it name the tokens
// behind that number (spec section 3.2). Recording it as a percentage out of 100 says
// exactly that and no more — the ratio the panel draws is exact, and the fields carry
// no invented token count. transcript.Usage.Estimated is what tells the two shapes
// apart: false is a reported percentage out of 100, true is a real token count out of
// the model's real window.
const reportedPercentWindow = 100

// usageTimeout bounds the one source that leaves this machine.
//
// Every other source Collect asks is local and bounded by its own package: the daemon
// client carries its own dials and deadlines, internal/board bounds every git
// invocation. The usage endpoint is an unofficial HTTP handle behind a beta header
// (spec section 3.2) reached with no client timeout of its own, so without a deadline
// here one slow response freezes the whole collect cycle and the panel stops showing
// sessions because a rate-limit gauge is slow. A failure is cached by nothing, so the
// next tick simply tries again.
//
// It bounds the request, not the Keychain lookup that precedes it: reading the token
// shells out to `security` with no context, which this cannot reach into.
//
// A var rather than a const solely so a test can shorten it instead of waiting the
// real deadline out; nothing outside a test may write to it.
var usageTimeout = 10 * time.Second

// localRateLimitsPath is where cmd/fleetdeck-status writes the rate-limit
// windows Claude Code already hands every session's statusline on stdin --
// see internal/usage/localfile.go. Collect reads it first, before ever
// asking the network endpoint usageTimeout bounds: that endpoint costs a
// real request and can be rate-limited itself, while this file costs
// nothing and is usually seconds old, written by whichever session's
// statusline last ran. A var for the same reason as usageTimeout: a test
// points it at its own temp file rather than the real machine's.
var localRateLimitsPath = usage.LocalFilePath()

// jobStoreDir is Claude Code's own job store, which is where a stopped
// session still exists — the daemon's control socket cannot report one at
// all (see internal/jobs' package doc). A var for the same reason
// localRateLimitsPath is one: a test points it at a store it built rather
// than at the machine's real one.
//
// Empty when there is no home directory to find it under, which reads as a
// machine with no stopped sessions rather than as a failure.
var jobStoreDir = func() string {
	dir, err := jobs.Dir()
	if err != nil {
		return ""
	}
	return dir
}()

// cachedUsage remembers the last context estimate together with the file state it was
// computed from, so an idle session costs no reads at all. Transcripts reach tens of
// megabytes and Collect runs every couple of seconds; without this the panel would
// read hundreds of megabytes a minute to learn nothing.
type cachedUsage struct {
	usage transcript.Usage
	voice transcript.Voice
	size  int64
	mtime time.Time
}

// reported is one statusline report, kept with the moment it arrived so a report from
// a reporter that has since stopped running can be told from a current one.
type reported struct {
	model          string
	contextPercent float64
	costUSD        float64
	at             time.Time
}

// Collector asks every source in turn. A source that fails fills its own error field;
// the others are unaffected. This is where spec section 7's degrade-in-parts rule
// becomes code.
type Collector struct {
	devBriefDir string
	views       *sessionViews
	antigravity *antigravity.Manager
	junie       *junie.Manager
	clauderaw   *clauderaw.Manager
	cfg         config.Config
	cfgMu       sync.RWMutex // guards cfg; everything else in Collector has its own mutex already

	daemon      *daemon.Client
	usage       *usage.Fetcher
	projectsDir string

	// cacheMu guards contextCache alone, and reportMu guards reports alone. They are
	// two mutexes rather than one because they are contended by different callers:
	// reports arrive on HTTP handler goroutines while a collect cycle may be part way
	// through reading a transcript from disk, and one lock would make the reporter
	// wait on that read.
	cacheMu      sync.Mutex
	contextCache map[string]cachedUsage

	reportMu sync.Mutex
	reports  map[string]reported

	// now is time.Now everywhere but in tests, which cannot wait out reportTTL.
	now func() time.Time

	// codexState is the Codex runtimes' state directory; empty lists none.
	codexState  string
	cardScan    board.ScanCache
	doneHistory board.DoneHistory

	// stalls judges every collected session's waiting verdict and stall,
	// remembering between cycles how long a bare blocked flag has been seen.
	stalls state.StalledTracker

	// domains is the operator's domains, carried in every snapshot; nil
	// carries none.
	domains *domains.Store

	// repoMu guards repoCache, repoFor's answers keyed by directory.
	repoMu    sync.Mutex
	repoCache map[string]string
}

// NewCollector builds a collector over the sources the panel was wired with. Any of
// dc and uf may be nil: a panel that could not reach a daemon, or was configured
// without the usage endpoint, still collects everything else.
func NewCollector(cfg config.Config, dc *daemon.Client, uf *usage.Fetcher, projectsDir string) *Collector {
	return &Collector{
		cfg:          cfg,
		daemon:       dc,
		usage:        uf,
		projectsDir:  projectsDir,
		contextCache: map[string]cachedUsage{},
		reports:      map[string]reported{},
		now:          time.Now,
	}
}

// Config returns a copy of the collector's current configuration. Safe for
// concurrent use with SetOrchestratorSession and SetSessionLabel.
//
// Every field of config.Config used to be a value type, which made "return
// c.cfg" under RLock a genuinely independent snapshot: copying the struct
// copied all of it. SessionLabels broke that silently — a map is a
// reference type, so copying the struct only copies the map header, and the
// copy still points at the very map SetSessionLabel mutates. Caught by
// go test -race: a goroutine reading cfg.SessionLabels from a Config() the
// poll loop's Collect() had just fetched, racing a goroutine calling
// SetSessionLabel, is a "concurrent map read and map write" fatal error
// outside of -race, not a panic anything can recover from. Cloning the map
// here is what makes the rest of this type's "everything is a value copy"
// contract true again.
func (c *Collector) Config() config.Config {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	cfg := c.cfg
	cfg.SessionLabels = maps.Clone(cfg.SessionLabels)
	cfg.Helpers.Allowed = slices.Clone(cfg.Helpers.Allowed)
	// The same holds for the fleets list, which SetFleetOrchestrator edits
	// in place.
	cfg.Fleets = slices.Clone(cfg.Fleets)
	return cfg
}

// ApplySettings takes f, the file as the settings page left it, as the live
// configuration: everything but what the panel keeps per fleet and per
// session, which has setters of its own and stays as it is here.
func (c *Collector) ApplySettings(f config.Config) {
	c.cfgMu.Lock()
	defer c.cfgMu.Unlock()
	cur := c.cfg
	f.BoardPath, f.DocsPaths, f.OrchestratorSession, f.Name = cur.BoardPath, cur.DocsPaths, cur.OrchestratorSession, cur.Name
	f.SessionLabels, f.Fleets = cur.SessionLabels, cur.Fleets
	c.cfg = f
}

// SetFleetOrchestrator is SetOrchestratorSession for a fleet of the fleets
// list, found by name; the top-level fleet goes through
// SetOrchestratorSession. It reports whether such a fleet is configured. The
// caller persists the pin first (config.SetFleetOrchestrator), for the same
// reason.
func (c *Collector) SetFleetOrchestrator(name, id string) bool {
	c.cfgMu.Lock()
	defer c.cfgMu.Unlock()
	for i := range c.cfg.Fleets {
		if c.cfg.Fleets[i].Name == name {
			c.cfg.Fleets[i].Orchestrator = id
			return true
		}
	}
	return false
}

// AddFleet adds f to the fleets the collector reads from its next cycle on,
// for a fleet made while the panel runs. It reports whether f was added: a
// fleet of that name on that board is already here and is kept as it is, so a
// fleet made twice is served once. A fleet the fleets already here would
// refuse — its name or its board taken by another — is an error, and nothing
// changes. The caller persists the fleet first (config.AddFleet).
// RemoveFleet stops reporting the listed fleet named name. The first fleet is
// the configuration's own keys and is never removed here. False when no listed
// fleet has that name.
func (c *Collector) RemoveFleet(name string) bool {
	c.cfgMu.Lock()
	defer c.cfgMu.Unlock()
	for i := range c.cfg.Fleets {
		if c.cfg.Fleets[i].Name == name {
			c.cardScan.Forget(c.cfg.Fleets[i].BoardPath)
			c.cfg.Fleets = slices.Delete(slices.Clone(c.cfg.Fleets), i, i+1)
			return true
		}
	}
	return false
}

func (c *Collector) AddFleet(f fleet.Fleet) (bool, error) {
	c.cfgMu.Lock()
	defer c.cfgMu.Unlock()
	for _, have := range c.cfg.FleetList() {
		if have.Name == f.Name && filepath.Clean(have.BoardPath) == filepath.Clean(f.BoardPath) {
			return false, nil
		}
	}
	next := c.cfg
	next.Fleets = append(slices.Clone(c.cfg.Fleets), f)
	if err := config.ValidateFleets(next); err != nil {
		return false, err
	}
	c.cfg.Fleets = next.Fleets
	return true, nil
}

// SetOrchestratorSession updates the pinned orchestrator session id kept in
// memory. The caller must persist it to disk first (config.Save) — this only
// updates what Collect() reports next, so a failed save never leaves memory
// ahead of the config file.
func (c *Collector) SetOrchestratorSession(id string) {
	c.cfgMu.Lock()
	c.cfg.OrchestratorSession = id
	c.cfgMu.Unlock()
}

// SetSessionLabel updates one entry of the in-memory session_labels map kept
// alongside the rest of the collector's configuration — the same "caller
// persists to disk first, this only updates what Collect() reports next"
// division of labor as SetOrchestratorSession, so a failed config.Save never
// leaves memory ahead of the file on disk. An empty label deletes the
// in-memory entry entirely rather than storing an empty string, matching
// internal/config.SetSessionLabel's own contract for the file itself: the
// two must never disagree about whether a session has a label.
func (c *Collector) SetSessionLabel(sessionID, label string) {
	c.cfgMu.Lock()
	defer c.cfgMu.Unlock()
	if label == "" {
		delete(c.cfg.SessionLabels, sessionID)
		return
	}
	if c.cfg.SessionLabels == nil {
		c.cfg.SessionLabels = map[string]string{}
	}
	c.cfg.SessionLabels[sessionID] = label
}

// PutStatus records what cmd/fleetdeck-status posted. It is server.Deps.PutStatus,
// field for field, and it is the only writer of the report store.
//
// Reports are keyed by sessionID, which is the transcript UUID
// (daemon.Session.SessionID): the reporter gets its id from Claude Code, which knows
// nothing of the daemon's short ids, so a store keyed on Short would never match a
// single report.
//
// A percentage outside 0..100 is clamped rather than stored as given. It cannot be
// drawn and it cannot be true, and clamping keeps one malformed report from producing
// a bar that runs off its track.
func (c *Collector) PutStatus(sessionID, model string, contextPercent, costUSD float64) {
	if sessionID == "" {
		return
	}
	c.reportMu.Lock()
	defer c.reportMu.Unlock()
	c.reports[sessionID] = reported{
		model:          model,
		contextPercent: math.Min(math.Max(contextPercent, 0), 100),
		costUSD:        costUSD,
		at:             c.now(),
	}
}

// reportFor returns the live report for a session, if it has one. An expired report
// is deleted on the way out rather than merely ignored, so the store does not grow a
// permanent entry for every session that ever ran.
func (c *Collector) reportFor(sessionID string) (reported, bool) {
	if sessionID == "" {
		return reported{}, false
	}
	c.reportMu.Lock()
	defer c.reportMu.Unlock()
	r, ok := c.reports[sessionID]
	if !ok {
		return reported{}, false
	}
	if c.now().Sub(r.at) > reportTTL {
		delete(c.reports, sessionID)
		return reported{}, false
	}
	return r, true
}

// transcriptState returns everything a session's transcript tells the panel: the
// context estimate, whether there is one, how long the session has been silent, and
// the tool call it is standing inside, if any.
//
// Silence is how long ago the session last said anything (spec section 6), read by
// transcript.ReadVoice -- not the age of the file. The file is also written by whoever
// addresses the session: a message sent to a session frozen inside a tool call lands in
// its transcript at once, and silence measured by modification time was reset by
// exactly the person trying to reach it (T-047). The file's age is used only for a
// transcript with no timestamped line to read a voice from, where it is all there is.
//
// It also returns how long the session has owed its next move without saying anything
// (transcript.Voice.Unanswered), zero when it owes nothing.
//
// Both readings are cached on the transcript's size and mtime, from one os.Stat, so an
// idle session costs no reads. The one exception is a session that owes its move: its
// voice is read again on every call, because while it works through a subagent -- or
// through a batch Claude Code has not written yet -- the parent file does not change at
// all, and a cached reading would let the unanswered stretch grow over a subagent that
// is busy throughout.
//
// A transcript that cannot be stat'ed at all returns a zero duration. Per spec
// section 6 that reads as "not measured", never as "silent forever": state.Diff does
// not fire the silence rule on a zero, which is what keeps a session whose transcript
// does not exist yet from being reported as half an hour silent in its first second.
func (c *Collector) transcriptState(path string) (transcript.Usage, bool, time.Duration, time.Duration, *transcript.Call) {
	fi, err := os.Stat(path)
	if err != nil {
		return transcript.Usage{}, false, 0, 0, nil
	}

	c.cacheMu.Lock()
	hit, ok := c.contextCache[path]
	c.cacheMu.Unlock()
	fresh := ok && hit.size == fi.Size() && hit.mtime.Equal(fi.ModTime())

	voice := hit.voice
	if !fresh || !voice.Unanswered.IsZero() {
		voice, err = transcript.ReadVoice(path)
		if err != nil {
			voice = transcript.Voice{}
		}
	}
	silentFor := c.silence(voice, fi.ModTime())
	unansweredFor := c.since(voice.Unanswered)

	if fresh {
		if !hit.voice.Unanswered.IsZero() {
			hit.voice = voice
			c.cacheMu.Lock()
			c.contextCache[path] = hit
			c.cacheMu.Unlock()
		}
		return hit.usage, true, silentFor, unansweredFor, voice.InCall
	}

	u, err := transcript.ContextUsage(path)
	if err != nil {
		return transcript.Usage{}, false, silentFor, unansweredFor, voice.InCall
	}

	c.cacheMu.Lock()
	c.contextCache[path] = cachedUsage{usage: u, voice: voice, size: fi.Size(), mtime: fi.ModTime()}
	c.cacheMu.Unlock()
	return u, true, silentFor, unansweredFor, voice.InCall
}

// since is now minus t, or zero for a zero t or a moment in the future: zero is "not
// measured" everywhere a duration crosses into the snapshot.
func (c *Collector) since(t time.Time) time.Duration {
	if t.IsZero() {
		return 0
	}
	if d := c.now().Sub(t); d > 0 {
		return d
	}
	return 0
}

// silence turns a voice reading into a duration: now minus the moment the session last
// spoke, or minus the file's modification time when the transcript held nothing
// timestamped to read a voice from.
func (c *Collector) silence(voice transcript.Voice, modTime time.Time) time.Duration {
	since := voice.LastSpoke
	if since.IsZero() {
		since = modTime
	}
	silentFor := c.now().Sub(since)
	if silentFor < 0 {
		// A moment in the future (a clock adjustment, a copied file) has not been
		// silent for a negative time. Zero is the honest answer: not measured.
		silentFor = 0
	}
	return silentFor
}

// enrich fills the two fields state.Link cannot: the context reading and the silence
// measurement. Both need I/O, which internal/state performs none of. It returns the
// set of transcript paths it visited, which is exactly the set of live transcripts
// the context cache may keep.
//
// Where a session has both a live statusline report and a transcript estimate, the
// report wins: it comes from Claude Code itself and is exact, and the estimate is the
// fallback for when the reporter is not installed (spec section 3.2). The estimate is
// still computed, because it is what the session falls back to the moment the report
// expires — and because the same stat is what measures silence either way.
//
// The report also carries the model name and the running cost, which have no fallback
// at all: nothing outside a session can obtain either, which is why cmd/fleetdeck-status
// exists. A session with no live report keeps an empty model and a nil cost, and the
// panel shows neither rather than inventing one.
// labels is the configuration file's session_labels map, keyed by the same
// transcript UUID as views[i].SessionID. It is read fresh from cfg on every
// call rather than cached on the Collector: a label an operator just wrote
// through the session-label route must show up on the very next Collect(),
// and there is nothing else Collector already mirrors in memory the way
// SetOrchestratorSession does for the pinned orchestrator id. A session
// whose id has no entry here simply gets no label — labels are never pruned
// when a session disappears from the daemon's list (see
// internal/config.SetSessionLabel's own comment), so a stale entry for a
// dead session is expected and harmless: this loop only ever assigns a
// label to a view that is already in the daemon's live list.
func (c *Collector) enrich(views []state.SessionView, labels map[string]string) map[string]struct{} {
	live := map[string]struct{}{}
	for i := range views {
		id := views[i].SessionID
		if id == "" {
			continue
		}
		views[i].Label = labels[id]
		// A label survives a session stopping — it is the operator's own
		// name for the work, and the row still shows it. The readings below
		// do not: silence is the age of the last line in a transcript
		// nothing is writing any more, which would report a session that
		// stopped this morning as having been silent for hours, and the
		// context bar would draw a reading frozen at the moment it stopped
		// as if it were current. Neither is measured for a session that is
		// not running; the panel shows nothing there rather than something
		// stale.
		if !views[i].Live() {
			continue
		}
		if path, err := transcript.Locate(c.projectsDir, id); err == nil {
			live[path] = struct{}{}
			estimate, haveEstimate, silentFor, unansweredFor, inCall := c.transcriptState(path)
			views[i].SilentFor = silentFor
			views[i].UnansweredFor = unansweredFor
			views[i].InCall = inCall
			if haveEstimate {
				u := estimate
				views[i].Context = &u
			}
		}
		if r, ok := c.reportFor(id); ok {
			views[i].Context = &transcript.Usage{
				Tokens:    int(math.Round(r.contextPercent)),
				Window:    reportedPercentWindow,
				Estimated: false,
			}
			// The model name and the cost have no fallback the way the context
			// does: Claude Code hands both to its statusline command and to
			// nothing else, so they are set here or they are never set at all.
			// The cost is taken by address rather than by value because zero is a
			// cost a session genuinely can have, and the panel must be able to
			// tell that from a session nobody reported on.
			views[i].Model = r.model
			cost := r.costUSD
			views[i].CostUSD = &cost
		}
	}
	return live
}

// pruneContextCache forgets the estimate of every transcript that is no longer behind
// a live session. Without it the cache keeps one entry per session the panel has ever
// seen, for as long as the process runs.
func (c *Collector) pruneContextCache(live map[string]struct{}) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	for path := range c.contextCache {
		if _, ok := live[path]; !ok {
			delete(c.contextCache, path)
		}
	}
}

// Fleet names may contain path separators. Include the board so a renamed
// or repurposed fleet cannot inherit another board's instructions.
func (c *Collector) devBrief(f fleet.Fleet) string {
	if c.devBriefDir == "" {
		return ""
	}
	id := sha256.Sum256([]byte(f.Name + "\x00" + filepath.Clean(f.BoardPath)))
	return filepath.Join(c.devBriefDir, fmt.Sprintf("orchestrator-%x.md", id[:16]))
}

// briefState says where f's orchestrator brief belongs and whether f is
// pinned to a session that has none, or has one fleetdeck did not write. It is
// asked on every collect cycle, and deliberately not once at appointment time:
// a brief written and then removed by hand is indistinguishable on disk from
// one never written, and a person's file put there afterwards is no different
// from one that was there first, so only a standing check reports them.
//
// Anything that is not a readable regular file at that path counts as none.
// A directory of that name, or a path the panel may not read, is not a
// working order any orchestrator can read, and calling either of them "there"
// would be the same silence in a new place. A readable file without the
// wizard's marker is foreign: the session reads it as its working order, and
// the wizard will not replace it (orchestrator.ErrNotOurs).
//
// Reading the file's first line rather than only its metadata costs a few
// microseconds a fleet, against the milliseconds the same cycle spends
// reading that fleet's board, so it is read every time rather than only when
// its metadata has moved -- a cache would add its own way of going stale for
// nothing measurable.
//
// Nothing is reported when no session is pinned: a brief claims nothing when
// no session is claimed to have been given one.
func (c *Collector) briefState(f fleet.Fleet) (path string, missing, foreign bool) {
	if f.BoardPath == "" && len(f.DocsPaths) == 0 {
		// Nowhere to put one, and an appointment is refused outright
		// (orchestrator.ErrNoBoard), so there is no claim to contradict.
		return "", false, false
	}
	path = orchestrator.BriefPath(orchestrator.Paths{Board: f.BoardPath, Docs: f.DocsPaths, BriefFile: c.devBrief(f)})
	if f.Orchestrator == "" {
		return path, false, false
	}
	switch orchestrator.ReadBriefState(path) {
	case orchestrator.BriefOurs:
		return path, false, false
	case orchestrator.BriefForeign:
		return path, false, true
	default:
		return path, true, false
	}
}

// Collect asks each source separately. A failure fills that source's own error field
// in the snapshot and leaves every other field alone, so a dead daemon still returns
// a full board and an unreadable board still returns a full session list.
func (c *Collector) Collect(ctx context.Context) state.Snapshot {
	cfg := c.Config()
	snap := state.Snapshot{At: c.now()}
	snap.OrchestratorSession = cfg.OrchestratorSession

	var sessions []daemon.Session
	if c.daemon == nil {
		// A panel built without a daemon client is a configuration fact, not a
		// crash. It reports the same way an unreachable daemon does.
		snap.DaemonError = daemon.ErrDaemonUnavailable.Error()
	} else {
		var err error
		sessions, err = c.daemon.ListSessions(ctx)
		if err != nil {
			snap.DaemonError = err.Error()
			// ListSessions returns nothing usable alongside an error; make sure a
			// partial slice can never be linked against.
			sessions = nil
		}
	}

	// Every fleet's board is read on every cycle, not only the one some tab
	// shows: the notification rules diff the cards of all of them, so a card
	// moving to review raises its banner whichever fleet is on screen. The
	// top-level fields stay the first fleet's, so a panel with one fleet
	// produces exactly the snapshot it always did; state.ForFleet cuts any
	// other fleet's view out of Boards.
	var cards []board.Card
	for _, f := range cfg.FleetList() {
		fb := state.FleetBoard{Fleet: f}
		if f.BoardPath != "" {
			scanned, err := c.cardScan.Scan(f.BoardPath)
			if err != nil {
				fb.BoardError = err.Error()
			} else {
				c.doneHistory.Apply(f.BoardPath, scanned)
				fb.Cards = scanned
			}
		}
		fb.BriefPath, fb.BriefMissing, fb.BriefForeign = c.briefState(f)
		fb.DocsRevision = server.DocsRevision(f.DocsPaths)
		snap.Boards = append(snap.Boards, fb)
		cards = append(cards, fb.Cards...)
	}
	snap.BoardError = snap.Boards[0].BoardError
	snap.OrchestratorBriefPath = snap.Boards[0].BriefPath
	snap.OrchestratorBriefMissing = snap.Boards[0].BriefMissing
	snap.OrchestratorBriefForeign = snap.Boards[0].BriefForeign
	snap.DocsRevision = snap.Boards[0].DocsRevision

	// The daemon's list is the live sessions and only those. Everything the
	// panel knows about a stopped session comes from Claude Code's job store
	// instead, read here and merged in below; a store that cannot be read
	// fills its own error field and leaves the live list alone.
	var records []jobs.Record
	if jobStoreDir != "" {
		var err error
		records, err = jobs.Load(jobStoreDir)
		if err != nil {
			snap.JobsError = err.Error()
		}
	}
	entries := mergeStopped(sessions, records)
	if c.clauderaw != nil {
		for _, rawSess := range c.clauderaw.List() {
			row := sessionRow(rawSess)
			row.view = "chat"
			row.session.SessionID = rawSess.NativeID
			replaced := false
			for idx := range entries {
				if entries[idx].session.Short == row.session.Short {
					entries[idx] = row
					replaced = true
					break
				}
			}
			if !replaced {
				entries = append([]listedSession{row}, entries...)
			}
		}
	}
	worktrees := map[string]string{}
	for _, r := range records {
		if r.WorktreePath != "" {
			worktrees[r.Short] = r.WorktreePath
		}
	}
	snap.CodexEnabled, snap.DefaultExecutor = cfg.Codex.Enabled, string(cfg.DefaultExecutor)
	snap.Theme, snap.TerminalFontSize = cfg.UI.Theme, cfg.UI.TerminalFontSize
	snap.Accent, snap.Glass, snap.TerminalBackground = cfg.UI.Accent, cfg.UI.Glass, cfg.UI.TerminalBackground
	snap.Language = cfg.UI.Language
	snap.ExecutorView = cfg.UI.SessionView()
	snap.LimitsLabels = cfg.UsageLabels
	if c.domains != nil {
		snap.Domains = c.domains.List()
	}
	if c.antigravity != nil {
		snap.AntigravityEnabled = cfg.Antigravity.Enabled
		sessions, err := c.antigravity.Adapter().List(ctx)
		if err != nil {
			snap.BoardError = err.Error()
		}
		for _, s := range sessions {
			entries = append(entries, sessionRow(s))
		}
	}
	if c.junie != nil {
		snap.TeamEnabled = true
		snap.JunieEnabled = cfg.Junie.Active()
		snap.JunieModel, snap.JunieHelperModel = cfg.Junie.Model, cfg.Helpers.Junie.Model
		sessions, err := c.junie.Adapter().List(ctx)
		if err != nil {
			snap.BoardError = err.Error()
		}
		for _, s := range sessions {
			entries = append(entries, sessionRow(s))
		}
	}
	if cfg.Codex.Enabled && c.codexState != "" {
		home, _ := codexHome(cfg.Codex, userenv.Environ())
		entries = append(entries, codexSessionRows(ctx, c.codexState, home, c.now())...)
	}
	listed := make([]daemon.Session, len(entries))
	for i, e := range entries {
		listed[i] = e.session
	}

	snap.Cards = cards
	snap.Sessions = state.Link(listed, cards)
	// Link returns one view per session, in order, which is what makes this
	// index-for-index stamping safe — see its own doc comment.
	for i := range snap.Sessions {
		snap.Sessions[i].Lifecycle = entries[i].lifecycle
		if entries[i].view != "" {
			snap.Sessions[i].ExecutorView = entries[i].view
		} else if snap.Sessions[i].Short != snap.OrchestratorSession {
			defView := snap.ExecutorView
			if strings.HasPrefix(snap.Sessions[i].Short, "antigravity:") && cfg.UI.ExecutorView == "" {
				defView = "chat"
			}
			snap.Sessions[i].ExecutorView = c.views.mode(snap.Sessions[i], defView)
		} else if explicit := c.views.explicit(snap.Sessions[i].Short); explicit != "" {
			snap.Sessions[i].ExecutorView = explicit
		}
		snap.Sessions[i].LastState = entries[i].lastState
		if model := entries[i].model; model != nil {
			snap.Sessions[i].Model = model.Value
		}
		if entries[i].context != nil {
			snap.Sessions[i].Context = entries[i].context
		}
		if entries[i].silentFor > 0 {
			snap.Sessions[i].SilentFor = entries[i].silentFor
		}
		// The card's repo, when Link found one, is the operator's word — unless
		// it names nothing on disk, as a card written before its project moved
		// does. Without it the session works in the worktree its record says it
		// entered, which the daemon's cwd never follows, and failing that where
		// it started.
		if r := snap.Sessions[i].Repo; r != "" {
			if info, err := os.Stat(filepath.Join(homeDir, r)); err != nil || !info.IsDir() {
				snap.Sessions[i].Repo = ""
			}
		}
		if snap.Sessions[i].Repo == "" {
			dir := worktrees[snap.Sessions[i].Short]
			if dir == "" {
				dir = snap.Sessions[i].CWD
			}
			snap.Sessions[i].Repo = c.repoFor(dir)
		}
	}
	snap.CodexLimits = accountLimits(entries)
	snap.OrphanCards = state.OrphanCards(snap.Sessions, snap.Boards[0].Cards)
	snap.StoppedCards = state.StoppedCards(snap.Sessions, snap.Boards[0].Cards)
	c.pruneContextCache(c.enrich(snap.Sessions, cfg.SessionLabels))
	// After enrich: the verdicts read SilentFor and UnansweredFor.
	c.stalls.Judge(snap.Sessions, c.now())

	if cfg.UsageEnabled && c.usage != nil {
		if l, err := usage.ReadLocal(localRateLimitsPath); err == nil {
			// The local file is a session's statusline having already asked
			// Claude Code for this, seconds ago and for free (spec: source
			// order is local-file-first, network endpoint as the fallback
			// for the one case the file cannot cover -- a machine where no
			// session has ever answered). No usage.Fetcher call, no
			// network request, no way to hit its rate limit.
			snap.Limits = &l
			snap.LimitsSource = state.LimitsSourceLocal
		} else {
			usageCtx, cancel := context.WithTimeout(ctx, usageTimeout)
			l, err := c.usage.Limits(usageCtx)
			cancel()
			if err != nil {
				snap.UsageError = err.Error()
				snap.UsageErrorKind = classifyUsageError(err)
			}
			// l carries the last successfully fetched value even when err != nil
			// (usage.Fetcher.Limits falls back to its cache on a failed refresh) --
			// its own FetchedAt is the only way to tell a real value from the zero
			// Limits a fetcher with no successful call yet returns. Setting
			// snap.Limits whenever there is a real value, independent of err,
			// is what stops a single transient failure between two good fetches
			// from blanking the gauges to "—" for one poll cycle: the panel keeps
			// showing what it last knew, aged, rather than discarding it because
			// the one attempt that happened to run this cycle failed.
			if !l.FetchedAt.IsZero() {
				snap.Limits = &l
				snap.LimitsSource = state.LimitsSourceNetwork
			}
		}
	}
	return snap
}

// listedSession is one row of the merged list: the session as the panel will
// show it, which of the three states it is in, and — for one that is no
// longer running — the state it last recorded.
type listedSession struct {
	view      string
	model     *executor.Metric[string]
	session   daemon.Session
	lifecycle string
	lastState string
	// context and limits are what a non-Claude executor reported; Claude's
	// are read from its transcript and statusline instead (enrich).
	context *transcript.Usage
	limits  *executor.Metric[[]executor.Limit]
	// silentFor is how long a non-Claude session's own record has gone
	// unwritten; zero is not measured.
	silentFor time.Duration
}

// mergeStopped puts the daemon's live sessions and the job store's records
// into one list, saying for each which of the three states it is in.
//
// A record the daemon is already listing is dropped, not merged: the live
// reply is the authority on a running session, and the record on disk is a
// frozen copy of what that session last wrote. Keying on the short id is
// what makes that work — it is the id the store names its directories by and
// the id the daemon lists sessions under, and it is the id a board card
// names a session with.
//
// The stopped ones come after every live one, most recently active first, so
// that the session just stopped is at the top of its group rather than
// wherever the alphabet put its short id. A record with no timestamp sorts
// last among them, by short id, rather than claiming to be the oldest or the
// newest.
func mergeStopped(live []daemon.Session, records []jobs.Record) []listedSession {
	listed := make(map[string]bool, len(live))
	for _, s := range live {
		listed[s.Short] = true
	}

	stopped := make([]jobs.Record, 0, len(records))
	for _, r := range records {
		if listed[r.Short] {
			continue
		}
		stopped = append(stopped, r)
	}
	sort.SliceStable(stopped, func(i, j int) bool {
		a, b := stopped[i], stopped[j]
		if a.UpdatedAt.Equal(b.UpdatedAt) {
			return a.Short < b.Short
		}
		// A zero time is "not known", which must not sort as the year zero
		// and drag an undated record to the bottom of a list ordered by
		// recency — it goes last among its own kind instead.
		if a.UpdatedAt.IsZero() != b.UpdatedAt.IsZero() {
			return b.UpdatedAt.IsZero()
		}
		return a.UpdatedAt.After(b.UpdatedAt)
	})

	merged := make([]listedSession, 0, len(live)+len(stopped))
	for _, s := range live {
		merged = append(merged, listedSession{session: s, lifecycle: state.LifecycleLive})
	}
	for _, r := range stopped {
		lifecycle := state.LifecycleDead
		if r.Resumable {
			lifecycle = state.LifecycleStopped
		}
		merged = append(merged, listedSession{
			session:   sessionFromRecord(r),
			lifecycle: lifecycle,
			lastState: r.State,
		})
	}
	return merged
}

// sessionFromRecord shapes a job-store record as the session the panel draws.
//
// What it deliberately leaves empty is the point of it. Tempo, State and
// Dying are live readings of a running process: a stopped session has no
// tempo, is not in any state right now, and is not being killed. Copying a frozen value into any of them would let
// a session that stopped hours ago keep asking for attention — State most of
// all, since "blocked" there means stalled to every rule that reads it, and
// a session that stopped while blocked would be counted as stalled every
// poll, forever, with nobody able to unstick it. The state it did record
// goes to SessionView.LastState, which no rule keys on. PID and StartedAt
// are left at zero for the same reason: nothing is running.
//
// Detail and Intent are carried as they are. They are prose — the last thing
// the session said about itself, and what it was last asked to do — and no
// rule keys on either.
func sessionFromRecord(r jobs.Record) daemon.Session {
	s := daemon.Session{
		Short:      r.Short,
		SessionID:  r.SessionID,
		CWD:        r.CWD,
		Backend:    r.Backend,
		Detail:     r.Detail,
		Intent:     r.Intent,
		Name:       r.Name,
		CLIVersion: r.CLIVersion,

		// Needs is the one of the four that is stated rather than left out. A
		// stopped session is not waiting on anyone's answer, and that is
		// something this function knows rather than something it failed to
		// find out -- so it says so, with Says(""), instead of leaving the
		// field nil. Nil is reserved for a source that never spoke, and
		// Waiting reads it as "do not know"; a stopped session would then be
		// drawn as an open question on the panel forever, which is the exact
		// opposite of what leaving it out was meant to achieve.
		Needs: daemon.Says(""),
	}
	if !r.CreatedAt.IsZero() {
		s.CreatedAt = r.CreatedAt.UnixMilli()
	}
	return s
}

// classifyUsageError turns a usage.Fetcher error into the three buckets the
// panel's text can honestly commit to. "auth" is deliberately narrow --
// usage.ErrNoToken (nothing to send) and usage.ErrUnauthorized (a token
// was sent and rejected) are the only two causes sign-in actually fixes;
// "rate_limit" is the account's own request budget, which the panel must
// not tell a person to sign in over; everything else is "other", which
// promises neither outcome because neither is known to be true.
func classifyUsageError(err error) string {
	switch {
	case errors.Is(err, usage.ErrNoToken), errors.Is(err, usage.ErrUnauthorized):
		return "auth"
	case errors.Is(err, usage.ErrRateLimited):
		return "rate_limit"
	default:
		return "other"
	}
}
