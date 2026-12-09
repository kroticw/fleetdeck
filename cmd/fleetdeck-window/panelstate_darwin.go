package main

/*
#include <stdlib.h>
#include "panelstate_darwin.h"
#include "frame_darwin.h"
#include "testhelpers_darwin.h"
*/
import "C"

import (
	"encoding/json"
	"errors"
	"sync"
	"unsafe"

	"github.com/kroticw/fleetdeck/internal/supervisor"
)

// showState puts one of the window's own pages up natively over the board
// (panelstate_darwin.h), as JSON; "" takes it down. Main thread.
func (f *frame) showState(page string) {
	c := C.CString(page)
	defer C.free(unsafe.Pointer(c))
	C.fd_frame_show_state(f.p, c)
}

// showNotice puts the notice about a panel of another build up across the
// window's bottom, as JSON; "" takes it down. Main thread.
func (f *frame) showNotice(notice string) {
	c := C.CString(notice)
	defer C.free(unsafe.Pointer(c))
	C.fd_frame_show_notice(f.p, c)
}

// panelStateMessage is what the native screens say through fleetdeckPanelState:
// a press on a button (Action, with the PID the notice names for "replace"),
// or what one shows (Report), for a stand's log.
type panelStateMessage struct {
	Action string `json:"action"`
	PID    int    `json:"pid"`
	Report string `json:"report"`
}

// The actions the screens' buttons ask for (ScreenAction in
// macos/Sources/FleetdeckCore/PanelScreens.swift).
const (
	panelActionRetry   = "retry"
	panelActionReload  = "reload"
	panelActionReplace = "replace"
)

// The window's log lines for the screens' reports on a stand.
// scripts/standcheck reads the state screen's (panelStatePrefix there).
const (
	panelStateReportPrefix  = "fleetdeck-window: the panel state screen reports: "
	panelNoticeReportPrefix = "fleetdeck-window: the panel notice reports: "
)

// panelStateReportLine is the log line for a screen's report, "" for a
// message that is no report.
func panelStateReportLine(m panelStateMessage, raw string) string {
	switch m.Report {
	case "panelState":
		return panelStateReportPrefix + raw
	case "panelNotice":
		return panelNoticeReportPrefix + raw
	}
	return ""
}

// panelStateEvents is where the screens' messages go (main.go). Until it is
// set they go nowhere.
var panelStateEvents = struct {
	sync.Mutex
	said func(m panelStateMessage, raw string)
}{}

func setPanelStateEvents(said func(m panelStateMessage, raw string)) {
	panelStateEvents.Lock()
	defer panelStateEvents.Unlock()
	panelStateEvents.said = said
}

//export fleetdeckPanelState
func fleetdeckPanelState(message *C.char) {
	raw := C.GoString(message)
	var m panelStateMessage
	if json.Unmarshal([]byte(raw), &m) != nil {
		return
	}
	panelStateEvents.Lock()
	said := panelStateEvents.said
	panelStateEvents.Unlock()
	if said != nil {
		said(m, raw)
	}
}

// panelScreensProbe is what the window's own screens did in a frame of the
// tests' own: what they showed after each step, what their buttons said, and
// what was left alive once taken down.
type panelScreensProbe struct {
	states map[string]string
	said   []string
	left   int
}

func panelScreensRun(f *frame, command string) string {
	c := C.CString(command)
	defer C.free(unsafe.Pointer(c))
	return C.GoString(C.fd_test_panel_screens_run(f.p, c))
}

const probePanelURL = "http://127.0.0.1:1/"

// probeOwnPages is each of the window's own pages, as the screen and the
// controller make them, in English; the failed start last.
func probeOwnPages() []*ownPage {
	pages := []*ownPage{
		{State: ownStarting, URL: probePanelURL, ShownAfterMs: waitShownAfter.Milliseconds()},
		{State: ownTakingOver, URL: probePanelURL, ShownAfterMs: waitShownAfter.Milliseconds()},
		{State: ownReplacing, URL: probePanelURL, Detail: "pid 7, left by window 6"},
		{State: ownNotLoaded, URL: probePanelURL + "?fleet=work", WaitedMs: 2856},
		stagedPage(runWhere{staged: "/Applications/.fleetdeck-update/fleetdeck.app", installed: "/Applications/fleetdeck.app"}),
		failedPage(probePanelURL, supervisor.Event{State: supervisor.Failed, Err: errors.New("the panel ended: exit status 1"),
			LogTail: "fleetdeck: config: unknown field"}, "/tmp/fleetdeck.log"),
	}
	for _, p := range pages {
		p.Language = "en"
	}
	return pages
}

// probeNotice is a panel of another build the notice offers to replace.
func probeNotice() *notice {
	return &notice{URL: probePanelURL, Panel: "v0.9.0", Window: "v1.0.0", Executable: "/tmp/fleetdeck",
		Holder: &supervisor.PanelBuild{PID: 4242}, CanReplace: true}
}

// probePanelScreensForTest puts each of the window's own pages and the notice
// up in f, presses their buttons, and takes them down again and again. Main
// thread only.
func probePanelScreensForTest(f *frame) panelScreensProbe {
	out := panelScreensProbe{states: map[string]string{}}
	setPanelStateEvents(func(m panelStateMessage, raw string) {
		if m.Report == "" {
			out.said = append(out.said, raw)
		}
	})
	defer setPanelStateEvents(nil)
	before := int(C.fd_panel_screens_live())
	show := func(p *ownPage) {
		raw, _ := json.Marshal(p)
		f.showState(string(raw))
	}
	f.setDragBand(0)
	out.states["none"] = panelScreensRun(f, "")
	for _, p := range probeOwnPages() {
		show(p)
		out.states[p.State] = panelScreensRun(f, "")
	}
	out.states["pressed"] = panelScreensRun(f, "press:state")
	// Pressed twice, it asks once: the button waits for the window's answer.
	panelScreensRun(f, "press:state")
	show(&ownPage{State: ownNotLoaded, URL: probePanelURL, WaitedMs: 2856, Language: "en"})
	out.states["again"] = panelScreensRun(f, "press:state")
	raw, _ := json.Marshal(probeNotice().view())
	f.showNotice(string(raw))
	out.states["notice"] = panelScreensRun(f, "press:notice")
	f.showState("")
	out.states["noticeOnly"] = panelScreensRun(f, "")
	f.showNotice("")
	out.states["down"] = panelScreensRun(f, "")

	for round := 0; round < 20; round++ {
		for _, p := range probeOwnPages() {
			show(p)
		}
		f.showNotice(string(raw))
		f.showState("")
		f.showNotice("")
	}
	C.fd_test_turn_run_loop(0.3)
	out.left = int(C.fd_panel_screens_live()) - before
	return out
}
