package main

// The native session sheet is run once, on the main thread, inside
// probeSurfacesForTest (surface_darwin.go); the tests below only read what it
// found.

import (
	"encoding/json"
	"testing"
)

type sheetState struct {
	Origin        string `json:"origin"`
	NeedsDelivery bool   `json:"needsDelivery"`
	Title         string `json:"title"`
	Mark          string `json:"mark"`
	State         string `json:"state"`
	Meta          string `json:"meta"`
	Cards         string `json:"cards"`
	TerminalMode  bool   `json:"terminalMode"`
	Terminal      bool   `json:"terminal"`
	InWindow      bool   `json:"inWindow"`
	Focused       bool   `json:"focused"`
}

func TestSessionViewFollowsTheRunningSession(t *testing.T) {
	if !sheetStep(t, "listed").TerminalMode || !sheetStep(t, "changed preference").TerminalMode || !sheetStep(t, "reopened").TerminalMode || sheetStep(t, "resumed").TerminalMode {
		t.Fatal("preference must follow the launch, including across sheet recreation")
	}
}

func TestNativeHelperSheetLinksTheOriginAndWarnsAboutMissingDelivery(t *testing.T) {
	if s := sheetStep(t, "helper"); s.Origin != "/cards/task.md" || !s.NeedsDelivery || s.State != "waiting" {
		t.Fatal(s)
	}
	if s := sheetStep(t, "listed"); s.Origin != "" || s.NeedsDelivery {
		t.Fatal("unrelated session acquired a helper action")
	}
}

func sheetStep(t *testing.T, step string) sheetState {
	t.Helper()
	text := surfaceResult.sheet.states[step]
	var s sheetState
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		t.Fatalf("%s: %v in %q", step, err, text)
	}
	return s
}

// Before the stream says anything the sheet names its session by its short
// id; once listed, by its name, with the panel's verdict and its folder.
func TestTheSessionSheetsHeadNamesItsSession(t *testing.T) {
	if s := sheetStep(t, "made"); s.Title != "ab12cd34" || s.Mark != "AB" || s.Terminal {
		t.Errorf("made: %+v, want the short id and no terminal before an address", s)
	}
	if s := sheetStep(t, "listed"); s.Title != "fix the sheet" || s.State != "waiting" || s.Meta != "opus · ~/src/x" {
		t.Errorf("listed: %+v", s)
	}
	if s := sheetStep(t, "unlisted"); s.Title != "ab12cd34" || s.State != "working" {
		t.Errorf("no longer listed: %+v, want the short id", s)
	}
}

// The terminal is in the sheet once it is laid out, and has the keys the
// window gave the sheet when it opened.
func TestTheSessionSheetsTerminalTakesTheKeysOnOpen(t *testing.T) {
	if s := sheetStep(t, "listed"); !s.Terminal || s.Cards != "loading" {
		t.Errorf("listed: %+v, want a terminal and the cards row reading", s)
	}
	if s := sheetStep(t, "laid out"); !s.InWindow || !s.Focused {
		t.Errorf("laid out: %+v, want its terminal in the window with the keys (%s)", s, surfaceResult.sheet.states["laid out"])
	}
}

// A sheet taken down leaves no sheet and no terminal behind, whatever was
// done to it first.
func TestTheSessionSheetLeavesNothingBehind(t *testing.T) {
	r := surfaceResult.sheet
	for step, left := range r.leftBy {
		if left != 0 {
			t.Errorf("a sheet %s and taken down left %d alive", step, left)
		}
	}
	if r.left != 0 || r.terminalsLeft != 0 {
		t.Errorf("after the churn: %d sheets and %d terminals alive, want none", r.left, r.terminalsLeft)
	}
}

func TestChatMenusConsumeEscapeBeforeAllThreeSheets(t *testing.T) {
	for name, states := range map[string]map[string]string{"session": surfaceResult.sheet.states, "card": surfaceResult.card.states, "review": surfaceResult.review.states} {
		if got := states["chat escape"]; got != "menus dismissed, turn interrupted, draft retained" {
			t.Errorf("%s did not route Escape to the chat first: %s", name, got)
		}
	}
}

func TestChatPasteRoutesThroughTheEditMenu(t *testing.T) {
	if got := surfaceResult.sheet.states["chat paste"]; got != "images attached, text inserted" {
		t.Errorf("ChatTextView did not handle Paste through the menu: %s", got)
	}
}
