//go:build darwin

package main

/*
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#include <stdlib.h>
#include "board_darwin.h"
*/
import "C"

import (
	"encoding/json"
	"errors"
	"reflect"
	"runtime"
	"strconv"
	"sync"
	"unsafe"
)

// The board's web view and the app around it, made by the Swift layer
// (Board.swift). Bind's reflection and the page's side of a call are ported
// from github.com/webview/webview_go (MIT), which the window used before.

func init() {
	// AppKit runs on the main thread, which main.main must therefore keep.
	runtime.LockOSThread()
}

// WebView is the board: its window, its web view, and the app's run loop.
type WebView interface {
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
	Navigate(url string)
	SetHTML(html string)
	// Init adds a script run at the start of every document, before the page's.
	Init(js string)
	// Eval runs js in the page, its result ignored.
	Eval(js string)
	// Bind makes window[name] in every page: a function whose call runs f on
	// the main thread with its arguments decoded from JSON, and returns a
	// promise resolved with f's result or rejected with its error. f returns
	// nothing, a value, an error, or a value and an error.
	Bind(name string, f any) error
}

// newBoard makes the app, finishes its launching, and shows the window with
// the board in it. One a process.
func newBoard() WebView {
	C.fd_board_new()
	return board{}
}

type board struct{}

var boardCalls = struct {
	sync.Mutex
	next     uintptr
	dispatch map[uintptr]func()
	bindings map[string]func(params json.RawMessage) (any, error)
}{dispatch: map[uintptr]func(){}, bindings: map[string]func(json.RawMessage) (any, error){}}

func (board) Run()                   { C.fd_board_run() }
func (board) Terminate()             { C.fd_board_terminate() }
func (board) Destroy()               { C.fd_board_destroy() }
func (board) Window() unsafe.Pointer { return C.fd_board_window() }

func (board) SetSize(width, height int) { C.fd_board_set_size(C.int(width), C.int(height)) }

func (board) SetTitle(title string) { withCString(title, func(s *C.char) { C.fd_board_set_title(s) }) }
func (board) Navigate(url string)   { withCString(url, func(s *C.char) { C.fd_board_navigate(s) }) }
func (board) SetHTML(html string)   { withCString(html, func(s *C.char) { C.fd_board_set_html(s) }) }
func (board) Init(js string)        { withCString(js, func(s *C.char) { C.fd_board_init(s) }) }
func (board) Eval(js string)        { withCString(js, func(s *C.char) { C.fd_board_eval(s) }) }

func withCString(s string, f func(*C.char)) {
	cs := C.CString(s)
	defer C.free(unsafe.Pointer(cs))
	f(cs)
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

func (b board) Bind(name string, f any) error {
	call, err := boundCall(f)
	if err != nil {
		return err
	}
	boardCalls.Lock()
	_, taken := boardCalls.bindings[name]
	if !taken {
		boardCalls.bindings[name] = call
	}
	boardCalls.Unlock()
	if taken {
		// The first binding of a name stays, as webview_go's did.
		return nil
	}
	js := bindScript(name)
	b.Init(js)
	b.Eval(js)
	return nil
}

// bindScript defines window[name], whose call posts {id, method, params} to
// the board's message handler and returns a promise kept in window._rpc[id].
func bindScript(name string) string {
	return "(function() { var name = " + strconv.Quote(name) + ";" + `
      var RPC = window._rpc = (window._rpc || {nextSeq: 1});
      window[name] = function() {
        var seq = RPC.nextSeq++;
        var promise = new Promise(function(resolve, reject) {
          RPC[seq] = {
            resolve: resolve,
            reject: reject,
          };
        });
        window.external.invoke(JSON.stringify({
          id: seq,
          method: name,
          params: Array.prototype.slice.call(arguments),
        }));
        return promise;
      }
    })()`
}

// boardMessage is a call bindScript's function posts.
type boardMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

//export fleetdeckBoardMessage
func fleetdeckBoardMessage(message *C.char) {
	var m boardMessage
	if err := json.Unmarshal([]byte(C.GoString(message)), &m); err != nil {
		return
	}
	boardCalls.Lock()
	call := boardCalls.bindings[m.Method]
	boardCalls.Unlock()
	if call == nil {
		return
	}
	status, result := 0, ""
	if res, err := call(m.Params); err != nil {
		status, result = -1, jsonText(err.Error())
	} else if out, err := json.Marshal(res); err != nil {
		status, result = -1, jsonText(err.Error())
	} else {
		result = string(out)
	}
	js := resolveScript(string(m.ID), status, result)
	b := board{}
	b.Dispatch(func() { b.Eval(js) })
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// resolveScript settles the promise of call seq: resolved with result, JSON
// text, when status is 0, and rejected with it otherwise.
func resolveScript(seq string, status int, result string) string {
	return "(function(){var seq = " + jsonText(seq) + ";\n" +
		"var status = " + strconv.Itoa(status) + ";\n" +
		"var result = " + jsonText(result) + ";" + `
var promise = window._rpc[seq];
delete window._rpc[seq];
if (result !== undefined) {
  try {
    result = JSON.parse(result);
  } catch {
    promise.reject(new Error("Failed to parse binding result as JSON"));
    return;
  }
}
if (status === 0) {
  promise.resolve(result);
} else {
  promise.reject(result);
}
})()`
}

var errorType = reflect.TypeFor[error]()

// boundCall is f called with a JSON array of its arguments.
func boundCall(f any) (func(params json.RawMessage) (any, error), error) {
	v := reflect.ValueOf(f)
	if v.Kind() != reflect.Func {
		return nil, errors.New("only functions can be bound")
	}
	t := v.Type()
	if t.NumOut() > 2 {
		return nil, errors.New("function may only return a value or a value+error")
	}
	return func(params json.RawMessage) (any, error) {
		raw := []json.RawMessage{}
		if err := json.Unmarshal(params, &raw); err != nil {
			return nil, err
		}
		variadic, numIn := t.IsVariadic(), t.NumIn()
		if (variadic && len(raw) < numIn-1) || (!variadic && len(raw) != numIn) {
			return nil, errors.New("function arguments mismatch")
		}
		args := []reflect.Value{}
		for i := range raw {
			var arg reflect.Value
			if variadic && i >= numIn-1 {
				arg = reflect.New(t.In(numIn - 1).Elem())
			} else {
				arg = reflect.New(t.In(i))
			}
			if err := json.Unmarshal(raw[i], arg.Interface()); err != nil {
				return nil, err
			}
			args = append(args, arg.Elem())
		}
		res := v.Call(args)
		switch len(res) {
		case 0:
			return nil, nil
		case 1:
			if res[0].Type().Implements(errorType) {
				if res[0].Interface() != nil {
					return nil, res[0].Interface().(error)
				}
				return nil, nil
			}
			return res[0].Interface(), nil
		default:
			if !res[1].Type().Implements(errorType) {
				return nil, errors.New("second return value must be an error")
			}
			if res[1].Interface() == nil {
				return res[0].Interface(), nil
			}
			return res[0].Interface(), res[1].Interface().(error)
		}
	}, nil
}
