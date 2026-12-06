//go:build darwin

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

// errUnknownBinding is a call to a name the window never registered: a page of
// another build asking for something this window does not have.
var errUnknownBinding = errors.New("unknown binding")

// errBoardOnly is a side surface calling a binding only the board's page may:
// what the board reports of itself.
var errBoardOnly = errors.New("binding is the board's only")

// bridgeHandler answers one binding for the view that called it. surface is
// "board", or a native panel's name with its generation, "sessions@3"
// (surfacename.go); args is the call's one argument as the caller sent it.
type bridgeHandler func(surface string, args json.RawMessage) (any, error)

// bridge is the one place a binding is defined. The board's web view reaches it
// through its Bind (board_darwin.go), each native panel through its message
// handler (fleetdeckSurfaceMessage); both land here, so a binding is written
// once for all.
type bridge struct {
	mu       sync.Mutex
	handlers map[string]bridgeHandler
}

func newBridge() *bridge {
	return &bridge{handlers: map[string]bridgeHandler{}}
}

func (b *bridge) handle(name string, h bridgeHandler) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.handlers[name] = h
}

// handleBoard registers a binding only the board's page may call: what the
// board reports of itself -- its layout, its capsules, its theme. A side
// surface calling it is refused: a panel reporting a layout would frame the
// window on that panel's word.
func (b *bridge) handleBoard(name string, h bridgeHandler) {
	b.handle(name, func(surface string, args json.RawMessage) (any, error) {
		if surface != "board" {
			return nil, fmt.Errorf("%w: %s, called from the %s surface", errBoardOnly, name, surface)
		}
		return h(surface, args)
	})
}

func (b *bridge) call(surface, name string, args json.RawMessage) (any, error) {
	b.mu.Lock()
	h, ok := b.handlers[name]
	b.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s", errUnknownBinding, name)
	}
	return h(surface, args)
}
