package main

import (
	"strings"
	"testing"
)

// A card sheet as the board reports it when its tabs and the author's session
// are where they belong: the document on the left, the session beside it.
func goodSheet() cardSheet {
	return cardSheet{
		Open:     true,
		Stage:    &box{X: 400, Y: 120, W: 820, H: 560},
		Pane:     &box{X: 400, Y: 120, W: 450, H: 560},
		Dock:     &box{X: 858, Y: 120, W: 362, H: 560},
		Terminal: &terminalBox{Open: true, Attached: true, box: box{X: 858, Y: 160, W: 362, H: 480}, Screen: &box{X: 866, Y: 168, W: 340, H: 460}},
		Place:    "right",
		Chosen:   "right",
		Tab:      "/stand/board/docs/reports/q.md",
		Author:   &sheetAuthor{Short: "5e55a002", From: "document"},
		Control:  &box{X: 1150, Y: 125, W: 60, H: 24},
		Body:     ptr("Booking branch: questions before the release candidate"),
	}
}

// The sheet has to be on a document's tab with that document's author docked:
// on the card's own tab, or with the card's session docked because the
// document's author was not read, every other gate would pass for nothing.
func TestASheetNotOnItsDocumentWithItsAuthorIsCaught(t *testing.T) {
	for name, edit := range map[string]func(*cardSheet){
		"the card's tab":          func(s *cardSheet) { s.Tab = "card" },
		"no tab":                  func(s *cardSheet) { s.Tab = "" },
		"the card's session":      func(s *cardSheet) { s.Author.From = "card" },
		"nobody's session docked": func(s *cardSheet) { s.Author = nil },
	} {
		s := goodSheet()
		edit(&s)
		if got := strings.Join(cardSheetVerdicts(s, "right"), "\n"); !strings.Contains(got, "the sheet is not on a document with its author docked") {
			t.Errorf("%s: verdicts %q", name, got)
		}
	}
}

// The session's own control -- open, fold -- has to be inside its place: on a
// narrow sheet it was cut off past the sheet's edge while every box held.
func TestASessionWhoseControlIsCutOffIsCaught(t *testing.T) {
	s := goodSheet()
	s.Control = &box{X: s.Dock.X + s.Dock.W - 20, Y: 125, W: 60, H: 24}
	if got := strings.Join(cardSheetVerdicts(s, "right"), "\n"); !strings.Contains(got, "the session's control lies outside its place") {
		t.Fatalf("verdicts %q", got)
	}
	s.Control = nil
	if got := strings.Join(cardSheetVerdicts(s, "right"), "\n"); !strings.Contains(got, "the session's control lies outside its place") {
		t.Fatalf("no control: verdicts %q", got)
	}
}

// The document's body is its text, not its frontmatter: on run 36340008873 the
// tab drew "---", "session: 5e55a002", "---" above the title while every box
// held. A body not drawn at all fails too.
func TestADocumentBodyShowingItsFrontmatterIsCaught(t *testing.T) {
	for name, body := range map[string]*string{
		"the session line":      ptr("---\nsession: 5e55a002\n---\nBooking branch: questions"),
		"the session line late": ptr("Booking branch\nsession: 5e55a002\n"),
		"a rule on top":         ptr("---\nBooking branch: questions"),
		"no body":               nil,
	} {
		s := goodSheet()
		s.Body = body
		if got := strings.Join(cardSheetVerdicts(s, "right"), "\n"); !strings.Contains(got, "the document's body is not its text") {
			t.Errorf("%s: verdicts %q", name, got)
		}
	}
}

func ptr(s string) *string { return &s }

func TestACardSheetWithItsSessionBesideTheDocumentHolds(t *testing.T) {
	if got := cardSheetVerdicts(goodSheet(), "right"); len(got) != 0 {
		t.Fatalf("verdicts %v", got)
	}
}

func TestACardSheetWithoutItsSessionIsCaught(t *testing.T) {
	for name, edit := range map[string]func(*cardSheet){
		"no session place":      func(s *cardSheet) { s.Dock = nil; s.Terminal = nil },
		"no terminal":           func(s *cardSheet) { s.Terminal = nil },
		"terminal folded":       func(s *cardSheet) { s.Terminal.Open = false },
		"terminal not attached": func(s *cardSheet) { s.Terminal.Attached = false },
		"terminal too narrow":   func(s *cardSheet) { s.Terminal.W = 149 },
		"terminal too low":      func(s *cardSheet) { s.Terminal.H = 99 },
		"sheet without panes":   func(s *cardSheet) { s.Pane, s.Dock, s.Terminal = nil, nil, nil },
		"sheet closed":          func(s *cardSheet) { s.Open = false },
	} {
		s := goodSheet()
		edit(&s)
		got := cardSheetVerdicts(s, "right")
		if !strings.Contains(strings.Join(got, "\n"), "the session is not open next to the document") {
			t.Errorf("%s: verdicts %v", name, got)
		}
	}
}

// The least a docked terminal and its document may be: what a 1000 pt window's
// sheet between two open panels leaves them (about 230 wide, less its padding).
func TestADockedSessionAtItsLeastSizeHolds(t *testing.T) {
	s := goodSheet()
	s.Terminal.W, s.Terminal.H = 150, 100
	s.Pane.W, s.Pane.H = 150, 100
	if got := cardSheetVerdicts(s, "right"); len(got) != 0 {
		t.Fatalf("verdicts %v", got)
	}
}

func TestASessionOverTheDocumentIsCaught(t *testing.T) {
	over := goodSheet()
	over.Dock.X = 840 // 10 px into the document
	squeezed := goodSheet()
	squeezed.Pane.W = 149
	for name, s := range map[string]cardSheet{"overlapping": over, "document squeezed": squeezed} {
		if got := strings.Join(cardSheetVerdicts(s, "right"), "\n"); !strings.Contains(got, "the session covers the document") {
			t.Errorf("%s: verdicts %q", name, got)
		}
	}
	touching := goodSheet()
	touching.Dock.X = 850 // edge to edge is not over it
	if got := cardSheetVerdicts(touching, "right"); len(got) != 0 {
		t.Errorf("touching: verdicts %v", got)
	}
}

func TestASessionAskedRightGoesBelowOnANarrowSheetOnly(t *testing.T) {
	narrow := goodSheet()
	narrow.Stage.W = 639
	if got := strings.Join(cardSheetVerdicts(narrow, "right"), "\n"); !strings.Contains(got, "a narrow sheet keeps the session on the right") {
		t.Errorf("639 wide, right: %q", got)
	}
	narrow.Place = "bottom"
	narrow.Pane = &box{X: 400, Y: 120, W: 639, H: 250}
	narrow.Dock = &box{X: 400, Y: 378, W: 639, H: 302}
	narrow.Terminal = &terminalBox{Open: true, Attached: true, box: box{X: 400, Y: 410, W: 639, H: 230}, Screen: &box{X: 408, Y: 418, W: 610, H: 210}}
	narrow.Control = &box{X: 980, Y: 382, W: 50, H: 24}
	if got := cardSheetVerdicts(narrow, "right"); len(got) != 0 {
		t.Errorf("639 wide, bottom: %v", got)
	}
	wide := goodSheet()
	wide.Stage.W = 640
	wide.Place = "bottom"
	if got := strings.Join(cardSheetVerdicts(wide, "right"), "\n"); !strings.Contains(got, "a wide sheet puts the session below though right was chosen") {
		t.Errorf("640 wide, bottom: %q", got)
	}
	below := goodSheet()
	below.Chosen, below.Place = "bottom", "right"
	if got := strings.Join(cardSheetVerdicts(below, "bottom"), "\n"); !strings.Contains(got, "the session is not below though below was chosen") {
		t.Errorf("bottom chosen, right taken: %q", got)
	}
}

// A sheet that reports no stage cannot say where its session is: that is a
// failure of the placement gate, not a pass by silence.
func TestASheetWithoutAStageFailsThePlacementGate(t *testing.T) {
	s := goodSheet()
	s.Stage = nil
	for _, chosen := range []string{"right", "bottom"} {
		if got := strings.Join(cardSheetVerdicts(s, chosen), "\n"); !strings.Contains(got, "the sheet reports no stage") {
			t.Errorf("%s: verdicts %q", chosen, got)
		}
	}
}

func TestTheLastCardSheetReportInTheLogIsTheOneHeld(t *testing.T) {
	log := strings.Join([]string{
		cardSheetPrefix + `{"report":"cardSheet","open":true,"stage":null,"pane":null,"dock":null,"terminal":null,"place":null,"chosen":null}`,
		cardSheetPrefix + `{"report":"cardSheet","open":true,"stage":{"x":400,"y":120,"w":820,"h":560},"pane":{"x":400,"y":120,"w":450,"h":560},` +
			`"dock":{"x":858,"y":120,"w":362,"h":560},"terminal":{"open":true,"attached":true,"x":858,"y":160,"w":362,"h":480,"screen":{"x":866,"y":168,"w":340,"h":460}},"place":"right","chosen":"right",` +
			`"tab":"/stand/board/docs/reports/q.md","author":{"short":"5e55a002","from":"document"},"control":{"x":1150,"y":125,"w":60,"h":24},` +
			`"body":"Booking branch: questions"}`,
	}, "\n")
	if got := cardSheetCheck(log, []string{"carddoc-right"}); len(got) != 0 {
		t.Fatalf("verdicts %v", got)
	}
}

func TestAStandThatOpenedACardSheetNeedsItsReport(t *testing.T) {
	got := strings.Join(cardSheetCheck("fleetdeck-window: nothing else\n", []string{"carddoc-bottom"}), "\n")
	if !strings.Contains(got, "the board never reported a card sheet") {
		t.Fatalf("verdicts %q", got)
	}
	if got := cardSheetCheck("", []string{"session"}); len(got) != 0 {
		t.Fatalf("a stand that opened no card sheet is not held to one: %v", got)
	}
}

// Folded beside the document (FLEETDECK_STAND_OPEN=carddoc-rail): the session
// is a strip like the folded session list, with no terminal attached, and its
// round unfold button whole inside it. The id and "Open" read down a strip once
// did not fit (the operator's dev build of T-091).
func railSheet() cardSheet {
	s := goodSheet()
	s.Pane = &box{X: 400, Y: 120, W: 760, H: 560}
	s.Dock = &box{X: 1168, Y: 120, W: 52, H: 560}
	s.Terminal = &terminalBox{Open: false, box: box{X: 1168, Y: 160, W: 0, H: 0}}
	s.Control = &box{X: 1174, Y: 126, W: 40, H: 40}
	return s
}

func TestASessionFoldedBesideTheDocumentHolds(t *testing.T) {
	if got := cardSheetVerdicts(railSheet(), "rail"); len(got) != 0 {
		t.Fatalf("verdicts %v", got)
	}
}

func TestAFoldedSessionThatIsNotARailIsCaught(t *testing.T) {
	for name, edit := range map[string]func(*cardSheet){
		"terminal open": func(s *cardSheet) {
			s.Terminal = &terminalBox{Open: true, Attached: true, box: box{X: 858, Y: 160, W: 362, H: 480}}
		},
		"strip too wide":       func(s *cardSheet) { s.Dock.W = 120; s.Dock.X = 1100 },
		"below the document":   func(s *cardSheet) { s.Place = "bottom" },
		"unfold button cut":    func(s *cardSheet) { s.Control = &box{X: 1174, Y: 126, W: 40, H: 12} },
		"unfold button absent": func(s *cardSheet) { s.Control = nil },
		"no session at all":    func(s *cardSheet) { s.Dock = nil },
	} {
		s := railSheet()
		edit(&s)
		if got := cardSheetVerdicts(s, "rail"); len(got) == 0 {
			t.Errorf("%s: no verdict", name)
		}
	}
}

// The terminal drawn across its place: xterm fitted to the box it is in, not
// left at the size of a place the session was in before. The operator saw
// Claude Code drawn across part of the place once it moved from beside the
// document to below it (T-091's dev build).
func TestATerminalNotFittedToItsPlaceIsCaught(t *testing.T) {
	s := goodSheet()
	s.Terminal.Screen = &box{X: 866, Y: 168, W: 200, H: 460}
	if got := strings.Join(cardSheetVerdicts(s, "right"), "\n"); !strings.Contains(got, "the terminal does not fill its place") {
		t.Fatalf("verdicts %q", got)
	}
	s.Terminal.Screen = nil
	if got := strings.Join(cardSheetVerdicts(s, "right"), "\n"); !strings.Contains(got, "the terminal does not fill its place") {
		t.Fatalf("no drawn terminal: verdicts %q", got)
	}
}

func TestATerminalFittedToItsPlaceHolds(t *testing.T) {
	s := goodSheet()
	s.Terminal.Screen = &box{X: 866, Y: 168, W: s.Terminal.W - fillSlack, H: 460}
	if got := cardSheetVerdicts(s, "right"); len(got) != 0 {
		t.Fatalf("verdicts %v", got)
	}
}

// FLEETDECK_STAND_OPEN=carddoc-flip opens the session beside the document and
// moves it below once it has attached: held as a session asked below.
func TestASessionMovedBelowIsHeldBelow(t *testing.T) {
	s := goodSheet()
	s.Place = "bottom"
	s.Pane = &box{X: 400, Y: 120, W: 820, H: 240}
	s.Dock = &box{X: 400, Y: 368, W: 820, H: 312}
	s.Terminal = &terminalBox{Open: true, Attached: true, box: box{X: 400, Y: 400, W: 820, H: 240}, Screen: &box{X: 408, Y: 408, W: 790, H: 220}}
	s.Control = &box{X: 1150, Y: 372, W: 60, H: 24}
	if got := cardSheetVerdicts(s, "flip"); len(got) != 0 {
		t.Fatalf("verdicts %v", got)
	}
	s.Place = "right"
	if got := cardSheetVerdicts(s, "flip"); len(got) == 0 {
		t.Fatal("a session left beside the document after the move: no verdict")
	}
}

// In the window the docked terminal is native: the page keeps its box with no
// xterm in it, and the window reports the native terminal's frame, which has
// to fill that box to a point.
func nativeLog(sheet, dock string) string {
	return strings.Join([]string{
		dockTerminalPrefix + dock,
		cardSheetPrefix + `{"report":"cardSheet","open":true,"stage":{"x":400,"y":120,"w":820,"h":560},"pane":{"x":400,"y":120,"w":450,"h":560},` +
			`"dock":{"x":858,"y":120,"w":362,"h":560},"terminal":` + sheet + `,"place":"right","chosen":"right",` +
			`"tab":"/stand/board/docs/reports/q.md","author":{"short":"5e55a002","from":"document"},"control":{"x":1150,"y":125,"w":60,"h":24},` +
			`"body":"Booking branch: questions"}`,
	}, "\n")
}

const nativeBox = `{"open":true,"attached":true,"native":true,"screen":null,"x":858,"y":160,"w":362,"h":480}`

func TestANativeTerminalFillingItsBoxHolds(t *testing.T) {
	log := nativeLog(nativeBox, `{"report":"dockTerminal","short":"5e55a002","shown":true,"attached":true,"focused":false,"x":858.4,"y":160,"w":361.5,"h":480}`)
	if got := cardSheetCheck(log, []string{"carddoc-right"}); len(got) != 0 {
		t.Fatalf("verdicts %v", got)
	}
}

func TestANativeTerminalOffItsBoxIsCaught(t *testing.T) {
	for name, dock := range map[string]string{
		"narrower":     `{"short":"5e55a002","shown":true,"attached":true,"x":858,"y":160,"w":300,"h":480}`,
		"moved":        `{"short":"5e55a002","shown":true,"attached":true,"x":858,"y":170,"w":362,"h":480}`,
		"hidden":       `{"short":"5e55a002","shown":false,"attached":false,"x":0,"y":0,"w":0,"h":0}`,
		"another's":    `{"short":"deadbeef","shown":true,"attached":true,"x":858,"y":160,"w":362,"h":480}`,
		"not attached": `{"short":"5e55a002","shown":true,"attached":false,"x":858,"y":160,"w":362,"h":480}`,
	} {
		got := strings.Join(cardSheetCheck(nativeLog(nativeBox, dock), []string{"carddoc-right"}), "\n")
		if !strings.Contains(got, "native terminal") {
			t.Errorf("%s: verdicts %q", name, got)
		}
	}
	got := strings.Join(cardSheetCheck(strings.SplitN(nativeLog(nativeBox, "{}"), "\n", 2)[1], []string{"carddoc-right"}), "\n")
	if !strings.Contains(got, "the window never reported the native terminal") {
		t.Errorf("no native report: verdicts %q", got)
	}
}

func TestAFoldedSessionShowsNoNativeTerminal(t *testing.T) {
	s := railSheet()
	s.Terminal.Native = true
	if got := nativeDockVerdicts(s, &dockTerminal{Short: "5e55a002"}, "rail"); len(got) != 0 {
		t.Fatalf("hidden: verdicts %v", got)
	}
	if got := nativeDockVerdicts(s, &dockTerminal{Short: "5e55a002", Shown: true}, "rail"); len(got) == 0 {
		t.Fatal("a native terminal shown over a folded session passed")
	}
}

// The window's native card sheet reports under the board's line, its terminal
// a view of its own in the place (native false) drawn as its screen: the same
// gates hold it, the screen to the place's width among them.
func TestTheNativeCardSheetsReportIsHeldToTheSameGates(t *testing.T) {
	line := func(screenW string) string {
		return cardSheetPrefix + `{"report":"cardSheet","open":true,"stage":{"x":14,"y":82,"w":714,"h":766},` +
			`"pane":{"x":14,"y":82,"w":714,"h":340},"dock":{"x":14,"y":426.7,"w":714,"h":421.3},` +
			`"terminal":{"open":true,"attached":true,"native":false,"screen":{"x":22,"y":460.5,"w":` + screenW + `,"h":379.5},"x":22,"y":460.7,"w":698,"h":379.3},` +
			`"place":"bottom","chosen":"bottom","tab":"/d/report.md","author":{"short":"ab12cd34","from":"document"},` +
			`"control":{"x":677,"y":434.7,"w":43,"h":20},"body":"Report: the questions"}` + "\n"
	}
	if got := cardSheetCheck(line("698"), []string{"carddoc-bottom"}); len(got) != 0 {
		t.Fatalf("a native sheet in its place: %q", got)
	}
	if got := strings.Join(cardSheetCheck(line("300"), []string{"carddoc-bottom"}), "\n"); !strings.Contains(got, "the terminal does not fill its place") {
		t.Fatalf("a narrow screen: %q", got)
	}
}
