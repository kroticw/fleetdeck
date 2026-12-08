//go:build darwin

package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
)

// The native board lies over the board's page and in its place: it is made
// with the side surfaces, the band is its word while it is shown, and the
// page's while the page shows its settings or a window of its own; a tab
// pressed in either row is followed by the other.

func section(id string) map[string]any { return map[string]any{"type": "section", "id": id} }

func TestTheBandIsTheNativeBoardsWhileItIsShownAndThePagesOtherwise(t *testing.T) {
	c := loadedFrame()
	// The page measures its own top under the native board: not the band.
	if got := c.topBand(30); !reflect.DeepEqual(got, []effect{setDragBand{Height: 0}}) {
		t.Fatalf("the page's word with the native board shown: %#v, want the native board's none yet", got)
	}
	if got := c.nativeTopBand(52); !reflect.DeepEqual(got, []effect{setDragBand{Height: 52}}) {
		t.Fatalf("the native board's word: %#v", got)
	}
	// Settings is the page's: the native board steps aside, and the page says the band.
	want := []effect{sendTo{Surface: "board", Message: section("settings")}, setDragBand{Height: 30}}
	if got := c.sectionChosen(true, "settings"); !reflect.DeepEqual(got, want) {
		t.Fatalf("settings from the native row: %#v, want %#v", got, want)
	}
	// The page's own row takes it back.
	want = []effect{sendTo{Surface: nativeBoardSurface, Message: section("board")}, setDragBand{Height: 52}}
	if got := c.sectionChosen(false, "board"); !reflect.DeepEqual(got, want) {
		t.Fatalf("the board from the page's row: %#v, want %#v", got, want)
	}
	// A window of the page's own over the board: the native board steps aside for it.
	want = []effect{sendTo{Surface: nativeBoardSurface, Message: map[string]any{"type": "pageOver", "over": true}}, setDragBand{Height: 30}}
	if got := c.pageOverChanged(true); !reflect.DeepEqual(got, want) {
		t.Fatalf("a page window opened: %#v, want %#v", got, want)
	}
	if got := c.pageOverChanged(true); got != nil {
		t.Fatalf("the same word again: %#v, want nothing", got)
	}
	want = []effect{sendTo{Surface: nativeBoardSurface, Message: map[string]any{"type": "pageOver", "over": false}}, setDragBand{Height: 52}}
	if got := c.pageOverChanged(false); !reflect.DeepEqual(got, want) {
		t.Fatalf("the page window closed: %#v, want %#v", got, want)
	}
}

func TestASectionIsTakenOnceAndOnlyWithTheFrameUp(t *testing.T) {
	c := started()
	if got := c.sectionChosen(true, "docs"); got != nil {
		t.Fatalf("before the frame: %#v, want nothing", got)
	}
	c = loadedFrame()
	if got := c.sectionChosen(true, "board"); got != nil {
		t.Fatalf("the board shown already: %#v, want nothing", got)
	}
	if got := c.sectionChosen(false, "wizard"); got != nil {
		t.Fatalf("a section that is none: %#v, want nothing", got)
	}
	want := []effect{sendTo{Surface: "board", Message: section("docs")}, setDragBand{Height: 0}}
	if got := c.sectionChosen(true, "docs"); !reflect.DeepEqual(got, want) {
		t.Fatalf("docs: %#v, want %#v", got, want)
	}
	// The page echoes what it was told: nothing more happens.
	if got := c.sectionChosen(false, "docs"); got != nil {
		t.Fatalf("the echo: %#v, want nothing", got)
	}
}

// A fleet switched to is a new board, on its board tab with nothing of the
// page's over it.
func TestANewFrameShowsTheNativeBoardAgain(t *testing.T) {
	c := loadedFrame()
	c.sectionChosen(true, "settings")
	c.pageOverChanged(true)
	c.layout(1, "panel", "other")
	if c.section != sectionBoard || c.pageOver || !c.nativeShown() {
		t.Fatalf("after a switch: section %q, page over %v, shown %v", c.section, c.pageOver, c.nativeShown())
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
