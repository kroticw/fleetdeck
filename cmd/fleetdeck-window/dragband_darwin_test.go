package main

// The band is probed once, on the main thread, in TestMain
// (menu_darwin_test.go), on a window never put on screen that counts what it is
// asked to do; the tests below only read what it found.

import (
	"math"
	"testing"
)

var bandResult bandProbe

// A sheet or panel at fractional points draws its text blurred (the operator's
// screenshot of the session sheet): the frame lays them on whole points.
func TestTheSheetAndPanelsLieOnWholePoints(t *testing.T) {
	for name, r := range map[string]rect{"sheet": bandResult.fractionalSheet, "orchestrator panel": bandResult.fractionalPanel} {
		for _, v := range []float64{r.X, r.Y, r.W, r.H} {
			if v != math.Round(v) {
				t.Errorf("the %s lies at %+v, off whole points", name, r)
				break
			}
		}
	}
}

var bandStates []bandStateProbe

func collectBandResults() {
	bandResult = probeBandForTest(frameGeometry)
	bandStates = probeBandStatesForTest()
}

const (
	drag = iota
	zoom
	fill
	minimize
)

// v0.10.0 could not be moved: the board runs under the title bar and takes
// every press there.
func TestAPressAtTheWindowsEmptyTopDragsTheWindow(t *testing.T) {
	r := bandResult
	if !r.bandTakesTheTop {
		t.Fatal("a press 30 pt from the top, over the board, does not land on the band")
	}
	if r.bandWidth != 1512 {
		t.Fatalf("band is %v pt wide, want the window's 1512", r.bandWidth)
	}
	if r.press != [4]int{drag: 1} {
		t.Fatalf("a press on the band asked the window for %v (drag, zoom, fill, minimize), want one drag", r.press)
	}
}

func TestTheBandLeavesThePanelsTheCapsulesAndTheBoardBelowIt(t *testing.T) {
	r := bandResult
	if !r.surfaceOverTheBand {
		t.Fatal("a press on the orchestrator panel's top lands on the band, not its surface")
	}
	if !r.capsuleOverTheBand {
		t.Fatal("a press on a capsule lands on the band, not the capsule")
	}
	if !r.boardBelowTheBand {
		t.Fatal("a press just under the band does not reach the board")
	}
}

// The toolbar that places the window's buttons makes the title bar reach down
// over the content, past the capsules. Routed as the window routes a click --
// title bar first -- a press there still lands on the band, on a capsule and on
// the orchestrator's header row.
func TestTheTitleBarOverTheContentTakesNoClickMeantForIt(t *testing.T) {
	r := bandResult
	if !r.bandFromWindow {
		t.Error("a press 30 pt from the top, over the board, routed from the window, does not land on the band")
	}
	if !r.capsuleFromWindow {
		t.Error("a press on a capsule, routed from the window, does not land on the capsule")
	}
	if !r.headerFromWindow {
		t.Error("a press on the orchestrator's header row, routed from the window, does not land on its surface")
	}
}

// The page says how much of its top is empty; what is not, the page keeps.
func TestTheBandIsOnlyAsTallAsThePageSays(t *testing.T) {
	r := bandResult
	if !r.bandAboveAShortBand || !r.boardBelowAShortBand {
		t.Fatalf("on a 20 pt band: band at 10 pt %v, board at 30 pt %v; want both", r.bandAboveAShortBand, r.boardBelowAShortBand)
	}
	if !r.boardWithNoBand {
		t.Fatal("with no band a press at the top does not reach the board")
	}
}

// v0.10.0's new card form could not be put away; nothing native may stand over
// its Cancel once the page has ended the band at the form's top.
func TestAPressOnTheOpenNewCardFormsCancelReachesTheBoard(t *testing.T) {
	if !bandResult.cancelOnTheOpenFormReachesTheBoard {
		t.Fatal("a press on Cancel of the open new card form lands on a native view, not the board")
	}
}

func TestADoubleClickOnTheBandDoesWhatTheSystemSettingSays(t *testing.T) {
	// Before macOS 15 there is no Fill, and the setting cannot say it.
	fills := [4]int{zoom: 1}
	if bandResult.hasFill {
		fills = [4]int{fill: 1}
	}
	want := map[string][4]int{
		"Maximize": {zoom: 1},
		"Fill":     fills,
		"Minimize": {minimize: 1},
		"None":     {},
	}
	for action, calls := range want {
		// The double click's first press is a drag, as on a title bar.
		if got := bandResult.doubleClick[action]; got != calls {
			t.Errorf("setting %q: a double click asked for %v (drag, zoom, fill, minimize), want %v", action, got, calls)
		}
	}
}

func TestTheBandDoesNothingInFullScreen(t *testing.T) {
	if bandResult.fullScreen != [4]int{} {
		t.Fatalf("in full screen a press and a double click asked for %v (drag, zoom, fill, minimize), want nothing", bandResult.fullScreen)
	}
}

// The window is dragged by the band wherever the page's top is empty, and the
// page's top is empty in every state its panels can be in. v0.11.0's window
// never heard what the page said and kept a band of no height, so it could not
// be moved with either panel out or folded (T-076).
func TestTheWindowHasABandToBeDraggedByInEveryStateOfThePanels(t *testing.T) {
	if len(bandStates) != 4 {
		t.Fatalf("the band was probed in %d states of the panels, want all four", len(bandStates))
	}
	for _, s := range bandStates {
		if s.height <= 0 {
			t.Errorf("with %s the band is %v pt tall, want the board's top inset", s.state, s.height)
		}
		if !s.hit {
			t.Errorf("with %s a press over the board at the middle of the band does not land on the band", s.state)
		}
	}
}

// v0.12.0 could not be moved with a session open: the page reported no band at
// all, so there was nothing over the board to press. With the band an open
// sheet leaves, the window is dragged above the sheet and the sheet keeps every
// press of its own.
func TestTheWindowIsDraggedByTheBandAnOpenSheetLeaves(t *testing.T) {
	if !bandResult.bandWithASheetOpen {
		t.Error("with a sheet open a press at the middle of the band, routed from the window, does not land on the band")
	}
	if !bandResult.sheetBelowTheBandReachesTheBoard {
		t.Error("a press on the open sheet's own first row lands on a native view, not the board")
	}
}

// The session sheet is native now, over the board and under everything the
// window is moved and worked by: the scrim dims the board around it and takes
// the board's presses, never the band's, a panel's or a capsule's.
func TestTheNativeSessionSheetLiesOverTheBoardAndUnderTheBand(t *testing.T) {
	r := bandResult
	o := r.sheetOrder
	if o[0] >= o[1] || o[1] >= o[2] || o[2] >= o[3] || o[3] >= o[4] || o[4] >= o[5] {
		t.Errorf("root order board, scrim, sheet, band, panel, capsules = %v, want rising", o)
	}
	if r.sheetFrame != frameGeometry.Sheet {
		t.Errorf("the sheet lies at %+v, want %+v", r.sheetFrame, frameGeometry.Sheet)
	}
	if !r.sheetBand {
		t.Error("with the sheet open a press in the band does not land on the band")
	}
	if !r.sheetCapsule || !r.sheetPanel {
		t.Errorf("with the sheet open a capsule takes its press: %v, a panel its own: %v", r.sheetCapsule, r.sheetPanel)
	}
	if !r.sheetItself {
		t.Error("a press on the sheet does not reach what is in it")
	}
	if !r.sheetScrimTakesTheBoard {
		t.Error("a press on the dimmed board beside the sheet is not the scrim's")
	}
	if !r.boardBackAfterTheSheet {
		t.Error("the sheet closed, a press there does not reach the board")
	}
}

// A card's docked terminal is native, over the board's card sheet that keeps
// its box: above the board, so a press on it never reaches the page (nor
// counts as outside the card), and below the session sheet's scrim and the
// band the window is dragged by.
func TestTheDockedTerminalLiesOverTheBoardAndUnderTheBand(t *testing.T) {
	r := bandResult
	o := r.dockOrder
	if o[0] >= o[1] || o[1] >= o[2] || o[2] >= o[3] {
		t.Errorf("root order board, dock, scrim, band = %v, want rising", o)
	}
	if want := (rect{X: frameGeometry.Orchestrator.X + frameGeometry.Orchestrator.W + 100, Y: 10, W: 300, H: 200}); r.dockFrame != want {
		t.Errorf("the dock lies at %+v, want %+v, the page's box as it is", r.dockFrame, want)
	}
	if !r.dockItself {
		t.Error("a press on the docked terminal does not reach it")
	}
	if !r.dockBand {
		t.Error("a press in the band over the dock does not land on the band")
	}
	if !r.boardBackAfterDock {
		t.Error("the dock hidden, a press there does not reach the board")
	}
}

// The redesign (T-226): the panels are under the bar, so the band runs across
// the bar over their tops too -- the window drags by the whole bar.
func TestTheBandRunsAcrossTheBarOverThePanels(t *testing.T) {
	if !bandResult.bandOverThePanelsTop {
		t.Fatal("a press on the bar above the orchestrator panel does not land on the band")
	}
}
