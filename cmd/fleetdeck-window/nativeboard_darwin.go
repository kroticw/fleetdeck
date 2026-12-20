package main

/*
#include <stdlib.h>
#include "frame_darwin.h"
#include "nativeboard_darwin.h"
#include "testhelpers_darwin.h"
*/
import "C"

import (
	"encoding/json"
	"fmt"
	"strings"
	"unsafe"
)

// boardProbe is what the native board did in a window never put on screen,
// with no panel behind its address: what it showed after each step, its stand
// reports, the calls it made to the window, and what was left alive once
// taken down.
type boardProbe struct {
	states  map[string]string
	reports map[string]string
	// calls is each binding the board called, with its argument as JSON.
	calls []string
	// layerIndex, boardIndex and scrimIndex are the board layer's, the board
	// page's and the scrim's places among the frame root's views.
	layerIndex, boardIndex, scrimIndex int
	// scrollTops is the done column's scroll after the stand's probe asked
	// for it and after each of the snapshots that followed.
	scrollTops []string
	// standOpens is what a stand's board asked the window to open, as JSON.
	standOpens []string
	leftBy     map[string]int
	left       int
}

// probeBoardSnapshot is a board with a card in every state the tiles draw,
// and more done cards than the done column has room for.
func probeBoardSnapshot() string {
	cards := []string{
		`{"path":"/b/new/T-1.md","id":"T-1","title":"Write the plan","stage":"new","zone":"urgent","repo":"src/fleetdeck","created":"2026-12-01"}`,
		`{"path":"/b/active/T-2.md","id":"T-2","title":"Draw the board","stage":"active","zone":"planned","session":"ab12cd34","progress":40,"links":["report"]}`,
		`{"path":"/b/review/T-3.md","id":"T-3","title":"Check the moves","stage":"review","zone":"unplanned","session":"cd34ef56","progress":80}`,
		`{"path":"/b/blocked/T-4.md","id":"T-4","title":"A session gone","stage":"blocked","session":"dead0000","progress":10}`,
		`{"path":"/b/active/T-6.md","title":"No number","stage":"active","zone":"niceToHave","session":"0ff0ff00","progress":20}`,
		`{"path":"/b/new/broken.md","parseError":"yaml: line 3: mapping values are not allowed"}`,
	}
	for i := 0; i < 24; i++ {
		cards = append(cards, fmt.Sprintf(`{"path":"/b/done/T-%d.md","id":"T-%d","title":"Finished task %d","stage":"done","zone":"planned","progress":100}`, 100+i, 100+i, i))
	}
	return `{"language":"en","codexEnabled":true,"canStartWork":true,` +
		`"domains":[{"name":"VPN","dir":"vpn","repos":["vpn/a"]},{"name":"Home","repos":["home/x"]}],` +
		`"sessions":[{"short":"ab12cd34","name":"board","waiting":"no"},{"short":"cd34ef56","name":"moves","waiting":"yes"},{"short":"0ff0ff00","name":"paused","waiting":"no"}],` +
		`"orphanCards":["/b/blocked/T-4.md"],"stoppedCards":["/b/active/T-6.md"],"cards":[` + strings.Join(cards, ",") + `]}`
}

const probeBoardDocs = `[{"path":"/d/report.md","title":"report.md","root":"/d","created":"2026-12-02T10:00:00Z"},` +
	`{"path":"/d/notes.md","title":"notes.md","root":"/d","created":"2026-12-03T10:00:00Z"}]`

// probeNativeBoardForTest runs the native board through what the panel, the
// operator and the window do to it, in f's board layer. Main thread only.
func probeNativeBoardForTest(f *frame) boardProbe {
	out := boardProbe{states: map[string]string{}, reports: map[string]string{}, leftBy: map[string]int{}}
	const page = "http://127.0.0.1:1/?fleet=work"
	root := C.fd_test_root(f.p)
	out.layerIndex = int(C.fd_test_subview_index(root, f.boardLayer()))
	out.boardIndex = int(C.fd_test_subview_index(root, f.board()))
	out.scrimIndex = int(C.fd_test_subview_index(root, C.fd_test_scrim(f.p)))
	run := func(p *surface, command string) string {
		c := C.CString(command)
		defer C.free(unsafe.Pointer(c))
		return C.GoString(C.fd_test_native_board_run(p.p, c))
	}
	setSurfaceEvents(func(surface, message, _ string, _ bool) {
		if call, err := parseSurfaceCall(message); err == nil && surfaceKind(surface) == nativeBoardSurface {
			out.calls = append(out.calls, call.Name+" "+string(call.Args))
		}
	})
	defer setSurfaceEvents(func(string, string, string, bool) {})

	for _, step := range []struct {
		name string
		do   func(*surface)
	}{
		{"made", func(*surface) {}},
		{"loaded", func(p *surface) { p.load(page) }},
		{"listed", func(p *surface) {
			p.load(page)
			run(p, "isolate")
			run(p, "snapshot:"+probeBoardSnapshot())
			C.fd_test_turn_run_loop(0.1)
		}},
		{"themed", func(p *surface) { p.send(map[string]any{"type": "theme", "choice": "dark"}) }},
		{"focused", func(p *surface) {
			p.load(page)
			p.focus()
		}},
	} {
		before := int(C.fd_native_board_live())
		p := newNativeBoard(f.boardLayer(), 1, glassModeGlass, false, "")
		step.do(p)
		p.close()
		C.fd_test_turn_run_loop(0.2)
		out.leftBy[step.name] = int(C.fd_native_board_live()) - before
	}

	// Reload before the queued submission has had a turn on the main actor.
	for _, outcome := range []string{"success", "failure"} {
		surface := newNativeBoard(f.boardLayer(), 1, glassModeGlass, false, "")
		surface.load(page)
		run(surface, "isolate")
		run(surface, "snapshot:{}")
		run(surface, "form")
		out.states["submitted "+outcome] = run(surface, "submitFixture:"+outcome)
		surface.load(page)
		const saved = "snapshot:{\"cards\":[{\"path\":\"/saved.md\",\"stage\":\"new\",\"title\":\"Draft\"}]}"
		if outcome == "success" {
			run(surface, saved)
		} else {
			run(surface, "snapshot:{}")
		}
		for range 50 {
			C.fd_test_turn_run_loop(0.02)
			state := run(surface, "")
			out.states["reloaded "+outcome] = state
			if !strings.Contains(state, "\"ghosts\":[\"Draft\"]") {
				break
			}
		}
		surface.close()
	}

	before := int(C.fd_native_board_live())
	b := newNativeBoard(f.boardLayer(), 1, glassModeGlass, true, "")
	out.states["made"] = run(b, "isolate")
	b.load(page)
	snap := probeBoardSnapshot()
	out.states["listed"] = run(b, "snapshot:"+snap)
	C.fd_test_turn_run_loop(0.3)
	out.states["resized"] = run(b, "resize:active")
	out.states["found"] = run(b, "find:draw")
	run(b, "find:")
	out.states["unfolded"] = run(b, "fold:done")
	out.states["older"] = run(b, "older")
	out.states["recent"] = run(b, "older")
	out.states["found old"] = run(b, "find:Finished task 0")
	out.states["cleared"] = run(b, "find:")
	C.fd_test_turn_run_loop(0.3)
	out.states["drag new"] = run(b, "drag:/b/new/T-1.md:review")
	out.states["drag live"] = run(b, "drag:/b/active/T-2.md:done")
	out.states["pending"] = run(b, "begin:/b/new/T-1.md:active")
	out.states["form"] = run(b, "form")
	C.fd_test_turn_run_loop(0.3)
	for _, kind := range []string{"controls", "topband", "scrolling"} {
		out.reports[kind] = run(b, "report:"+kind)
	}
	// The stand's scrolled column: scrolled once it is taller than its room,
	// then measured after two more snapshots.
	run(b, "form")
	run(b, "stand")
	C.fd_test_turn_run_loop(0.2)
	out.scrollTops = append(out.scrollTops, run(b, "scrollTop:done"))
	for i := 0; i < 2; i++ {
		run(b, "snapshot:"+snap)
		C.fd_test_turn_run_loop(0.2)
		out.scrollTops = append(out.scrollTops, run(b, "scrollTop:done"))
	}
	run(b, "stand")
	out.states["docs"] = run(b, "choose:docs")
	out.states["docs listed"] = run(b, "docs:"+probeBoardDocs)
	// Settings are no tab: a section that is none is not taken.
	out.states["settings"] = run(b, "choose:settings")
	out.states["board again"] = run(b, "choose:board")
	// The domain windows, as the sessions list opens them.
	out.states["domain new"] = run(b, "domain:")
	out.states["domain found"] = run(b, "domainFound:src/vpn:vpn/a,vpn/b")
	// No panel behind the address: the create is refused, and says why.
	run(b, "domainCreate")
	C.fd_test_turn_run_loop(0.5)
	out.states["domain refused"] = run(b, "")
	out.states["domain repos"] = run(b, "domain:VPN")
	out.states["domain offered"] = run(b, "domainInDir:vpn/a,vpn/b")
	out.states["domain confirm"] = run(b, "domainDelete")
	out.states["domain esc"] = run(b, "key:esc")
	out.states["domain gone"] = run(b, "domain:Nobody")
	out.states["error"] = run(b, `snapshot:{"boardError":"the board's directory is gone"}`)
	b.close()

	// A stand that asked for a session and a card's document open: the board
	// asks the window for them once a snapshot names them, and once only.
	mark := len(out.calls)
	s := newNativeBoard(f.boardLayer(), 2, glassModeGlass, true, "session,carddoc-bottom")
	s.load(page)
	run(s, "isolate")
	standSnap := strings.Replace(snap, `{"language":"en",`, `{"language":"en","orchestratorSession":"ab12cd34",`, 1)
	run(s, "snapshot:"+standSnap)
	run(s, "snapshot:"+standSnap)
	s.close()
	for _, call := range out.calls[mark:] {
		if strings.HasPrefix(call, "fleetdeckOpen ") {
			out.standOpens = append(out.standOpens, strings.TrimPrefix(call, "fleetdeckOpen "))
		}
	}

	for round := 0; round < 20; round++ {
		p := newNativeBoard(f.boardLayer(), round, glassModeOpaque, round%2 == 0, "newcard")
		p.load(page)
		run(p, "isolate")
		run(p, "snapshot:"+snap)
		p.close()
	}
	C.fd_test_turn_run_loop(0.3)
	out.left = int(C.fd_native_board_live()) - before
	return out
}

// boardCalls is the board's calls to binding, their arguments as JSON.
func (p boardProbe) boardCalls(binding string) []json.RawMessage {
	var out []json.RawMessage
	for _, call := range p.calls {
		if name, args, ok := strings.Cut(call, " "); ok && name == binding {
			out = append(out, json.RawMessage(args))
		}
	}
	return out
}
