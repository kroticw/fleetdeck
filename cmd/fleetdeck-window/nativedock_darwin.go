package main

/*
#include <stdlib.h>
#include "frame_darwin.h"
#include "liveterminal_darwin.h"
#include "nativedock_darwin.h"
#include "testhelpers_darwin.h"
*/
import "C"

// dockProbe is what a card's docked native terminal did in a window never put
// on screen, with no panel behind its address: what it showed after each
// step, and what was left alive once taken down.
type dockProbe struct {
	states map[string]string
	// left and terminalsLeft: docks and live terminals alive after the dock
	// was attached, let go, attached again and taken down, and twenty more made,
	// attached or not and taken down, and the run loop turned.
	left, terminalsLeft int
}

// probeDockBox is where the probe's card sheet keeps the terminal's box.
var probeDockBox = rect{X: 420, Y: 360, W: 600, H: 280}

// probeNativeDockForTest runs the dock through what the window does to it, in
// f's dock view. Main thread only, as every AppKit call.
func probeNativeDockForTest(f *frame) dockProbe {
	out := dockProbe{states: map[string]string{}}
	const page = "http://127.0.0.1:1/?fleet=work"
	run := func(d *surface) string { return C.GoString(C.fd_test_native_dock_run(d.p)) }
	before := int(C.fd_native_dock_live())
	terminals := int(C.fd_live_terminals())

	d := newNativeDock(f.dock(), f.board(), 1, "ab12cd34", "", true)
	d.load(page)
	out.states["made"] = run(d)
	f.placeDock(probeDockBox, true)
	d.attachDock(true)
	C.fd_test_turn_run_loop(0.2)
	out.states["attached"] = run(d)
	d.focus()
	out.states["focused"] = run(d)
	f.placeDock(probeDockBox, false)
	d.attachDock(false)
	out.states["let go"] = run(d)
	moved := rect{X: 700, Y: 120, W: 380, H: 500}
	f.placeDock(moved, true)
	d.attachDock(true)
	C.fd_test_turn_run_loop(0.2)
	out.states["moved"] = run(d)
	d.send(map[string]any{"type": "theme", "choice": "dark"})
	d.close()
	f.placeDock(rect{}, false)

	for round := 0; round < 20; round++ {
		p := newNativeDock(f.dock(), f.board(), round, "codex:ab12", "light", round%2 == 0)
		p.load(page)
		if round%2 == 0 {
			p.attachDock(true)
		}
		p.close()
	}
	C.fd_test_turn_run_loop(0.3)
	out.left = int(C.fd_native_dock_live()) - before
	out.terminalsLeft = int(C.fd_live_terminals()) - terminals
	return out
}
