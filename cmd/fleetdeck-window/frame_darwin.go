package main

/*
#cgo LDFLAGS: -framework Cocoa
#include "frame_darwin.h"
#include <stdlib.h>
*/
import "C"

import (
	"sync"
	"unsafe"
)

// frame is the glass frame over the board's web view (frame_darwin.c). Every
// method is AppKit and runs on the main thread.
type frame struct{ p unsafe.Pointer }

// installFrame puts the frame into window, the pointer webview's Window()
// returns, around the web view that is its content view. The panels take their
// material from setMode and their place from layout.
func installFrame(window unsafe.Pointer) *frame {
	return &frame{p: C.fd_frame_install(window)}
}

func (f *frame) setMode(m glassMode) {
	mode := C.CString(string(m))
	defer C.free(unsafe.Pointer(mode))
	C.fd_frame_set_mode(f.p, mode)
}

func (f *frame) layout(g geometry) {
	C.fd_frame_layout(f.p, fdRect(g.Orchestrator), fdRect(g.Sessions), fdRect(g.Capsules), fdRect(g.Sheet),
		cBool(g.OrchestratorResizable), cBool(g.SessionsResizable))
}

// sheet is the view the native session sheet goes into; showSheet shows it
// and the scrim around it, or hides both.
func (f *frame) sheet() unsafe.Pointer { return C.fd_frame_sheet(f.p) }
func (f *frame) showSheet(shown bool)  { C.fd_frame_show_sheet(f.p, cBool(shown)) }

// dock is the view a card's docked native terminal goes into; placeDock lays
// it over r, a box in the board page's CSS px, and shows it, or hides it.
func (f *frame) dock() unsafe.Pointer { return C.fd_frame_dock(f.p) }
func (f *frame) placeDock(r rect, shown bool) {
	C.fd_frame_place_dock(f.p, fdRect(r), cBool(shown))
}

func cBool(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

// resizeEvents is where a drag on a panel's edge goes: glasswindow.go hands it
// to the controller. phase is 0 for the press, 1 for a drag, 2 for the release;
// x is the pointer's, in the window.
var resizeEvents = struct {
	sync.Mutex
	drag func(side string, phase int, x float64)
}{}

func setResizeEvents(drag func(side string, phase int, x float64)) {
	resizeEvents.Lock()
	defer resizeEvents.Unlock()
	resizeEvents.drag = drag
}

//export fleetdeckResize
func fleetdeckResize(side *C.char, phase C.int, x C.double) {
	resizeEvents.Lock()
	drag := resizeEvents.drag
	resizeEvents.Unlock()
	if drag != nil {
		drag(C.GoString(side), int(phase), float64(x))
	}
}

// panelContent is the view a side surface's web view goes into.
func (f *frame) panelContent(side string) unsafe.Pointer {
	if side == "sessions" {
		return C.fd_frame_panel_content(f.p, 1)
	}
	return C.fd_frame_panel_content(f.p, 0)
}

// setDragBand is the band at the window's top the window is dragged by, height
// points tall across the window; 0 is none.
func (f *frame) setDragBand(height float64) { C.fd_frame_set_drag_band(f.p, C.double(height)) }

// titlebarInset is where the title bar's zoom button ends, in points from the
// window's left edge; 0 when there is none (titlebar.go).
func (f *frame) titlebarInset() float64 { return float64(C.fd_frame_titlebar_inset(f.p)) }

// titlebarCenter is the line the title bar's buttons are centred on, in points
// from the window's top edge; 0 when there are none (titlebar.go).
func (f *frame) titlebarCenter() float64 { return float64(C.fd_frame_titlebar_center(f.p)) }

func (f *frame) capsules() unsafe.Pointer { return C.fd_frame_capsules(f.p) }
func (f *frame) board() unsafe.Pointer    { return C.fd_frame_board(f.p) }

// boardObserved says whether installing the frame set WebKit's navigation
// delegate on the board; observeBoardNavigation says where its events go.
func (f *frame) boardObserved() bool { return C.fd_frame_board_observed(f.p) != 0 }

func fdRect(r rect) C.fd_rect {
	return C.fd_rect{x: C.double(r.X), y: C.double(r.Y), w: C.double(r.W), h: C.double(r.H)}
}

// currentGlassMode is what the system allows under the side surfaces now. With
// reduced transparency there is nothing; increased contrast is treated the same
// until a stand shows macOS 26 turning transparency down with it (spec 7.2).
func currentGlassMode() glassMode {
	switch {
	case C.fd_reduce_transparency() != 0 || C.fd_increase_contrast() != 0:
		return glassModeOpaque
	case C.fd_glass_available() == 0:
		return glassModeVibrancy
	default:
		return glassModeGlass
	}
}

// What frame_darwin_test.go reads; Go test files cannot use cgo.

type frameProbe struct {
	contentFitsPanel    bool
	contentFollowsDrag  bool
	stripShown          bool
	stripOfFoldedHidden bool
	draggedWidth        float64
	clampedWidth        float64
	savedWidths         []panelWidths
	glassAvailable      bool
	classes             [2]string
	styles              [2]int
	radii               [2]float64
	boardIndex          int
	panelIndexes        [2]int
	capsuleIndex        int
	orchestratorFrame   rect
	contentKept         bool
	capsulesPassThrough bool
	vibrancyClass       string
	vibrancyBlending    int
	vibrancyMaterial    int
	opaqueClass         string
	board, capsulesView unsafe.Pointer
	// The window, and what covers it once the frame is in: the root, the
	// board, and the content size the geometry is laid out for.
	windowFrameBefore                  rect
	windowFrame, rootFrame, boardFrame rect
	contentWidth, contentHeight        float64
	// Where the title bar's zoom button ends once the frame is in, and the
	// line its buttons are centred on as the window says it.
	titlebarInset, titlebarCenter float64
	// The close button once the frame is in, and again with the panels
	// opaque; the toolbar the frame put in: its items, its style, and whether
	// the title bar is transparent over it.
	closeButton, closeButtonOpaque rect
	toolbarItems, toolbarStyle     int
	titlebarTransparent            bool
}

func rectOf(r C.fd_rect) rect {
	return rect{X: float64(r.x), Y: float64(r.y), W: float64(r.w), H: float64(r.h)}
}

func probeFrameForTest(g geometry) frameProbe {
	var out frameProbe
	window := C.fd_test_window(1512, 982)
	out.windowFrameBefore = rectOf(C.fd_test_window_frame(window))
	f := installFrame(window)
	f.layout(g)
	root := C.fd_test_root(f.p)
	out.windowFrame = rectOf(C.fd_test_window_frame(window))
	out.rootFrame = rectOf(C.fd_test_frame_of(root))
	out.boardFrame = rectOf(C.fd_test_frame_of(f.board()))
	out.contentWidth, out.contentHeight = windowContentSize(window)
	out.titlebarInset = f.titlebarInset()
	out.titlebarCenter = f.titlebarCenter()
	out.closeButton = rectOf(C.fd_test_window_button(window, 0))
	out.toolbarItems = int(C.fd_test_toolbar_items(window))
	out.toolbarStyle = int(C.fd_test_toolbar_style(window))
	out.titlebarTransparent = C.fd_test_titlebar_transparent(window) != 0
	out.glassAvailable = C.fd_glass_available() != 0
	f.setMode(glassModeGlass)
	content := f.panelContent("orchestrator")
	fits := C.fd_test_frame_of(content)
	out.contentFitsPanel = float64(fits.w) == g.Orchestrator.W && float64(fits.h) == g.Orchestrator.H
	for side := 0; side < 2; side++ {
		panel := C.fd_test_panel(f.p, C.int(side))
		out.classes[side] = C.GoString(C.fd_test_class_name(panel))
		if out.glassAvailable {
			out.styles[side] = int(C.fd_test_glass_style(panel))
		}
		out.radii[side] = float64(C.fd_test_corner_radius(panel))
		out.panelIndexes[side] = int(C.fd_test_subview_index(root, panel))
	}
	out.board, out.capsulesView = f.board(), f.capsules()
	out.boardIndex = int(C.fd_test_subview_index(root, out.board))
	out.capsuleIndex = int(C.fd_test_subview_index(root, out.capsulesView))
	r := C.fd_test_frame_of(C.fd_test_panel(f.p, 0))
	out.orchestratorFrame = rect{X: float64(r.x), Y: float64(r.y), W: float64(r.w), H: float64(r.h)}
	out.capsulesPassThrough = C.fd_test_passes_through(out.capsulesView) != 0

	f.setMode(glassModeVibrancy)
	vib := C.fd_test_panel(f.p, 0)
	out.vibrancyClass = C.GoString(C.fd_test_class_name(vib))
	out.vibrancyBlending = int(C.fd_test_blending_mode(vib))
	out.vibrancyMaterial = int(C.fd_test_material(vib))

	f.setMode(glassModeOpaque)
	out.closeButtonOpaque = rectOf(C.fd_test_window_button(window, 0))
	out.opaqueClass = C.GoString(C.fd_test_class_name(C.fd_test_panel(f.p, 0)))
	out.contentKept = f.panelContent("orchestrator") == content

	// The edge dragged through the strip's own mouse methods, into a
	// controller, and back into the frame.
	ctl := newController("http://127.0.0.1:7777/", panelWidths{Orchestrator: 368, Sessions: 348}, glassModeOpaque)
	ctl.resized(1512, 982, false)
	ctl.layout(1, "panel", "work")
	var start, pressedAt float64
	setResizeEvents(func(side string, phase int, x float64) {
		var effects []effect
		switch phase {
		case 0:
			start, _ = ctl.resizeStart(side)
			pressedAt = x
		case 1:
			effects = ctl.resizeTo(side, start, x-pressedAt)
		case 2:
			effects = ctl.resizeEnd()
		}
		for _, e := range effects {
			switch e := e.(type) {
			case applyGeometry:
				f.layout(e.G)
			case saveWidths:
				out.savedWidths = append(out.savedWidths, e.W)
			}
		}
	})
	// On glass, whose content view is the one AppKit does not size by itself.
	f.setMode(glassModeGlass)
	strip := C.fd_test_strip(f.p, 0)
	out.stripShown = C.fd_test_is_hidden(strip) == 0
	C.fd_test_mouse(strip, 0, 380)
	C.fd_test_mouse(strip, 1, 430)
	C.fd_test_mouse(strip, 2, 430)
	out.draggedWidth = float64(C.fd_test_frame_of(C.fd_test_panel(f.p, 0)).w)
	out.contentFollowsDrag = float64(C.fd_test_frame_of(f.panelContent("orchestrator")).w) == out.draggedWidth
	C.fd_test_mouse(strip, 0, 426)
	C.fd_test_mouse(strip, 1, -1000)
	C.fd_test_mouse(strip, 2, -1000)
	out.clampedWidth = float64(C.fd_test_frame_of(C.fd_test_panel(f.p, 0)).w)
	setResizeEvents(nil)

	f.layout(layoutFor(1512, 982, panelWidths{Orchestrator: 368, Sessions: 348, SessionsFolded: true}))
	out.stripOfFoldedHidden = C.fd_test_is_hidden(C.fd_test_strip(f.p, 1)) != 0
	return out
}

// What dragband_darwin_test.go reads: where a press at the window's top lands,
// and what the band asks of the window.
type bandProbe struct {
	hasFill   bool
	bandWidth float64
	// On a 64 pt band.
	bandTakesTheTop, boardBelowTheBand, surfaceOverTheBand, capsuleOverTheBand bool
	// The band runs across the bar over the panels' tops too: they are under it.
	bandOverThePanelsTop bool
	// The same clicks and one on the orchestrator's header row, routed as the
	// window routes them: from above the title bar and its toolbar.
	bandFromWindow, capsuleFromWindow, headerFromWindow bool
	// On a 20 pt band and on none.
	boardBelowAShortBand, bandAboveAShortBand, boardWithNoBand bool
	// On the band the open new card form leaves.
	cancelOnTheOpenFormReachesTheBoard bool
	// On the band an open sheet leaves: whether a press at the middle of it,
	// routed from the window, lands on the band, and whether a press on the
	// sheet's own first row reaches the board.
	bandWithASheetOpen, sheetBelowTheBandReachesTheBoard bool
	// The session sheet open: the root's subview order (board, scrim, sheet,
	// band, a panel, the capsules), where it lies, and where clicks land.
	sheetOrder [6]int
	sheetFrame rect
	// Laid out from a geometry at fractional points: where the sheet and a
	// panel came to lie.
	fractionalSheet, fractionalPanel                 rect
	sheetBand, sheetCapsule, sheetPanel, sheetItself bool
	sheetScrimTakesTheBoard, boardBackAfterTheSheet  bool
	// A card's docked native terminal over the board: the root's subview
	// order (board, dock, scrim, band), where it lies, and where clicks land.
	dockOrder                                [4]int
	dockFrame                                rect
	dockItself, dockBand, boardBackAfterDock bool
	// Counts of drag, zoom, fill, minimize.
	press       [4]int
	doubleClick map[string][4]int
	fullScreen  [4]int
}

func probeBandForTest(g geometry) bandProbe {
	out := bandProbe{hasFill: C.fd_test_has_fill() != 0, doubleClick: map[string][4]int{}}
	window := C.fd_test_counting_window(1512, 982)
	f := installFrame(window)
	f.layout(g)
	f.setMode(glassModeGlass)
	// What a surface and a capsule put where the band is.
	surface := C.fd_test_add_subview(f.panelContent("orchestrator"), fdRect(rect{W: g.Orchestrator.W, H: g.Orchestrator.H}))
	capsule := C.fd_test_add_subview(f.capsules(), fdRect(rect{W: 40, H: capsuleHeight}))
	within := func(x, y float64, view unsafe.Pointer) bool {
		return C.fd_test_hit_within(f.p, C.double(x), C.double(y), view) != 0
	}
	band := C.fd_test_band(f.p)
	// Between the panels, where the board shows.
	boardX := g.Orchestrator.X + g.Orchestrator.W + 200

	f.setDragBand(boardInsetTop)
	out.bandOverThePanelsTop = within(g.Orchestrator.X+20, 30, band)
	out.bandWidth = float64(C.fd_test_frame_of(band).w)
	out.bandTakesTheTop = within(boardX, 30, band)
	out.boardBelowTheBand = within(boardX, boardInsetTop+6, f.board())
	out.surfaceOverTheBand = within(g.Orchestrator.X+20, g.Orchestrator.Y+20, f.panelContent("orchestrator"))
	out.capsuleOverTheBand = within(g.Capsules.X+20, g.Capsules.Y+capsuleHeight/2, capsule)
	fromWindow := func(x, y float64, view unsafe.Pointer) bool {
		return C.fd_test_window_hit_within(window, C.double(x), C.double(y), view) != 0
	}
	out.bandFromWindow = fromWindow(boardX, 30, band)
	out.capsuleFromWindow = fromWindow(g.Capsules.X+20, g.Capsules.Y+capsuleHeight/2, capsule)
	// On the orchestrator panel's header row, under the bar.
	out.headerFromWindow = fromWindow(g.Orchestrator.X+160, g.Orchestrator.Y+18, surface)

	C.fd_test_reset_window_calls()
	C.fd_test_press_band(f.p, 1)
	out.press = windowCalls()
	for _, action := range []string{"Maximize", "Fill", "Minimize", "None"} {
		setting := C.CString(action)
		C.fd_test_set_double_click_action(setting)
		C.fd_test_reset_window_calls()
		C.fd_test_press_band(f.p, 2)
		out.doubleClick[action] = windowCalls()
		C.fd_test_set_double_click_action(nil)
		C.free(unsafe.Pointer(setting))
	}
	C.fd_test_set_full_screen(1)
	C.fd_test_reset_window_calls()
	C.fd_test_press_band(f.p, 1)
	C.fd_test_press_band(f.p, 2)
	out.fullScreen = windowCalls()
	C.fd_test_set_full_screen(0)

	// A card, a document or a session open as a sheet over the dimmed board: the
	// sheet's top is the board's inset less 4 pt (web/app.css), and the dimmed
	// board above it is the board, so the page ends the band there. v0.12.0 sent
	// 0 instead -- the scrim was not marked as the page's ground -- and the
	// window could not be moved at all while a session was open (T-079).
	sheetTop := boardInsetTop - 4
	f.setDragBand(sheetTop)
	out.bandWithASheetOpen = fromWindow(boardX, sheetTop/2, band)
	out.sheetBelowTheBandReachesTheBoard = within(boardX, sheetTop+2, f.board())

	// The new card form open under the capsules: the page ends the band at the
	// form's top, and a press on its Cancel, a row down, is the board's.
	formTop := boardInsetTop - 8
	f.setDragBand(formTop)
	out.cancelOnTheOpenFormReachesTheBoard = within(g.Board.Left+60, formTop+50, f.board())

	// The native session sheet open over the board: the scrim takes the
	// board's clicks around it, the sheet its own, and the band, the panels and
	// the capsules keep theirs. Closed, the board has its clicks back.
	f.setDragBand(boardInsetTop)
	sheetView := C.fd_test_add_subview(f.sheet(), fdRect(rect{W: g.Sheet.W, H: g.Sheet.H}))
	f.showSheet(true)
	root := C.fd_test_root(f.p)
	for i, v := range []unsafe.Pointer{f.board(), C.fd_test_scrim(f.p), f.sheet(), band, C.fd_test_panel(f.p, 0), f.capsules()} {
		out.sheetOrder[i] = int(C.fd_test_subview_index(root, v))
	}
	out.sheetFrame = rectOf(C.fd_test_frame_of(f.sheet()))
	out.sheetBand = fromWindow(boardX, 30, band)
	out.sheetCapsule = fromWindow(g.Capsules.X+20, g.Capsules.Y+capsuleHeight/2, capsule)
	out.sheetPanel = within(g.Orchestrator.X+20, g.Orchestrator.Y+20, f.panelContent("orchestrator"))
	out.sheetItself = within(g.Sheet.X+20, g.Sheet.Y+20, sheetView)
	out.sheetScrimTakesTheBoard = within(boardX, g.Sheet.Y-20, C.fd_test_scrim(f.p))
	f.showSheet(false)
	out.boardBackAfterTheSheet = within(boardX, g.Sheet.Y-20, f.board())
	// Panels dragged to a fractional width put the board, and so the sheet,
	// at fractional points: a view placed there draws its text blurred.
	fg := g
	fg.Sheet.X += 0.4
	fg.Sheet.W += 0.3
	fg.Orchestrator.W += 0.6
	f.layout(fg)
	out.fractionalSheet = rectOf(C.fd_test_frame_of(f.sheet()))
	out.fractionalPanel = rectOf(C.fd_test_frame_of(f.panelContent("orchestrator")))
	f.layout(g)

	// A card's docked terminal laid over its box on the board, up into the
	// band: a press on it is the terminal's and never the board's, and the band
	// keeps its own. Hidden, the board has its clicks back.
	dockBox := rect{X: boardX - 100, Y: 10, W: 300, H: 200}
	f.placeDock(dockBox, true)
	dockView := C.fd_test_add_subview(f.dock(), fdRect(rect{W: dockBox.W, H: dockBox.H}))
	for i, v := range []unsafe.Pointer{f.board(), f.dock(), C.fd_test_scrim(f.p), band} {
		out.dockOrder[i] = int(C.fd_test_subview_index(root, v))
	}
	out.dockFrame = rectOf(C.fd_test_frame_of(f.dock()))
	out.dockItself = within(boardX, 120, dockView)
	out.dockBand = fromWindow(boardX, 30, band)
	f.placeDock(rect{}, false)
	out.boardBackAfterDock = within(boardX, 120, f.board())

	f.setDragBand(20)
	out.boardBelowAShortBand = within(boardX, 30, f.board())
	out.bandAboveAShortBand = within(boardX, 10, band)
	f.setDragBand(0)
	out.boardWithNoBand = within(boardX, 10, f.board())
	return out
}

// bandStateProbe is the band in one state of the panels: its height, and
// whether a press over the board at the middle of it, routed from the window,
// lands on the band.
type bandStateProbe struct {
	state  string
	height float64
	hit    bool
}

// probeBandStatesForTest is the band in each state the panels can be in, given
// the page's word that its whole top inset is empty. The operator could not
// move v0.11.0's window in any of them (T-076).
func probeBandStatesForTest() []bandStateProbe {
	window := C.fd_test_counting_window(1512, 982)
	f := installFrame(window)
	f.setMode(glassModeGlass)
	var out []bandStateProbe
	for _, s := range []struct {
		state  string
		widths panelWidths
	}{
		{"both panels out", panelWidths{Orchestrator: 368, Sessions: 348}},
		{"the orchestrator panel folded", panelWidths{Orchestrator: 368, Sessions: 348, OrchestratorFolded: true}},
		{"the sessions panel folded", panelWidths{Orchestrator: 368, Sessions: 348, SessionsFolded: true}},
		{"both panels folded", panelWidths{Orchestrator: 368, Sessions: 348, OrchestratorFolded: true, SessionsFolded: true}},
	} {
		g := layoutFor(1512, 982, s.widths)
		f.layout(g)
		f.setDragBand(boardInsetTop)
		band := C.fd_test_band(f.p)
		// Between the panels, halfway down the band: the board's own top, where
		// the page says nothing is.
		x := (g.Orchestrator.X + g.Orchestrator.W + g.Sessions.X) / 2
		out = append(out, bandStateProbe{
			state:  s.state,
			height: float64(C.fd_test_frame_of(band).h),
			hit:    C.fd_test_window_hit_within(window, C.double(x), C.double(boardInsetTop/2), band) != 0,
		})
	}
	return out
}

func windowCalls() [4]int {
	var calls [4]int
	for kind := range calls {
		calls[kind] = int(C.fd_test_window_calls(C.int(kind)))
	}
	return calls
}
