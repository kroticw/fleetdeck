package main

/*
#cgo LDFLAGS: -framework Cocoa -framework WebKit -framework SwiftUI
#include <stdlib.h>
#include "frame_darwin.h"
#include "nativedock_darwin.h"
#include "nativeorchestrator_darwin.h"
#include "nativesessions_darwin.h"
#include "nativesheet_darwin.h"
#include "surface_darwin.h"
*/
import "C"

import (
	"encoding/json"
	"sync"
	"unsafe"
)

// surface is a side surface -- the orchestrator's column or the sessions
// column -- inside its glass panel: a web view (surface_darwin.c), or a panel
// the Swift layer draws natively. Every method is AppKit and runs on the main
// thread.
type surface struct {
	p    unsafe.Pointer
	kind string
	// gen is the surface's generation: its web view is named surfaceName(kind, gen).
	gen int
	url string
	// calls is the page's binding calls, answered in order (callQueue); nil
	// until glasswindow.go gives the surface one.
	calls *callQueue
	// native is a panel drawn by the Swift layer instead of a web view, by
	// kind (nativesessions_darwin.h, nativeorchestrator_darwin.h): it reads the
	// panel itself and has no page to evaluate anything in; a call with an
	// answer is answered with a "reply" message (glasswindow.go answerCalls).
	native bool
}

// surfaceScripts is what a surface's pages get at the start of every document,
// in order: the host object with the bindings (hostscript.go), the page load
// report T-057 gives the board (owner.go), and the mark on a foreign build for
// the surface that shows the build (noticescript.go).
func surfaceScripts(kind, panelURL string, glass glassMode, b *bridge) []string {
	scripts := []string{hostScript(kind, glass, b.surfaceNames()), pageLoadScript(panelURL)}
	if notice := noticeScriptFor(kind); notice != "" {
		scripts = append(scripts, notice)
	}
	return scripts
}

// newSurface makes kind's web view in container, sharing board's process and
// store. It loads nothing: load does.
func newSurface(board, container unsafe.Pointer, kind string, gen int, panelURL string, glass glassMode, b *bridge) *surface {
	scripts := surfaceScripts(kind, panelURL, glass, b)
	cScripts := make([]*C.char, len(scripts))
	for i, s := range scripts {
		cScripts[i] = C.CString(s)
	}
	name := C.CString(surfaceName(kind, gen))
	defer func() {
		C.free(unsafe.Pointer(name))
		for _, s := range cScripts {
			C.free(unsafe.Pointer(s))
		}
	}()
	// A Go slice's backing array may be handed to C for the length of the call.
	p := C.fd_surface_create(board, container, name, &cScripts[0], C.int(len(cScripts)))
	return &surface{p: p, kind: kind, gen: gen}
}

// newNativeSessions makes the native sessions panel in container, named as
// the sessions surface of generation gen. It loads nothing: load does. On a
// stand (hostOnStand, as the pages' host script says it) it reports what the
// sessions page reported there.
func newNativeSessions(container unsafe.Pointer, gen int, glass glassMode, onStand bool) *surface {
	name := C.CString(surfaceName("sessions", gen))
	cGlass := C.CString(string(glass))
	defer func() {
		C.free(unsafe.Pointer(name))
		C.free(unsafe.Pointer(cGlass))
	}()
	stand := C.int(0)
	if onStand {
		stand = 1
	}
	return &surface{p: C.fd_native_sessions_create(container, name, cGlass, stand), kind: "sessions", gen: gen, native: true}
}

// newNativeOrchestrator makes the native orchestrator panel in container,
// named as the orchestrator surface of generation gen. It loads nothing: load
// does. On a stand it reports what the orchestrator page reported there, and
// holds its update panel in the state standOpen names (check-*), if any.
func newNativeOrchestrator(container unsafe.Pointer, gen int, glass glassMode, onStand bool, standOpen string) *surface {
	name := C.CString(surfaceName("orchestrator", gen))
	cGlass := C.CString(string(glass))
	cOpen := C.CString(standOpen)
	defer func() {
		C.free(unsafe.Pointer(name))
		C.free(unsafe.Pointer(cGlass))
		C.free(unsafe.Pointer(cOpen))
	}()
	stand := C.int(0)
	if onStand {
		stand = 1
	}
	return &surface{p: C.fd_native_orchestrator_create(container, name, cGlass, stand, cOpen), kind: "orchestrator", gen: gen, native: true}
}

// newNativeSheet makes the native session sheet on short in container (the
// frame's sheet view), named as surface sheetSurface of generation gen. It
// loads nothing: load does.
func newNativeSheet(container unsafe.Pointer, gen int, short, theme string, onStand bool) *surface {
	name := C.CString(surfaceName(sheetSurface, gen))
	cShort := C.CString(short)
	cTheme := C.CString(theme)
	defer func() {
		C.free(unsafe.Pointer(name))
		C.free(unsafe.Pointer(cShort))
		C.free(unsafe.Pointer(cTheme))
	}()
	p := C.fd_native_sheet_create(container, name, cShort, cTheme, cBool(onStand))
	return &surface{p: p, kind: sheetSurface, gen: gen, native: true}
}

// newNativeDock makes the native terminal of a card's docked session short in
// container (the frame's dock view), named as surface dockSurface of
// generation gen; the keys go back to board when it is taken down holding
// them. It loads and attaches nothing: load and attachDock do.
func newNativeDock(container, board unsafe.Pointer, gen int, short, theme string, onStand bool) *surface {
	name := C.CString(surfaceName(dockSurface, gen))
	cShort := C.CString(short)
	cTheme := C.CString(theme)
	defer func() {
		C.free(unsafe.Pointer(name))
		C.free(unsafe.Pointer(cShort))
		C.free(unsafe.Pointer(cTheme))
	}()
	p := C.fd_native_dock_create(container, board, name, cShort, cTheme, cBool(onStand))
	return &surface{p: p, kind: dockSurface, gen: gen, native: true}
}

// attachDock attaches the dock's terminal, or lets it go; any other surface
// has no such thing.
func (s *surface) attachDock(attached bool) {
	if s.native && s.kind == dockSurface {
		C.fd_native_dock_attach(s.p, cBool(attached))
	}
}

func (s *surface) load(url string) {
	s.url = url
	cURL := C.CString(url)
	defer C.free(unsafe.Pointer(cURL))
	switch {
	case s.native && s.kind == dockSurface:
		C.fd_native_dock_load(s.p, cURL)
		return
	case s.native && s.kind == sheetSurface:
		C.fd_native_sheet_load(s.p, cURL)
		return
	case s.native && s.kind == "orchestrator":
		C.fd_native_orchestrator_load(s.p, cURL)
		return
	case s.native:
		C.fd_native_sessions_load(s.p, cURL)
		return
	}
	C.fd_surface_load(s.p, cURL)
}

// reload asks for the surface's page again at the address it was given: a page
// that never reached its document has nothing for WebKit's reload to repeat.
func (s *surface) reload() { s.load(s.url) }

// eval runs js in the surface's page; the native panel has none.
func (s *surface) eval(js string) {
	if s.native {
		return
	}
	cJS := C.CString(js)
	defer C.free(unsafe.Pointer(cJS))
	C.fd_surface_eval(s.p, cJS)
}

// send hands the page one of the window's messages (hostactions.js).
func (s *surface) send(message map[string]any) {
	if !s.native {
		s.eval(receiveScript(message))
		return
	}
	text, err := json.Marshal(message)
	if err != nil {
		return
	}
	cText := C.CString(string(text))
	defer C.free(unsafe.Pointer(cText))
	switch s.kind {
	case "orchestrator":
		C.fd_native_orchestrator_receive(s.p, cText)
		return
	case sheetSurface:
		C.fd_native_sheet_receive(s.p, cText)
		return
	case dockSurface:
		C.fd_native_dock_receive(s.p, cText)
		return
	}
	C.fd_native_sessions_receive(s.p, cText)
}

func (s *surface) focus() {
	switch {
	case s.native && s.kind == dockSurface:
		C.fd_native_dock_focus(s.p)
		return
	case s.native && s.kind == sheetSurface:
		C.fd_native_sheet_focus(s.p)
		return
	case s.native && s.kind == "orchestrator":
		C.fd_native_orchestrator_focus(s.p)
		return
	case s.native:
		C.fd_native_sessions_focus(s.p)
		return
	}
	C.fd_surface_focus(s.p)
}

// close takes the web view down and releases it; s is not used after.
func (s *surface) close() {
	if s.calls != nil {
		s.calls.close()
	}
	switch {
	case s.native && s.kind == dockSurface:
		C.fd_native_dock_destroy(s.p)
	case s.native && s.kind == sheetSurface:
		C.fd_native_sheet_destroy(s.p)
	case s.native && s.kind == "orchestrator":
		C.fd_native_orchestrator_destroy(s.p)
	case s.native:
		C.fd_native_sessions_destroy(s.p)
	default:
		C.fd_surface_destroy(s.p)
	}
	s.p = nil
}

// surfaceEvents is where the surfaces' web views report to: a binding call from
// a page, and a navigation to decide. effects.go sets both; until then a call is
// dropped and a navigation cancelled.
// A call carries the origin of the frame that posted it and whether that is the
// page's main frame; a navigation, whether it is the main frame's.
var surfaceEvents = struct {
	sync.Mutex
	message  func(surface, message, origin string, mainFrame bool)
	navigate func(surface, target string, mainFrame bool) bool
}{}

func setSurfaceEvents(message func(surface, message, origin string, mainFrame bool), navigate func(surface, target string, mainFrame bool) bool) {
	surfaceEvents.Lock()
	defer surfaceEvents.Unlock()
	surfaceEvents.message, surfaceEvents.navigate = message, navigate
}

//export fleetdeckSurfaceMessage
func fleetdeckSurfaceMessage(surface, message, origin *C.char, mainFrame C.int) {
	surfaceEvents.Lock()
	handle := surfaceEvents.message
	surfaceEvents.Unlock()
	if handle != nil {
		handle(C.GoString(surface), C.GoString(message), C.GoString(origin), mainFrame != 0)
	}
}

//export fleetdeckSurfaceNavigation
func fleetdeckSurfaceNavigation(surface, target *C.char, mainFrame C.int) C.int {
	surfaceEvents.Lock()
	decide := surfaceEvents.navigate
	surfaceEvents.Unlock()
	if decide != nil && decide(C.GoString(surface), C.GoString(target), mainFrame != 0) {
		return 1
	}
	return 0
}

// What surface_darwin_test.go reads; Go test files cannot use cgo.

type surfaceProbe struct {
	clickInPanelLandsOn        string
	surfaceFrame               rect
	clickInPanelReachesSurface bool
	clickOnEdgeReachesStrip    bool
	drawsBackground            bool
	sharesStore                bool
	userScripts                int
	liveAfterCreate            int
	liveAfterChurn             int
	webViewsBeforeChurn        int
	webViewsAfterChurn         int
	subviewsAfterChurn         int
	classRegistrations         int
	eventsSet                  bool
	boardObserved              bool
	reportsNavigation          bool
	nativeLiveAfterCreate      int
	nativeLiveAfterChurn       int
	nativeLiveAfterFirst       int
	nativeLeftBy               map[string]int
	// The native panel's stand reports (fd_test_native_sessions_reports), each
	// a JSON array: open on glass, folded to its strip, open and opaque.
	nativeStandOpen, nativeStandFolded, nativeStandOpaque, nativeStandLegacy string

	// The native live terminal, made and taken down in the orchestrator's panel.
	liveTerminal liveTerminalProbe
	// The native orchestrator panel, made and taken down in its panel.
	orchestrator orchestratorProbe
	// The native session sheet, made and taken down in the frame's sheet view.
	sheet sheetProbe
	// A card's docked native terminal, made and taken down in the frame's dock view.
	dock dockProbe
}

func probeSurfacesForTest() surfaceProbe {
	var out surfaceProbe
	window := C.fd_test_board_window(1512, 982)
	f := installFrame(window)
	f.layout(layoutFor(1512, 982, panelWidths{Orchestrator: 368, Sessions: 348}))
	f.setMode(glassModeGlass)
	// The board moved under the frame is still the web view WebKit reports on:
	// installing the frame, as the window does, set the delegate on it.
	out.boardObserved = f.boardObserved()
	out.liveTerminal = probeLiveTerminalForTest(f.panelContent("orchestrator"))
	b := newBridge()
	setSurfaceEvents(func(string, string, string, bool) {}, func(string, string, bool) bool { return false })
	surfaceEvents.Lock()
	out.eventsSet = surfaceEvents.message != nil && surfaceEvents.navigate != nil
	surfaceEvents.Unlock()
	out.orchestrator = probeNativeOrchestratorForTest(f)
	out.sheet = probeNativeSheetForTest(f)
	out.dock = probeNativeDockForTest(f)

	const page = "http://127.0.0.1:7777/?fleet=work"
	s := newSurface(f.board(), f.panelContent("sessions"), "board", 1, page, glassModeGlass, b)
	webview := C.fd_test_surface_webview(s.p)
	out.drawsBackground = C.fd_test_draws_background(webview) != 0
	out.reportsNavigation = C.fd_test_reports_navigation(s.p) != 0
	out.sharesStore = C.fd_test_shares_store(s.p, f.board()) != 0
	out.userScripts = int(C.fd_test_user_scripts(s.p))
	out.liveAfterCreate = int(C.fd_surface_live_handlers())
	// The sessions panel is at x 1156-1504: its middle is the surface's, its
	// edge the width strip's.
	out.clickInPanelReachesSurface = C.fd_test_hit_within(f.p, 1330, 491, webview) != 0
	out.clickInPanelLandsOn = C.GoString(C.fd_test_hit_chain(f.p, 1330, 491))
	r := C.fd_test_frame_of(webview)
	out.surfaceFrame = rect{X: float64(r.x), Y: float64(r.y), W: float64(r.w), H: float64(r.h)}
	out.clickOnEdgeReachesStrip = C.fd_test_hit_within(f.p, 1156, 491, C.fd_test_strip(f.p, 1)) != 0
	s.send(map[string]any{"type": "glass", "glass": "glass"})
	s.focus()
	s.load("about:blank")
	s.reload()
	s.close()

	// Twenty fleet switches' worth of surfaces made and taken down. The web view
	// above was asked to load, and WebKit holds a web view with a load under way
	// until the run loop turns, which it does not here: the churn is counted
	// against what was alive before it.
	out.webViewsBeforeChurn = int(C.fd_surface_live_webviews())
	for round := 0; round < 20; round++ {
		o := newSurface(f.board(), f.panelContent("orchestrator"), "board", 1, page, glassModeGlass, b)
		t := newSurface(f.board(), f.panelContent("sessions"), "board", 1, page, glassModeGlass, b)
		o.close()
		t.close()
	}
	// Each thing the window does to its panel, done to a panel of its own and
	// counted alone, so a panel left alive names what kept it.
	out.nativeLeftBy = map[string]int{}
	for _, step := range []struct {
		name string
		do   func(*surface)
	}{
		{"loaded", func(p *surface) { p.load("about:blank") }},
		{"themed", func(p *surface) { p.send(map[string]any{"type": "theme", "choice": "dark"}) }},
		{"folded", func(p *surface) { p.send(map[string]any{"type": "folded", "folded": true}) }},
		{"measured", func(p *surface) { C.fd_test_native_sessions_reports(p.p) }},
		{"focused", func(p *surface) { p.focus() }},
	} {
		before := int(C.fd_native_sessions_live())
		p := newNativeSessions(f.panelContent("sessions"), 1, glassModeGlass, true)
		step.do(p)
		p.close()
		C.fd_test_turn_run_loop(0.2)
		out.nativeLeftBy[step.name] = int(C.fd_native_sessions_live()) - before
	}
	// The native sessions panel, the window's own since it stopped being a
	// page: made, given the window's messages, and taken down as often.
	n := newNativeSessions(f.panelContent("sessions"), 1, glassModeGlass, true)
	out.nativeLiveAfterCreate = int(C.fd_native_sessions_live()) - liveBeforeFirst(out.nativeLeftBy)
	n.load("about:blank")
	// Its stand reports, open on glass, folded to its strip, and opaque.
	out.nativeStandOpen = C.GoString(C.fd_test_native_sessions_reports(n.p))
	C.fd_test_native_sessions_legacy_scrollers(n.p)
	C.fd_test_turn_run_loop(0.1)
	out.nativeStandLegacy = C.GoString(C.fd_test_native_sessions_reports(n.p))
	n.send(map[string]any{"type": "theme", "choice": "dark"})
	n.send(map[string]any{"type": "folded", "folded": true})
	f.layout(layoutFor(1512, 982, panelWidths{Orchestrator: 368, Sessions: 348, SessionsFolded: true}))
	out.nativeStandFolded = C.GoString(C.fd_test_native_sessions_reports(n.p))
	n.send(map[string]any{"type": "folded", "folded": false})
	n.send(map[string]any{"type": "glass", "glass": "opaque"})
	f.layout(layoutFor(1512, 982, panelWidths{Orchestrator: 368, Sessions: 348}))
	out.nativeStandOpaque = C.GoString(C.fd_test_native_sessions_reports(n.p))
	n.eval("ignored")
	n.focus()
	n.close()
	C.fd_test_turn_run_loop(0.2)
	// Counted apart from the churn below, so a panel left alive says whether it
	// is the one shown, focused and measured, or a plain one.
	out.nativeLiveAfterFirst = int(C.fd_native_sessions_live()) - liveBeforeFirst(out.nativeLeftBy)
	for round := 0; round < 20; round++ {
		newNativeSessions(f.panelContent("sessions"), round, glassModeOpaque, round%2 == 0).close()
	}
	out.liveAfterChurn = int(C.fd_surface_live_handlers())
	out.webViewsAfterChurn = int(C.fd_surface_live_webviews())
	out.subviewsAfterChurn = int(C.fd_test_subview_count(f.panelContent("orchestrator"))) + int(C.fd_test_subview_count(f.panelContent("sessions")))
	out.classRegistrations = int(C.fd_surface_handler_class_registrations())
	// The window lets a view it was to lay out or draw go on its next turn of
	// the run loop, which a test takes only when asked: the panel themed and
	// folded above waits for one, as the window would give it at once.
	C.fd_test_turn_run_loop(0.2)
	out.nativeLiveAfterChurn = int(C.fd_native_sessions_live()) - liveBeforeFirst(out.nativeLeftBy)
	return out
}

// liveBeforeFirst is how many panels the single steps left alive, which every
// later count leaves out so it speaks of its own panels only.
func liveBeforeFirst(left map[string]int) int {
	n := 0
	for _, v := range left {
		n += v
	}
	return n
}
