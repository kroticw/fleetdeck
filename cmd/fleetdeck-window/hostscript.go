//go:build darwin

package main

// hostOnStand is true for a window on a CI stand (standSocketEnv): the native
// surfaces then say in the window's log what a screenshot alone cannot prove.
// Never set in a person's window.
var hostOnStand bool

// hostStandOpen is what a stand's native surfaces open as they load
// (standOpenEnv): "newcard", "session", ... comma-separated, or nothing. Read
// only when hostOnStand.
var hostStandOpen string
