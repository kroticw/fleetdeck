//go:build darwin

package main

/*
#cgo LDFLAGS: -framework Cocoa
#include <stdlib.h>
#include "board_darwin.h"
*/
import "C"

import (
	"runtime"
	"sync"
	"unsafe"
)

// The window and the app around it, made by the Swift layer (Board.swift):
// everything in it is drawn natively, on the window's wall.

func init() {
	// AppKit runs on the main thread, which main.main must therefore keep.
	runtime.LockOSThread()
}

// AppWindow is the app's window and its run loop.
type AppWindow interface {
	// Run runs the app until Terminate.
	Run()
	// Terminate ends Run; from any goroutine.
	Terminate()
	// Dispatch runs f on the main thread; from any goroutine.
	Dispatch(f func())
	// Destroy closes the window, once Run has returned.
	Destroy()
	// Window is the NSWindow.
	Window() unsafe.Pointer
	SetTitle(title string)
	// SetSize gives the window this frame, resizable, centered.
	SetSize(width, height int)
}

// newBoard makes the app, finishes its launching, and shows the window. One a
// process.
func newBoard() AppWindow {
	C.fd_board_new()
	return board{}
}

type board struct{}

var boardCalls = struct {
	sync.Mutex
	next     uintptr
	dispatch map[uintptr]func()
}{dispatch: map[uintptr]func(){}}

func (board) Run()                   { C.fd_board_run() }
func (board) Terminate()             { C.fd_board_terminate() }
func (board) Destroy()               { C.fd_board_destroy() }
func (board) Window() unsafe.Pointer { return C.fd_board_window() }

func (board) SetSize(width, height int) { C.fd_board_set_size(C.int(width), C.int(height)) }

func (board) SetTitle(title string) {
	c := C.CString(title)
	defer C.free(unsafe.Pointer(c))
	C.fd_board_set_title(c)
}

func (board) Dispatch(f func()) {
	boardCalls.Lock()
	id := boardCalls.next
	boardCalls.next++
	boardCalls.dispatch[id] = f
	boardCalls.Unlock()
	C.fd_board_dispatch(C.uintptr_t(id))
}

//export fleetdeckBoardDispatch
func fleetdeckBoardDispatch(id C.uintptr_t) {
	boardCalls.Lock()
	f := boardCalls.dispatch[uintptr(id)]
	delete(boardCalls.dispatch, uintptr(id))
	boardCalls.Unlock()
	if f != nil {
		f()
	}
}
