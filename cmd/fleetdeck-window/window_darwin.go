package main

/*
#cgo LDFLAGS: -framework Cocoa
#include <stdlib.h>
#include "capsules_darwin.h"
#include "window_darwin.h"
*/
import "C"

import (
	"log"
	"sync"
	"unsafe"
)

// standAppearance is a stand's appearance (standAppearanceEnv), "light" or
// "dark" in place of the system's; "" off a stand.
var standAppearance string

// applyAppearance sets the window's light or dark look to the page's theme:
// "light", "dark", or "auto" for the system's -- a stand's, on a stand. The
// log says what the app is drawn in after it, as AppKit reports it: a
// screenshot said to be dark is taken on that word, not on what was asked.
func applyAppearance(choice string) {
	asked := choice
	if choice != "light" && choice != "dark" && standAppearance != "" {
		choice = standAppearance
	}
	// The system's mode, said while the app still has no appearance of its own:
	// once it has one, AppKit no longer says the system's. A stand checks its
	// system dark or light by this line.
	if system := C.GoString(C.fd_window_system_appearance()); system != "" {
		log.Printf("fleetdeck-window: the system's appearance is %s", system)
	}
	c := C.CString(choice)
	defer C.free(unsafe.Pointer(c))
	C.fd_window_set_appearance(c)
	log.Printf("fleetdeck-window: the window is drawn in %s (theme %q)", C.GoString(C.fd_window_effective_appearance()), asked)
}

// What systemappearance_darwin_test.go reads; Go test files cannot use cgo.
type systemAppearanceProbe struct {
	appBefore, appAfter string
	// withoutOwn and effective are read with the app given no appearance of its
	// own; withOwn with the app dark.
	withoutOwn, effective, withOwn string
}

func probeSystemAppearanceForTest() systemAppearanceProbe {
	out := systemAppearanceProbe{appBefore: C.GoString(C.fd_test_app_appearance())}
	set := func(choice string) {
		c := C.CString(choice)
		defer C.free(unsafe.Pointer(c))
		C.fd_window_set_appearance(c)
	}
	set("auto")
	out.withoutOwn = C.GoString(C.fd_window_system_appearance())
	out.effective = C.GoString(C.fd_window_effective_appearance())
	set("dark")
	out.withOwn = C.GoString(C.fd_window_system_appearance())

	before := C.CString(out.appBefore)
	C.fd_test_set_app_appearance(before)
	C.free(unsafe.Pointer(before))
	out.appAfter = C.GoString(C.fd_test_app_appearance())
	return out
}

func openExternalURL(url string) {
	c := C.CString(url)
	defer C.free(unsafe.Pointer(c))
	C.fd_open_external(c)
}

func focusView(view unsafe.Pointer) { C.fd_focus_view(view) }

// The panels' widths and folds, kept by the window: in the window the page has
// no shared <main> to take percentages of (spec 6.4).
const (
	orchestratorWidthKey  = "glassOrchestratorWidth"
	sessionsWidthKey      = "glassSessionsWidth"
	orchestratorFoldedKey = "glassOrchestratorFolded"
	sessionsFoldedKey     = "glassSessionsFolded"
	defaultOrchestrator   = 368.0
	defaultSessions       = 348.0
)

func defaultsDouble(key string, fallback float64) float64 {
	c := C.CString(key)
	defer C.free(unsafe.Pointer(c))
	var found C.int
	v := float64(C.fd_defaults_double(c, &found))
	if found == 0 || v <= 0 {
		return fallback
	}
	return v
}

// lastFleetKey is the fleet the window last showed a board of, which the start
// screen marks (the page kept it in localStorage, web/js/fleet.js
// rememberedFleet).
const lastFleetKey = "lastFleet"

func defaultsString(key string) string {
	c := C.CString(key)
	defer C.free(unsafe.Pointer(c))
	return C.GoString(C.fd_defaults_string(c))
}

func setDefaultsString(key, value string) {
	k, v := C.CString(key), C.CString(value)
	defer C.free(unsafe.Pointer(k))
	defer C.free(unsafe.Pointer(v))
	C.fd_defaults_set_string(k, v)
}

func defaultsBool(key string) bool {
	c := C.CString(key)
	defer C.free(unsafe.Pointer(c))
	return C.fd_defaults_bool(c) != 0
}

// useWidthsSuite keeps the panels' widths in suite from now on (widthsSuite);
// "" leaves them in the app's own defaults.
func useWidthsSuite(suite string) {
	if suite == "" {
		return
	}
	c := C.CString(suite)
	defer C.free(unsafe.Pointer(c))
	C.fd_defaults_use_suite(c)
}

func loadPanelWidths() panelWidths {
	return panelWidths{
		Orchestrator:       defaultsDouble(orchestratorWidthKey, defaultOrchestrator),
		Sessions:           defaultsDouble(sessionsWidthKey, defaultSessions),
		OrchestratorFolded: defaultsBool(orchestratorFoldedKey),
		SessionsFolded:     defaultsBool(sessionsFoldedKey),
	}
}

func storePanelWidths(w panelWidths) {
	for key, v := range map[string]float64{orchestratorWidthKey: w.Orchestrator, sessionsWidthKey: w.Sessions} {
		c := C.CString(key)
		C.fd_defaults_set_double(c, C.double(v))
		C.free(unsafe.Pointer(c))
	}
	for key, v := range map[string]bool{orchestratorFoldedKey: w.OrchestratorFolded, sessionsFoldedKey: w.SessionsFolded} {
		c := C.CString(key)
		folded := C.int(0)
		if v {
			folded = 1
		}
		C.fd_defaults_set_bool(c, folded)
		C.free(unsafe.Pointer(c))
	}
}

func observeWindow(window unsafe.Pointer) { C.fd_observe_window(window) }

func windowContentSize(window unsafe.Pointer) (width, height float64) {
	var w, h C.double
	C.fd_window_content_size(window, &w, &h)
	return float64(w), float64(h)
}

func windowIsFullscreen(window unsafe.Pointer) bool { return C.fd_window_is_fullscreen(window) != 0 }

// toggleFullScreen puts the window into full screen or out of it, as its green
// button does; a stand's only (standfullscreen.go).
func toggleFullScreen(window unsafe.Pointer) { C.fd_window_toggle_fullscreen(window) }

// menuBarVisible is whether the menu bar is shown; a stand's only
// (standframe_darwin.go).
func menuBarVisible() bool { return C.fd_window_menu_bar_visible() != 0 }

// menuBarHeight is the menu bar's height in points; a stand's only.
func menuBarHeight() float64 { return float64(C.fd_window_menu_bar_height()) }

// setToolbarVisible shows or hides window's toolbar: hidden in full screen
// (controller.go showToolbar).
func setToolbarVisible(window unsafe.Pointer, visible bool) {
	C.fd_window_set_toolbar_visible(window, cBool(visible))
}

func toolbarVisible(window unsafe.Pointer) bool { return C.fd_window_toolbar_visible(window) != 0 }

// windowEvents is where word of the window changing goes: glasswindow.go.
var windowEvents = struct {
	sync.Mutex
	changed func(kind string)
}{}

func setWindowEvents(changed func(kind string)) {
	windowEvents.Lock()
	defer windowEvents.Unlock()
	windowEvents.changed = changed
}

//export fleetdeckWindowChanged
func fleetdeckWindowChanged(kind *C.char) {
	windowEvents.Lock()
	changed := windowEvents.changed
	windowEvents.Unlock()
	if changed != nil {
		changed(C.GoString(kind))
	}
}
