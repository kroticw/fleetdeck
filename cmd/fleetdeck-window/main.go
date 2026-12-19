//go:build darwin

// Command fleetdeck-window is the fleetdeck app: a native window around the
// panel, and the panel's owner.
//
// Owner is new. Until 2026-09-11 this command owned only itself: the panel ran
// as a separate process, started at login by a launch agent `fleetdeck init`
// installed, and the window never started, stopped or restarted it -- it only
// opened a window on the URL the panel already answered on, the way a browser
// tab does. The operator revoked that contract on 2026-09-11: the app is to
// need no terminal and no ritual. So the app bundle carries the panel, beside
// this binary in Contents/MacOS, and the window starts it. What the window
// owns now:
//
//   - starting the panel when nothing answers at its URL, and starting it
//     again when it dies, the way launchd's KeepAlive did for the agent -- and,
//     like launchd, not over and over when it dies at once (see
//     internal/supervisor's Keeper);
//   - saying so in the window, with the end of the panel's log, when the panel
//     will not start, and starting it again when asked.
//
// The panel lives exactly as long as the window -- the operator's rule, later
// the same day, 2026-09-11: "with fleetdeck the panel goes out, with its start
// it starts". The first version of this command let the panel outlive the
// window, and a panel an earlier window left behind was how a new window came
// to show an old build. Now the window starts its panel with its own PID as
// the owner, and the panel goes when the window's process does, however it
// went: quit, crash, SIGKILL (cmd/fleetdeck, owner.go). Hiding the window --
// the red button -- is not the window going: the process runs on, and so does
// the panel. A panel a window left behind that still answers is replaced; a
// panel started from a terminal, or anything that is not a fleetdeck panel,
// is used as it is (see internal/supervisor's Keeper) -- and, when it is not
// this window's build, named over its page (foreign.go).
//
// The window is AppKit and SwiftUI from the Swift layer under macos/, linked
// through cgo, and nothing else: every screen in it is drawn natively and
// reads the panel's API itself. Since phase 5c it has no web view at all --
// no WebKit, no bundled browser runtime, no frontend dependency chain; it
// links only against system frameworks. The window started on
// github.com/webview/webview_go; Board.swift makes the app and the window as
// its Cocoa engine did. The wrapper stays deliberately thin -- the panel's
// keeping lives in internal/supervisor, with no cgo.
//
// The //go:build darwin above is load-bearing, not decoration: this project's
// own CI runs a ubuntu-latest leg too, and this package's cgo links AppKit
// and the Swift layer, none of which that runner has, nor has any
// reason to, since the panel itself is darwin-only (spec section 1). With the
// tag, the package has no buildable files at all outside darwin, and the
// standard toolchain treats that as "nothing to build here", not an error, so
// `go build ./...`/`govulncheck ./...` there pass over it.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	appconfig "github.com/kroticw/fleetdeck/internal/config"
	"github.com/kroticw/fleetdeck/internal/supervisor"
)

// defaultURL matches cmd/fleetdeck-status's own default (see its FLEETDECK_ENDPOINT
// handling) rather than reading internal/config: the window has exactly one thing to
// know -- where the panel answers -- and pulling in the whole config package to learn
// a port would be a second way to fail the config file can never affect the panel
// itself failing to load.
const defaultURL = "http://127.0.0.1:7777/"

func main() {
	// Whether this is a dev app is the build's to say, and is needed before the
	// plan is made: the dev app's own log is opened, and -url's default chosen,
	// before the flags are parsed.
	dev := isDevBuild()
	if dev {
		openDevWindowLog()
	}
	var shareSessions bool
	if dev {
		flag.BoolVar(&shareSessions, "share-sessions", false, "connect to the installed panel's Codex sessions")
	}
	url := flag.String("url", startURL(dev, devURL), "URL the panel answers on")
	handover := flag.String("handover", "", "set by an update: the handover file of the window taking the panel over")
	toldCanonical := flag.String("canonical", "", "set by an update: the installed app bundle this window replaces")
	toldHandoverTimeout := flag.Duration(handoverTimeoutFlag, 0, "set by an update: how long the window that started this one gives the handover, from this window's start")
	flag.Parse()
	// Milliseconds in the window's log: a handover and the panel asked for
	// what the window shows all happen within one second, and whole seconds tell nothing
	// of which came first or how long each took.
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	// Each step of the start, timed from the process's own start (startupsteps.go).
	startupStep := startupSteps()
	startupStep("started")
	// For a window started by an update, the window that started it.
	oldWindow := os.Getppid()

	exe, err := os.Executable()
	if err != nil {
		log.Fatalf("fleetdeck-window: locate own binary: %v", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		log.Fatalf("fleetdeck-window: locate home directory: %v", err)
	}
	// What a panic anywhere in the window says and where it is kept, before
	// the first goroutine starts (panicexit.go).
	panics = panicExit{logf: log.Printf, exit: os.Exit, file: panicLogPath(home, dev), build: ownBuild(), exe: exe, now: time.Now}
	// A stand's socket, when this window runs on a stand, handed to every panel
	// it starts; a stand that names none is refused before anything starts.
	standSocket, err := standIsolation(os.LookupEnv)
	if err != nil {
		log.Fatalf("fleetdeck-window: %v", err)
	}
	// What a stand sets and a person's window never has (standsettings.go).
	stand, err := standSettingsFrom(standSocket, os.LookupEnv)
	if err != nil {
		log.Fatalf("fleetdeck-window: %v", err)
	}
	// What the window works out before anything of it is made -- its panel's
	// keeper, logs, widths, title, how it updates -- taken as it is
	// (startplan.go). A dev app shares the board and Claude daemon and
	// optionally connects to the same Codex runtimes (devapp.go).
	plan, err := planStart(startInput{
		dev:            dev,
		url:            *url,
		exe:            exe,
		home:           home,
		handover:       *handover,
		canonical:      *toldCanonical,
		standSocket:    standSocket,
		pid:            os.Getpid(),
		operatorConfig: appconfig.DefaultPath(),
		shareSessions:  shareSessions,
		startTimeout:   stand.startTimeout(),
		env:            os.Environ(),
	})
	if err != nil {
		log.Fatalf("fleetdeck-window: %v", err)
	}
	if plan.way.dev {
		log.Printf("fleetdeck-window: a dev app on %s; its panel is started with %q", *url, plan.keeper.Args)
	}
	for _, note := range plan.notes {
		log.Printf("fleetdeck-window: %s", note)
	}
	// A stand's and a dev app's panel widths stay out of the operator's app's
	// defaults.
	useWidthsSuite(plan.widthsSuite)

	// A window in an update's staging directory opens the installed app and
	// goes, before it has a window to flash (staged.go).
	where := whereToRun(exe, *handover, func(p string) bool {
		_, err := os.Stat(p)
		return err == nil
	})
	if where.action == runElsewhere {
		log.Printf("fleetdeck-window: started from %s, in an update's staging directory; opening the installed app at %s instead", where.staged, where.installed)
		if where.err = goToInstalled(where); where.err == nil {
			return
		}
		log.Printf("fleetdeck-window: %v", where.err)
		where.action = runRefused
	}

	width, height := stand.size()
	if stand != (standSettings{}) {
		log.Printf("fleetdeck-window: on this stand: the panel has %s to answer, the window is %dx%d, appearance %q, full screen %v, panels folded %q",
			stand.startTimeout(), width, height, stand.appearance, stand.fullScreen, stand.fold)
	}

	// The keeper's word waits in keeperEvents until the window can act on it:
	// the keeper is made before the window, and nothing it says may be lost
	// to that.
	keeperEvents := supervisor.NewKeeperEvents()
	keeper := plan.keeper
	keeper.OnEvent = keeperEvents.Push
	// A panel this window did not start, of another build than the window's,
	// is used as it is and named over its page (foreign.go).
	own := ownBuild()
	// Asked again at a press, about the panel on the port by then.
	keeper.MayReplace = mayReplace(own, *url, home)
	kept := &keeperRun{k: keeper}

	// A window started by an update takes the panel over now, before anything
	// of its window is made; what the handover comes to for the window waits in
	// gate until the window is (handoverstart.go).
	gate := &windowGate{}
	if *handover != "" {
		// Its Events are set by keeperEvents.Take: every keeper event from
		// when it starts, whether or not this window is reading them yet.
		tk := &supervisor.Takeover{
			URL:         *url,
			Handover:    supervisor.Handover{Path: *handover},
			Staged:      bundleOf(exe),
			Canonical:   *toldCanonical,
			Revision:    ownRevision(),
			Keeper:      keeper,
			StartKeeper: kept.start,
			// The bundle swapped out is forgotten by LaunchServices and then
			// removed, once the old window's update has let go of the lock
			// (docs/engineering/window-and-panel.md).
			Registry: supervisor.LaunchServices{Lsregister: supervisor.LsregisterPath},
			LockPath: updateLockPath(*toldCanonical),
			// The old window started this one, so it is this process's parent
			// until it exits, and then this process is handed to launchd: the
			// parent changing is the old window gone, with no PID to be reused.
			// Works with an old window of any version, which says nothing of
			// itself in the handover.
			OldWindowGone: func() bool { return os.Getppid() != oldWindow },
			// And the moment it exits is told, so the bundle goes then rather
			// than at the next try past the close watch.
			OldWindowQuit: exitOf(oldWindow, func() bool { return os.Getppid() == oldWindow }),
			Logf:          func(format string, args ...any) { log.Printf("fleetdeck-window: "+format, args...) },
		}
		// Every start of the keeper held inside the old window's deadline: the
		// keeper's own ceiling is longer than a v0.10.0 window's whole handover.
		tk.Deadline = handoverDeadline(*toldHandoverTimeout)
		keeper.StartLimitsNow = func() supervisor.StartLimits { return tk.StartLimits(keeper.StartTimeout) }
		log.Printf("fleetdeck-window: taking the panel over by %s, the old window's deadline", tk.Deadline.Format("15:04:05.000"))
		// A failure before the window is made ends the process: no window is
		// shown for a handover that did not happen.
		startHandover(keeperEvents, tk, gate, kept.stop, func() { os.Exit(1) })
	}

	w := newBoard()
	startupStep("the window is made")
	defer w.Destroy()
	// Deferred after Destroy, so it runs first: a panic on the main thread is
	// kept and ends the process, rather than hanging in Destroy (panicexit.go).
	defer panics.in("on the main thread").guard()
	w.SetTitle(plan.title)
	w.SetSize(width, height)
	hostOnStand, hostStandOpen = standSocket != "", stand.open
	standFullScreenOn = stand.fullScreen
	standFold = stand.fold
	if stand.appearance != "" {
		standAppearance = stand.appearance
		applyAppearance("auto")
	}

	// Both calls need the native window, which is already valid here --
	// confirmed by timing, not assumed: SetTitle/SetSize above already rely
	// on the same fact. installMenu is what makes Cmd+X/C/V/A/Z (and Cmd+Q)
	// do anything at all; see menu_darwin.c for why. installCloseToHide
	// makes the red button hide the window rather than quit: the process runs
	// on, and with it the panel it owns -- hiding is not the window going.
	installMenu(plan.title)
	installCloseToHide(w.Window())

	if where.action == runRefused {
		log.Printf("fleetdeck-window: started from %s, in an update's staging directory, with no installed app to open at %s; starting no panel", where.staged, where.installed)
		// The frame only for its state screen: no panel, no surfaces.
		f := installFrame(w.Window())
		f.setMode(currentGlassMode())
		raw, _ := json.Marshal(stagedPage(where))
		f.showState(string(raw))
		w.Run()
		return
	}

	scr := &screen{url: *url, logPath: keeper.LogPath, takingOver: *handover != "", now: time.Now}
	// The window taken to an address: a fleet's board, the start screen or
	// the wizard, asked of the panel and drawn natively (boardopen.go). Its
	// answers are taken on the UI thread, once the frame below is made.
	var glass *glassWindow
	var show func(ask bool, page *ownPage)
	askClient := &http.Client{Timeout: boardAskTimeout}
	opener := &boardOpener{
		panelURL: *url,
		ask: func(fleet string) (string, boardAnswer) {
			return askBoard(context.Background(), askClient, *url, fleet, boardAskTimeout)
		},
		askStart: func() boardAnswer { return askStart(context.Background(), askClient, *url) },
		dispatch: w.Dispatch,
	}
	opener.answered = func(target, fleet string, a boardAnswer) {
		since := ""
		if scr.asked {
			since = fmt.Sprintf(", %s after it was asked for", time.Since(scr.askedAt).Round(time.Millisecond))
		}
		// scripts/ci-window-stand.sh waits for the line of the board found.
		log.Printf("fleetdeck-window: asked for the board at %s, the panel answers with %s%s", target, a, since)
		switch a {
		case boardFound:
			scr.boardShown(target)
			glass.boardUp(fleet)
		case startFound:
			scr.boardShown(target)
			glass.startUp(target)
		case wizardFound:
			scr.boardShown(target)
			glass.wizardUp(target, fleet)
		case boardNone, boardUnreachable:
			again, page := scr.boardUnanswered()
			if again {
				// Asked again shortly, unless something else was asked for
				// or put up meanwhile.
				asks := opener.asks
				time.AfterFunc(askAgainAfterMiss, func() {
					w.Dispatch(func() {
						if opener.asks == asks && scr.asked {
							show(scr.ask(), nil)
						}
					})
				})
			}
			show(false, page)
		}
	}
	// goTo is the window sent to an address by itself or by a screen, rather
	// than by the keeper.
	goTo := func(target string) {
		scr.goTo(target)
		log.Printf("fleetdeck-window: asked for %s", target)
		opener.open(target)
	}
	// The glass frame on the window's wall (glasswindow.go): the panels, the
	// native board and the capsules, up while the panel answers for a fleet's
	// board; the start screen, the wizard and the window's own pages otherwise.
	glass = newGlassWindow(w, *url, func() {
		if !scr.reload() {
			log.Printf("fleetdeck-window: a reload over the window's own page asks for nothing")
			return
		}
		log.Printf("fleetdeck-window: asked the panel again at %s", scr.target())
		opener.open(scr.target())
	}, goTo)
	startupStep("the glass frame is made")
	// show does what the screen says, on the UI thread.
	show = func(ask bool, page *ownPage) {
		switch {
		case ask:
			log.Printf("fleetdeck-window: asked the panel at %s (try %d)", scr.target(), scr.tries)
			opener.open(scr.target())
		case page != nil:
			// In the log by its state: a page of the window's put up that
			// never draws looks, from outside, like none.
			log.Printf("fleetdeck-window: put up the window's page %q", page.State)
			// A page of the window's own is no board: the frame goes, and an
			// answer about one still to come is not wanted.
			opener.drop()
			glass.boardShowsOwnPage()
			glass.showState(page)
		}
	}
	notices := &panelNotice{}
	handleKeeperEvent := func(e supervisor.Event) {
		log.Printf("fleetdeck-window: panel %s", describeEvent(e))
		// Worked out here, off the UI thread: it may read a launch agent's file.
		n := noticeFor(own, *url, e, home)
		w.Dispatch(func() {
			if notices.set(n) {
				if n != nil {
					log.Printf("fleetdeck-window: %s", n)
				} else {
					log.Printf("fleetdeck-window: the notice about the panel at %s is taken down: %s", *url, describeEvent(e))
				}
				glass.showNotice(n)
			}
			show(scr.on(e))
		})
	}
	// The keeper's word, in order, now that the window can act on it.
	go func() {
		defer panics.in("in the goroutine handing the keeper's events to the window").guard()
		keeperEvents.Run(context.Background(), handleKeeperEvent)
	}()

	// The panel asked again by a person or a screen, rather than the keeper:
	// at the address the window was last answered at, not its own URL -- a
	// reload over a fleet's screen stays on that fleet.
	reopen := func(asker string) {
		scr.reopen()
		log.Printf("fleetdeck-window: asked the panel again at %s, as %s asked", scr.target(), asker)
		opener.open(scr.target())
	}
	// The buttons of the window's own pages and of the notice
	// (panelstate_darwin.h), on the UI thread after the press has returned.
	// The replace press names the panel it was shown -- by the PID on the port
	// when the notice was drawn -- and is taken only for the notice shown now;
	// the keeper checks the port again before anything is stopped.
	setPanelStateEvents(func(m panelStateMessage, raw string) {
		w.Dispatch(func() {
			switch m.Action {
			case "":
				// The notice's word is the one record, short of a person
				// looking, that it reached the screen; a page's is a stand's.
				if line := panelStateReportLine(m, raw); line != "" && (hostOnStand || m.Report == "panelNotice") {
					log.Print(line)
				}
			case panelActionRetry:
				log.Printf("fleetdeck-window: starting the panel again, as the window's page asked")
				keeper.Retry()
			case panelActionReload:
				reopen("the window's page")
			case panelActionReplace:
				want, ok := replaceRequest(notices.current(), m.PID)
				if !ok {
					log.Printf("fleetdeck-window: a press to replace the panel at %s (pid %d) is not for the notice shown now; ignored", *url, m.PID)
					return
				}
				log.Printf("fleetdeck-window: replacing the panel at %s (pid %d), as asked from the notice", *url, m.PID)
				keeper.Replace(want)
			}
		})
	})
	// The start screen's word (startscreen_darwin.h), on the UI thread after
	// the press has returned: a fleet chosen is its board, opened as a switch
	// of fleet is; what it shows goes to a stand's log.
	setStartScreenEvents(func(m startScreenMessage, raw string) {
		w.Dispatch(func() {
			switch m.Action {
			case "":
				if hostOnStand && m.Report != "" {
					log.Print(startScreenReportPrefix + raw)
				}
			case startActionOpen:
				if m.Fleet == "" {
					return
				}
				log.Printf("fleetdeck-window: the start screen opens the fleet %q", m.Fleet)
				glass.run(glass.ctl.switchFleet(m.Fleet))
			}
		})
	})
	// The wizard's word (wizard_darwin.h), the same way: Open and Skip are the
	// fleet's board -- the panel's first for a wizard run for none, as the
	// wizard's page left for "/?fleet=" -- and what it shows goes to a
	// stand's log.
	setWizardEvents(func(m wizardMessage, raw string) {
		w.Dispatch(func() {
			switch m.Action {
			case "":
				if hostOnStand && m.Report != "" {
					log.Print(wizardReportPrefix + raw)
				}
			case wizardActionOpen:
				log.Printf("fleetdeck-window: the wizard opens the fleet %q", m.Fleet)
				glass.run(glass.ctl.switchFleet(m.Fleet))
			}
		})
	})
	// The update button is on screen only while there is something to update
	// to, and its appearing is the notice (watch.go). A build that cannot
	// update itself never finds anything to update to, so it shows no button;
	// why it cannot is in the log, and in the answer to the update binding
	// should anything call it anyway.
	canonical := plan.canonical
	// How this build updates is worked out beside the start, not in front of it:
	// ownTeamID asks codesign, a process of its own, and a window started by an
	// update has the old window's deadline to keep (handoverstart.go).
	updateWayOf := sync.OnceValue(func() way {
		asked := plan.way
		asked.teamID = ownTeamID(exe)
		how := updateWay(asked)
		startupStep("worked out how this build updates")
		if how.Refusal != "" {
			log.Printf("fleetdeck-window: this build cannot update itself: %s", how.Refusal)
		}
		return how
	})
	// Looking for a newer version runs beside the window for as long as it is
	// open, silent unless what it knows changes. A window started by a
	// handover looks too: it stays open as long as the one it replaced would
	// have, and the answer kept for the version before it does not apply.
	var watching atomic.Pointer[updateWatch]
	// watchOf is made once, by whichever comes first: the looking below, or a
	// press of Check for Updates… while this build is still working out how it
	// updates. nil when it cannot look.
	watchOf := sync.OnceValue(func() *updateWatch {
		how := updateWayOf()
		if how.Source == nil {
			return nil
		}
		markPath, err := askedMarkPath()
		if err != nil {
			log.Printf("fleetdeck-window: no home directory to keep the answer about a newer version in, so this window will not look for one: %v", err)
			return nil
		}
		watch := &updateWatch{
			source:   how.Source,
			running:  how.Running,
			markPath: markPath,
			tell:     glass.tellUpdate,
			now:      time.Now,
		}
		watching.Store(watch)
		return watch
	})
	go func() {
		defer panics.in("in the goroutine watching for an update").guard()
		if watch := watchOf(); watch != nil {
			watch.run(context.Background(), time.NewTicker(lookEvery).C)
		}
	}()
	// A native surface asks this as it loads -- the first time, and again after
	// every reload -- because it misses every report sent before it was there.
	// Asked before the watch has begun, the answer is nothing newer, which is
	// what the watch knows until its first look, and that look tells it.
	known := func() report {
		watch := watching.Load()
		if watch == nil {
			return report{Step: "none"}
		}
		return watch.known()
	}
	var updating atomic.Bool
	update := func() {
		// The panel takes no second press either, and the update itself holds
		// a lock for a second window or a terminal; this is the third guard,
		// for this window's own binding.
		if !updating.CompareAndSwap(false, true) {
			return
		}
		go func() {
			defer panics.in("in the goroutine running an update").guard()
			defer updating.Store(false)
			how := updateWayOf()
			if how.Refusal != "" {
				glass.tellUpdate(refusalProgress(how.Refusal))
				return
			}
			source := how.Source
			if watch := watchOf(); watch != nil {
				source = watch.heard(source)
			}
			runUpdate(glass.w, glass.tellUpdate, *url, canonical, source, kept)
		}()
	}
	// Check for Updates… in the app menu asks the releases page now (watch.go).
	// It asks nothing while an update runs, and one press at a time; a build
	// that cannot update itself says why, as the update binding does.
	var checking atomic.Bool
	setMenuCheckForUpdates(func() {
		if updating.Load() || !checking.CompareAndSwap(false, true) {
			return
		}
		go func() {
			defer panics.in("in the goroutine checking for an update").guard()
			defer checking.Store(false)
			if how := updateWayOf(); how.Refusal != "" {
				glass.tellUpdate(refusalProgress(how.Refusal))
				return
			}
			watch := watchOf()
			if watch == nil {
				glass.tellUpdate(report{Step: "check-failed", Reason: reasonOther, Detail: "there is no home directory to keep the answer in"})
				return
			}
			watch.checkNow(context.Background())
		}()
	})
	// The update button lives in the orchestrator's panel.
	glass.share(knownBindingName, func() (any, error) { return known(), nil })
	glass.share(updateBindingName, func() (any, error) {
		update()
		return nil, nil
	})

	// The window's wall is its ground until the keeper's first word, which
	// comes within one look at the URL. A window started by an update began taking the panel over before any of
	// this; any other starts its keeper now.
	if *handover == "" {
		kept.start()
	}
	// A bundle an earlier update swapped out and could not remove -- its new
	// window quit while the old one still ran out of it -- is removed now, beside
	// the start, unless an update runs or something still runs out of it
	// (supervisor.RetireLeftover, leftoverstart.go).
	if plan.retiresLeftover {
		go func() {
			defer panics.in("in the goroutine retiring a leftover bundle").guard()
			supervisor.RetireLeftover(context.Background(), canonical, updateLockPath(canonical),
				supervisor.LaunchServices{Lsregister: supervisor.LsregisterPath},
				func(format string, args ...any) { log.Printf("fleetdeck-window: "+format, args...) })
		}()
	}

	// The window is made: what a takeover begun before it held back for it goes
	// to the UI thread now, and runs as the window starts to run.
	gate.open(windowUI{
		dispatch: w.Dispatch,
		handedOver: func() {
			if scr.handedOver() {
				show(true, nil)
			}
		},
		terminate: w.Terminate,
	})

	w.Run()
	// The keeper stops here; the panel goes by itself once this process has
	// ended, having watched it. Waiting for the keeper keeps it from
	// dispatching onto a window already destroyed.
	kept.stop()
}

// updateLockPath is the update lock an update of canonical takes: beside the
// source tree for a build that has one, and otherwise beside the installed
// app, so that two windows of the same installed app cannot update it at once.
func updateLockPath(canonical string) string {
	root := treeDir
	if root == "" {
		root = canonical
	}
	path, err := supervisor.LockPath(root)
	if err != nil {
		return ""
	}
	return path
}

// runUpdate is one press of the update button: supervisor.Update over
// whichever source this build has, with each step handed to tell (the board's
// page and the orchestrator's panel, glassWindow.tellUpdate), and the window
// quitting once the new one has taken over.
func runUpdate(w AppWindow, tell func(report), url, canonical string, source supervisor.Source, kept *keeperRun) {
	say := func(p supervisor.Progress) { tell(progressReport(p, "")) }
	// The lock lives beside whatever this build updates from: a source tree
	// for a build that has one, and otherwise the installed app itself, so
	// that two windows of the same installed app cannot update it at once.
	lockRoot := treeDir
	if lockRoot == "" {
		lockRoot = canonical
	}
	lockPath, err := supervisor.LockPath(lockRoot)
	if err != nil {
		tell(resultProgress(err))
		return
	}
	var last string
	u := &supervisor.Update{
		Source:          source,
		Canonical:       canonical,
		LockPath:        lockPath,
		HandoverTimeout: handoverTimeout,
		Launch:          launchNewWindow(url),
		Pause:           kept.stop,
		Resume:          kept.start,
		Progress: func(p supervisor.Progress) {
			last = p.Step
			log.Printf("fleetdeck-window: update %s %s", p.Step, p.Detail)
			say(p)
		},
	}
	if err := u.Run(context.Background()); err != nil {
		log.Printf("fleetdeck-window: update: %v", err)
		tell(resultProgress(err))
		return
	}
	if last == "done" {
		// The new window has the panel and the canonical path; this one, and
		// the bundle it ran from, are the previous version.
		w.Dispatch(w.Terminate)
	}
}

// keeperRun starts and stops the keeper's Run: an update pauses it while the
// new window takes the panel over, and resumes it when that fails.
type keeperRun struct {
	k      *supervisor.Keeper
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

func (r *keeperRun) start() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	r.cancel, r.done = cancel, done
	go func() {
		defer panics.in("in the keeper's goroutine").guard()
		r.k.Run(ctx)
		close(done)
	}()
}

func (r *keeperRun) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel == nil {
		return
	}
	r.cancel()
	<-r.done
	r.cancel = nil
}

func describeEvent(e supervisor.Event) string {
	switch {
	case e.Err != nil:
		return fmt.Sprintf("%s: %v", e.State, e.Err)
	case e.Detail != "":
		return fmt.Sprintf("%s: %s", e.State, e.Detail)
	case e.PID != 0 && e.Took > 0:
		return fmt.Sprintf("%s (pid %d, started by this window, answered %s after it started)", e.State, e.PID, e.Took.Round(time.Millisecond))
	case e.PID != 0:
		return fmt.Sprintf("%s (pid %d, started by this window)", e.State, e.PID)
	default:
		return fmt.Sprintf("%s (not started by this window)", e.State)
	}
}
