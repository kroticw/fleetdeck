package main

/*
#cgo LDFLAGS: -framework Cocoa -framework WebKit -framework SwiftUI
#include <stdlib.h>
#include "frame_darwin.h"
#include "nativecard_darwin.h"
#include "nativedock_darwin.h"
#include "nativeorchestrator_darwin.h"
#include "nativesessions_darwin.h"
#include "nativesheet_darwin.h"
#include "testhelpers_darwin.h"
*/
import "C"

import (
	"encoding/json"
	"sync"
	"unsafe"
)

// surface is a panel the Swift layer draws natively inside the window: a side
// panel (the orchestrator's column, the sessions column), the session sheet,
// the card sheet, the reader, or a card's dock. Every method is AppKit and runs on the main thread.
type surface struct {
	p    unsafe.Pointer
	kind string
	// gen is the surface's generation: it is named surfaceName(kind, gen).
	gen int
	url string
	// calls is the panel's binding calls, answered in order (callQueue); nil
	// until glasswindow.go gives the surface one. A call with an answer is
	// answered with a "reply" message (glasswindow.go answerCalls).
	calls *callQueue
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
	return &surface{p: C.fd_native_sessions_create(container, name, cGlass, stand), kind: "sessions", gen: gen}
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
	return &surface{p: C.fd_native_orchestrator_create(container, name, cGlass, stand, cOpen), kind: "orchestrator", gen: gen}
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
	return &surface{p: p, kind: sheetSurface, gen: gen}
}

// newNativeCard makes the native card sheet (kind cardSurface) on the card
// at path, open on the tab of doc, or the reader (kind readerSurface) on the
// document at path, in container (the frame's sheet view), named as surface
// kind of generation gen. On a stand it takes the place standOpen names. It
// loads nothing: load does.
func newNativeCard(container unsafe.Pointer, kind string, gen int, path, doc, theme string, onStand bool, standOpen string) *surface {
	open := "card"
	if kind == readerSurface {
		open = "doc"
	}
	cs := []*C.char{C.CString(surfaceName(kind, gen)), C.CString(open), C.CString(path), C.CString(doc), C.CString(theme), C.CString(standOpen)}
	defer func() {
		for _, c := range cs {
			C.free(unsafe.Pointer(c))
		}
	}()
	p := C.fd_native_card_create(container, cs[0], cs[1], cs[2], cs[3], cs[4], cBool(onStand), cs[5])
	return &surface{p: p, kind: kind, gen: gen}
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
	return &surface{p: p, kind: dockSurface, gen: gen}
}

// attachDock attaches the dock's terminal, or lets it go; any other surface
// has no such thing.
func (s *surface) attachDock(attached bool) {
	if s.kind == dockSurface {
		C.fd_native_dock_attach(s.p, cBool(attached))
	}
}

func (s *surface) load(url string) {
	s.url = url
	cURL := C.CString(url)
	defer C.free(unsafe.Pointer(cURL))
	switch s.kind {
	case cardSurface, readerSurface:
		C.fd_native_card_load(s.p, cURL)
	case dockSurface:
		C.fd_native_dock_load(s.p, cURL)
	case sheetSurface:
		C.fd_native_sheet_load(s.p, cURL)
	case "orchestrator":
		C.fd_native_orchestrator_load(s.p, cURL)
	default:
		C.fd_native_sessions_load(s.p, cURL)
	}
}

// reload asks for the surface's page again at the address it was given: a page
// that never reached its document has nothing to repeat.
func (s *surface) reload() { s.load(s.url) }

// send hands the panel one of the window's messages.
func (s *surface) send(message map[string]any) {
	text, err := json.Marshal(message)
	if err != nil {
		return
	}
	cText := C.CString(string(text))
	defer C.free(unsafe.Pointer(cText))
	switch s.kind {
	case "orchestrator":
		C.fd_native_orchestrator_receive(s.p, cText)
	case sheetSurface:
		C.fd_native_sheet_receive(s.p, cText)
	case cardSurface, readerSurface:
		C.fd_native_card_receive(s.p, cText)
	case dockSurface:
		C.fd_native_dock_receive(s.p, cText)
	default:
		C.fd_native_sessions_receive(s.p, cText)
	}
}

func (s *surface) focus() {
	switch s.kind {
	case dockSurface:
		C.fd_native_dock_focus(s.p)
	case sheetSurface:
		C.fd_native_sheet_focus(s.p)
	case cardSurface, readerSurface:
		C.fd_native_card_focus(s.p)
	case "orchestrator":
		C.fd_native_orchestrator_focus(s.p)
	default:
		C.fd_native_sessions_focus(s.p)
	}
}

// close takes the panel down and releases it; s is not used after.
func (s *surface) close() {
	if s.calls != nil {
		s.calls.close()
	}
	switch s.kind {
	case dockSurface:
		C.fd_native_dock_destroy(s.p)
	case sheetSurface:
		C.fd_native_sheet_destroy(s.p)
	case cardSurface, readerSurface:
		C.fd_native_card_destroy(s.p)
	case "orchestrator":
		C.fd_native_orchestrator_destroy(s.p)
	default:
		C.fd_native_sessions_destroy(s.p)
	}
	s.p = nil
}

// surfaceEvents is where the panels' binding calls go: a call carries the name
// of the panel that made it, the origin of the frame that posted it and whether
// that is the main frame. glasswindow.go sets it; until then a call is dropped.
var surfaceEvents = struct {
	sync.Mutex
	message func(surface, message, origin string, mainFrame bool)
}{}

func setSurfaceEvents(message func(surface, message, origin string, mainFrame bool)) {
	surfaceEvents.Lock()
	defer surfaceEvents.Unlock()
	surfaceEvents.message = message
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

// What surface_darwin_test.go reads; Go test files cannot use cgo.

type surfaceProbe struct {
	clickOnEdgeReachesStrip bool
	subviewsAfterChurn      int
	eventsSet               bool
	boardObserved           bool
	nativeLiveAfterCreate   int
	nativeLiveAfterChurn    int
	nativeLiveAfterFirst    int
	nativeLeftBy            map[string]int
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
	// The native card sheet and reader, made and taken down in the frame's sheet view.
	card cardProbe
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
	setSurfaceEvents(func(string, string, string, bool) {})
	surfaceEvents.Lock()
	out.eventsSet = surfaceEvents.message != nil
	surfaceEvents.Unlock()
	out.orchestrator = probeNativeOrchestratorForTest(f)
	out.sheet = probeNativeSheetForTest(f)
	out.dock = probeNativeDockForTest(f)
	out.card = probeNativeCardForTest(f)

	// The sessions panel is at x 1156-1504: its edge is the width strip's.
	out.clickOnEdgeReachesStrip = C.fd_test_hit_within(f.p, 1156, 491, C.fd_test_strip(f.p, 1)) != 0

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
	n.focus()
	n.close()
	C.fd_test_turn_run_loop(0.2)
	// Counted apart from the churn below, so a panel left alive says whether it
	// is the one shown, focused and measured, or a plain one.
	out.nativeLiveAfterFirst = int(C.fd_native_sessions_live()) - liveBeforeFirst(out.nativeLeftBy)
	for round := 0; round < 20; round++ {
		newNativeSessions(f.panelContent("sessions"), round, glassModeOpaque, round%2 == 0).close()
	}
	out.subviewsAfterChurn = int(C.fd_test_subview_count(f.panelContent("orchestrator"))) + int(C.fd_test_subview_count(f.panelContent("sessions")))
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
