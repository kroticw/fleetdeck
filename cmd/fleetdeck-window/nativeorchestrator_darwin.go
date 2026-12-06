package main

/*
#include <stdlib.h>
#include "liveterminal_darwin.h"
#include "nativeorchestrator_darwin.h"
#include "testhelpers_darwin.h"
*/
import "C"

import "unsafe"

// orchestratorProbe is what the native orchestrator panel did in a window
// never put on screen, with no panel behind its address: what it showed after
// each step, its stand reports, and what was left alive once taken down.
type orchestratorProbe struct {
	states  map[string]string
	reports map[string]string
	// leftBy is the panels left alive by each thing the window does to one,
	// done to a panel of its own and counted alone.
	leftBy map[string]int
	// left and terminalsLeft: panels and live terminals alive after the
	// panel shown, given a terminal, focused, folded and measured, and twenty
	// more made and taken down, were taken down and the run loop turned.
	left, terminalsLeft int
}

// The snapshots the probe hands the panel: the pin listed, the pin not
// listed, nothing pinned.
const (
	probePinned   = `{"orchestratorSession":"0c7e1a2b","sessions":[{"short":"0c7e1a2b","name":"orchestrator"}],"orchestratorBriefMissing":true,"orchestratorBriefPath":"/b/orchestrator.md"}`
	probeUnlisted = `{"orchestratorSession":"0c7e1a2b","sessions":[{"short":"ffff"}]}`
	probeUnpinned = `{"sessions":[{"short":"ffff"}]}`
)

// probeNativeOrchestratorForTest runs the panel through what the window does
// to it, in f's orchestrator panel. Main thread only, as every AppKit call.
func probeNativeOrchestratorForTest(f *frame) orchestratorProbe {
	out := orchestratorProbe{states: map[string]string{}, reports: map[string]string{}, leftBy: map[string]int{}}
	const page = "http://127.0.0.1:1/?fleet=work"
	content := f.panelContent("orchestrator")
	run := func(p *surface, command string) string {
		c := C.CString(command)
		defer C.free(unsafe.Pointer(c))
		return C.GoString(C.fd_test_native_orchestrator_run(p.p, c))
	}
	reports := func(p *surface) string { return C.GoString(C.fd_test_native_orchestrator_reports(p.p)) }
	for _, step := range []struct {
		name string
		do   func(*surface)
	}{
		{"loaded", func(p *surface) { p.load(page) }},
		{"given a terminal", func(p *surface) {
			p.load(page)
			run(p, "snapshot:"+probePinned)
			C.fd_test_turn_run_loop(0.1)
		}},
		{"themed", func(p *surface) { p.send(map[string]any{"type": "theme", "choice": "dark"}) }},
		{"folded", func(p *surface) { p.send(map[string]any{"type": "folded", "folded": true}) }},
		{"measured", func(p *surface) { reports(p) }},
		{"focused", func(p *surface) { p.focus() }},
	} {
		before := int(C.fd_native_orchestrator_live())
		p := newNativeOrchestrator(content, 1, glassModeGlass, true, "")
		step.do(p)
		p.close()
		C.fd_test_turn_run_loop(0.2)
		out.leftBy[step.name] = int(C.fd_native_orchestrator_live()) - before
	}

	before := int(C.fd_native_orchestrator_live())
	terminals := int(C.fd_live_terminals())
	n := newNativeOrchestrator(content, 1, glassModeGlass, true, "check-latest")
	n.load(page)
	out.states["made"] = run(n, "")
	out.states["pinned"] = run(n, "snapshot:"+probePinned)
	// Laid out: the terminal is in its pane, and opens.
	C.fd_test_turn_run_loop(0.2)
	out.states["laid out"] = run(n, "")
	out.reports["open"] = reports(n)
	n.focus()
	out.states["focused"] = run(n, "")
	n.send(map[string]any{"type": "folded", "folded": true})
	f.layout(layoutFor(1512, 982, panelWidths{Orchestrator: 368, Sessions: 348, OrchestratorFolded: true}))
	out.states["folded"] = run(n, "")
	out.reports["folded"] = reports(n)
	n.send(map[string]any{"type": "folded", "folded": false})
	n.send(map[string]any{"type": "glass", "glass": "opaque"})
	f.layout(layoutFor(1512, 982, panelWidths{Orchestrator: 368, Sessions: 348}))
	C.fd_test_turn_run_loop(0.2)
	out.states["unfolded"] = run(n, "")
	out.reports["opaque"] = reports(n)
	n.send(map[string]any{"type": "focusTerminal"})
	out.states["focusTerminal"] = run(n, "")
	n.send(map[string]any{"type": "updateProgress", "step": "checking"})
	out.states["checking"] = run(n, "")
	out.states["unlisted"] = run(n, "snapshot:"+probeUnlisted)
	out.states["unpinned"] = run(n, "snapshot:"+probeUnpinned)
	n.close()
	for round := 0; round < 20; round++ {
		p := newNativeOrchestrator(content, round, glassModeOpaque, round%2 == 0, "")
		if round%2 == 0 {
			p.load(page)
			run(p, "snapshot:"+probePinned)
		}
		p.close()
	}
	C.fd_test_turn_run_loop(0.3)
	out.left = int(C.fd_native_orchestrator_live()) - before
	out.terminalsLeft = int(C.fd_live_terminals()) - terminals
	return out
}
