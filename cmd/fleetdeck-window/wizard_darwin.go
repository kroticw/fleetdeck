package main

/*
#include <stdlib.h>
#include "wizard_darwin.h"
#include "testhelpers_darwin.h"
*/
import "C"

import (
	"encoding/json"
	"os"
	"sync"
	"unsafe"
)

// wizardPage is what the wizard is put up with (WizardPage in
// macos/Sources/FleetdeckCore/Wizard.swift).
type wizardPage struct {
	// URL is the address on the panel's origin the wizard was asked at.
	URL string `json:"url"`
	// Fleet is the fleet the wizard is run for, "" for the panel's first.
	Fleet    string `json:"fleet,omitempty"`
	Language string `json:"language,omitempty"`
	Glass    string `json:"glass,omitempty"`
}

// showWizard puts the wizard up natively on the window's wall
// (wizard_darwin.h), as JSON; "" takes it down. Main thread.
func (f *frame) showWizard(page string) {
	c := C.CString(page)
	defer C.free(unsafe.Pointer(c))
	C.fd_frame_show_wizard(f.p, c)
}

// wizardMessage is what the wizard says through fleetdeckWizard: Open or
// Skip (Action "open", with the fleet it was run for), or what it shows
// (Report), for a stand's log.
type wizardMessage struct {
	Action string `json:"action"`
	Fleet  string `json:"fleet"`
	Report string `json:"report"`
}

// wizardActionOpen is Open or Skip pressed: the fleet's board is opened.
const wizardActionOpen = "open"

// wizardReportPrefix is the window's log line for the wizard's report on a
// stand. scripts/standcheck reads it (wizardPrefix there).
const wizardReportPrefix = "fleetdeck-window: the wizard reports: "

// wizardEvents is where the wizard's messages go (main.go). Until it is set
// they go nowhere.
var wizardEvents = struct {
	sync.Mutex
	said func(m wizardMessage, raw string)
}{}

func setWizardEvents(said func(m wizardMessage, raw string)) {
	wizardEvents.Lock()
	defer wizardEvents.Unlock()
	wizardEvents.said = said
}

//export fleetdeckWizard
func fleetdeckWizard(message *C.char) {
	raw := C.GoString(message)
	var m wizardMessage
	if json.Unmarshal([]byte(raw), &m) != nil {
		return
	}
	wizardEvents.Lock()
	said := wizardEvents.said
	wizardEvents.Unlock()
	if said != nil {
		said(m, raw)
	}
}

// wizardProbe is what the wizard did in a frame of the tests' own: what it
// showed after each step, what it said, and what was left alive once taken
// down.
type wizardProbe struct {
	states map[string]string
	band   string
	said   []string
	left   int
	home   string
}

func wizardRun(f *frame, command string) string {
	c := C.CString(command)
	defer C.free(unsafe.Pointer(c))
	return C.GoString(C.fd_test_wizard_run(f.p, c))
}

// probeWizardSnapshot is a fleet led by a, with a session waiting.
const probeWizardSnapshot = `{"fleet":"work","fleets":["work"],"orchestratorSession":"a","accent":"teal","sessions":[` +
	`{"short":"a","label":"lead","cwd":"/w","state":"working","context":{"tokens":50000,"window":200000}},` +
	`{"short":"b","cwd":"/b","state":"waiting","needs":"Proceed?"},` +
	`{"short":"c","fleets":["home"]}]}`

// probeWizardForTest puts the wizard up in f, walks both steps with the
// panel's answers handed in, and takes it down again and again. Main thread
// only.
func probeWizardForTest(f *frame) wizardProbe {
	home, _ := os.UserHomeDir()
	out := wizardProbe{states: map[string]string{}, home: home}
	setWizardEvents(func(m wizardMessage, raw string) {
		if m.Report == "" {
			out.said = append(out.said, raw)
		}
	})
	defer setWizardEvents(nil)
	before := int(C.fd_wizards_live())
	show := func(p wizardPage) {
		raw, _ := json.Marshal(p)
		f.showWizard(string(raw))
	}
	f.setDragBand(0)
	page := wizardPage{URL: probePanelURL, Language: "en", Glass: string(glassModeGlass)}
	out.states["none"] = wizardRun(f, "")
	show(page)
	out.states["up"] = wizardRun(f, "")
	out.band = panelScreensRun(f, "")
	out.states["folder"] = wizardRun(f, "state:folder:"+home+"/fleetdeck")
	out.states["noPath"] = wizardRun(f, "fill: ")
	out.states["refused"] = wizardRun(f, "press:create")
	out.states["outside"] = wizardRun(f, "chose:/")
	out.states["chosen"] = wizardRun(f, "chose:"+home+"/Projects/")
	out.states["failed"] = wizardRun(f, `setup:{"ok":false,"steps":[{"name":"board","error":"the folder is not empty"}]}`)
	out.states["noHandover"] = wizardRun(f, "handover:none")
	out.states["handedOver"] = wizardRun(f, `setup:{"ok":true,"steps":[{"name":"board","note":"made"},{"name":"docs","note":"made"}]}`)
	out.states["preview"] = wizardRun(f, `preview:{"message":"Read the brief","path":"/w/board/ORCHESTRATOR.md","brief":"b","name":"orchestrator","workspace":"/w","canStart":false}`)
	out.states["sessions"] = wizardRun(f, "snapshot:"+probeWizardSnapshot)
	out.states["chosenSession"] = wizardRun(f, "press:session:b")
	out.states["chosenCurrent"] = wizardRun(f, "press:session:a")
	out.states["newRefused"] = wizardRun(f, "press:new")
	out.states["appointed"] = wizardRun(f, `appointed:{"ok":true,"steps":[{"name":"send","note":"sent"}]}`)
	out.states["skip"] = wizardRun(f, "press:skip")
	f.showWizard("")
	out.states["down"] = wizardRun(f, "")
	// Asked at the wizard's address of a fleet: the panel is set up.
	fleet := wizardPage{URL: probePanelURL + "setup.html?fleet=work", Fleet: "work", Language: "ru", Glass: string(glassModeOpaque)}
	show(fleet)
	out.states["configured"] = wizardRun(f, "state:configured")
	out.states["open"] = wizardRun(f, "press:open")
	f.showWizard("")

	for round := 0; round < 20; round++ {
		show(page)
		wizardRun(f, "state:configured")
		wizardRun(f, "snapshot:"+probeWizardSnapshot)
		wizardRun(f, "press:session:b")
		f.showWizard("")
	}
	C.fd_test_turn_run_loop(0.3)
	out.left = int(C.fd_wizards_live()) - before
	return out
}
