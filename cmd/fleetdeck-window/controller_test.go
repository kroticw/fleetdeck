//go:build darwin

package main

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func started() *controller {
	c := newController("http://127.0.0.1:7777/", panelWidths{Orchestrator: 368, Sessions: 348}, glassModeGlass)
	c.resized(1512, 982, false)
	return c
}

// loadedFrame is a window whose board reported the panel and whose surfaces both loaded.
func loadedFrame() *controller {
	c := started()
	c.layout(1, "panel", "work")
	c.pageLoaded("orchestrator", "panel")
	c.pageLoaded("sessions", "panel")
	return c
}

// boardInsets is the board told its insets once the effects before it have
// been carried out; insetsMessage the message that then goes to the board.
func boardInsets() effect { return sendBoardInsets{} }

func insetsMessage(left, contentRight float64) []effect {
	return []effect{sendTo{Surface: "board", Message: map[string]any{"type": "insets", "top": 52.0, "left": left, "right": 0.0, "contentRight": contentRight}}}
}

// The insets go to the board as the frame is when they are sent, and not at
// all while the frame is down.
func TestTheBoardsInsetsAreThoseOfTheFrameAsItIsNow(t *testing.T) {
	c := started()
	if got := c.boardInsetsNow(); len(got) != 0 {
		t.Fatalf("before the frame is up: %#v, want nothing", got)
	}
	c.layout(1, "panel", "work")
	if got, want := c.boardInsetsNow(), insetsMessage(396, 358); !reflect.DeepEqual(got, want) {
		t.Fatalf("the frame up: %#v, want %#v", got, want)
	}
	// A window made narrower after the insets were asked for narrows the panels.
	c.resized(1000, 700, false)
	g := c.geometry()
	if got, want := c.boardInsetsNow(), insetsMessage(g.Board.Left, g.Board.ContentRight); !reflect.DeepEqual(got, want) || g.Board.Left == 396 {
		t.Fatalf("after the window narrowed the panels: %#v, want %#v", got, want)
	}
}

func TestAPageThatReportsTheCurrentVersionGetsItsSurfaces(t *testing.T) {
	got := started().layout(1, "panel", "work")
	want := []effect{
		createSurfaces{Fleet: "work", URL: "http://127.0.0.1:7777/?fleet=work", Glass: glassModeGlass, Gen: 1},
		applyGeometry{G: layoutFor(1512, 982, panelWidths{Orchestrator: 368, Sessions: 348})},
		boardInsets(),
		sendTo{Surface: "board", Message: map[string]any{"type": "glass", "glass": "glass"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("effects = %#v\nwant      %#v", got, want)
	}
}

// A window opened on a fleet's page -- the CI stand opens /?fleet=stand, since
// / is the start page -- gives its surfaces that fleet's page, not an address
// with the query twice.
func TestAWindowOpenedOnAFleetsPageGivesItsSurfacesTheirOwnAddress(t *testing.T) {
	c := newController("http://127.0.0.1:7791/?fleet=stand", panelWidths{Orchestrator: 368, Sessions: 348}, glassModeVibrancy)
	c.resized(1512, 982, false)
	got := c.layout(1, "panel", "stand")
	if len(got) == 0 || got[0] != (createSurfaces{Fleet: "stand", URL: "http://127.0.0.1:7791/?fleet=stand", Glass: glassModeVibrancy, Gen: 1}) {
		t.Fatalf("effects = %#v", got)
	}
}

func TestAPageOfAnUnknownVersionStaysOnePlainWebView(t *testing.T) {
	if got := started().layout(2, "panel", "work"); len(got) != 0 {
		t.Fatalf("effects = %#v, want none", got)
	}
}

func TestABoardPageThatIsNotAPanelTakesTheFrameDown(t *testing.T) {
	c := loadedFrame()
	if got := c.layout(1, "setup", ""); !reflect.DeepEqual(got, []effect{destroySurfaces{}}) {
		t.Fatalf("effects = %#v", got)
	}
	if got := c.layout(1, "setup", ""); len(got) != 0 {
		t.Fatalf("second time: %#v, want none", got)
	}
}

func TestNothingIsSentToASurfaceBeforeItSaysItLoaded(t *testing.T) {
	c := started()
	c.layout(1, "panel", "work")
	if got := c.theme("dark"); !reflect.DeepEqual(got, []effect{setAppearance{Choice: "dark"}}) {
		t.Fatalf("before the surfaces loaded: %#v, want only the window's appearance", got)
	}
	if got := c.pageLoaded("sessions", "loading"); len(got) != 0 {
		t.Fatalf("a document begun is not a page loaded: %#v", got)
	}
	got := c.pageLoaded("sessions", "panel")
	want := []effect{
		sendTo{Surface: "sessions", Message: map[string]any{"type": "theme", "choice": "dark"}},
		sendTo{Surface: "sessions", Message: map[string]any{"type": "glass", "glass": "glass"}},
		sendTo{Surface: "sessions", Message: map[string]any{"type": "folded", "folded": false}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("on load: %#v", got)
	}
}

func TestALeavingSurfaceGetsNothingUntilItLoadsAgain(t *testing.T) {
	c := loadedFrame()
	c.pageLoaded("sessions", "leaving")
	for _, e := range c.panel("sessions", true) {
		if msg, ok := e.(sendTo); ok && msg.Surface == "sessions" {
			t.Fatalf("sent to a leaving surface: %#v", msg)
		}
	}
}

// onClock puts c on a clock the test moves.
func onClock(c *controller) *time.Time {
	now := time.Date(2026, 9, 14, 15, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	return &now
}

// framedOnClock is a window whose board reported the panel, on a clock the test
// moves from the moment the surfaces were asked for.
func framedOnClock() (*controller, *time.Time) {
	c := started()
	clock := onClock(c)
	c.layout(1, "panel", "work")
	return c, clock
}

const surfacePage = "http://127.0.0.1:7777/?fleet=work"

// windowPage is the heading of the page of the window's own effects put up, ""
// for none.
func windowPage(effects []effect) string {
	for _, e := range effects {
		if p, ok := e.(showWindowPage); ok {
			return pageHeading(p.HTML)
		}
	}
	return ""
}

// The same rules as the board's (navscreen_test.go), for the surfaces: their
// web views start with the board's web content process, and a surface that
// gave up on its page at the old 531 ms would take the frame down over a
// panel that answers, as T-059 found for the board on the macos-15 runner.

func TestABrokenSurfaceIsAskedForAgainAfterAPauseAndThenTheWindowSaysSo(t *testing.T) {
	c, clock := framedOnClock()
	for try := 1; try < pageLoadTries; try++ {
		if got := c.pageLoaded("orchestrator", "broken"); len(got) != 0 {
			t.Fatalf("try %d: a broken page: %#v, want nothing yet", try, got)
		}
		brokenAt := *clock
		*clock = brokenAt.Add(100 * time.Millisecond)
		if got := c.tick(); len(got) != 0 {
			t.Fatalf("try %d: tick 100 ms after the broken page: %#v, want nothing yet", try, got)
		}
		*clock = brokenAt.Add(300 * time.Millisecond)
		if got := c.tick(); !reflect.DeepEqual(got, []effect{reloadSurface{Surface: "orchestrator"}}) {
			t.Fatalf("try %d: tick after the pause: %#v, want the orchestrator asked for again", try, got)
		}
	}
	c.pageLoaded("orchestrator", "broken")
	*clock = clock.Add(300 * time.Millisecond)
	got := c.tick()
	if len(got) == 0 || got[0] != (destroySurfaces{}) || windowPage(got) != "Страница панели не загрузилась" {
		t.Fatalf("after %d broken pages: %#v, want the frame down and the failure page", pageLoadTries, got)
	}
}

func TestASurfaceNavigationUnderWayIsNotAskedForAgain(t *testing.T) {
	c, clock := framedOnClock()
	start := *clock
	c.surfaceNavigated("sessions", navEvent{kind: navStarted, href: surfacePage})
	for clock.Sub(start)+pageLoadTick < navSilentWait {
		*clock = clock.Add(pageLoadTick)
		if got := c.tick(); len(got) != 0 {
			t.Fatalf("%s after the surfaces were asked for: %#v, want them left to start", clock.Sub(start), got)
		}
	}
	*clock = start.Add(navSilentWait)
	want := []effect{reloadSurface{Surface: "orchestrator"}, reloadSurface{Surface: "sessions"}}
	if got := c.tick(); !reflect.DeepEqual(got, want) {
		t.Fatalf("at navSilentWait: %#v, want both surfaces asked for again", got)
	}
}

func TestASurfaceNavigationThatFailsIsAskedForAgainAfterAPause(t *testing.T) {
	c, clock := framedOnClock()
	refused := navEvent{kind: navFailedProvisional, href: surfacePage, errDomain: "NSURLErrorDomain", errCode: -1004}
	for try := 1; try < pageLoadTries; try++ {
		if got := c.surfaceNavigated("sessions", refused); len(got) != 0 {
			t.Fatalf("try %d failed: %#v, want nothing yet", try, got)
		}
		failedAt := *clock
		*clock = failedAt.Add(100 * time.Millisecond)
		if got := c.tick(); len(got) != 0 {
			t.Fatalf("try %d: tick 100 ms after the failure: %#v, want nothing yet", try, got)
		}
		*clock = failedAt.Add(300 * time.Millisecond)
		if got := c.tick(); !reflect.DeepEqual(got, []effect{reloadSurface{Surface: "sessions"}}) {
			t.Fatalf("try %d: tick after the pause: %#v, want the sessions surface asked for again", try, got)
		}
	}
	got := c.surfaceNavigated("sessions", refused)
	if len(got) == 0 || got[0] != (destroySurfaces{}) || windowPage(got) != "Страница панели не загрузилась" {
		t.Fatalf("after %d failed navigations: %#v, want the frame down and the failure page", pageLoadTries, got)
	}
}

func TestACancelledOrInterruptedSurfaceNavigationIsNotAFailure(t *testing.T) {
	c, clock := framedOnClock()
	start := *clock
	c.surfaceNavigated("sessions", navEvent{kind: navFailedProvisional, errDomain: "NSURLErrorDomain", errCode: nsURLErrorCancelled})
	c.surfaceNavigated("sessions", navEvent{kind: navFailedProvisional, href: surfacePage, errDomain: "WebKitErrorDomain", errCode: webKitErrorFrameLoadInterrupted})
	*clock = start.Add(time.Second)
	if got := c.tick(); len(got) != 0 {
		t.Fatalf("a second after a replaced navigation: %#v, want nothing", got)
	}
}

func TestASlowlyCommittedSurfaceGetsItsLoadingWaitFromTheCommit(t *testing.T) {
	c, clock := framedOnClock()
	start := *clock
	*clock = start.Add(1200 * time.Millisecond)
	c.surfaceNavigated("sessions", navEvent{kind: navCommitted, href: surfacePage})
	c.surfaceNavigated("orchestrator", navEvent{kind: navCommitted, href: surfacePage})
	*clock = start.Add(1200*time.Millisecond + pageLoadingWait - pageLoadTick)
	if got := c.tick(); len(got) != 0 {
		t.Fatalf("short of pageLoadingWait after the commit: %#v, want the documents left to load", got)
	}
	*clock = start.Add(1200*time.Millisecond + pageLoadingWait)
	if got := c.tick(); len(got) != 2 {
		t.Fatalf("pageLoadingWait after the commit: %#v, want both surfaces asked for again", got)
	}
}

func TestASurfacesWordBeforeWebKitCommitsItsNavigationIsIgnored(t *testing.T) {
	c, _ := framedOnClock()
	c.surfaceNavigated("sessions", navEvent{kind: navStarted, href: surfacePage})
	if got := c.pageLoaded("sessions", "panel"); len(got) != 0 {
		t.Fatalf("the word of a document not yet committed: %#v, want it ignored", got)
	}
	c.surfaceNavigated("sessions", navEvent{kind: navCommitted, href: surfacePage})
	if got := c.pageLoaded("sessions", "panel"); len(got) == 0 {
		t.Fatal("the committed document saying it loaded gets nothing")
	}
}

// surfaceShown is the sessions surface's page loaded, as WebKit and the page say.
func surfaceShown(t *testing.T, c *controller) {
	t.Helper()
	c.surfaceNavigated("sessions", navEvent{kind: navCommitted, href: surfacePage})
	c.surfaceNavigated("sessions", navEvent{kind: navFinished, href: surfacePage})
	if got := c.pageLoaded("sessions", "panel"); len(got) == 0 {
		t.Fatal("the sessions surface's page is not taken as loaded")
	}
}

func TestASurfaceWhoseProcessGoesIsReloadedOnceAndThenTheWindowSaysSo(t *testing.T) {
	c, clock := framedOnClock()
	surfaceShown(t, c)
	if got := c.surfaceNavigated("sessions", navEvent{kind: navProcessGone}); !reflect.DeepEqual(got, []effect{reloadSurface{Surface: "sessions"}}) {
		t.Fatalf("the web content process gone under the shown surface: %#v, want it asked for again", got)
	}
	*clock = clock.Add(time.Second)
	surfaceShown(t, c)
	*clock = clock.Add(time.Second)
	got := c.surfaceNavigated("sessions", navEvent{kind: navProcessGone})
	if len(got) == 0 || got[0] != (destroySurfaces{}) || windowPage(got) != "Страница панели падает" {
		t.Fatalf("a second loss 1 s after the reload loaded: %#v, want the frame down and the page saying the page keeps falling", got)
	}
}

func TestASurfaceProcessLostLongAfterTheLastLossIsReloadedAgain(t *testing.T) {
	c, clock := framedOnClock()
	surfaceShown(t, c)
	c.surfaceNavigated("sessions", navEvent{kind: navProcessGone})
	surfaceShown(t, c)
	*clock = clock.Add(31 * time.Second)
	if got := c.surfaceNavigated("sessions", navEvent{kind: navProcessGone}); !reflect.DeepEqual(got, []effect{reloadSurface{Surface: "sessions"}}) {
		t.Fatalf("a loss 31 s after the reloaded page loaded: %#v, want it asked for again", got)
	}
}

func TestNoSurfaceIsWatchedWithoutAFrame(t *testing.T) {
	c := started()
	onClock(c)
	if got := c.surfaceNavigated("sessions", navEvent{kind: navProcessGone}); len(got) != 0 {
		t.Fatalf("a navigation event with no frame: %#v", got)
	}
	if got := c.tick(); len(got) != 0 {
		t.Fatalf("a tick with no frame: %#v", got)
	}
}

func TestTheTakeoverSequenceCreatesSurfacesOnce(t *testing.T) {
	c := started()
	creates := 0
	count := func(effects []effect) []effect {
		for _, e := range effects {
			if _, ok := e.(createSurfaces); ok {
				creates++
			}
		}
		return effects
	}
	// The new window's "taking over" page, then the staged panel answering while
	// the handover is not done: the window's own page both times, with no frame
	// up yet to take down.
	for i := 1; i <= 2; i++ {
		if got := count(c.boardShowsOwnPage()); len(got) != 0 {
			t.Fatalf("the window's own page %d before any panel page: %#v, want nothing", i, got)
		}
	}
	// Handed over: the board loads and reports, then loads again once the panel
	// is restarted from the canonical bundle.
	count(c.layout(1, "panel", "work"))
	again := count(c.layout(1, "panel", "work"))
	if creates != 1 {
		t.Fatalf("surfaces created %d times, want once", creates)
	}
	if len(again) == 0 || !reflect.DeepEqual(again[0], boardInsets()) {
		t.Fatalf("a repeated report must give the new board page its insets again: %#v", again)
	}
	// The next update replacing the panel under the frame: its page takes the
	// frame down once, and a second page of the window's finds nothing to take.
	if got := count(c.boardShowsOwnPage()); !reflect.DeepEqual(got, []effect{destroySurfaces{}}) {
		t.Fatalf("the window's own page over the frame: %#v, want the surfaces taken down", got)
	}
	if got := count(c.boardShowsOwnPage()); len(got) != 0 {
		t.Fatalf("a second own page: %#v, want nothing", got)
	}
	count(c.layout(1, "panel", "work"))
	if creates != 2 {
		t.Fatalf("the panel page after the update must bring the surfaces back once: created %d times", creates)
	}
	count(c.layout(1, "panel", "home"))
	if creates != 3 {
		t.Fatalf("another fleet must bring the surfaces back on it: created %d times", creates)
	}
}

func TestTheWindowsOwnPageTakesTheSurfacesDown(t *testing.T) {
	c := loadedFrame()
	if got := c.boardShowsOwnPage(); !reflect.DeepEqual(got, []effect{destroySurfaces{}}) {
		t.Fatalf("effects = %#v", got)
	}
	if got := c.boardShowsOwnPage(); len(got) != 0 {
		t.Fatalf("second time: %#v, want none", got)
	}
}

// A session opens in the window's own sheet over the board, from any surface
// and from the board too: the board page draws no session sheet in the window.
func TestOpeningASessionOpensTheNativeSheetOverTheBoard(t *testing.T) {
	c := loadedFrame()
	c.theme("dark")
	got := c.open("session", "", "abc12345")
	want := []effect{openSheet{Short: "abc12345", URL: "http://127.0.0.1:7777/?fleet=work", Theme: "dark", Gen: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("effects = %#v", got)
	}
	// The same session again keeps its terminal and takes the keys back.
	if got := c.open("session", "", "abc12345"); !reflect.DeepEqual(got, []effect{focusSurface{Surface: sheetSurface}}) {
		t.Fatalf("the same session again: %#v", got)
	}
	// Another session replaces it, under a name of its own.
	if got := c.open("session", "", "def67890"); len(got) != 1 || got[0].(openSheet).Gen != 2 || got[0].(openSheet).Short != "def67890" {
		t.Fatalf("another session: %#v", got)
	}
	if got := c.open("session", "", ""); len(got) != 0 {
		t.Fatalf("no session: %#v, want nothing", got)
	}
	if got := started().open("session", "", "abc12345"); len(got) != 0 {
		t.Fatalf("with the frame down: %#v, want nothing", got)
	}
}

// A card, a document or a domain opens in the board, and the session sheet
// over it goes first; with no sheet open there is nothing to close.
func TestOpeningACardClosesTheSessionSheet(t *testing.T) {
	c := loadedFrame()
	c.open("session", "", "abc12345")
	got := c.open("card", "/b/active/T-1.md", "")
	want := []effect{
		closeSheet{},
		sendTo{Surface: "board", Message: map[string]any{"type": "open", "kind": "card", "path": "/b/active/T-1.md"}},
		focusSurface{Surface: "board"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("effects = %#v", got)
	}
	if got := c.open("doc", "/d/x.md", ""); len(got) != 2 {
		t.Fatalf("with no sheet open: %#v, want the open and the focus only", got)
	}
}

// The sheet's ✕, and the board opening a sheet of its own, close it and give
// the board the keys; once closed, there is nothing more to close.
func TestTheSheetsCloseAndTheBoardsOwnSheetCloseIt(t *testing.T) {
	c := loadedFrame()
	if got := c.sheetClosed(); len(got) != 0 {
		t.Fatalf("no sheet open: %#v, want nothing", got)
	}
	c.open("session", "", "abc12345")
	if got, want := c.sheetClosed(), []effect{closeSheet{}, focusSurface{Surface: "board"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("effects = %#v", got)
	}
	if got := c.sheetClosed(); len(got) != 0 {
		t.Fatalf("closed twice: %#v, want nothing", got)
	}
	// Closed, the same session opens anew.
	if got := c.open("session", "", "abc12345"); len(got) != 1 {
		t.Fatalf("reopened: %#v", got)
	}
}

// The sheet is the window's: a reload of the board's page keeps it, and the
// theme reaches its terminal; a switch of fleet takes it down with the frame.
func TestTheSheetOutlivesABoardReloadAndNotAFleetSwitch(t *testing.T) {
	c := loadedFrame()
	c.open("session", "", "abc12345")
	for _, e := range c.layout(1, "panel", "work") {
		if _, ok := e.(closeSheet); ok {
			t.Fatalf("the board's page reloaded closed the sheet: %#v", e)
		}
	}
	if got := c.theme("light"); !reflect.DeepEqual(got[len(got)-1], sendTo{Surface: sheetSurface, Message: map[string]any{"type": "theme", "choice": "light"}}) {
		t.Fatalf("theme effects = %#v, want the sheet told last", got)
	}
	if got := c.switchFleet("home"); !reflect.DeepEqual(got[0], destroySurfaces{}) {
		t.Fatalf("switch = %#v", got)
	}
	if c.sheet != "" {
		t.Fatalf("after a fleet switch the sheet is still %q", c.sheet)
	}
	for _, e := range c.theme("dark") {
		if s, ok := e.(sendTo); ok && s.Surface == sheetSurface {
			t.Fatalf("a closed sheet was told the theme: %#v", e)
		}
	}
}

// The sheet has no page: a page's word under its name is nobody's.
func TestTheSheetsNameIsNoPagesSurface(t *testing.T) {
	c := loadedFrame()
	if _, ok := c.current(surfaceName(sheetSurface, c.generation)); ok {
		t.Fatal("the sheet's name was taken as a surface shown now")
	}
	if got := c.pageLoadedFrom(surfaceName(sheetSurface, c.generation), "panel"); len(got) != 0 {
		t.Fatalf("effects = %#v, want none", got)
	}
}

// A card's docked terminal: made natively on the board page's word, laid over
// the box the page keeps for it and attached while the page says so, and taken
// down when the page says the place is gone.
func TestTheDockFollowsTheBoardPagesWord(t *testing.T) {
	c := loadedFrame()
	c.theme("dark")
	box := rect{X: 420, Y: 360, W: 600, H: 280}
	got := c.dockTerminal(&dockReport{Short: "ab12cd34", Rect: box, Attached: true})
	want := []effect{
		openDock{Short: "ab12cd34", URL: "http://127.0.0.1:7777/?fleet=work", Theme: "dark", Gen: 1},
		placeDock{Rect: box, Attached: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("first report: %#v", got)
	}
	// The box moved: laid over it again, the same terminal.
	moved := rect{X: 700, Y: 120, W: 380, H: 500}
	if got := c.dockTerminal(&dockReport{Short: "ab12cd34", Rect: moved, Attached: true}); !reflect.DeepEqual(got, []effect{placeDock{Rect: moved, Attached: true}}) {
		t.Fatalf("moved: %#v", got)
	}
	// Folded, or not to be attached, or with no box: let go and hidden.
	for _, r := range []dockReport{
		{Short: "ab12cd34", Rect: moved, Attached: true, Folded: true},
		{Short: "ab12cd34", Rect: moved},
		{Short: "ab12cd34", Rect: rect{X: 700, Y: 120}, Attached: true},
	} {
		if got := c.dockTerminal(&r); !reflect.DeepEqual(got, []effect{placeDock{Rect: r.Rect, Attached: false}}) {
			t.Fatalf("%+v: %#v, want it let go", r, got)
		}
	}
	// Another session's place: a new dock of its own generation.
	if got := c.dockTerminal(&dockReport{Short: "codex:ef56", Rect: box, Attached: true}); len(got) != 2 || got[0].(openDock).Gen != 2 {
		t.Fatalf("another session: %#v", got)
	}
	if got := c.dockTerminal(nil); !reflect.DeepEqual(got, []effect{closeDock{}}) {
		t.Fatalf("gone: %#v", got)
	}
	if got := c.dockTerminal(nil); len(got) != 0 {
		t.Fatalf("gone twice: %#v, want nothing", got)
	}
	if got := started().dockTerminal(&dockReport{Short: "ab12cd34", Rect: box, Attached: true}); len(got) != 0 {
		t.Fatalf("with the frame down: %#v, want nothing", got)
	}
}

// The dock's terminal attached: the board's page is told, for its place; a
// word from a dock taken down is nobody's.
func TestTheDockSaysItAttachedToTheBoard(t *testing.T) {
	c := loadedFrame()
	if got := c.dockAttached("ab12cd34"); len(got) != 0 {
		t.Fatalf("no dock: %#v, want nothing", got)
	}
	c.dockTerminal(&dockReport{Short: "ab12cd34", Rect: rect{W: 10, H: 10}, Attached: true})
	want := []effect{sendTo{Surface: "board", Message: map[string]any{"type": "dockAttached", "short": "ab12cd34"}}}
	if got := c.dockAttached("ab12cd34"); !reflect.DeepEqual(got, want) {
		t.Fatalf("effects = %#v", got)
	}
	if got := c.dockAttached("other"); len(got) != 0 {
		t.Fatalf("another session's word: %#v, want nothing", got)
	}
}

// The dock is the board page's: the page loaded again or reloading takes it
// down, a fleet switch takes it down with the frame, and the theme reaches it
// while it is there.
func TestTheDockGoesWithTheBoardsPage(t *testing.T) {
	c := loadedFrame()
	report := &dockReport{Short: "ab12cd34", Rect: rect{W: 10, H: 10}, Attached: true}
	c.dockTerminal(report)
	if got := c.theme("light"); !reflect.DeepEqual(got[len(got)-1], sendTo{Surface: dockSurface, Message: map[string]any{"type": "theme", "choice": "light"}}) {
		t.Fatalf("theme effects = %#v, want the dock told last", got)
	}
	if got := c.layout(1, "panel", "work"); len(got) == 0 || !reflect.DeepEqual(got[0], closeDock{}) {
		t.Fatalf("the page loaded again: %#v, want the dock closed first", got)
	}
	c.dockTerminal(report)
	if got := c.reloadSurfaces(); len(got) == 0 || !reflect.DeepEqual(got[0], closeDock{}) {
		t.Fatalf("the page reloading: %#v, want the dock closed first", got)
	}
	c.dockTerminal(report)
	c.switchFleet("home")
	if c.dock != "" {
		t.Fatalf("after a fleet switch the dock is still %q", c.dock)
	}
	for _, e := range c.theme("dark") {
		if s, ok := e.(sendTo); ok && s.Surface == dockSurface {
			t.Fatalf("a closed dock was told the theme: %#v", e)
		}
	}
}

// The dock has no page: a page's word under its name is nobody's.
func TestTheDocksNameIsNoPagesSurface(t *testing.T) {
	c := loadedFrame()
	name := surfaceName(dockSurface, 1)
	if kind, gen, ok := parseSurfaceName(name); !ok || kind != dockSurface || gen != 1 {
		t.Fatalf("parseSurfaceName(%q) = %q %d %v", name, kind, gen, ok)
	}
	if _, ok := c.current(name); ok {
		t.Fatal("the dock's name was taken as a surface shown now")
	}
}

// A domain's window is drawn by the board over the whole window, whichever
// panel asked for it; its name rides in path.
func TestOpeningADomainFromASideSurfaceGoesToTheBoardAndFocusesIt(t *testing.T) {
	got := loadedFrame().open("domain", "VPN", "")
	want := []effect{
		sendTo{Surface: "board", Message: map[string]any{"type": "open", "kind": "domain", "path": "VPN"}},
		focusSurface{Surface: "board"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("effects = %#v", got)
	}
}

func TestThePinnedOrchestratorIsFocusedNotOpenedTwice(t *testing.T) {
	got := loadedFrame().open("orchestrator", "", "")
	want := []effect{
		focusSurface{Surface: "orchestrator"},
		sendTo{Surface: "orchestrator", Message: map[string]any{"type": "focusTerminal"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("effects = %#v", got)
	}
}

func TestSwitchingFleetNavigatesTheBoardAndDropsTheSurfaces(t *testing.T) {
	got := loadedFrame().switchFleet("home life")
	want := []effect{destroySurfaces{}, navigateBoard{URL: "http://127.0.0.1:7777/?fleet=home+life"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("effects = %#v", got)
	}
}

func TestASurfaceLinkElsewhereOnThePanelOpensInTheBoard(t *testing.T) {
	allow, got := loadedFrame().navigate("http://127.0.0.1:7777/setup.html", true)
	want := []effect{destroySurfaces{}, navigateBoard{URL: "http://127.0.0.1:7777/setup.html"}}
	if allow || !reflect.DeepEqual(got, want) {
		t.Fatalf("allow = %v, effects = %#v", allow, got)
	}
}

func TestASurfaceLinkToAnotherSiteOpensInTheBrowser(t *testing.T) {
	allow, got := loadedFrame().navigate("https://github.com/kroticw/fleetdeck/pull/1", true)
	if allow || !reflect.DeepEqual(got, []effect{openExternal{URL: "https://github.com/kroticw/fleetdeck/pull/1"}}) {
		t.Fatalf("allow = %v, effects = %#v", allow, got)
	}
}

func TestASurfaceLoadingItsOwnPageIsLetThrough(t *testing.T) {
	allow, got := loadedFrame().navigate("http://127.0.0.1:7777/?fleet=work", true)
	if !allow || len(got) != 0 {
		t.Fatalf("allow = %v, effects = %#v", allow, got)
	}
}

func TestFoldingSavesTheWidthsAndTellsTheSurface(t *testing.T) {
	c := loadedFrame()
	got := c.panel("sessions", true)
	w := panelWidths{Orchestrator: 368, Sessions: 348, SessionsFolded: true}
	want := []effect{
		saveWidths{W: w},
		applyGeometry{G: layoutFor(1512, 982, w)},
		boardInsets(),
		sendTo{Surface: "sessions", Message: map[string]any{"type": "folded", "folded": true}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("effects = %#v", got)
	}
	if got, want := c.boardInsetsNow(), insetsMessage(396, 58); !reflect.DeepEqual(got, want) {
		t.Fatalf("the board's insets once folded: %#v, want %#v", got, want)
	}
}

func TestDraggingAPanelsEdgeMovesTheFrameAndGivesTheBoardItsInsetsOnRelease(t *testing.T) {
	c := loadedFrame()
	start, ok := c.resizeStart("orchestrator")
	if !ok || start != 368 {
		t.Fatalf("resizeStart = %v, %v; want the panel's width", start, ok)
	}
	w := panelWidths{Orchestrator: 408, Sessions: 348}
	got := c.resizeTo("orchestrator", start, 40)
	if !reflect.DeepEqual(got, []effect{applyGeometry{G: layoutFor(1512, 982, w)}}) {
		t.Fatalf("during the drag: %#v; want only the frame laid out again", got)
	}
	got = c.resizeEnd()
	want := []effect{saveWidths{W: w}, boardInsets()}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("on release: %#v", got)
	}
	if got, want := c.boardInsetsNow(), insetsMessage(436, 358); !reflect.DeepEqual(got, want) {
		t.Fatalf("the board's insets on release: %#v, want %#v", got, want)
	}
	if got := c.resizeEnd(); len(got) != 0 {
		t.Fatalf("a release with no drag: %#v, want none", got)
	}
}

func TestAFoldedPanelHasNoEdgeToDrag(t *testing.T) {
	c := loadedFrame()
	c.panel("sessions", true)
	if _, ok := c.resizeStart("sessions"); ok {
		t.Fatal("a folded panel is the strip of marks and has no width to drag")
	}
	if got := c.resizeTo("sessions", 348, -40); len(got) != 0 {
		t.Fatalf("a drag on a folded panel: %#v, want none", got)
	}
}

func TestAThemeReportedByTheBoardReachesTheOthersAndTheWindow(t *testing.T) {
	got := loadedFrame().theme("dark")
	want := []effect{
		setAppearance{Choice: "dark"},
		sendTo{Surface: "orchestrator", Message: map[string]any{"type": "theme", "choice": "dark"}},
		sendTo{Surface: "sessions", Message: map[string]any{"type": "theme", "choice": "dark"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("effects = %#v", got)
	}
}

func TestReducedTransparencyRebuildsTheFrameAndTellsEverySurface(t *testing.T) {
	got := loadedFrame().glassChanged(glassModeOpaque)
	want := []effect{
		setFrameMode{Mode: glassModeOpaque},
		sendTo{Surface: "board", Message: map[string]any{"type": "glass", "glass": "opaque"}},
		sendTo{Surface: "orchestrator", Message: map[string]any{"type": "glass", "glass": "opaque"}},
		sendTo{Surface: "sessions", Message: map[string]any{"type": "glass", "glass": "opaque"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("effects = %#v", got)
	}
}

func TestACapsulePressBecomesAMessageToTheBoard(t *testing.T) {
	c := loadedFrame()
	cases := map[string]map[string]any{
		"limits":       {"type": "limits"},
		"limitSources": {"type": "limitSources"},
		"theme:light":  {"type": "setTheme", "choice": "light"},
		"theme:system": {"type": "setTheme", "choice": ""},
		"theme:dark":   {"type": "setTheme", "choice": "dark"},
	}
	for action, msg := range cases {
		if got := c.capsuleAction(action); !reflect.DeepEqual(got, []effect{sendTo{Surface: "board", Message: msg}}) {
			t.Fatalf("%s: effects = %#v", action, got)
		}
	}
	// The limits capsule says where it is: the menu opens under it (T-226).
	if got, want := c.capsuleAction("limits:221.5,42"), []effect{sendTo{Surface: "board", Message: map[string]any{"type": "limits", "left": 221.5, "top": 42.0}}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("limits with its place: effects = %#v", got)
	}
	// The update goes to the orchestrator's page: it asks about text unsent in
	// its terminal first, and shows the update's progress over it.
	if got, want := c.capsuleAction("update"), []effect{sendTo{Surface: "orchestrator", Message: map[string]any{"type": "update"}}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("update: effects = %#v", got)
	}
	for _, action := range []string{"theme:sepia", "tab:docs", "newCard", "nonsense"} {
		if got := c.capsuleAction(action); len(got) != 0 {
			t.Errorf("%s: effects = %#v, want none", action, got)
		}
	}
}

// The fleet's menu in the bar changes all three web views, as the page's own
// switch does in the window: another fleet, the start page with every fleet,
// or the start page's form for a new one. The fleet shown already is nothing.
func TestTheFleetsMenuSwitchesTheWholeWindow(t *testing.T) {
	cases := map[string]string{
		"fleet:home": "http://127.0.0.1:7777/?fleet=home",
		"fleets":     "http://127.0.0.1:7777/",
		"newFleet":   "http://127.0.0.1:7777/#new",
	}
	for action, url := range cases {
		c := loadedFrame()
		want := []effect{destroySurfaces{}, navigateBoard{URL: url}}
		if got := c.capsuleAction(action); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: effects = %#v\nwant %#v", action, got, want)
		}
		if c.framed {
			t.Errorf("%s: the frame is still up", action)
		}
	}
	if got := loadedFrame().capsuleAction("fleet:work"); len(got) != 0 {
		t.Fatalf("the fleet shown: %#v, want none", got)
	}
}

func toolbarEffects(effects []effect) []effect {
	var out []effect
	for _, e := range effects {
		if _, ok := e.(showToolbar); ok {
			out = append(out, e)
		}
	}
	return out
}

// v0.11.0's dev build on a stand: in full screen a pointer at the top of the
// screen brought the title bar's strip out over the capsule row, 66 pt tall with
// the toolbar and 32 without it. The toolbar only places the buttons out of
// full screen: it is hidden going in, whether or not the frame is up, and shown
// again coming out, before the buttons are measured.
func TestTheToolbarIsHiddenInFullScreenAndShownAgainOutOfIt(t *testing.T) {
	c := started()
	if got := toolbarEffects(c.resized(1440, 900, true)); !reflect.DeepEqual(got, []effect{showToolbar{Visible: false}}) {
		t.Fatalf("going into full screen: %#v, want the toolbar hidden", got)
	}
	if got := toolbarEffects(c.resized(1728, 1117, true)); len(got) != 0 {
		t.Fatalf("resized in full screen: %#v, want nothing of the toolbar", got)
	}
	if got := toolbarEffects(c.resized(1512, 982, false)); !reflect.DeepEqual(got, []effect{showToolbar{Visible: true}}) {
		t.Fatalf("coming out of full screen: %#v, want the toolbar shown", got)
	}
	if got := toolbarEffects(c.resized(1000, 700, false)); len(got) != 0 {
		t.Fatalf("resized out of full screen: %#v, want nothing of the toolbar", got)
	}
}

func TestFullScreenTellsTheOrchestratorSurfaceToDropTheButtonsRoom(t *testing.T) {
	got := loadedFrame().resized(1440, 900, true)
	if got[0] != (applyGeometry{G: layoutFor(1440, 900, panelWidths{Orchestrator: 368, Sessions: 348})}) {
		t.Fatalf("the frame is not laid out for the new size: %#v", got[0])
	}
	last := got[len(got)-1]
	if !reflect.DeepEqual(last, sendTo{Surface: "orchestrator", Message: map[string]any{"type": "fullscreen", "on": true}}) {
		t.Fatalf("effects = %#v", got)
	}
}

func TestTheCapsuleModelIsDrawnAsTheBoardGaveIt(t *testing.T) {
	model := []byte(`{"version":1}`)
	if got := loadedFrame().capsules(model); !reflect.DeepEqual(got, []effect{setCapsules{Model: model}}) {
		t.Fatalf("effects = %#v", got)
	}
}

// The window's policy is for the surface's page itself: a frame the page
// embeds navigates as the page's content does, and is not sent to the board or
// the browser.
func TestAFrameInsideASurfacesPageIsNotTheWindowsToSend(t *testing.T) {
	allow, got := loadedFrame().navigate("https://github.com/kroticw/fleetdeck/pull/1", false)
	if !allow || len(got) != 0 {
		t.Fatalf("a navigation of an embedded frame: allow = %v, effects = %#v; want it left to the page", allow, got)
	}
}

func TestReloadReloadsEveryWebView(t *testing.T) {
	want := []effect{reloadBoard{}, reloadSurface{Surface: "orchestrator"}, reloadSurface{Surface: "sessions"}}
	if got := loadedFrame().reload(); !reflect.DeepEqual(got, want) {
		t.Fatalf("effects = %#v", got)
	}
	if got := started().reload(); !reflect.DeepEqual(got, []effect{reloadBoard{}}) {
		t.Fatalf("with no frame: %#v, want only the board", got)
	}
}

// A reload is a person's: the surfaces are asked for afresh, their tries
// counted from the start, and nothing is sent to them until they load again.
func TestAReloadAsksForTheSurfacesAfresh(t *testing.T) {
	c := loadedFrame()
	clock := onClock(c)
	c.pageLoaded("sessions", "leaving")
	c.reloadSurfaces()
	for _, e := range c.panel("sessions", true) {
		if msg, ok := e.(sendTo); ok && msg.Surface == "sessions" {
			t.Fatalf("sent to a surface asked for again: %#v", msg)
		}
	}
	for try := 1; try < pageLoadTries; try++ {
		c.pageLoaded("sessions", "broken")
		*clock = clock.Add(300 * time.Millisecond)
		if got := c.tick(); !reflect.DeepEqual(got, []effect{reloadSurface{Surface: "sessions"}}) {
			t.Fatalf("try %d after the reload: %#v, want the surface asked for again, not given up on", try, got)
		}
	}
}

func hasSave(effects []effect) bool {
	for _, e := range effects {
		if _, ok := e.(saveWidths); ok {
			return true
		}
	}
	return false
}

func geometryOf(t *testing.T, effects []effect) geometry {
	t.Helper()
	for _, e := range effects {
		if a, ok := e.(applyGeometry); ok {
			return a.G
		}
	}
	t.Fatalf("no geometry in %#v", effects)
	return geometry{}
}

// The capsule row has the bar to itself: its minimum moves no panel.
func TestTheCapsuleRowsMinimumLeavesThePanelsWhereTheyAre(t *testing.T) {
	c := loadedFrame()
	before := c.geometry()
	if got := c.capsuleRow(900); len(got) != 0 {
		t.Fatalf("effects = %#v, want none", got)
	}
	if c.geometry() != before {
		t.Fatalf("the row's minimum moved the frame: %+v, was %+v", c.geometry(), before)
	}
}

// Narrowing the panels for the board is what the window shows, not the widths
// a person set: a window made wide again has them back, and nothing is saved.
func TestANarrowWindowNarrowsThePanelsOnlyOnScreen(t *testing.T) {
	c := loadedFrame()
	narrow := c.resized(1000, 700, false)
	if g := geometryOf(t, narrow); g.Orchestrator.W >= 368 || g.Sessions.X-(g.Orchestrator.X+g.Orchestrator.W)-2*panelMargin < minCenterWidth-1e-9 {
		t.Fatalf("at 1000: %+v, want the panels narrower and the board's island at its minimum", g)
	}
	wide := c.resized(1440, 700, false)
	if g := geometryOf(t, wide); g.Orchestrator.W != 368 || g.Sessions.W != 348 {
		t.Fatalf("at 1440 again: panels %v and %v, want 368 and 348", g.Orchestrator.W, g.Sessions.W)
	}
	if hasSave(narrow) || hasSave(wide) {
		t.Fatalf("a resize saved widths: %#v %#v", narrow, wide)
	}
	if c.widths != (panelWidths{Orchestrator: 368, Sessions: 348}) {
		t.Fatalf("widths = %+v, want the ones set", c.widths)
	}
}

// The board's layout decides the frame before the window's buttons are
// measured; laid out after they moved the row, that geometry is stale, and the
// frame as it is now follows it whatever order the effects ran in.
func TestAFrameLaidOutBeforeTheButtonsWereMeasuredIsLaidOutAgain(t *testing.T) {
	c := started()
	c.resized(1000, 700, false)
	effects := c.layout(1, "panel", "work")
	stale := geometryOf(t, effects)
	c.titlebarButtons(79)
	c.pageLoaded("orchestrator", "panel")
	now := layoutPastButtons(1000, 700, panelWidths{Orchestrator: 368, Sessions: 348}, 79)
	want := []effect{applyGeometry{G: now}, boardInsets()}
	if got := c.laidOut(stale); !reflect.DeepEqual(got, want) {
		t.Fatalf("after the stale geometry: %#v\nwant %#v", got, want)
	}
	if got, want := c.boardInsetsNow(), insetsMessage(now.Board.Left, now.Board.ContentRight); !reflect.DeepEqual(got, want) {
		t.Fatalf("the board's insets after the stale geometry: %#v, want %#v", got, want)
	}
	if got := c.laidOut(now); len(got) != 0 {
		t.Fatalf("after the frame as it is: %#v, want none", got)
	}
	c.boardShowsOwnPage()
	if got := c.laidOut(stale); len(got) != 0 {
		t.Fatalf("with no frame: %#v, want none", got)
	}
}

func TestDraggingAPanelInANarrowWindowStopsWhereTheBoardNeedsItsMinimum(t *testing.T) {
	c := loadedFrame()
	c.resized(1000, 700, false)
	start, ok := c.resizeStart("orchestrator")
	if !ok {
		t.Fatal("no edge to drag")
	}
	g := geometryOf(t, c.resizeTo("orchestrator", start, 2000))
	if island := g.Sessions.X - (g.Orchestrator.X + g.Orchestrator.W) - 2*panelMargin; island < minCenterWidth-1e-9 {
		t.Fatalf("dragged wide: the board's island = %v, want at least %v; %+v", island, minCenterWidth, g)
	}
	saved := c.resizeEnd()
	// The sessions panel at 348 already leaves only 1000-40-360-348 = 252.
	want := 1000 - 4*panelMargin - minCenterWidth - 348
	if len(saved) == 0 || saved[0] != (saveWidths{W: panelWidths{Orchestrator: want, Sessions: 348}}) {
		t.Fatalf("on release: %#v, want the orchestrator saved at %v", saved, want)
	}
}

// The glass setting "no transparency" makes the window opaque as Reduce
// Transparency does, and lifting it gives the window back to the system.
func TestThePagesOpaqueSettingRebuildsTheFrameAsReducedTransparencyDoes(t *testing.T) {
	c := loadedFrame()
	opaque := []effect{
		setCapsules{Model: json.RawMessage(`{"version":1,"opaque":true}`)},
		setFrameMode{Mode: glassModeOpaque},
		sendTo{Surface: "board", Message: map[string]any{"type": "glass", "glass": "opaque"}},
		sendTo{Surface: "orchestrator", Message: map[string]any{"type": "glass", "glass": "opaque"}},
		sendTo{Surface: "sessions", Message: map[string]any{"type": "glass", "glass": "opaque"}},
	}
	if got := c.capsules(json.RawMessage(`{"version":1,"opaque":true}`)); !reflect.DeepEqual(got, opaque) {
		t.Fatalf("asking for opaque: effects = %#v", got)
	}
	// The same wish again changes nothing.
	if got := c.capsules(json.RawMessage(`{"version":1,"opaque":true,"accent":"#000000"}`)); len(got) != 1 {
		t.Fatalf("an unchanged wish rebuilt the frame: %#v", got)
	}
	// While the page asks, the system turning transparency back on keeps it opaque.
	if got := c.glassChanged(glassModeGlass); got[0] != (setFrameMode{Mode: glassModeOpaque}) {
		t.Fatalf("the system overrode the page: %#v", got)
	}
	got := c.capsules(json.RawMessage(`{"version":1}`))
	if len(got) < 2 || got[1] != (setFrameMode{Mode: glassModeGlass}) {
		t.Fatalf("lifting the wish: effects = %#v", got)
	}
}
