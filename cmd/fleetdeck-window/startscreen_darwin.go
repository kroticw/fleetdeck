package main

/*
#include <stdlib.h>
#include "startscreen_darwin.h"
#include "panelstate_darwin.h"
#include "testhelpers_darwin.h"
*/
import "C"

import (
	"encoding/json"
	"os"
	"sync"
	"unsafe"
)

// startPage is what the start screen is put up with (StartPage in
// macos/Sources/FleetdeckCore/StartScreen.swift).
type startPage struct {
	// URL is the start address on the panel's origin, which the screen reads
	// the panel from.
	URL string `json:"url"`
	// OpenNew opens the new fleet form from the start ("#new").
	OpenNew bool `json:"openNew,omitempty"`
	// Last is the fleet the window last showed a board of.
	Last     string `json:"last,omitempty"`
	Language string `json:"language,omitempty"`
	Glass    string `json:"glass,omitempty"`
}

// showStart puts the start screen up natively over the board's web view
// (startscreen_darwin.h), as JSON; "" takes it down. Main thread.
func (f *frame) showStart(page string) {
	c := C.CString(page)
	defer C.free(unsafe.Pointer(c))
	C.fd_frame_show_start(f.p, c)
}

// startScreenMessage is what the start screen says through
// fleetdeckStartScreen: a fleet chosen (Action "open"), or what it shows
// (Report), for a stand's log.
type startScreenMessage struct {
	Action string `json:"action"`
	Fleet  string `json:"fleet"`
	Report string `json:"report"`
}

// startActionOpen is a fleet's row pressed: its board is opened.
const startActionOpen = "open"

// startScreenReportPrefix is the window's log line for the start screen's
// report on a stand. scripts/standcheck reads it (startPrefix there).
const startScreenReportPrefix = "fleetdeck-window: the start screen reports: "

// startScreenEvents is where the start screen's messages go (main.go). Until
// it is set they go nowhere.
var startScreenEvents = struct {
	sync.Mutex
	said func(m startScreenMessage, raw string)
}{}

func setStartScreenEvents(said func(m startScreenMessage, raw string)) {
	startScreenEvents.Lock()
	defer startScreenEvents.Unlock()
	startScreenEvents.said = said
}

//export fleetdeckStartScreen
func fleetdeckStartScreen(message *C.char) {
	raw := C.GoString(message)
	var m startScreenMessage
	if json.Unmarshal([]byte(raw), &m) != nil {
		return
	}
	startScreenEvents.Lock()
	said := startScreenEvents.said
	startScreenEvents.Unlock()
	if said != nil {
		said(m, raw)
	}
}

// startScreenProbe is what the start screen did in a frame of the tests' own:
// what it showed after each step, what it said, and what was left alive once
// taken down.
type startScreenProbe struct {
	states map[string]string
	band   string
	said   []string
	left   int
	home   string
}

func startScreenRun(f *frame, command string) string {
	c := C.CString(command)
	defer C.free(unsafe.Pointer(c))
	return C.GoString(C.fd_test_start_screen_run(f.p, c))
}

// probeStartSnapshot is a panel of three fleets: one of work's sessions
// waiting, one no fleet claims, a stopped one of home's.
const probeStartSnapshot = `{"fleet":"work","fleets":["work","home","lab"],"accent":"teal","sessions":[` +
	`{"id":"1","short":"a","fleets":["work"],"waiting":"yes","lifecycle":"running"},` +
	`{"id":"2","short":"b","waiting":"no","lifecycle":"running"},` +
	`{"id":"3","short":"c","fleets":["home"],"waiting":"no","lifecycle":"stopped"}]}`

// probeStartScreenForTest puts the start screen up in f, fills it, presses its
// buttons, and takes it down again and again. Main thread only.
func probeStartScreenForTest(f *frame) startScreenProbe {
	home, _ := os.UserHomeDir()
	out := startScreenProbe{states: map[string]string{}, home: home}
	setStartScreenEvents(func(m startScreenMessage, raw string) {
		if m.Report == "" {
			out.said = append(out.said, raw)
		}
	})
	defer setStartScreenEvents(nil)
	before := int(C.fd_start_screens_live())
	show := func(p startPage) {
		raw, _ := json.Marshal(p)
		f.showStart(string(raw))
	}
	f.setDragBand(0)
	page := startPage{URL: probePanelURL, Last: "home", Language: "en", Glass: string(glassModeGlass)}
	out.states["none"] = startScreenRun(f, "")
	show(page)
	out.states["up"] = startScreenRun(f, "")
	out.band = panelScreensRun(f, "")
	out.states["fleets"] = startScreenRun(f, "snapshot:"+probeStartSnapshot)
	out.states["lost"] = startScreenRun(f, "lost")
	startScreenRun(f, "snapshot:"+probeStartSnapshot)
	startScreenRun(f, "press:fleet:home")
	out.states["form"] = startScreenRun(f, "press:new")
	out.states["noName"] = startScreenRun(f, "press:create")
	startScreenRun(f, "fill:lab|")
	out.states["noPath"] = startScreenRun(f, "press:create")
	out.states["outside"] = startScreenRun(f, "chose:/")
	out.states["chosen"] = startScreenRun(f, "chose:"+home+"/fleets/")
	out.states["delete"] = startScreenRun(f, "press:delete:lab")
	out.states["deleteCancel"] = startScreenRun(f, "press:deleteCancel")
	out.states["cancel"] = startScreenRun(f, "press:cancel")
	f.showStart("")
	out.states["down"] = startScreenRun(f, "")
	page.OpenNew = true
	show(page)
	out.states["openNew"] = startScreenRun(f, "")
	f.showStart("")

	for round := 0; round < 20; round++ {
		show(page)
		startScreenRun(f, "snapshot:"+probeStartSnapshot)
		startScreenRun(f, "press:delete:lab")
		f.showStart("")
	}
	C.fd_test_turn_run_loop(0.3)
	out.left = int(C.fd_start_screens_live()) - before
	return out
}
