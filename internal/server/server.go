// Package server exposes the panel's snapshot over HTTP and WebSocket and accepts
// every write the panel performs.
//
// Deliberately not a list, and deliberately not a count. This comment said "the
// four writes" while there were seven routes answering a write method, because
// each of the three additions since — a configuration patch, a session label, an
// image — was made without anyone thinking to come back here. A sentence naming
// a number goes stale on somebody else's change and keeps sounding authoritative
// while it does. New() below is the list, it cannot drift from itself, and spec
// section 5 is where the kinds of write are argued rather than enumerated.
//
// It performs no I/O of its own beyond the connection it is answering. Every source
// it needs — the assembled snapshot, the daemon client, the board writer, the store
// that keeps statusline reports — arrives as a function in Deps, which is what makes
// the whole HTTP surface testable with no daemon, no board directory and no browser.
// Wiring those functions to the real thing is the caller's job (Task 11).
package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/kroticw/fleetdeck/internal/codexruntime"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/buildinfo"
	"github.com/kroticw/fleetdeck/internal/chathub"
	"github.com/kroticw/fleetdeck/internal/domains"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
	"github.com/kroticw/fleetdeck/internal/state"
	"github.com/kroticw/fleetdeck/internal/team"
)

// ErrFieldWrittenNotCommitted is what SetCardField wraps when the field reached
// the card file but the commit did not happen. The edit is applied; only the git
// history is missing it.
//
// It exists because a card write is two steps and only the first one decides
// whether the operator's edit took effect. Once the file is written, any later
// failure — a signing passphrase prompt with nobody to answer it, a repository in
// a state git will not commit from — leaves the panel holding an error for
// something that already happened. Reported as a plain failure, the operator
// redoes an edit that took effect, and a progress field applied twice moves
// somewhere nobody asked for.
var ErrFieldWrittenNotCommitted = board.ErrWrittenNotCommitted

// ErrCardWrittenNotCommitted is ErrFieldWrittenNotCommitted for a new card: the
// card file exists and the commit did not happen. Reported as a failure, the
// operator would create the card again and get a second one.
var ErrCardWrittenNotCommitted = errors.New("card written but not committed")

// ErrSessionNotResumable is what ResumeSession wraps when the session itself is
// the reason the resume cannot happen — no id to resume by, a working directory
// that is gone, no transcript to resume from — as opposed to the daemon having
// failed at it.
//
// It exists because those two failures call for different things and read
// identically as a bare error. The daemon failing is worth another press; a
// session that cannot come back is not, and nothing the operator does to this
// panel changes it. The words reach them either way — only the status code
// differs, for whatever else reads this API.
var ErrSessionNotResumable = errors.New("session cannot be resumed")

// Deps holds everything the HTTP surface needs from the rest of the program.
//
// Every field is optional. A nil function means a panel wired without that
// capability — a configuration fact, not a bug — and its routes answer 503 rather
// than panicking. The routes are registered either way, so the answer is an
// explicit "this panel does not do that" instead of an indistinguishable 404.
type Deps struct {
	HelperAssignment func(string) (string, string, team.Job, bool)
	TeamPID          func(context.Context, string, string) int
	OperatorPID      int
	TeamAgent        func(context.Context, int, team.Request) bool
	TeamView         func(boardDir, id string) team.Reply
	BeginEdit        func(context.Context, string) (context.Context, func(), error)
	Team             TeamFunc
	Transfer         TransferFunc
	Previous         func(string) []string
	External         func(ctx context.Context, ref, cursor string) (any, error)
	CodexLibrary     func(ctx context.Context, ref, cursor string) (any, error)
	// Snapshot returns the panel's current view of the fleet. It is called on
	// every /api/snapshot request and once per push on the WebSocket, so it must
	// be cheap: the caller is expected to hand over a cached snapshot refreshed
	// on its own cadence, not to poll the daemon from inside it.
	Snapshot func() state.Snapshot

	// ResumeSession brings a stopped session back in place, under its own short
	// id and with its history, and returns only once it is up or certainly not
	// coming. It takes the short id and nothing else: everything the daemon
	// needs to rebuild the session — the id to resume by, the working
	// directory, the flags it ran with — is read on the far side of this
	// function from Claude Code's job store, and none of it has any business
	// passing through a browser.
	//
	// An error wrapping ErrSessionNotResumable means the session is why it
	// cannot happen; anything else means the attempt failed. A panel wired
	// without it resumes nothing and says so.
	ResumeSession func(short string) error

	// SetCardField writes one field of one card, and records it in the board's git
	// history if the caller wired it to do so. The server does not decide which
	// fields the panel owns or which values are legal — internal/board does, and
	// this server only maps its refusals onto status codes.
	//
	// Two of those returns carry a meaning the status codes depend on. An error
	// wrapping ErrFieldWrittenNotCommitted means the field reached the card and
	// only the commit did not happen, and is answered as a success. An error
	// wrapping board.ErrNothingToCommit means the card already held the value, and
	// is answered as an ordinary success. Everything else is a failed write.
	//
	// expect, when not nil, is the value the caller believes the field holds;
	// an error wrapping board.ErrStale means the card holds something else and
	// nothing was written, which is answered as a conflict.
	//
	// path arrives from the browser and is confined to BoardDir before this
	// function is called, so what it receives is always an absolute path that
	// resolves to somewhere inside the board.
	SetCardField func(path, field, value string, expect *string) error

	// CreateCard starts a card on the board from what the form sent, and records
	// it in the board's git history if the caller wired it to do so. It returns
	// the new card's path. internal/board decides what a valid title and zone
	// are; this server maps its refusals onto status codes. An error wrapping
	// ErrCardWrittenNotCommitted, returned with the path, means the card exists
	// and only the commit did not happen, and is answered as a success.
	//
	// Nothing from the request names a file: the caller creates the card in its
	// own board, under a name made from the title.
	CreateCard func(card board.NewCard) (string, error)

	// QueuedCommits says SetCardField and CreateCard answer once the file is
	// written and leave its commit to the board's queue (T-161): a created card
	// is then answered as queued, not as committed. CommitState is that queue
	// for a board directory, served in every snapshot of its fleet, and
	// RetryCommits tries its failed commits again (POST
	// /api/board/commits/retry). Nil for a panel without a queue.
	QueuedCommits bool
	CommitState   func(boardDir string) board.CommitState
	RetryCommits  func(boardDir string)

	// Changed is told after every write that happened, so the snapshot is
	// refreshed at once rather than when the board watcher's burst window
	// closes. Updates wakes every open socket to push the snapshot now (see
	// Notifier). Either may be nil.
	Changed func()
	Updates *Notifier

	// PickDirectory shows the operator a folder dialog with prompt and answers
	// the chosen folder as a card's repo, "" when the dialog was cancelled.
	// ChooseFolder on macOS; nil elsewhere, where the route answers 503.
	PickDirectory func(ctx context.Context, prompt string) (string, error)

	// Domains is the operator's domains, which the /api/domains routes change
	// and /api/repos offers repositories for. Nil answers those routes 503.
	Domains *domains.Store

	// CreateFleet makes a fleet from the start page: the folder with its board
	// and documentation, and the line in the configuration naming them. It
	// reports the steps setting up reports, and ok says whether the fleet is
	// there. An error means the request itself was refused before any step was
	// taken — an empty name, or a folder that is not a full path — and nothing
	// was made.
	//
	// A name or a board the configuration would not take is NOT an error here:
	// it comes back as a step that was refused, with ok false, because that is
	// where `fleetdeck init --fleet` puts it and this route runs the same
	// steps. The page shows it in the report rather than beside the form.
	//
	// A panel wired without it makes no fleets and says so (a stand). The fleet
	// it makes is served after a restart, never at once: see handleCreateFleet.
	CreateFleet func(name, path string) (steps []SetupStep, ok bool, err error)

	// DeleteFleet deletes a listed fleet from the start page: its own sessions
	// stopped, its entry gone from the configuration and the running panel, its
	// workspace removed. It answers the directories it left in place —
	// documentation configured outside the workspace. An error is a refusal,
	// and a refusal changed nothing; nil is a panel that does not delete
	// fleets.
	DeleteFleet func(name string) (kept []string, err error)

	// BoardDir is the only directory card writes may touch. Every path a card
	// write arrives with is resolved and checked against it, and anything that
	// lands elsewhere is refused before board.SetField — which will rewrite a
	// frontmatter line in any file that has one — ever sees it.
	//
	// Unlike the functions above, an empty BoardDir is not a capability the panel
	// simply lacks: SetCardField without it is a write with nothing confining it.
	// The card route answers 503 in that case rather than guessing where the
	// board is.
	BoardDir string

	// Home is the directory a card's repo is a path from (board.RepoDir). A
	// repo written through the panel must name a folder there, or be empty
	// for home itself; anything else is refused with a code the page has
	// words for. Empty, the repo is not checked against the disk.
	Home string

	// DocsRoots are the directories the documentation section reads from, and the
	// only directories a document request may resolve into. Like BoardDir, this is
	// not a capability the panel simply lacks when it is empty: a document path
	// arrives from the browser, and without roots there is nothing to confine it
	// to. Both documentation routes answer 404 saying no roots are configured
	// rather than reading an unconfined path or showing an empty list, which would
	// claim there is no documentation instead of that none was configured.
	DocsRoots []string

	// PutStatus records a statusline reporter's report. It cannot fail: the
	// reporter never reads the response and a panel that cannot store a report
	// has nothing useful to say about it, so the receiver's only job is to refuse
	// a report it could not attribute to a session.
	PutStatus func(sessionID, model string, contextPercent, costUSD float64)

	// SetOrchestratorSession pins (or, given an empty string, unpins) the session
	// shown in the orchestrator column, and persists the choice to the
	// configuration file. A nil value means a panel wired without a
	// configuration store; the route then answers 503.
	SetOrchestratorSession func(id string) error

	// Settings is the settings page: every setting's value and what each may
	// be set to. WriteSettings writes the given keys to the configuration
	// file, applies what applies without a restart, and returns the page
	// anew; a refusal wraps ErrBadSettings. Nil answers 503.
	Settings      func(ctx context.Context) (any, error)
	WriteSettings func(ctx context.Context, values map[string]any) (any, error)

	// SetSessionLabel writes (or, given an empty label, deletes) the
	// operator's own name for one session, persisted to the configuration
	// file's session_labels map — see internal/config.SetSessionLabel,
	// which this is expected to wrap. sessionID is the transcript UUID
	// (daemon.Session.SessionID) —
	// never the daemon's short id, which is reassigned on every restart and
	// cannot durably name anything.
	//
	// No frontend calls this route yet. It exists so the panel's next
	// change — showing operator-assigned names once the neighbouring
	// orchestrator/sessions restructure has landed — has something to write
	// to; until then the label is stored and served in every snapshot
	// (state.SessionView.Label) but rendered nowhere.
	SetSessionLabel func(sessionID, label string) error

	// OrchestratorPreview and Appoint are the orchestrator wizard's two routes
	// (orchestrator.go): what an appointment would write and send, and the
	// appointment itself — internal/orchestrator.Appointer's Preview and
	// Appoint. Nil leaves both answering 503.
	OrchestratorPreview func(lang string) (orchestrator.Preview, error)
	Appoint             func(ctx context.Context, req orchestrator.Request) (orchestrator.Result, error)

	// Fleet answers, for a fleet name from a request's fleet query parameter
	// ("" being the first fleet), the capabilities that fleet has in place of
	// BoardDir, DocsRoots, CreateCard, SetOrchestratorSession,
	// OrchestratorPreview and Appoint above, which are then the first
	// fleet's. An error wrapping fleet.ErrUnknown is a fleet no configuration
	// has, answered 404. Nil is a panel with one fleet, served from the fields
	// above as it always was. See fleetdeps.go.
	Fleet func(name string) (FleetDeps, error)

	// Build describes the running panel. It is stamped on every snapshot, so
	// the app learns from the socket which panel answers it and when the panel
	// under it has changed. Nil serves the snapshot without it.
	Build *buildinfo.Fingerprint

	// FleetOpened is told the name of a fleet a page opened; nil does nothing.
	FleetOpened func(name string)
	// HandOver is told by the window that a panel replacing this one comes
	// next: what this panel owns is left for it rather than put out.
	HandOver func()

	AntigravityChat   func(context.Context, executor.Key, executor.ChatAction) error
	SessionChat       func(ctx context.Context, fleetName string, key executor.Key, action executor.ChatAction) error
	SwitchSessionView func(ctx context.Context, session, mode string, interrupt bool) error
	ToolOutput        func(ctx context.Context, session, itemID string) (string, error)
	SessionFiles      func(ctx context.Context, session, query string) ([]string, error)
	DrainSessionQueue func(ctx context.Context, session string)
	ChatBroker        *chathub.Broker
	SessionQueue      *chathub.QueueManager
	WatchChat         func(context.Context, executor.Key, func())
	ChatLive          func(context.Context, executor.Key) (executor.HistoryPage, error)
	Conversation      func(context.Context, string, string) (executor.HistoryPage, error)
	InterruptTurn     func(context.Context, string) error
	// SessionRequests lists what a session waits on, and RespondRequest
	// answers one. Nil on a panel without Codex.
	SessionRequests func(ctx context.Context, session string) ([]codexruntime.PendingRequest, error)
	RespondRequest  func(ctx context.Context, session string, answer codexruntime.Answer) error

	// Attach opens a held, two-way terminal on a session at the given geometry —
	// daemon.Client.Attach. It backs GET /api/sessions/{id}/pty. ctx bounds opening
	// only; the terminal lives until it is closed. Nil leaves the route answering 503.
	Attach func(ctx context.Context, session string, cols, rows int) (Terminal, error)

	// StartWork starts a session for one card and hands the card to it, in the
	// order internal/orchestrator.Dispatcher documents. Nil is a panel, or a
	// fleet, that cannot start a worker session: the route says so, and the
	// snapshot tells the page (state.Snapshot.CanStartWork) so it does not
	// offer a start that would fail.
	StartWork func(ctx context.Context, w orchestrator.Work) (orchestrator.Result, error)

	// SendToSession delivers one line into a session that is already running,
	// as a message of its own. It is how the agent keeping a card learns that
	// the operator moved its stage by hand (stagebyhand.go): the panel and the
	// agent write the same file, and the agent goes on writing the stage it
	// wrote unless something tells it otherwise.
	//
	// It is the ordinary send and not the first-message one: the session it
	// reaches has been working for a while, so there is no boot to wait out.
	// Nil is a panel, or a fleet, with no way to reach its sessions; the card
	// still moves and the answer says the agent was not told.
	SendToSession func(ctx context.Context, session, text string) error

	// CleanupSession tidies away the session behind a card the operator has
	// accepted, in the order internal/orchestrator.Cleaner documents. Nil
	// leaves a card moved into done with its session running, as it was before
	// the panel did any of this.
	CleanupSession func(ctx context.Context, a orchestrator.Accepted) (orchestrator.Result, error)

	// ReviewWorkdir is the working tree of the session keeping a card, where
	// its branch is read for review. Nil is a panel that cannot tell, and the
	// review routes say so.
	ReviewWorkdir func(ctx context.Context, c board.Card) (string, error)

	// SessionListed reports whether the daemon lists session as alive right now —
	// present in its list and not dying. The terminal bridge asks it when a stream
	// ends with no reason attached, because that alone does not say the session
	// ended (see streamEnding in pty.go). It must ask the daemon, not the cached
	// Snapshot, which can be a whole poll behind. Nil leaves such an ending
	// unexplained rather than guessed.
	SessionListed func(ctx context.Context, session string) (bool, error)

	// TerminalToken is the secret a terminal socket must present as its first
	// message before the bridge attaches to anything (see authenticateTerminal in
	// pty.go). It is expected to be random and to live exactly as long as the
	// process: the panel's page reads it from GET /api/terminal-token each time it
	// opens a terminal, so a restart costs nothing the restart has not already
	// cost — every socket the old process held is gone with it. It is never
	// written to disk, logged, or put in a snapshot.
	//
	// Like BoardDir, an empty value is not a capability the panel simply lacks:
	// without it the terminal socket would have only the Origin rule between a
	// page and a live session, so both routes answer 503 instead.
	TerminalToken string

	// terminalAuthTimeout overrides how long a terminal socket may take to send
	// its token. It exists for tests, which cannot wait the real ten seconds; zero
	// means terminalAuthWait.
	terminalAuthTimeout time.Duration

	// interval overrides the WebSocket's one-second push cadence. It exists for
	// tests, which cannot afford to wait whole seconds to observe a cadence; zero
	// means the one second the panel actually uses.
	interval time.Duration

	// starts is the sessions being started right now (POST /api/sessions),
	// which every snapshot this panel serves carries. Made by New.
	starts *starts
}

// New builds the router. Routing uses net/http's own pattern matching (Go 1.22+),
// which also supplies the 405 for a known path reached with the wrong method — no
// third-party mux is involved.
//
// Every route, read and write alike, is wrapped in guard: the origin and content
// type checks that keep a page on another site from driving this panel through
// the operator's own browser.
func New(d Deps) http.Handler {
	// Stamped here, once, so the HTTP route and the socket cannot disagree:
	// both read snapshots through d.Snapshot, and the handlers below are bound
	// to this copy of d.
	if d.Snapshot != nil && d.Build != nil {
		collect, build := d.Snapshot, d.Build
		d.Snapshot = func() state.Snapshot {
			snap := collect()
			snap.Build = build
			return snap
		}
	}

	d.starts = newStarts()
	return guard(d.routes())
}

// routes is every route the panel answers, unguarded: New wraps it, and the
// tests ask it which routes exist (routes_test.go).
func (d Deps) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/codex/external", d.handleExternal)
	mux.HandleFunc("GET /api/codex/external/{ref}/history", d.handleExternal)
	mux.HandleFunc("POST /api/codex/external/{ref}/connect", d.handleExternal)
	mux.HandleFunc("POST /api/team", d.handleTeam)
	mux.HandleFunc("POST /api/transfers/preview", d.handleTransfer)
	mux.HandleFunc("GET /api/transfers/{id}", d.handleTransfer)
	mux.HandleFunc("POST /api/transfers/{id}/actions", d.handleTransfer)
	mux.HandleFunc("GET /api/snapshot", d.handleSnapshot)
	mux.HandleFunc("POST /api/sessions", d.handleDispatch)
	mux.HandleFunc("POST /api/sessions/{id}/resume", d.handleResume)
	mux.HandleFunc("PATCH /api/cards", d.handlePatchCard)
	mux.HandleFunc("POST /api/cards", d.handleCreateCard)
	mux.HandleFunc("GET /api/cards/body", d.handleCardBody)
	mux.HandleFunc("POST /api/board/commits/retry", d.handleRetryCommits)
	mux.HandleFunc("GET /api/review", d.handleReview)
	mux.HandleFunc("GET /api/review/lines", d.handleReviewLines)
	mux.HandleFunc("POST /api/review/comments", d.handleReviewAdd)
	mux.HandleFunc("PATCH /api/review/comments", d.handleReviewEdit)
	mux.HandleFunc("DELETE /api/review/comments", d.handleReviewDelete)
	mux.HandleFunc("POST /api/review/resolve", d.handleReviewResolve)
	mux.HandleFunc("POST /api/review/send", d.handleReviewSend)
	mux.HandleFunc("POST /api/review/notify", d.handleReviewNotify)
	mux.HandleFunc("POST /api/pick-directory", d.handlePickDirectory)
	mux.HandleFunc("GET /api/repos", d.handleRepos)
	mux.HandleFunc("POST /api/domains", d.handleCreateDomain)
	mux.HandleFunc("PATCH /api/domains/{name}", d.handleRenameDomain)
	mux.HandleFunc("DELETE /api/domains/{name}", d.handleDeleteDomain)
	mux.HandleFunc("POST /api/domains/{name}/repos", d.handleAddDomainRepo)
	mux.HandleFunc("DELETE /api/domains/{name}/repos", d.handleRemoveDomainRepo)
	mux.HandleFunc("GET /api/attachments", d.handleAttachment)
	mux.HandleFunc("POST /api/fleets", d.handleCreateFleet)
	mux.HandleFunc("DELETE /api/fleets/{name}", d.handleDeleteFleet)
	mux.HandleFunc("GET /api/docs", d.handleDocsList)
	mux.HandleFunc("GET /api/docs/content", d.handleDocsContent)
	mux.HandleFunc("POST /api/status", d.handleStatus)
	mux.HandleFunc("GET /api/sessions/{id}/cards", d.handleSessionCards)
	mux.HandleFunc("PATCH /api/config", d.handlePatchConfig)
	mux.HandleFunc("GET /api/settings", d.handleGetSettings)
	mux.HandleFunc("PATCH /api/settings", d.handlePatchSettings)
	mux.HandleFunc("PATCH /api/sessions/{id}/label", d.handleSetSessionLabel)
	mux.HandleFunc("GET /api/orchestrator", d.handleOrchestratorPreview)
	mux.HandleFunc("POST /api/orchestrator", d.handleAppoint)
	mux.HandleFunc("GET /ws", d.handleWS)
	mux.HandleFunc("GET /ws/sessions/{id}/chat", d.handleChatWS)
	mux.HandleFunc("GET /ws/cards/{cardId}/team", d.handleTeamWS)
	mux.HandleFunc("POST /api/handover", d.handleHandOver)
	mux.HandleFunc("GET /api/sessions/{id}/conversation", d.handleConversation)
	mux.HandleFunc("POST /api/sessions/{id}/conversation", d.handleConversation)
	mux.HandleFunc("GET /api/sessions/{id}/conversation/items/{itemId}/output", d.handleToolOutput)
	mux.HandleFunc("POST /api/sessions/{id}/view", d.handleSwitchView)
	mux.HandleFunc("POST /api/sessions/{id}/queue", d.handleSessionQueue)
	mux.HandleFunc("GET /api/sessions/{id}/files", d.handleSessionFiles)
	mux.HandleFunc("GET /api/sessions/{id}/requests", d.handleSessionRequests)
	mux.HandleFunc("POST /api/sessions/{id}/requests/respond", d.handleRespondRequest)
	mux.HandleFunc("GET /api/sessions/{id}/pty", d.handlePTY)
	mux.HandleFunc("GET /api/terminal-token", d.handleTerminalToken)
	mux.HandleFunc("GET /{$}", panelRoot)
	return mux
}

// panelRootNote is all the panel says at "/": it serves the fleetdeck app's
// JSON and WebSocket API and no pages. Any other path that is not a route is
// the mux's plain 404.
const panelRootNote = "fleetdeck panel API; open the fleetdeck app\n"

func panelRoot(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(panelRootNote))
}
