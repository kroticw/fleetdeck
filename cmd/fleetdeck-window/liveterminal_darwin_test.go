package main

// The native live terminal is run once, on the main thread, inside
// probeSurfacesForTest (surface_darwin.go); the tests below only read what it
// found.

import (
	"encoding/json"
	"strings"
	"testing"
)

type liveTerminalState struct {
	Wheel       []byte   `json:"wheel"`
	Taken       bool     `json:"taken"`
	NeedsLayout bool     `json:"needsLayout"`
	Cols        int      `json:"cols"`
	Rows        int      `json:"rows"`
	FontSize    int      `json:"fontSize"`
	Notice      string   `json:"notice"`
	SizeNote    string   `json:"sizeNote"`
	Unfitted    bool     `json:"unfitted"`
	Opened      []string `json:"opened"`
}

func liveTerminalStep(t *testing.T, step string) liveTerminalState {
	t.Helper()
	text := surfaceResult.liveTerminal.states[step]
	var s liveTerminalState
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		t.Fatalf("%s: %v in %q", step, err, text)
	}
	return s
}

func TestALiveTerminalFitsItsPane(t *testing.T) {
	made := liveTerminalStep(t, "made")
	if made.Cols <= 2 || made.Rows <= 1 || made.Unfitted || made.FontSize != 12 {
		t.Fatalf("a 600 x 300 terminal at the default type: %+v", made)
	}
	if folded := liveTerminalStep(t, "folded"); !folded.Unfitted {
		t.Fatalf("a terminal with no room says it is not fitted: %+v", folded)
	}
}

func TestAWikiLinkInATerminalOpensItsCardAndNothingElse(t *testing.T) {
	clicked := liveTerminalStep(t, "clicked")
	if len(clicked.Opened) != 1 || clicked.Opened[0] != "/board/active/T-1 fix.md" {
		t.Fatalf("[[T-1 fix]] opens its card once and [[nope]] nothing: %v", clicked.Opened)
	}
}

func TestATerminalFollowsTheCurrentMouseModeAndResetsOnShift(t *testing.T) {
	for _, step := range []string{"off", "shift", "disabled"} {
		if s := liveTerminalStep(t, step); s.Taken || len(s.Wheel) != 0 {
			t.Errorf("%s should leave the event to SwiftTerm: %+v", step, s)
		}
	}
	// X10 at the first cell, up twice and down once. Shift discards the first half-line.
	for step, want := range map[string]string{
		"half": "", "afterShift": "", "up": "\x1b[M\x60!!\x1b[M\x60!!", "down": "\x1b[Ma!!",
	} {
		if s := liveTerminalStep(t, step); !s.Taken || string(s.Wheel) != want {
			t.Errorf("%s taken=%t bytes=%q, want %q", step, s.Taken, s.Wheel, want)
		}
	}
}

func TestATerminalOnlyRelayoutsForANewLanguage(t *testing.T) {
	if liveTerminalStep(t, "sameLanguage").NeedsLayout {
		t.Error("a snapshot in the current language scheduled another layout")
	}
	if !liveTerminalStep(t, "newLanguage").NeedsLayout {
		t.Error("changing language did not refresh the overlays")
	}
}

func TestAWikiLinkInScrollbackKeepsItsCellBounds(t *testing.T) {
	if got := liveTerminalStep(t, "plain").Opened; len(got) != 1 {
		t.Fatalf("a click on plain output reopened a stale link: %v", got)
	}
	// Two wide characters and a space put the link at cells 5 through 15.
	if got := liveTerminalStep(t, "history").Opened; len(got) != 2 || got[1] != got[0] {
		t.Fatalf("the last cell of the visible link should open it once: %v", got)
	}
}

func TestATerminalWithNoStreamRefusesKeysAloud(t *testing.T) {
	if typed := liveTerminalStep(t, "typed"); typed.Notice != "the terminal is not connected yet" {
		t.Fatalf("a key with no stream: %q", typed.Notice)
	}
}

func TestAFontStepShowsTheSessionsNewSize(t *testing.T) {
	made, stepped := liveTerminalStep(t, "made"), liveTerminalStep(t, "stepped")
	if stepped.FontSize != 13 || stepped.Cols >= made.Cols {
		t.Fatalf("one step bigger is fewer columns: %+v after %+v", stepped, made)
	}
	if !strings.HasPrefix(stepped.SizeNote, "13 px · session ") {
		t.Fatalf("the size note after a step: %q", stepped.SizeNote)
	}
}

func TestAStoppedLiveTerminalLeavesNothingAlive(t *testing.T) {
	if left := surfaceResult.liveTerminal.left; left != 0 {
		t.Fatalf("%d live terminals left after stop", left)
	}
}

func TestClosedTerminalDoesNotDependOnSwiftUIViewLifetime(t *testing.T) {
	if got := surfaceResult.liveTerminal.states["retained"]; got != "false" {
		t.Fatalf("stale view retained its terminal: %q", got)
	}
}
