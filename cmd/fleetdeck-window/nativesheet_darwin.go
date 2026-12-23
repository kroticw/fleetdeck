package main

/*
#include <stdlib.h>
#include "liveterminal_darwin.h"
#include "nativesheet_darwin.h"
#include "testhelpers_darwin.h"
*/
import "C"

import "unsafe"

// sheetProbe is what the native session sheet did in a window never put on
// screen, with no panel behind its address: what it showed after each step,
// and what was left alive once taken down.
type sheetProbe struct {
	states map[string]string
	// leftBy is the sheets left alive by each thing the window does to one,
	// done to a sheet of its own and counted alone.
	leftBy map[string]int
	// left and terminalsLeft: sheets and live terminals alive after the sheet
	// shown, laid out, focused and themed, and twenty more made and taken
	// down, were taken down and the run loop turned.
	left, terminalsLeft int
}

// probeSheet is a snapshot that lists the sheet's session, named and waiting.
const probeSheet = `{"sessions":[{"short":"ab12cd34","name":"fix the sheet","model":"opus","cwd":"/Users/me/src/x","waiting":"yes","costUSD":1.5,"context":{"tokens":50,"window":200}}]}`

// probeNativeSheetForTest runs the sheet through what the window does to it,
// in f's sheet view, shown. Main thread only, as every AppKit call.
func probeNativeSheetForTest(f *frame) sheetProbe {
	out := sheetProbe{states: map[string]string{}, leftBy: map[string]int{}}
	const page = "http://127.0.0.1:1/?fleet=work"
	f.showSheet(true)
	defer f.showSheet(false)
	run := func(p *surface, command string) string {
		c := C.CString(command)
		defer C.free(unsafe.Pointer(c))
		return C.GoString(C.fd_test_native_sheet_run(p.p, c))
	}
	for _, step := range []struct {
		name string
		do   func(*surface)
	}{
		{"made", func(*surface) {}},
		{"loaded", func(p *surface) { p.load(page) }},
		{"laid out", func(p *surface) {
			p.load(page)
			run(p, "snapshot:"+probeSheet)
			C.fd_test_turn_run_loop(0.1)
		}},
		{"themed", func(p *surface) { p.send(map[string]any{"type": "theme", "choice": "dark"}) }},
		{"focused", func(p *surface) {
			p.load(page)
			p.focus()
			C.fd_test_turn_run_loop(0.1)
		}},
	} {
		before := int(C.fd_native_sheet_live())
		p := newNativeSheet(f.sheet(), 1, "ab12cd34", "", true)
		step.do(p)
		p.close()
		C.fd_test_turn_run_loop(0.2)
		out.leftBy[step.name] = int(C.fd_native_sheet_live()) - before
	}

	before := int(C.fd_native_sheet_live())
	terminals := int(C.fd_live_terminals())
	n := newNativeSheet(f.sheet(), 1, "ab12cd34", "light", true)
	out.states["made"] = run(n, "")
	n.load(page)
	n.focus()
	out.states["listed"] = run(n, "snapshot:"+probeSheet)
	// Laid out: the terminal is in its pane, opens, and takes the keys.
	C.fd_test_turn_run_loop(0.2)
	out.states["laid out"] = run(n, "")
	out.states["chat escape"] = run(n, "chat-escape")
	out.states["chat paste"] = run(n, "chat-paste")
	out.states["helper"] = run(n, `snapshot:{"sessions":[{"short":"ab12cd34","state":"idle"}],"cards":[{"id":"task","path":"/cards/task.md","session":"owner","stage":"active"}],"teams":{"task":{"jobs":[{"id":"job","provider":"junie","owner":"owner","session":"ab12cd34","task":"text","state":"running","pendingDelivery":true,"base":"","worktree":"/tree","result":""}]}}}`)
	out.states["unlisted"] = run(n, `snapshot:{"sessions":[]}`)
	out.states["changed preference"] = run(n, `snapshot:{"executorView":"chat","sessions":[]}`)
	n.load(page)
	out.states["reopened"] = run(n, `snapshot:{"executorView":"chat","sessions":[{"short":"ab12cd34","executorView":"terminal"}]}`)
	n.load(page)
	out.states["resumed"] = run(n, `snapshot:{"executorView":"terminal","sessions":[{"short":"ab12cd34","executorView":"chat"}]}`)
	n.close()
	for round := 0; round < 20; round++ {
		p := newNativeSheet(f.sheet(), round, "codex:ab12", "", round%2 == 0)
		if round%2 == 0 {
			p.load(page)
			run(p, "snapshot:"+probeSheet)
		}
		p.close()
	}
	C.fd_test_turn_run_loop(0.3)
	out.left = int(C.fd_native_sheet_live()) - before
	out.terminalsLeft = int(C.fd_live_terminals()) - terminals
	return out
}
