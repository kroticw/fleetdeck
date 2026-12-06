package main

// The native review sheet is run once, on the main thread, inside
// probeSurfacesForTest (surface_darwin.go); the tests below only read what it
// found.

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type reviewState struct {
	Files         []string `json:"files"`
	Lines         int      `json:"lines"`
	DrawnLines    int      `json:"drawnLines"`
	DrawnComments []string `json:"drawnComments"`
	Detached      []string `json:"detached"`
	Forms         []string `json:"forms"`
	Unsent        []string `json:"unsent"`
	CanSend       bool     `json:"canSend"`
	FontSize      int      `json:"fontSize"`
	Author        string   `json:"author"`
	Terminal      bool     `json:"terminal"`
	Scrim         bool     `json:"scrim"`
	Back          *bool    `json:"back"`
}

func reviewStep(t *testing.T, step string) reviewState {
	t.Helper()
	text := surfaceResult.review.states[step]
	var s reviewState
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		t.Fatalf("%s: %v in %q", step, err, text)
	}
	return s
}

// The review's files are drawn with their hunks, rename and all, and the
// comments traced onto lines under them; one with no line is listed apart.
// Only the rows in sight are made: the long file's are not all there.
func TestTheReviewSheetDrawsTheDiffAndItsThreads(t *testing.T) {
	if s := reviewStep(t, "made"); len(s.Files) != 0 || !s.Scrim {
		t.Errorf("made: %+v, want nothing read and the scrim to close it", s)
	}
	s := reviewStep(t, "laid out")
	if want := []string{"a/old.go → a/new.go", "web/big.js"}; !reflect.DeepEqual(s.Files, want) {
		t.Errorf("files = %q, want %q", s.Files, want)
	}
	// The renamed file's five lines and the context revealed above the hunk
	// are not read yet: one expand row stands for them.
	if s.Lines != 605 {
		t.Errorf("lines = %d, want 605", s.Lines)
	}
	if s.DrawnLines == 0 || s.DrawnLines >= s.Lines {
		t.Errorf("drawn lines = %d of %d, want some and not all", s.DrawnLines, s.Lines)
	}
	if !slices.Contains(s.DrawnComments, "c1") || !slices.Contains(s.DrawnComments, "c2") || !slices.Contains(s.DrawnComments, "c3") {
		t.Errorf("drawn comments = %q, want the two on lines and the detached one", s.DrawnComments)
	}
	if !reflect.DeepEqual(s.Detached, []string{"c3"}) {
		t.Errorf("detached = %q, want the comment whose file is gone", s.Detached)
	}
	if !s.CanSend {
		t.Errorf("a draft waits: %+v, want send offered", s)
	}
}

// The card's session is docked beside the diff, open, with a terminal.
func TestTheReviewSheetDocksTheCardsSession(t *testing.T) {
	if s := reviewStep(t, "laid out"); s.Author != "ab12cd34" || !s.Terminal {
		t.Errorf("laid out: %+v, want ab12cd34's terminal", s)
	}
}

// A drag over lines opens the form for the range under its last line; a write
// refused stale puts its words back in a form on the line it was about.
func TestTheReviewSheetOpensAFormOnARange(t *testing.T) {
	if s := reviewStep(t, "dragged"); !slices.Contains(s.Forms, "line a/new.go:13 a/new.go:10-13 ") {
		t.Errorf("dragged: forms %q, want one for 10-13 under 13", s.Forms)
	}
	if s := reviewStep(t, "failed add"); !slices.Contains(s.Forms, "line a/new.go:11 a/new.go:11-11 keep these words") {
		t.Errorf("failed add: forms %q, want the words back on line 11", s.Forms)
	}
}

// The code's size steps on its own key; Esc with no form holding the keys
// goes back to the card.
func TestTheReviewSheetSizesItsCodeAndGoesBackOnEscape(t *testing.T) {
	if s := reviewStep(t, "font"); s.FontSize != 17 {
		t.Errorf("font: %d, want 17", s.FontSize)
	}
	if text := surfaceResult.review.states["escape"]; !strings.Contains(text, `"back":true`) {
		t.Errorf("escape = %s, want the way back", text)
	}
}

// A sheet taken down leaves no sheet and no terminal behind.
func TestTheReviewSheetLeavesNothingBehind(t *testing.T) {
	r := surfaceResult.review
	for step, left := range r.leftBy {
		if left != 0 {
			t.Errorf("a review sheet %s and taken down left %d alive", step, left)
		}
	}
	if r.left != 0 || r.terminalsLeft != 0 {
		t.Errorf("after the churn: %d sheets and %d terminals alive, want none", r.left, r.terminalsLeft)
	}
}
