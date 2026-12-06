package main

// A card's docked native terminal is run once, on the main thread, inside
// probeSurfacesForTest (surface_darwin.go); the tests below only read what it
// found.

import (
	"encoding/json"
	"testing"
)

type dockState struct {
	Terminal bool `json:"terminal"`
	InWindow bool `json:"inWindow"`
	Focused  bool `json:"focused"`
	Frame    rect `json:"frame"`
}

func dockStep(t *testing.T, step string) dockState {
	t.Helper()
	text := surfaceResult.dock.states[step]
	var s dockState
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		t.Fatalf("%s: %v in %q", step, err, text)
	}
	return s
}

// Made, the dock attaches nothing: the page has not said to.
func TestTheDockAttachesNothingUntilThePageSays(t *testing.T) {
	if s := dockStep(t, "made"); s.Terminal {
		t.Errorf("made: %+v, want no terminal", s)
	}
}

// Attached, its terminal fills the box the page keeps for it, wherever the box
// goes, and takes the keys when given them; let go, it is gone.
func TestTheDockedTerminalFillsThePagesBox(t *testing.T) {
	if s := dockStep(t, "attached"); !s.Terminal || !s.InWindow || s.Frame != probeDockBox {
		t.Errorf("attached: %+v, want a terminal in the window at %+v", s, probeDockBox)
	}
	if s := dockStep(t, "focused"); !s.Focused {
		t.Errorf("focused: %+v, want the keys", s)
	}
	if s := dockStep(t, "let go"); s.Terminal {
		t.Errorf("let go: %+v, want no terminal", s)
	}
	if s, want := dockStep(t, "moved"), (rect{X: 700, Y: 120, W: 380, H: 500}); !s.Terminal || s.Frame != want {
		t.Errorf("attached again where the box moved: %+v, want a terminal at %+v", s, want)
	}
}

// A dock taken down leaves no dock and no terminal behind.
func TestTheDockLeavesNothingBehind(t *testing.T) {
	if r := surfaceResult.dock; r.left != 0 || r.terminalsLeft != 0 {
		t.Errorf("after the churn: %d docks and %d terminals alive, want none", r.left, r.terminalsLeft)
	}
}
