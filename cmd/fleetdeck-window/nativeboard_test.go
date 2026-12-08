//go:build darwin

package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
)

// The native board is the board: it is made with the side surfaces when the
// panel answers for a fleet's board, and the band the window is dragged by is
// its word while the frame is up, the word of the page in the board's web
// view -- the start page, the wizard, the window's own -- otherwise.

func TestTheBandIsTheNativeBoardsWhileTheFrameIsUpAndThePagesOtherwise(t *testing.T) {
	c := started()
	if got := c.topBand(30); !reflect.DeepEqual(got, []effect{setDragBand{Height: 30}}) {
		t.Fatalf("the page's word with no frame: %#v", got)
	}
	c.boardUp("work")
	if got := c.topBand(20); !reflect.DeepEqual(got, []effect{setDragBand{Height: 0}}) {
		t.Fatalf("a page's word with the frame up: %#v, want the native board's none yet", got)
	}
	if got := c.nativeTopBand(52); !reflect.DeepEqual(got, []effect{setDragBand{Height: 52}}) {
		t.Fatalf("the native board's word: %#v", got)
	}
	c.boardShowsOwnPage()
	if got := c.dragBand(); got != (setDragBand{Height: 20}) {
		t.Fatalf("the frame down: %#v, want the page's band again", got)
	}
}

// A fleet switched to is a new board, whose band is its own word, not the
// last board's.
func TestANewFrameTakesItsOwnBand(t *testing.T) {
	c := loadedFrame()
	c.nativeTopBand(52)
	c.switchFleet("other")
	c.boardUp("other")
	if got := c.dragBand(); got != (setDragBand{Height: 0}) {
		t.Fatalf("after a switch: %#v, want none until the new board says", got)
	}
}

// The native board is named as a surface, and has no page whose load or
// navigation could be its.
func TestTheNativeBoardIsASurfaceWithNoPage(t *testing.T) {
	kind, gen, ok := parseSurfaceName(surfaceName(nativeBoardSurface, 4))
	if !ok || kind != nativeBoardSurface || gen != 4 {
		t.Fatalf("parsed %q %d %v", kind, gen, ok)
	}
	c := loadedFrame()
	if _, shown := c.current(surfaceName(nativeBoardSurface, c.generation)); shown {
		t.Fatal("the native board's word was taken for a page's load")
	}
}

// What the native board reports on a stand goes under the board's line:
// scripts/ci-window-stand.sh and scripts/standcheck read that line.
func TestOnAStandTheNativeBoardReportsAsTheBoard(t *testing.T) {
	var logged []string
	b := newBridge()
	handleStandReports(b, true, func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) })
	for _, report := range []json.RawMessage{
		json.RawMessage(`{"scrollWidth":1200,"overflowY":"hidden"}`),
		json.RawMessage(`{"report":"columnScroll","stage":"done","asked":120,"renders":2,"scrollTop":120}`),
		json.RawMessage(`{"report":"topband","height":52}`),
		json.RawMessage(`{"surface":"board","report":"controls","glass":"glass","controls":[]}`),
	} {
		if _, err := b.call(surfaceName(nativeBoardSurface, 1), standReportBindingName, report); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		`fleetdeck-window: the board reports its scrolling: {"scrollWidth":1200,"overflowY":"hidden"}`,
		`fleetdeck-window: the board reports its column scroll: {"report":"columnScroll","stage":"done","asked":120,"renders":2,"scrollTop":120}`,
		`fleetdeck-window: the board reports its top band: {"report":"topband","height":52}`,
		`fleetdeck-window: the board reports its controls: {"surface":"board","report":"controls","glass":"glass","controls":[]}`,
	}
	if !reflect.DeepEqual(logged, want) {
		t.Fatalf("logged %q\nwant %q", logged, want)
	}
}
