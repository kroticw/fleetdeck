package main

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// cardSheetPrefix is the line written about an open card sheet: where it keeps
// the document it shows and the session that wrote it (web/js/standreport.js,
// cardSheetReport; T-091). In the window the card sheet is native
// (NativeCardSheet.swift) and says the same under the same line, its terminal
// a view of its own in the place, reported as drawn (native false, screen).
const cardSheetPrefix = "fleetdeck-window: the board reports its card sheet: "

// dockTerminalPrefix is the line the window's native terminal over a card's
// docked session writes about itself: its frame in the board page's CSS px
// (macos/Sources/FleetdeckWindowKit/NativeDock.swift).
const dockTerminalPrefix = "fleetdeck-window: the dock surface reports its dock terminal: "

// nativeFillSlack is how far the native terminal's frame may lie from the box
// the page keeps for it: a point, for rounding.
const nativeFillSlack = 1.0

// dockRightMin is web/js/carddock.js DOCK_RIGHT_MIN: the narrowest sheet the
// session is kept beside the document in, rather than below it.
const dockRightMin = 640

// The smallest a docked terminal and the document next to it may be and still
// be read: a few lines of a question, a few lines of the document.
const (
	// railMaxW is the widest a session folded beside the document may be, and
	// railControlMin the least its round unfold button is across: 52 and 40 in
	// web/app.css.
	railMaxW       = 64
	railControlMin = 36
	// fillSlack is how much narrower than its box the drawn terminal may be:
	// the box's padding, xterm's scrollbar and less than one cell.
	fillSlack  = 48
	minDockedW = 150
	minDockedH = 100
)

// terminalBox is the docked terminal's box, and whether the session is open in
// it rather than folded to its handle.
type terminalBox struct {
	Open bool `json:"open"`
	// Attached: the bridge has attached to the session -- a box of the right
	// size with nothing in it passed before this was held.
	Attached bool `json:"attached"`
	// Native: in the window the terminal is drawn natively over this box, and
	// reports its own frame (dockTerminal); there is no xterm screen.
	Native bool `json:"native"`
	// Screen is the terminal as xterm draws it: fitted, it is as wide as the
	// box, less fillSlack.
	Screen *box `json:"screen"`
	box
}

// cardSheet is the board's report of a card sheet; a part the sheet does not
// have is nil.
type cardSheet struct {
	Open     bool         `json:"open"`
	Stage    *box         `json:"stage"`
	Pane     *box         `json:"pane"`
	Dock     *box         `json:"dock"`
	Terminal *terminalBox `json:"terminal"`
	Place    string       `json:"place"`
	Chosen   string       `json:"chosen"`
	// Tab is the open tab's key: "card", or a document's path.
	Tab string `json:"tab"`
	// Author is whose session is docked, and where the sheet learnt who that
	// is: the document's frontmatter ("document") or the card ("card").
	Author *sheetAuthor `json:"author"`
	// Control is the session's open/fold button: on a narrow sheet the
	// handle cut it off past the sheet's edge while every box above held.
	Control *box `json:"control"`
	// Body is the start of the open document's text as drawn: the gates
	// above hold its place, this holds what is in it.
	Body *string `json:"body"`
}

// dockTerminal is the native terminal's word on itself: whose it is, whether
// it is shown and attached, and its frame.
type dockTerminal struct {
	Short    string `json:"short"`
	Shown    bool   `json:"shown"`
	Attached bool   `json:"attached"`
	box
}

type sheetAuthor struct {
	Short string `json:"short"`
	From  string `json:"from"`
}

// within is whether inner lies inside outer, to layout rounding.
func within(inner, outer box) bool {
	return inner.X >= outer.X-edgeSlack && inner.Y >= outer.Y-edgeSlack &&
		inner.X+inner.W <= outer.X+outer.W+edgeSlack && inner.Y+inner.H <= outer.Y+outer.H+edgeSlack
}

// cardSheetCheck holds the log's last card sheet report to the sheet's gates,
// when the stand opened one (FLEETDECK_STAND_OPEN=carddoc-bottom or
// carddoc-right); a stand that opened none is not held to them.
func cardSheetCheck(log string, open []string) []string {
	chosen := ""
	for _, name := range open {
		if place, ok := strings.CutPrefix(name, "carddoc-"); ok {
			chosen = place
		}
	}
	if chosen == "" {
		return nil
	}
	var last *cardSheet
	var dock *dockTerminal
	for _, line := range strings.Split(log, "\n") {
		if i := strings.Index(line, dockTerminalPrefix); i >= 0 {
			var d dockTerminal
			if err := json.Unmarshal([]byte(line[i+len(dockTerminalPrefix):]), &d); err != nil {
				return []string{fmt.Sprintf("a dock terminal report that is not one: %v", err)}
			}
			dock = &d
			continue
		}
		i := strings.Index(line, cardSheetPrefix)
		if i < 0 {
			continue
		}
		var s cardSheet
		if err := json.Unmarshal([]byte(line[i+len(cardSheetPrefix):]), &s); err != nil {
			return []string{fmt.Sprintf("a card sheet report that is not one: %v", err)}
		}
		last = &s
	}
	if last == nil {
		return []string{"the board never reported a card sheet: the stand asked for a card's document with its session " + chosen}
	}
	problems := cardSheetVerdicts(*last, chosen)
	if t := last.Terminal; t != nil && t.Native {
		problems = append(problems, nativeDockVerdicts(*last, dock, chosen)...)
	}
	return problems
}

// nativeDockVerdicts is what is wrong with the window's native terminal over a
// card sheet's docked session, by its last word on itself d (nil with none):
// shown and attached over exactly the box the page keeps for it, to a point --
// or, folded beside the document, not shown at all.
func nativeDockVerdicts(s cardSheet, d *dockTerminal, chosen string) []string {
	if chosen == "rail" {
		if d != nil && d.Shown {
			return []string{fmt.Sprintf("the folded session shows a native terminal: %+v", *d)}
		}
		return nil
	}
	t := s.Terminal
	if d == nil {
		return []string{"the window never reported the native terminal over the docked session's box"}
	}
	var problems []string
	if !d.Shown || !d.Attached || (s.Author != nil && d.Short != s.Author.Short) {
		problems = append(problems, fmt.Sprintf("the native terminal over the docked session is not shown attached to it: %+v, author %v", *d, s.Author))
	}
	if math.Abs(d.X-t.X) > nativeFillSlack || math.Abs(d.Y-t.Y) > nativeFillSlack ||
		math.Abs(d.W-t.W) > nativeFillSlack || math.Abs(d.H-t.H) > nativeFillSlack {
		problems = append(problems, fmt.Sprintf("the native terminal does not fill its place: drawn %v in %v", d.box, t.box))
	}
	return problems
}

// cardSheetVerdicts is what is wrong with a card sheet whose session was asked
// to be chosen ("bottom" or "right"), by the spec's gates
// (docs/superpowers/specs/2026-09-27-card-document-tabs-design.md, 8.1): the
// session open next to the document; not over it; and beside it only when the
// sheet has room, below otherwise. Nothing, when the sheet keeps all three.
func cardSheetVerdicts(s cardSheet, chosen string) []string {
	var problems []string
	// On the card's own tab, or with the card's session docked because the
	// document's author was not read, every gate below would pass for nothing.
	if s.Tab == "" || s.Tab == "card" || s.Author == nil || s.Author.From != "document" {
		problems = append(problems, fmt.Sprintf("the sheet is not on a document with its author docked: tab %q, author %v", s.Tab, s.Author))
	}
	t := s.Terminal
	if chosen == "rail" {
		problems = append(problems, railVerdicts(s)...)
	} else if !s.Open || s.Dock == nil || t == nil || !t.Open || !t.Attached || t.W < minDockedW || t.H < minDockedH {
		problems = append(problems, fmt.Sprintf("the session is not open next to the document: sheet open %v, session %v, terminal %v", s.Open, s.Dock, t))
	} else if !t.Native && (t.Screen == nil || t.Screen.W < t.W-fillSlack) {
		// Claude Code drawn across part of the place: the operator saw it once
		// the session moved from beside the document to below it.
		problems = append(problems, fmt.Sprintf("the terminal does not fill its place: drawn %v in %v", t.Screen, t.box))
	}
	if s.Pane == nil || s.Pane.W < minDockedW || s.Pane.H < minDockedH || (s.Dock != nil && overlaps(*s.Pane, *s.Dock)) {
		problems = append(problems, fmt.Sprintf("the session covers the document: document %v, session %v", s.Pane, s.Dock))
	}
	// The body is the document's text, not its frontmatter: on run 36340008873
	// the tab drew "---", "session: <id>", "---" above the title while every
	// box held.
	if s.Body == nil || strings.HasPrefix(strings.TrimSpace(*s.Body), "---") ||
		(s.Author != nil && strings.Contains(*s.Body, "session: "+s.Author.Short)) {
		body := "none"
		if s.Body != nil {
			body = fmt.Sprintf("%.120q", *s.Body)
		}
		problems = append(problems, "the document's body is not its text: it starts "+body)
	}
	if s.Dock != nil && (s.Control == nil || !within(*s.Control, *s.Dock)) {
		problems = append(problems, fmt.Sprintf("the session's control lies outside its place: control %v, place %v", s.Control, s.Dock))
	}
	if s.Stage == nil {
		// Without the stage there is no telling where the session is, or should
		// be: the placement gate fails rather than passes by saying nothing.
		return append(problems, fmt.Sprintf("the sheet reports no stage: where the session is, %s asked, cannot be told", chosen))
	}
	switch {
	case chosen == "rail" && s.Place != "right":
		problems = append(problems, fmt.Sprintf("the folded session is not beside the document: it is %q on a sheet %v wide", s.Place, s.Stage.W))
	case chosen == "right" && s.Stage.W < dockRightMin && s.Place != "bottom":
		problems = append(problems, fmt.Sprintf("a narrow sheet keeps the session on the right: the sheet is %v wide, under %d", s.Stage.W, dockRightMin))
	case chosen == "right" && s.Stage.W >= dockRightMin && s.Place != "right":
		problems = append(problems, fmt.Sprintf("a wide sheet puts the session below though right was chosen: the sheet is %v wide", s.Stage.W))
	case (chosen == "bottom" || chosen == "flip") && s.Place != "bottom":
		problems = append(problems, fmt.Sprintf("the session is not below though below was chosen: it is %q", s.Place))
	}
	return problems
}

// railVerdicts is what is wrong with a session folded beside the document
// (FLEETDECK_STAND_OPEN=carddoc-rail): it holds no terminal, is a strip no
// wider than the folded session list's, and its round unfold button is whole
// inside it. The id and "Open" read down the strip once did not fit (the
// operator's dev build of T-091).
func railVerdicts(s cardSheet) []string {
	var problems []string
	if s.Dock == nil {
		return []string{"the folded session is not on the sheet"}
	}
	if t := s.Terminal; t != nil && t.Open {
		problems = append(problems, fmt.Sprintf("the folded session holds an open terminal: %v", t))
	}
	if s.Dock.W > railMaxW {
		problems = append(problems, fmt.Sprintf("the folded session is not a strip: %v wide, over %d", s.Dock.W, railMaxW))
	}
	if c := s.Control; c == nil || c.W < railControlMin || c.H < railControlMin {
		problems = append(problems, fmt.Sprintf("the folded session's unfold button is not whole: %v, at least %d across", s.Control, railControlMin))
	}
	return problems
}
