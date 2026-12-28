package main

/*
#include <stdlib.h>
#include "liveterminal_darwin.h"
#include "testhelpers_darwin.h"
*/
import "C"

import (
	"strings"
	"unsafe"
)

// liveTerminalProbe is what the native live terminal did in a window never put
// on screen, with no stream behind it: its state after each step, by step,
// and how many terminals were left alive once it was taken down.
type liveTerminalProbe struct {
	states map[string]string
	left   int
}

// probeLiveTerminalForTest runs the terminal through its steps inside
// container. Main thread only, as every AppKit call.
func probeLiveTerminalForTest(container unsafe.Pointer) liveTerminalProbe {
	out := liveTerminalProbe{states: map[string]string{}}
	before := int(C.fd_live_terminals())
	p := C.fd_test_live_terminal_create(container)
	run := func(command string) string {
		c := C.CString(command)
		defer C.free(unsafe.Pointer(c))
		return C.GoString(C.fd_test_live_terminal_run(p, c))
	}
	out.states["made"] = run("")
	out.states["retained"] = run("retained")
	run("feed:ok [[T-1 fix]] and [[nope]]\n")
	C.fd_test_turn_run_loop(0.2)
	run("click:5,0")
	out.states["clicked"] = run("click:22,0")
	out.states["sameLanguage"] = run("language:en")
	out.states["newLanguage"] = run("language:ru")
	run("language:en")
	out.states["typed"] = run("type:x")
	out.states["off"] = run("wheel:1")
	run("feed:\x1b[?1000h")
	out.states["half"] = run("wheel:0.5")
	out.states["shift"] = run("wheel:1,shift")
	out.states["afterShift"] = run("wheel:0.5")
	out.states["up"] = run("wheel:1.5")
	run("feed:\x1b[?1000l")
	out.states["disabled"] = run("wheel:-1")
	run("feed:\x1b[?1000h")
	out.states["down"] = run("wheel:-1")
	run("feed:\x1b[?1000l")
	run("step:1")
	C.fd_test_turn_run_loop(0.4)
	out.states["stepped"] = run("")
	run("feed:\x1b[2J\x1b[H漢字 [[T-1 fix]]" + strings.Repeat("\r\nplain", 50))
	C.fd_test_turn_run_loop(0.2)
	out.states["plain"] = run("click:14,0")
	run("scroll:0")
	run("click:16,0")
	out.states["history"] = run("click:15,0")
	run("frame:0,0")
	C.fd_test_turn_run_loop(0.4)
	out.states["folded"] = run("")
	C.fd_test_live_terminal_destroy(p)
	C.fd_test_turn_run_loop(0.2)
	out.left = int(C.fd_live_terminals()) - before
	return out
}
