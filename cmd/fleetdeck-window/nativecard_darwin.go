package main

/*
#include <stdlib.h>
#include "liveterminal_darwin.h"
#include "nativecard_darwin.h"
#include "testhelpers_darwin.h"
*/
import "C"

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"unsafe"
)

// cardProbe is what the native card sheet and reader did in a window never
// put on screen, with no panel behind their address: what they showed after
// each step, and what was left alive once taken down.
type cardProbe struct {
	states map[string]string
	// leftBy is the sheets left alive by each thing the window does to one,
	// done to a sheet of its own and counted alone.
	leftBy map[string]int
	// left and terminalsLeft: sheets and live terminals alive after a card
	// sheet with its author's session docked and open, a reader, and twenty
	// more of each made and taken down, and the run loop turned.
	left, terminalsLeft int
}

// probeCardSnapshot lists a card whose body links a document and its
// session, live; probeCardDocs is the documentation list naming the document.
const (
	probeCardSnapshot = `{"sessions":[{"short":"ab12cd34","name":"write the report","waiting":"no"}],` +
		`"cards":[{"path":"/b/active/T-7.md","id":"T-7","title":"Report","stage":"active","progress":40,"session":"ab12cd34","links":["report","T-8"]},` +
		`{"path":"/b/new/T-8.md","id":"T-8","title":"Next","stage":"new","links":["T-7"]}]}`
	probeCardDocs = `[{"path":"/d/report.md","title":"report.md","root":"/d","session":"ab12cd34"}]`
)

// probeNativeCardForTest runs the card sheet and the reader through what the
// window does to them, in f's sheet view, shown. Main thread only.
func probeNativeCardForTest(f *frame) cardProbe {
	out := cardProbe{states: map[string]string{}, leftBy: map[string]int{}}
	const page = "http://127.0.0.1:1/?fleet=work"
	f.showSheet(true)
	defer f.showSheet(false)
	run := func(p *surface, command string) string {
		c := C.CString(command)
		defer C.free(unsafe.Pointer(c))
		return C.GoString(C.fd_test_native_card_run(p.p, c))
	}
	for _, step := range []struct {
		name string
		do   func(*surface)
	}{
		{"made", func(*surface) {}},
		{"loaded", func(p *surface) { p.load(page) }},
		{"listed", func(p *surface) {
			p.load(page)
			run(p, "snapshot:"+probeCardSnapshot)
			run(p, "docs:"+probeCardDocs)
			C.fd_test_turn_run_loop(0.1)
		}},
		{"themed", func(p *surface) { p.send(map[string]any{"type": "theme", "choice": "dark"}) }},
		{"focused", func(p *surface) {
			p.load(page)
			p.focus()
			C.fd_test_turn_run_loop(0.1)
		}},
	} {
		before := int(C.fd_native_card_live())
		p := newNativeCard(f.sheet(), cardSurface, 1, "/b/active/T-7.md", "", "", false, "")
		step.do(p)
		p.close()
		C.fd_test_turn_run_loop(0.2)
		out.leftBy[step.name] = int(C.fd_native_card_live()) - before
	}

	before := int(C.fd_native_card_live())
	terminals := int(C.fd_live_terminals())
	// A stand's card sheet: on the card's document, its author's session open below.
	c := newNativeCard(f.sheet(), cardSurface, 1, "/b/active/T-7.md", "report", "light", true, "carddoc-bottom")
	out.states["card made"] = run(c, "")
	c.load(page)
	c.focus()
	out.states["quote layout"] = run(c, "quote-layout")
	out.states["card listed"] = run(c, "snapshot:"+probeCardSnapshot)
	out.states["card docs"] = run(c, "docs:"+probeCardDocs)
	C.fd_test_turn_run_loop(0.2)
	out.states["card laid out"] = run(c, "")
	// The list the sheet asked the panel for has failed by now, with no panel
	// behind the address, and taken the documents away: given again.
	run(c, "docs:"+probeCardDocs)
	run(c, "pick:/d/report.md")
	C.fd_test_turn_run_loop(0.2)
	out.states["card report"] = run(c, "report")
	out.states["chat escape"] = run(c, "chat-escape")
	c.close()

	probeStoppedCard(f, run, out.states)

	// The documents' list answered before the first snapshot brought the card,
	// as on CI's runners: the sheet still opens on the document asked for.
	early := newNativeCard(f.sheet(), cardSurface, 3, "/b/active/T-7.md", "report", "light", false, "")
	early.load(page)
	run(early, "docs:"+probeCardDocs)
	out.states["card docs first"] = run(early, "snapshot:"+probeCardSnapshot)
	early.close()

	r := newNativeCard(f.sheet(), readerSurface, 2, "/d/report.md", "", "", false, "")
	r.load(page)
	out.states["reader"] = run(r, "snapshot:"+probeCardSnapshot)
	r.close()

	for round := 0; round < 20; round++ {
		kind := cardSurface
		if round%2 == 1 {
			kind = readerSurface
		}
		p := newNativeCard(f.sheet(), kind, round, "/b/active/T-7.md", "report", "", round%4 == 0, "carddoc-right")
		p.load(page)
		run(p, "snapshot:"+probeCardSnapshot)
		run(p, "docs:"+probeCardDocs)
		p.close()
	}
	C.fd_test_turn_run_loop(0.3)
	out.left = int(C.fd_native_card_live()) - before
	out.terminalsLeft = int(C.fd_live_terminals()) - terminals
	return out
}

// Exercise the real AppKit editor against a loopback panel with no executor.
func probeStoppedCard(f *frame, run func(*surface, string) string, states map[string]string) {
	var sends, resumes, switches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch r.URL.Path {
		case "/api/sessions/ab12cd34/conversation":
			var msg struct{ Text, ClientID, Mode string }
			if json.NewDecoder(r.Body).Decode(&msg) == nil && msg.Text == "hello" && msg.ClientID != "" && msg.Mode == "" {
				sends.Add(1)
			}
		case "/api/sessions/ab12cd34/resume":
			resumes.Add(1)
		case "/api/sessions/ab12cd34/view":
			var v struct{ Mode string }
			if json.NewDecoder(r.Body).Decode(&v) == nil && v.Mode == "terminal" {
				switches.Add(1)
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c := newNativeCard(f.sheet(), cardSurface, 4, "/b/active/T-7.md", "", "light", true, "carddoc-bottom")
	defer c.close()
	c.load(srv.URL + "/?fleet=work")
	stopped := strings.Replace(probeCardSnapshot, `"waiting":"no"`, `"waiting":"no","lifecycle":"stopped"`, 1)
	run(c, "snapshot:"+stopped)
	wait := func(ready func() bool) {
		for range 100 {
			C.fd_test_turn_run_loop(0.02)
			if ready() {
				return
			}
		}
	}
	wait(func() bool { return run(c, "write-draft") == "written" })
	run(c, "snapshot:"+stopped)
	if sends.Load() != 0 || resumes.Load() != 0 {
		return
	}
	wait(func() bool { return run(c, "submit-draft") == "submitted" })
	wait(func() bool { return sends.Load() > 0 })
	run(c, "snapshot:"+probeCardSnapshot)
	if run(c, "dock-mode") == "chat" && sends.Load() == 1 && resumes.Load() == 0 {
		states["stopped send"] = "ok"
	}
	run(c, "snapshot:"+stopped)
	run(c, "resume-terminal")
	wait(func() bool { return resumes.Load() > 0 })
	run(c, "snapshot:"+probeCardSnapshot)
	wait(func() bool { return run(c, "dock-mode") == "terminal" })
	if run(c, "dock-mode") == "terminal" && resumes.Load() == 1 && switches.Load() == 1 && sends.Load() == 1 {
		states["stopped terminal"] = "ok"
	}
}
