package main

// The native card sheet and reader are run once, on the main thread, inside
// probeSurfacesForTest (surface_darwin.go); the tests below only read what
// they found.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

type cardState struct {
	Kind     string   `json:"kind"`
	Current  string   `json:"current"`
	Active   string   `json:"active"`
	Tabs     []string `json:"tabs"`
	Author   string   `json:"author"`
	Terminal bool     `json:"terminal"`
	Scrim    bool     `json:"scrim"`
}

func cardStep(t *testing.T, step string) cardState {
	t.Helper()
	text := surfaceResult.card.states[step]
	var s cardState
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		t.Fatalf("%s: %v in %q", step, err, text)
	}
	return s
}

// Before the documents are listed the card has its own tab only; once they
// are, a tab per document it links, and the sheet opens on the one it was
// asked for, with that document's author docked.
func TestTheCardSheetOpensOnTheDocumentItWasAskedFor(t *testing.T) {
	if s := cardStep(t, "card listed"); !reflect.DeepEqual(s.Tabs, []string{"card"}) || s.Active != "card" || s.Author != "ab12cd34" {
		t.Errorf("listed, no documents yet: %+v, want the card's tab with its session docked", s)
	}
	if s := cardStep(t, "card docs"); !reflect.DeepEqual(s.Tabs, []string{"card", "/d/report.md"}) || s.Active != "/d/report.md" {
		t.Errorf("documents listed: %+v, want the report's tab open", s)
	}
	// The list before the card (CI's stand found the sheet left on the card's tab).
	if s := cardStep(t, "card docs first"); s.Active != "/d/report.md" {
		t.Errorf("documents listed before the card arrived: %+v, want the report's tab open", s)
	}
	// A stand's carddoc-bottom opens the place: a live author has a terminal.
	if s := cardStep(t, "card laid out"); !s.Terminal {
		t.Errorf("laid out: %+v, want the author's terminal in the place", s)
	}
	// A press on the dimmed board closes the sheet.
	if s := cardStep(t, "card made"); !s.Scrim {
		t.Errorf("made: %+v, want the scrim to close it", s)
	}
}

// The reader is the document alone: no tabs of a card.
func TestTheReaderReadsOneDocument(t *testing.T) {
	if s := cardStep(t, "reader"); s.Kind != "reader" || s.Current != "/d/report.md" || s.Terminal {
		t.Errorf("reader: %+v", s)
	}
}

// The native sheet reports what the board's card sheet said, in its order:
// the stand's script reads the line with patterns, terminal before place.
func TestTheCardSheetReportsAsTheBoardsDid(t *testing.T) {
	text := surfaceResult.card.states["card report"]
	if !strings.HasPrefix(text, `{"report":"cardSheet","open":true,"stage":`) {
		t.Fatalf("report = %s", text)
	}
	var r struct {
		Tab    string          `json:"tab"`
		Place  string          `json:"place"`
		Author json.RawMessage `json:"author"`
	}
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		t.Fatalf("%v in %s", err, text)
	}
	if r.Tab != "/d/report.md" || r.Place != "bottom" || string(r.Author) != `{"short":"ab12cd34","from":"document"}` {
		t.Errorf("report = %s", text)
	}
	if strings.Index(text, `"terminal":`) > strings.Index(text, `"place":`) {
		t.Errorf("terminal after place: %s", text)
	}
}

// A sheet taken down leaves no sheet and no terminal behind.
func TestTheCardSheetLeavesNothingBehind(t *testing.T) {
	r := surfaceResult.card
	for step, left := range r.leftBy {
		if left != 0 {
			t.Errorf("a card sheet %s and taken down left %d alive", step, left)
		}
	}
	if r.left != 0 || r.terminalsLeft != 0 {
		t.Errorf("after the churn: %d sheets and %d terminals alive, want none", r.left, r.terminalsLeft)
	}
}

func TestStoppedCardChatAndTerminal(t *testing.T) {
	for _, step := range []string{"stopped send", "stopped terminal"} {
		if surfaceResult.card.states[step] != "ok" {
			t.Errorf("card did not complete %s", step)
		}
	}
}

func TestNativeQuotesIndentEveryLine(t *testing.T) {
	if got := surfaceResult.card.states["quote layout"]; got != "ok" {
		t.Fatalf("quote layout: %s", got)
	}
}
