//go:build darwin

package main

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	appconfig "github.com/kroticw/fleetdeck/internal/config"
	"github.com/kroticw/fleetdeck/internal/supervisor"
)

// panelBinaryName is the panel the window starts: in the app bundle it sits
// beside the window in Contents/MacOS, and after a plain `make build` both
// are in bin/ -- beside each other either way.
const panelBinaryName = "fleetdeck"

func panelBinary(windowExecutable string) string {
	return filepath.Join(filepath.Dir(windowExecutable), panelBinaryName)
}

// panelArgs tells the panel which window it belongs to: the panel refuses to
// start unless that window is its parent, and goes when it is gone
// (cmd/fleetdeck, owner.go).
//
// On a stand it also hands on the stand's socket (standIsolation): a panel
// finds the fleet daemon by uid, not by HOME, and -stand-socket is the only
// thing that keeps it off the real one. The keeper starts every panel with
// these arguments -- the restart after an update's swap too -- so none is
// started without it.
//
// It hands on the port too, the port of the URL the window looks at
// (panelPort), so the panel listens where the window looks rather than on
// server.port; and a dev app's copy of the operator's config (devapp.go).
func panelArgs(window int, standSocket string, port int, configPath string) []string {
	args := []string{"--owner-pid", strconv.Itoa(window)}
	if port != 0 {
		args = append(args, "--port", strconv.Itoa(port))
	}
	if standSocket != "" {
		args = append(args, "--stand-socket", standSocket)
	}
	if configPath != "" {
		args = append(args, "--config", configPath)
	}
	return args
}

// standSocketEnv names a stand's daemon socket for a window run on a stand.
// An environment variable rather than a flag, because a window is also started
// by another window -- an update's new window, by the one it replaces, which
// may be a version that knows nothing of stands -- and the environment is what
// passes through every such start untouched.
const standSocketEnv = "FLEETDECK_STAND_SOCKET"

// standIsolation is the stand socket this window hands its panels, "" when it
// is not on a stand, and an error when it is on one that names no socket: a
// variable templated from nothing must not become a panel that finds the real
// daemon, as an empty -stand-socket is refused by the panel itself
// (cmd/fleetdeck, checkStandSocket).
func standIsolation(lookup func(string) (string, bool)) (string, error) {
	socket, set := lookup(standSocketEnv)
	if !set {
		return "", nil
	}
	if strings.TrimSpace(socket) == "" {
		return "", fmt.Errorf("%s is set but empty: this window is on a stand that names no daemon socket, and a panel started without one would find the real fleet daemon; refusing to start", standSocketEnv)
	}
	return socket, nil
}

// How long a panel the window started has to answer. The window shows its
// starting page for as long as it waits, and a panel that answers sooner is not
// kept waiting, so a long ceiling costs a fast start nothing; a short one fails
// a slow start that would have answered.
//
// Measured on 2026-09-11 on the operator's kind of machine, with the fleet
// running: ten separately built panels, each run for the first time, answered
// at the second poll, 107-110 ms. The deadline was that three times over,
// 330 ms. On 2026-09-14 on GitHub's macos-26 runner the window's panel did not
// answer within 330 ms three runs of three, each right after the window's
// tests, and logged nothing; how long it would have taken is not known, the
// keeper stopped it. Measured there since, the keeper logging the time to
// answer (runs 34852671968 and 34854756877): 104-110 ms before the tests, 254
// ms at the moment they ended, 103-106 ms after, and 102-107 ms while they ran;
// a panel started by a script with no window, on fresh runners, 32-104 ms.
// The load under which 330 ms was missed was not caught again, so the ceiling
// is not three times a worst case: it is a choice, 3 s, well past every start
// measured and still short enough that a panel which will not start is said
// so soon. Not measured: a start straight after login with nothing in the
// disk cache.
const panelStartTimeout = 3 * time.Second

// launchdThrottle is what launchd's ThrottleInterval defaults to: the launch
// agent the window replaces did not start the panel again sooner than this
// after it last started, and the keeper does not either -- a panel that dies
// within it is reported, not restarted.
const launchdThrottle = 10 * time.Second

// takenPanelPoll is how often a panel the window did not start -- one from a
// launch agent, a terminal, another window still running -- is checked for
// being gone.
const takenPanelPoll = 2 * time.Second

// waitShownAfter: any wait longer than this is shown to the person, with the
// time it has taken so far.
const waitShownAfter = 2 * time.Second

// ownPage is one of the window's own pages: what the native state screen over
// the window's wall says (panelstate_darwin.h) while no screen of the panel's
// is up. State names which; the rest are its particulars. The words are the
// Swift layer's, in the window's language
// (macos/Sources/FleetdeckCore/PanelScreens.swift). nil is no page of the
// window's.
type ownPage struct {
	State string `json:"state"`
	URL   string `json:"url"`
	// Detail is whose panel is being replaced, for ownReplacing, why the
	// start failed, for ownFailed, and why the installed app did not open,
	// for ownStaged.
	Detail string `json:"detail,omitempty"`
	// Asked: a person asked for the replacement, from the notice about a panel
	// of another build (foreign.go).
	Asked bool `json:"asked,omitempty"`
	// LogTail is what the panel last wrote, LogPath its whole log, for ownFailed.
	LogTail string `json:"logTail,omitempty"`
	LogPath string `json:"logPath,omitempty"`
	// WaitedMs is how long the window waited after its first try, for ownNotLoaded.
	WaitedMs int64 `json:"waitedMs,omitempty"`
	// ShownAfterMs: past this the starting screens count the seconds.
	ShownAfterMs int64 `json:"shownAfterMs,omitempty"`
	// Language is ui.language from the operator's config as the page is put
	// up, "" to follow the system: the panel that would say it is not there.
	Language string `json:"language,omitempty"`
	// Installed is the installed app beside the staging directory, for ownStaged.
	Installed string `json:"installed,omitempty"`
}

// String is what the page is of, as the window's log names it; "" for none.
func (p *ownPage) String() string {
	if p == nil {
		return ""
	}
	return p.State
}

// uiLanguage is ui.language in the config at path, "" -- the system's -- when
// it names none or cannot be read: a config the panel refused to start on is
// one of the reasons a page of the window's is up.
func uiLanguage(path string) string {
	cfg, err := appconfig.Load(path)
	if err != nil {
		return ""
	}
	return cfg.UI.Language
}

// What an ownPage is of. The names are a contract with the Swift layer
// (PanelScreens.swift); panelstate_darwin_test.go holds both sides.
const (
	// ownStarting: a panel the window started has not answered yet.
	ownStarting = "starting"
	// ownTakingOver: the window an update started is taking the panel over.
	ownTakingOver = "takingOver"
	// ownReplacing: a panel is being stopped for the window to start its own.
	ownReplacing = "replacing"
	// ownFailed: the keeper's panel did not start; it offers to start it again.
	ownFailed = "failed"
	// ownNotLoaded: the panel runs and did not answer the window's request for
	// what it shows -- a fleet's board, the start screen; it offers to ask
	// again.
	ownNotLoaded = "pageFailed"
	// ownStaged: the window was started from an update's staging directory
	// and could not open the installed app (staged.go).
	ownStaged = "staged"
)

// screen is what the window shows for each thing the keeper reports, and for
// each answer of the panel's to what the window asked of it (boardopen.go). It
// is driven from the UI thread only.
//
// An ask is a request, not a screen. Until 2026-09-14 the window took the
// panel's first answer as its page shown; an update restarts its panel a
// moment after that first answer, and the page was cut off while it loaded.
// The window has no web view since phase 5c: what it shows is asked of the
// panel's API (askBoard, askStart), and a screen is up only once the panel
// has answered for it. Until it has, the window asks again: when a panel
// answers again, and shortly after an ask nothing answered.
type screen struct {
	url     string
	logPath string
	// href is the address the window last asked for and was answered at, ""
	// for its own URL.
	href string
	// showing: a screen of the panel's -- a fleet's board, the start screen,
	// the wizard -- is up, by the panel's answer.
	showing bool
	// asked: what the window shows is asked of the panel, and not answered
	// yet. askedAt is the first ask in a row, tries how many in a row.
	asked   bool
	askedAt time.Time
	tries   int
	// answering: a panel answers, as the keeper last reported.
	answering bool
	// startingUp: the starting page is on screen.
	startingUp bool
	// takingOver: this window was started by an update to take the panel over
	// from the previous version, rather than because nothing answered. Until
	// handed, the handover is still restarting the panel, and nothing is
	// asked of it.
	takingOver bool
	handed     bool
	now        func() time.Time
}

// pagePanel is what a native side panel says through pageLoadedBindingName
// once it is drawn (spec 6.6), as the panel's page once said it loaded: the
// window sends it the theme, the glass and the fold from then on.
const (
	pageLoadedBindingName = "fleetdeckPageLoaded"
	pagePanel             = "panel"
)

// How many times in a row the panel is asked before the window says it did
// not answer, and the pause after an ask that nothing answered: long enough
// that the tries are not spent within milliseconds on a panel not listening
// for a moment.
const (
	askTries          = 3
	askAgainAfterMiss = 250 * time.Millisecond
)

// on returns what to do for e: ask the panel for what the window shows, or
// put up a page of the window's own, or -- both zero -- nothing.
func (s *screen) on(e supervisor.Event) (ask bool, page *ownPage) {
	switch e.State {
	case supervisor.Answering:
		s.answering = true
		if s.showing || (s.takingOver && !s.handed) {
			return false, nil
		}
		s.tries = 0
		return s.ask(), nil
	case supervisor.Starting:
		s.answering = false
		if s.showing {
			// A restart after a crash: the native surfaces say they are
			// offline and reconnect by themselves, keeping what the person
			// had open. Covering them with a page of the window's would lose
			// that.
			return false, nil
		}
		if s.startingUp {
			// Already up, counting: the handover's second start, or a panel
			// that died before it answered.
			return false, nil
		}
		s.asked, s.startingUp = false, true
		state := ownStarting
		if s.takingOver {
			state = ownTakingOver
		}
		return false, &ownPage{State: state, URL: s.url, ShownAfterMs: waitShownAfter.Milliseconds()}
	case supervisor.Replacing:
		// Covers the panel's screens too: they belong to the panel being
		// stopped, and would only go offline under the person.
		s.answering = false
		s.cover()
		return false, &ownPage{State: ownReplacing, URL: s.url, Detail: e.Detail, Asked: e.Asked}
	case supervisor.Failed:
		s.answering = false
		s.cover()
		return false, failedPage(s.url, e, s.logPath)
	}
	return false, nil
}

// failedPage says why the panel is not there, with what the panel itself last
// wrote and where its whole log is, and offers to start it again.
func failedPage(url string, e supervisor.Event, logPath string) *ownPage {
	why := ""
	if e.Err != nil {
		why = e.Err.Error()
	}
	return &ownPage{State: ownFailed, URL: url, Detail: why, LogTail: e.LogTail, LogPath: logPath}
}

// ask is the panel asked, counted.
func (s *screen) ask() bool {
	s.startingUp = false
	if !s.asked || s.tries == 0 {
		s.askedAt = s.time()
	}
	s.showing, s.asked = false, true
	s.tries++
	return true
}

// time is now, by the screen's clock.
func (s *screen) time() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

// cover is one of the window's own pages going up.
func (s *screen) cover() {
	s.startingUp, s.showing, s.asked = false, false, false
}

// reopen is the panel asked by a person or by a screen of the window's,
// rather than by the keeper: counted afresh.
func (s *screen) reopen() {
	s.tries = 0
	s.ask()
}

// reload is a person's reload of the window -- Cmd+R, Reload in the menu --
// with no fleet's board up. It says whether to ask: the panel is asked again,
// as a first try, only where the screen would ask it itself -- a panel
// answering and no handover still restarting it. Over the window's own pages
// it does nothing: the starting page is replaced when the panel answers, the
// handover page when the handover is done, and the keeper's failure page has
// its own button to start the panel, which a reload should not become a
// second way to press. The page saying the panel did not answer is shown with
// a panel answering, and a reload asks again there, as its button does.
func (s *screen) reload() bool {
	if !s.answering || (s.takingOver && !s.handed) {
		return false
	}
	s.reopen()
	return true
}

// goTo is the window sent to target by itself or by a screen -- a switch of
// fleet, a fleet chosen on the start screen, the wizard -- rather than by the
// keeper: asked for as a first try, and asked for there again from now on.
func (s *screen) goTo(target string) {
	s.href = target
	s.reopen()
}

// boardShown is the panel answering for what the window asked at target
// (boardopen.go): a fleet's board, the start screen or the wizard is up.
func (s *screen) boardShown(target string) {
	s.startingUp = false
	s.showing, s.asked, s.tries = true, false, 0
	s.href = target
}

// boardUnanswered is nothing answering when the panel was asked: asked again
// after askAgainAfterMiss, askTries times in a row in all, and then a page
// saying so, with a button to ask again.
func (s *screen) boardUnanswered() (askAgain bool, page *ownPage) {
	if !s.asked {
		return false, nil
	}
	if s.tries < askTries {
		return true, nil
	}
	waited := s.time().Sub(s.askedAt)
	s.cover()
	return false, &ownPage{State: ownNotLoaded, URL: s.target(), WaitedMs: waited.Milliseconds()}
}

// target is the address the window asks for: where it was last answered,
// and the window's own URL until it has been.
func (s *screen) target() string {
	if s.href != "" {
		return s.href
	}
	return s.url
}

// handedOver is the handover this window was started for being done. It says
// whether to ask: the panel is asked now if one answers, and otherwise when
// one does.
func (s *screen) handedOver() bool {
	s.handed = true
	if !s.answering || s.showing {
		return false
	}
	s.tries = 0
	return s.ask()
}
