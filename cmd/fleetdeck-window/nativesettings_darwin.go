package main

/*
#include <stdlib.h>
#include "nativesettings_darwin.h"
#include "testhelpers_darwin.h"
*/
import "C"

import "unsafe"

// nativeSettings is the native Settings window (nativesettings_darwin.h): one
// for the app's life, made on its first opening and reopened where it was.
// Every method is AppKit and runs on the main thread.
type nativeSettings struct {
	p   unsafe.Pointer
	url string
}

func newNativeSettings() *nativeSettings {
	return &nativeSettings{p: C.fd_native_settings_create()}
}

// load gives the window the panel's address; the same address again reads
// nothing anew.
func (s *nativeSettings) load(url string) {
	if url == s.url {
		return
	}
	s.url = url
	c := C.CString(url)
	defer C.free(unsafe.Pointer(c))
	C.fd_native_settings_load(s.p, c)
}

// show brings the window to the front on section ("" where it was).
func (s *nativeSettings) show(section string) {
	c := C.CString(section)
	defer C.free(unsafe.Pointer(c))
	C.fd_native_settings_show(s.p, c)
}

func (s *nativeSettings) close() {
	C.fd_native_settings_destroy(s.p)
	s.p = nil
}

// settingsProbe is what the native Settings window did with no panel behind
// its address: what it showed after each step, and what was left alive once
// taken down.
type settingsProbe struct {
	states map[string]string
	// left is the windows alive after one shown and twenty more made, loaded
	// and taken down, and the run loop turned.
	left int
}

// probeSettingsPage is a settings page as GET /api/settings answers it: Codex
// on with its models listed, an unknown Claude model typed in, a restart key.
const probeSettingsPage = `{"values":{"workers.model":"claude-x-1","workers.effort":"high","workers.permission_mode":"",` +
	`"workers.sandbox":true,"default_executor":"claude","executors.codex.enabled":true,"executors.codex.model":"",` +
	`"executors.codex.effort":"","executors.codex.sandbox":"workspace-write","executors.codex.approval_policy":"on-request",` +
	`"executors.codex.home":"","executors.codex.profile":"","notify.enabled.waiting":true,"notify.enabled.failed":true,` +
	`"notify.enabled.silent":false,"notify.enabled.card_blocked":true,"notify.silence_after":"10m","usage.enabled":true,` +
	`"usage.labels.claude":"Max","usage.labels.codex":"","server.port":7777,"daemon.poll_interval":"2s",` +
	`"agent.command":["claude"],"agent.config_dir":"","statusline.wrap":"","statusline.rate_limits_path":"",` +
	`"ui.theme":"dark","ui.terminal_font_size":0,"ui.accent":"teal","ui.glass":"","ui.terminal_background":"","ui.language":"en"},` +
	`"restart":["agent.command","server.port"],` +
	`"claude":{"version":"2.1.316","defaultModel":"opus","models":["fable","opus","sonnet","haiku"],"efforts":["low","high"],` +
	`"defaultPermissionMode":"default","permissionModes":["default","plan"]},` +
	`"codex":{"version":"0.50.0","models":[{"id":"gpt-5","name":"GPT-5","default":true,"efforts":["low","medium"]}]}}`

func settingsRun(s *nativeSettings, command string) string {
	c := C.CString(command)
	defer C.free(unsafe.Pointer(c))
	return C.GoString(C.fd_test_native_settings_run(s.p, c))
}

// probeNativeSettingsForTest runs the Settings window through what the window
// and the panel do to it. Main thread only.
func probeNativeSettingsForTest() settingsProbe {
	out := settingsProbe{states: map[string]string{}}
	const page = "http://127.0.0.1:1/?fleet=work"
	before := int(C.fd_native_settings_live())

	s := newNativeSettings()
	out.states["made"] = settingsRun(s, "")
	s.load(page)
	// No panel behind the address: the read fails, and says so.
	C.fd_test_turn_run_loop(0.5)
	out.states["unread"] = settingsRun(s, "")
	out.states["page"] = settingsRun(s, "page:"+probeSettingsPage)
	out.states["section"] = settingsRun(s, "section:panel")
	// A write the panel does not answer: the page stays, the error says why.
	settingsRun(s, `write:{"usage.enabled":false}`)
	C.fd_test_turn_run_loop(0.5)
	out.states["refused"] = settingsRun(s, "")
	s.show("look")
	C.fd_test_turn_run_loop(0.1)
	out.states["shown"] = settingsRun(s, "")
	s.close()

	for round := 0; round < 20; round++ {
		p := newNativeSettings()
		p.load(page)
		settingsRun(p, "page:"+probeSettingsPage)
		p.close()
	}
	C.fd_test_turn_run_loop(0.3)
	out.left = int(C.fd_native_settings_live()) - before
	return out
}
