//go:build darwin

package main

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func TestABindingIsCalledWithTheSurfaceThatAskedAndItsArguments(t *testing.T) {
	b := newBridge()
	var gotSurface string
	var gotArgs map[string]string
	b.handle("fleetdeckOpen", func(surface string, args json.RawMessage) (any, error) {
		gotSurface = surface
		return "ok", json.Unmarshal(args, &gotArgs)
	})
	answer, err := b.call("sessions", "fleetdeckOpen", json.RawMessage(`{"kind":"card","path":"a.md"}`))
	if err != nil || answer != "ok" {
		t.Fatalf("call = %v, %v", answer, err)
	}
	if gotSurface != "sessions" || !reflect.DeepEqual(gotArgs, map[string]string{"kind": "card", "path": "a.md"}) {
		t.Fatalf("handler saw %q %v", gotSurface, gotArgs)
	}
}

func TestAnUnknownBindingIsRefusedByName(t *testing.T) {
	_, err := newBridge().call("board", "fleetdeckTeleport", nil)
	if !errors.Is(err, errUnknownBinding) {
		t.Fatalf("err = %v, want errUnknownBinding", err)
	}
}

// The bar's model sets the window's look: only the native board's is taken,
// not a side panel's nor a page's in the board's web view.
func TestANativeOnlyBindingRefusesEveryOtherCaller(t *testing.T) {
	b := newBridge()
	called := 0
	b.handleNative("fleetdeckCapsules", func(string, json.RawMessage) (any, error) {
		called++
		return nil, nil
	})
	for _, surface := range []string{"board", "orchestrator@1", "sessions@1", "card@2"} {
		if _, err := b.call(surface, "fleetdeckCapsules", json.RawMessage(`{}`)); !errors.Is(err, errBoardOnly) {
			t.Fatalf("%s calling it: err = %v, want errBoardOnly", surface, err)
		}
	}
	if _, err := b.call(surfaceName(nativeBoardSurface, 3), "fleetdeckCapsules", json.RawMessage(`{}`)); err != nil || called != 1 {
		t.Fatalf("the native board calling it: err = %v, handler called %d times, want once", err, called)
	}
}
