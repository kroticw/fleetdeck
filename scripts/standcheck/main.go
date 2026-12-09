// Command standcheck reads the window's log from a CI stand
// (scripts/ci-window-stand.sh) and says whether the frame keeps what the
// operator saw broken in v0.10.1, by what the window measured of itself
// natively (cmd/fleetdeck-window/standframe_darwin.go) and what the pages
// measured of themselves (web/js/standheader.js, web/js/standreport.js):
//
//   - every capsule is inside the row and over neither panel, out of full
//     screen, in it, and after each time it left;
//   - the board meets both panels as they are laid out, and its last column
//     comes out from under the sessions panel, in each of those;
//   - the selected tab is a capsule, where the system has border shapes;
//   - the window's buttons sit concentric in the orchestrator panel's corner,
//     before full screen and after each time it left, and the header's row, its
//     brand and its fleet menu button are centred on their line;
//   - out of full screen the window has a drag band over the board's empty top
//     that a press there lands on, so the window can be moved, and in full
//     screen, where a window is not moved, it has none;
//   - in full screen nothing of the title bar keeps the window's top or lies
//     shown over the capsule row;
//   - a folded strip, the orchestrator's or the sessions', has nothing wider
//     than it or past its edge, no page scrolling sideways under it, and an
//     unfold control inside it that a press reaches -- the orchestrator's clear
//     of the window's buttons;
//   - the capsules the pages draw (web/js/standcontrols.js) are of the window's
//     material: see-through and round on glass, solid with no glass, blurring
//     nothing but the panels that float over content, their text 4.5:1 over the
//     worst ground under it, and what the stand opened among them.
//
// The board's own verdict on its last column -- worked out from the insets the
// page was sent -- is not read: in v0.10.1 it said true while the insets were
// stale. The board is held to the native panels' frames.
//
// With -panel-state it holds the window's own page instead, drawn natively
// while no screen of the panel's is up: a stand on which the panel fails to start
// has no frame (panelstate.go).
//
// Usage: standcheck -log <window.log> [-fullscreen-trips <n>] [-open <names>]
//
//	standcheck -log <window.log> -panel-state failed
//	standcheck -log <window.log> -start <fleet>,<fleet>
//	standcheck -log <window.log> -wizard folder
//
// With -start it holds the start screen instead, drawn natively on a stand
// that opens the window on / (start.go); with -wizard the wizard, drawn
// natively on a stand whose panel has no configuration (wizard.go).
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"strings"
	"time"
)

const (
	framePrefix    = "fleetdeck-window: the frame measures "
	headerPrefix   = "fleetdeck-window: the orchestrator surface reports its scrolling: "
	sessionsPrefix = "fleetdeck-window: the sessions surface reports its scrolling: "
	boardPrefix    = "fleetdeck-window: the board reports its scrolling: "
)

const (
	// The board's inset past the orchestrator panel
	// (cmd/fleetdeck-window/geometry.go boardGapLeft); the board's own box
	// starts inside it.
	boardGapLeft = 18
)

// Slack: sub-point layout for an edge, a point for a line.
const (
	edgeSlack = 0.5
	lineSlack = 1
	// A folded strip's round unfold control is at least this wide and tall.
	minUnfoldTarget = 36
	// A capsule's top row starts further in than a rounded rectangle's drawn
	// in its place, by this much at the least: 0.46 against 0.19 on a 2x
	// screen. On the 1x runner a capsule measured 0.375, and 0.29 once the
	// window had been in full screen, so no fixed number holds a capsule.
	capsuleOverRoundedInset = 0.05
	// An overlay this transparent shows nothing.
	clearAlpha = 0.01
)

type box struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

type capsule struct {
	Name string `json:"name"`
	box
}

// overlay is what may lie over the window's content at its top: the title bar's
// container, or another window of the app over this one.
type overlay struct {
	Kind string `json:"kind"`
	box
	Visible bool    `json:"visible"`
	Alpha   float64 `json:"alpha"`
}

// frameReport is the window's word on its frame, in points from the window's
// top left.
type frameReport struct {
	Glass      string `json:"glass"`
	FullScreen bool   `json:"fullScreen"`
	// MenuBarVisible: the menu bar is shown, as a pointer at the top of the
	// screen shows it in full screen, the title bar coming out under it.
	MenuBarVisible bool `json:"menuBarVisible"`
	ToolbarVisible bool `json:"toolbarVisible"`
	// MenuBarHeight is how far down the menu bar comes over the window's top
	// in full screen when it is brought out.
	MenuBarHeight float64   `json:"menuBarHeight"`
	Close         box       `json:"close"`
	Minimize      box       `json:"minimize"`
	Zoom          box       `json:"zoom"`
	Orchestrator  box       `json:"orchestrator"`
	Sessions      box       `json:"sessions"`
	Row           box       `json:"row"`
	Capsules      []capsule `json:"capsules"`
	// SegmentBorderShape is the tabs' NSControlBorderShape, -1 on a system
	// without one; SelectedTopInset where the selected tab's fill starts in
	// its top row, as a share of its height.
	SegmentBorderShape int     `json:"segmentBorderShape"`
	SelectedTopInset   float64 `json:"selectedTopInset"`
	// RoundedTopInset is the same measure of a rounded rectangle drawn in the
	// tabs' place.
	RoundedTopInset float64 `json:"roundedTopInset"`
	// ContentLayoutTop is how much of the window's top its title bar and
	// toolbar keep from the content; Overlays what lies over it there.
	ContentLayoutTop float64   `json:"contentLayoutTop"`
	Overlays         []overlay `json:"overlays"`
	// DragBand is the band at the window's top the window is dragged by, as the
	// frame has it, and DragBandHit whether a press over the board in the middle
	// of it lands on the band. Out of full screen the board page's empty top
	// gives the band its height; in full screen a window is not moved and there
	// is no band.
	DragBand      box   `json:"dragBand"`
	DragBandPress point `json:"dragBandPress"`
	DragBandHit   bool  `json:"dragBandHit"`
	// Sheet is the native session sheet over the board, zero while none is
	// open. Open, it lies under the band, and the band is measured with it.
	Sheet box `json:"sheet"`
}

// point is a point in the window, in points from its top left.
type point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// headerReport is the orchestrator surface's word on its header, in points
// from the surface's top.
type headerReport struct {
	Surface         string  `json:"surface"`
	HeaderRowCenter float64 `json:"headerRowCenter"`
	BrandCenter     float64 `json:"brandCenter"`
	// FleetCenter is the fleet menu button's, nil before the header draws one.
	FleetCenter *float64 `json:"fleetCenter"`
	FullScreen  bool     `json:"fullscreen"`
}

// boardReport is the board's word on its box, in points from the window's left
// edge: the board's web view is the whole window. LastColumnRightAtEnd is where
// its last column ends at the end of its scroll, nil with no columns.
type boardReport struct {
	BoardLeft            float64  `json:"boardLeft"`
	BoardRight           float64  `json:"boardRight"`
	LastColumnRightAtEnd *float64 `json:"lastColumnRightAtEnd"`
}

// stripReport is a side surface's word on its fit, the orchestrator's or the
// sessions' (web/js/standoverflow.js for a page; the native sessions panel's
// StandProbe.swift, whose boxes are its AppKit views and whose scrollWidth is
// where its widest view ends), in points from the surface's top left: whether
// it is folded, how wide it and its page are, every box that does not fit, and,
// folded, what it shows and its unfold control.
type stripReport struct {
	Surface     string `json:"surface"`
	Report      string `json:"report"`
	Folded      bool   `json:"folded"`
	Width       float64
	ScrollWidth float64 `json:"scrollWidth"`
	Overflowing []struct {
		Element     string  `json:"element"`
		ScrollWidth float64 `json:"scrollWidth"`
		ClientWidth float64 `json:"clientWidth"`
		Left        float64 `json:"left"`
		Right       float64 `json:"right"`
	} `json:"overflowing"`
	// FullScreen is the layout the page measured, in full screen or out of it,
	// as the window last told it; nil from a page that does not say.
	FullScreen *bool    `json:"fullscreen"`
	Shown      []string `json:"shown"`
	Unfold     *struct {
		Left      float64 `json:"left"`
		Top       float64 `json:"top"`
		Right     float64 `json:"right"`
		Bottom    float64 `json:"bottom"`
		Reachable bool    `json:"reachable"`
	} `json:"unfold"`
}

type stripAfter struct {
	frame int
	stripReport
}

// laidOutFor is whether the report can be of the run r. Only the orchestrator's
// page is told of full screen, and it says which layout
// it measured: such a report is of a run in that layout, made during it. The
// page lays itself out for full screen when the window tells it, and reports
// that layout before the window logs its first frame in full screen: run
// 36977200789 logged the strip's full screen report 60 ms ahead of it, and held
// to the frame out of full screen before, its unfold control lay under the
// window's buttons (T-106). So a report logged after the frame before r's first
// is r's when its layout is r's; and since the layout changes at every run, the
// page reports anew in each, and a report from an earlier run never stands in
// for a page that did not lay itself out again.
// saysLayout is whether surface's strip reports say which layout they measured.
func (l standLog) saysLayout(surface string) bool {
	for _, s := range l.strips {
		if s.Surface == surface && s.FullScreen != nil {
			return true
		}
	}
	return false
}

func (s stripAfter) laidOutFor(r run) bool {
	if s.Surface != "orchestrator" || s.FullScreen == nil {
		return true
	}
	return *s.FullScreen == r.fullScreen && s.frame >= r.from-1
}

// standLog is what the log says, in order: the frames, the header's reports,
// the board's and the side surfaces' words on their fit, each of the last two
// with the frame last measured before it (-1 for none).
type standLog struct {
	frames []frameReport
	// frameTimes is when the window logged each frame; zero for a line
	// without a time.
	frameTimes []time.Time
	headers    []headerReport
	boards     []boardAfter
	strips     []stripAfter
}

// reportLead is how long before the window measures a frame the board's page
// may report on it: the page reports on its insets as the window sends them,
// and the window logs its frame once AppKit has laid it out. Run 34941628912
// logged a board report 58 ms before the frame it was of.
const reportLead = 250 * time.Millisecond

// lineTime is when the window logged line, zero for a line without a time.
func lineTime(line string) time.Time {
	const layout = "2006/01/02 15:04:05.000000"
	if len(line) < len(layout) {
		return time.Time{}
	}
	t, err := time.Parse(layout, line[:len(layout)])
	if err != nil {
		return time.Time{}
	}
	return t
}

// laidOutAnew is whether frame b lays the window out differently from frame a:
// in or out of full screen, or either panel elsewhere.
func laidOutAnew(a, b frameReport) bool {
	return a.FullScreen != b.FullScreen || a.Orchestrator != b.Orchestrator || a.Sessions != b.Sessions
}

type boardAfter struct {
	frame int
	at    time.Time
	boardReport
}

// run is the frames from index from to index to, all in full screen or all out
// of it.
type run struct {
	from, to   int
	fullScreen bool
}

func main() {
	logPath := flag.String("log", "", "the window's log")
	trips := flag.Int("fullscreen-trips", 0, "how many times the stand took the window into full screen and out (FLEETDECK_STAND_FULLSCREEN)")
	open := flag.String("open", "", "what the stand opened, comma-separated (FLEETDECK_STAND_OPEN)")
	panelState := flag.String("panel-state", "", "the window's own page the stand put up instead of the frame (failed)")
	start := flag.String("start", "", "the fleets the start screen has to list, in order, comma-separated")
	wizard := flag.String("wizard", "", "the step the wizard has to be at (folder)")
	flag.Parse()
	raw, err := os.ReadFile(*logPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "standcheck: %v\n", err)
		os.Exit(2)
	}
	if *wizard != "" {
		problems := wizardCheck(string(raw), *wizard)
		for _, p := range problems {
			fmt.Println("wizard: " + p)
		}
		if len(problems) > 0 {
			os.Exit(1)
		}
		fmt.Println("wizard: the screen is at the " + *wizard + " step, with what it offers")
		return
	}
	if *start != "" {
		problems := startCheck(string(raw), strings.Split(*start, ","))
		for _, p := range problems {
			fmt.Println("start: " + p)
		}
		if len(problems) > 0 {
			os.Exit(1)
		}
		fmt.Println("start: the screen lists every fleet with its counts and offers a new one")
		return
	}
	if *panelState != "" {
		problems := panelStateCheck(string(raw), *panelState)
		for _, p := range problems {
			fmt.Println("panel state: " + p)
		}
		if len(problems) > 0 {
			os.Exit(1)
		}
		fmt.Println("panel state: the screen says everything it should")
		return
	}
	for _, n := range revealedNotes(string(raw)) {
		fmt.Println("frame: " + n)
	}
	for _, n := range controlsNotes(string(raw)) {
		fmt.Println("frame: not measured: " + n)
	}
	problems := append(check(string(raw), *trips), controlsCheck(string(raw), openList(*open))...)
	problems = append(problems, cardSheetCheck(string(raw), openList(*open))...)
	problems = append(problems, updateControlCheck(string(raw), openList(*open))...)
	for _, p := range problems {
		fmt.Println("frame: " + p)
	}
	if len(problems) > 0 {
		os.Exit(1)
	}
	fmt.Println("frame: every property holds")
}

// check is what is wrong with the frame the log describes; nothing when the
// frame keeps every property. trips: how many times the stand took the window
// into full screen and out.
func check(log string, trips int) []string {
	l, problems := parse(log)
	if len(l.frames) == 0 {
		return append(problems, "no frame report in the window's log: the window never measured its frame")
	}
	runs := runsOf(l.frames)
	if runs[0].fullScreen {
		problems = append(problems, "no frame report out of full screen before it")
	}
	in, out := 0, 0
	for i, r := range runs {
		f := l.frames[r.to]
		if r.fullScreen {
			in++
			when := fmt.Sprintf("in full screen %d: ", in)
			problems = append(problems, capsuleProblems(when, f)...)
			problems = append(problems, tabProblems(when, f)...)
			problems = append(problems, l.boardProblems(when, r)...)
			problems = append(problems, coverProblems(when, f)...)
			problems = append(problems, dragBandProblems(when, f)...)
			problems = append(problems, l.stripProblems(when, r, false)...)
			continue
		}
		out++
		when := ""
		if i > 0 {
			when = fmt.Sprintf("after full screen %d: ", in)
		}
		problems = append(problems, capsuleProblems(when, f)...)
		problems = append(problems, tabProblems(when, f)...)
		problems = append(problems, l.boardProblems(when, r)...)
		problems = append(problems, buttonProblems(when, f)...)
		problems = append(problems, underButtonProblems(when, f)...)
		problems = append(problems, dragBandProblems(when, f)...)
		problems = append(problems, l.stripProblems(when, r, true)...)
		if i == 0 {
			problems = append(problems, barLineProblems(f)...)
		}
	}
	switch {
	case trips == 0:
	case in == 0:
		problems = append(problems, "the window was asked for full screen and never entered full screen")
	case in < trips:
		problems = append(problems, fmt.Sprintf("the window was asked into full screen %d times and entered it %d", trips, in))
	}
	if trips > 0 && runs[len(runs)-1].fullScreen {
		problems = append(problems, "the window entered full screen and never left full screen")
	}
	return problems
}

func parse(log string) (standLog, []string) {
	var l standLog
	var problems []string
	for _, line := range strings.Split(log, "\n") {
		at := lineTime(line)
		if i := strings.Index(line, framePrefix); i >= 0 {
			var f frameReport
			if err := json.Unmarshal([]byte(line[i+len(framePrefix):]), &f); err != nil {
				problems = append(problems, fmt.Sprintf("a frame report that is not one: %v", err))
				continue
			}
			l.frames = append(l.frames, f)
			l.frameTimes = append(l.frameTimes, at)
		}
		if i := strings.Index(line, headerPrefix); i >= 0 && strings.Contains(line, `"headerRowCenter"`) {
			var h headerReport
			if err := json.Unmarshal([]byte(line[i+len(headerPrefix):]), &h); err != nil {
				problems = append(problems, fmt.Sprintf("a header report that is not one: %v", err))
				continue
			}
			l.headers = append(l.headers, h)
		}
		// A side surface's word on its fit comes through its own line: the
		// orchestrator's or the sessions'.
		for _, prefix := range []string{headerPrefix, sessionsPrefix} {
			i := strings.Index(line, prefix)
			if i < 0 || !strings.Contains(line, `"report":"overflow"`) {
				continue
			}
			var s stripReport
			if err := json.Unmarshal([]byte(line[i+len(prefix):]), &s); err != nil {
				problems = append(problems, fmt.Sprintf("an overflow report that is not one: %v", err))
				continue
			}
			l.strips = append(l.strips, stripAfter{frame: len(l.frames) - 1, stripReport: s})
		}
		if i := strings.Index(line, boardPrefix); i >= 0 {
			var b boardReport
			if err := json.Unmarshal([]byte(line[i+len(boardPrefix):]), &b); err != nil {
				problems = append(problems, fmt.Sprintf("a board report that is not one: %v", err))
				continue
			}
			l.boards = append(l.boards, boardAfter{frame: len(l.frames) - 1, at: at, boardReport: b})
		}
	}
	// A board report logged just before the window measured a frame that lays
	// it out anew is that frame's: the page reports on the insets it was sent
	// a few milliseconds before the window logs what AppKit laid out.
	for k := range l.boards {
		b := &l.boards[k]
		next := b.frame + 1
		if next >= len(l.frames) || b.at.IsZero() || l.frameTimes[next].IsZero() || l.frameTimes[next].Sub(b.at) > reportLead {
			continue
		}
		if b.frame < 0 || laidOutAnew(l.frames[b.frame], l.frames[next]) {
			b.frame = next
		}
	}
	return l, problems
}

// runsOf splits frames into runs in full screen and out of it, in order.
func runsOf(frames []frameReport) []run {
	var runs []run
	for i, f := range frames {
		if len(runs) > 0 && runs[len(runs)-1].fullScreen == f.FullScreen {
			runs[len(runs)-1].to = i
			continue
		}
		runs = append(runs, run{from: i, to: i, fullScreen: f.FullScreen})
	}
	return runs
}

func (b box) span() string { return fmt.Sprintf("%v..%v", b.X, b.X+b.W) }

func overlaps(a, b box) bool {
	return a.X < b.X+b.W-edgeSlack && b.X < a.X+a.W-edgeSlack && a.Y < b.Y+b.H-edgeSlack && b.Y < a.Y+a.H-edgeSlack
}

func capsuleProblems(when string, f frameReport) []string {
	var out []string
	for _, c := range f.Capsules {
		if c.X < f.Row.X-edgeSlack || c.X+c.W > f.Row.X+f.Row.W+edgeSlack {
			out = append(out, fmt.Sprintf("%s%s at %s is outside the row %s", when, c.Name, c.span(), f.Row.span()))
		}
		for _, panel := range []struct {
			name string
			b    box
		}{{"orchestrator panel", f.Orchestrator}, {"sessions panel", f.Sessions}} {
			if overlaps(c.box, panel.b) {
				out = append(out, fmt.Sprintf("%s%s at %s lies over the %s at %s", when, c.Name, c.span(), panel.name, panel.b.span()))
			}
		}
	}
	return out
}

// coverProblems is what of the title bar keeps the window's top or lies shown
// over the capsule row, in full screen.
func coverProblems(when string, f frameReport) []string {
	var out []string
	if f.ContentLayoutTop > lineSlack {
		out = append(out, fmt.Sprintf("%sthe top %v pt of the window is kept by its title bar", when, f.ContentLayoutTop))
	}
	for _, o := range f.Overlays {
		if o.Visible && o.Alpha > clearAlpha && overlaps(o.box, f.Row) {
			out = append(out, fmt.Sprintf("%s%s at y %v..%v is shown over the capsule row at y %v..%v", when, o.Kind, o.Y, o.Y+o.H, f.Row.Y, f.Row.Y+f.Row.H))
		}
	}
	return out
}

// boardProblems holds the board's last report among the frames of r to r's last
// frame.
// revealedNotes is what a pointer at the top of the screen brought out over the
// capsule row in each time in full screen, as the window measured its frame
// after it settled, the menu bar hidden: the stand brings the pointer there
// meanwhile. The operator accepted it for v0.11.0 — in full screen the menu bar
// and the title bar's strip lie over the capsule row, and no room is kept for
// them — so it is said, and never a problem.
func revealedNotes(log string) []string {
	l, _ := parse(log)
	if len(l.frames) == 0 {
		return nil
	}
	var out []string
	in := 0
	for _, r := range runsOf(l.frames) {
		if !r.fullScreen {
			continue
		}
		in++
		for _, k := range settledFrames(l.frames, r) {
			if top, bottom, ok := revealedCover(l.frames[k]); ok {
				out = append(out, fmt.Sprintf("revealed: title bar covers y %v..%v over the capsule row (accepted), in full screen %d", top, bottom, in))
				break
			}
		}
	}
	return out
}

// revealedCover is how far down from the top what is shown over f's capsule row
// reaches: from the menu bar's top when it lies just under the menu bar, which
// is not one of the app's windows.
func revealedCover(f frameReport) (top, bottom float64, ok bool) {
	for _, o := range f.Overlays {
		if !o.Visible || o.Alpha <= clearAlpha || !overlaps(o.box, f.Row) {
			continue
		}
		if !ok || o.Y < top {
			top = o.Y
		}
		if !ok || o.Y+o.H > bottom {
			bottom = o.Y + o.H
		}
		ok = true
	}
	if ok && f.MenuBarHeight > 0 && top <= f.MenuBarHeight+lineSlack {
		top = 0
	}
	return top, bottom, ok
}

// settledFrames is the frames of r after the first with the menu bar hidden,
// short of r's last, which is held to the cover property on its own. The window
// goes in with the menu bar still shown from before, under the transition's
// overlay.
func settledFrames(frames []frameReport, r run) []int {
	var out []int
	settled := false
	for k := r.from; k < r.to; k++ {
		if settled {
			out = append(out, k)
		}
		settled = settled || !frames[k].MenuBarVisible
	}
	return out
}

func (l standLog) boardProblems(when string, r run) []string {
	f := l.frames[r.to]
	for k := len(l.boards) - 1; k >= 0; k-- {
		b := l.boards[k]
		// A report before the window first measured its frame is of the first
		// frame: the board's page can report first by a few milliseconds.
		if b.frame < 0 {
			b.frame = 0
		}
		if b.frame < r.from || b.frame > r.to {
			continue
		}
		var out []string
		sessions, orchestrator := f.Sessions.X, f.Orchestrator.X+f.Orchestrator.W
		if math.Abs(b.BoardRight-sessions) > lineSlack {
			out = append(out, fmt.Sprintf("%sthe board ends at %v, the sessions panel starts at %v", when, b.BoardRight, sessions))
		}
		if b.BoardLeft < orchestrator-lineSlack || b.BoardLeft > orchestrator+boardGapLeft+lineSlack {
			out = append(out, fmt.Sprintf("%sthe board starts at %v, want within %v pt past the orchestrator panel's edge at %v", when, b.BoardLeft, boardGapLeft, orchestrator))
		}
		if b.LastColumnRightAtEnd != nil && *b.LastColumnRightAtEnd > sessions+lineSlack {
			out = append(out, fmt.Sprintf("%sthe board's last column ends at %v at the end of its scroll, under the sessions panel from %v", when, *b.LastColumnRightAtEnd, sessions))
		}
		return out
	}
	return []string{when + "no board report beside the frame"}
}

// tabProblems holds the tabs to a capsule: their border shape, and the selected
// tab's fill against a rounded rectangle drawn in its place.
// dragBandProblems is the window left with no way of being moved: out of full
// screen the board page's empty top is the band, and a press over the board
// there must land on it; in full screen a window is not moved and the band is
// gone. v0.11.0 heard nothing from the page and kept a band of no height, so
// the window could not be dragged anywhere (T-076).
func dragBandProblems(when string, f frameReport) []string {
	var out []string
	if f.FullScreen {
		if f.DragBand.H > 0 {
			out = append(out, fmt.Sprintf("%sthe window keeps a %v pt drag band in full screen, where it is not moved", when, f.DragBand.H))
		}
		return out
	}
	if f.DragBand.H <= 0 {
		return append(out, when+"the window has no drag band: nothing of its top is the page's empty ground, and it cannot be moved")
	}
	if f.DragBand.W < f.Row.X+f.Row.W {
		out = append(out, fmt.Sprintf("%sthe drag band is %v pt wide and the capsule row ends at %v: the window's top is not covered", when, f.DragBand.W, f.Row.X+f.Row.W))
	}
	if !f.DragBandHit {
		out = append(out, fmt.Sprintf("%sa press over the board at %v, %v pt does not land on the drag band", when, f.DragBandPress.X, f.DragBandPress.Y))
	}
	// The session sheet opens under the bar and the board's head; one that
	// reached into the band would take the window's top from it (T-079).
	if f.Sheet.H > 0 && f.Sheet.Y < f.DragBand.Y+f.DragBand.H {
		out = append(out, fmt.Sprintf("%sthe session sheet starts at %v pt, inside the %v pt drag band", when, f.Sheet.Y, f.DragBand.H))
	}
	return out
}

func tabProblems(when string, f frameReport) []string {
	if f.SegmentBorderShape < 0 {
		return nil
	}
	var out []string
	if f.SegmentBorderShape != 1 {
		out = append(out, fmt.Sprintf("%sthe theme segments' border shape is %d, want 1 (a capsule)", when, f.SegmentBorderShape))
	}
	if f.RoundedTopInset <= 0 {
		out = append(out, when+"no rounded rectangle measured to hold the selected segment against")
	} else if f.SelectedTopInset < f.RoundedTopInset+capsuleOverRoundedInset {
		out = append(out, fmt.Sprintf("%sthe selected segment's fill starts %.2f of its height in at its top, a rounded rectangle's in its place %.2f: want a capsule's, at least %.2f further in", when, f.SelectedTopInset, f.RoundedTopInset, capsuleOverRoundedInset))
	}
	return out
}

// closeCentre is where the close button is centred, and whether one was measured.
func closeCentre(f frameReport) (float64, float64, bool) {
	return f.Close.X + f.Close.W/2, f.Close.Y + f.Close.H/2, f.Close.W != 0
}

func buttonProblems(when string, f frameReport) []string {
	cx, cy, ok := closeCentre(f)
	if !ok {
		return []string{when + "no close button measured out of full screen"}
	}
	// On the bar's line, as far in from the window's left as down from its top
	// (T-226): the buttons are in the bar, not over a panel.
	line := f.Row.Y + f.Row.H/2
	if math.Abs(cx-line) > lineSlack || math.Abs(cy-line) > lineSlack {
		return []string{fmt.Sprintf("%sthe close button is centred at (%v, %v), want (%v, %v), on the bar's line", when, cx, cy, line, line)}
	}
	return nil
}

// foldedStripWidth is a folded side panel's width
// (cmd/fleetdeck-window/geometry.go foldedWidth).
const foldedStripWidth = 48

// openPanelMin is the narrowest an open panel is (web/js/columnwidth.js
// MIN_PIXELS). A folded strip is narrower than that, however wide it is: the
// orchestrator's widens to hold the window's buttons (geometry.go
// foldedButtonsPad), 81 pt beside a 79 pt row of them.
//
// shortcut: a window narrower than about 460 pt squeezes an open panel below
// this and the stand would take it for a strip; the stands run at 1000 pt and
// up. Read the folded state from the frame report if a narrower stand appears.
const openPanelMin = 220

func orchestratorFolded(f frameReport) bool {
	return f.Orchestrator.W < openPanelMin
}

func sessionsFolded(f frameReport) bool {
	return f.Sessions.W < openPanelMin
}

// stripProblems is what is wrong with each folded strip at the end of r: the
// orchestrator's, whose unfold control is also held clear of the window's
// buttons out of full screen, and the sessions'. v0.11.0's dev build scrolled
// the orchestrator's page sideways under its strip, and ran the sessions
// counters off the sessions strip's edge (the operator's frame 1368). Nothing
// for a panel that is not folded.
func (l standLog) stripProblems(when string, r run, buttons bool) []string {
	f := l.frames[r.to]
	var out []string
	if orchestratorFolded(f) {
		out = append(out, l.foldedStripProblems(when, r, "orchestrator", f.Orchestrator, buttons)...)
	} else {
		out = append(out, l.unfoldedOrchestratorProblems(when, r)...)
	}
	// The window's buttons sit in the orchestrator panel's corner, never over
	// the sessions panel.
	if sessionsFolded(f) {
		out = append(out, l.foldedStripProblems(when, r, "sessions", f.Sessions, false)...)
	}
	return out
}

// unfoldedOrchestratorProblems is what is wrong with the unfolded orchestrator
// surface's fit in the run r, by its last word on it up to the frame at r's end:
// a page that scrolls sideways under the island, or the fleet menu's list past
// either edge of the surface. Run 34949576998 (#185): the list ran from the
// button's left edge past the surface's right one, and the page scrolled
// sideways. A text cut with an ellipsis is no problem, and a surface that never
// reported unfolded is not held here.
func (l standLog) unfoldedOrchestratorProblems(when string, r run) []string {
	var s *stripReport
	for k := len(l.strips) - 1; k >= 0; k-- {
		if l.strips[k].frame <= r.to && l.strips[k].Surface == "orchestrator" && !l.strips[k].Folded && l.strips[k].laidOutFor(r) {
			s = &l.strips[k].stripReport
			break
		}
	}
	if s == nil {
		return nil
	}
	var out []string
	if s.ScrollWidth > s.Width+lineSlack {
		out = append(out, fmt.Sprintf("%sthe orchestrator surface's page is %v wide in %v: it scrolls sideways", when, s.ScrollWidth, s.Width))
	}
	for _, o := range s.Overflowing {
		if !strings.HasPrefix(o.Element, "div.fleet-menu-list") {
			continue
		}
		if o.Left < -lineSlack || o.Right > s.Width+lineSlack {
			out = append(out, fmt.Sprintf("%sthe fleet menu's list at %v..%v reaches past the orchestrator surface %v wide", when, o.Left, o.Right, s.Width))
		}
	}
	return out
}

// foldedStripProblems is what is wrong with surface's folded strip, panel in
// the frame at the end of r, by the surface's last word on its fit up to then:
// a box wider than the strip or past its edge, a page that scrolls sideways
// under it, or an unfold control not shown, not reached by a press, outside
// the strip or, with buttons, under one of the window's.
func (l standLog) foldedStripProblems(when string, r run, surface string, panel box, buttons bool) []string {
	f := l.frames[r.to]
	var s *stripReport
	for k := len(l.strips) - 1; k >= 0; k-- {
		if l.strips[k].frame <= r.to && l.strips[k].Surface == surface && l.strips[k].laidOutFor(r) {
			s = &l.strips[k].stripReport
			break
		}
	}
	if s == nil {
		layout := ""
		if l.saysLayout(surface) {
			layout = " laid out in full screen"
			if !r.fullScreen {
				layout = " laid out out of full screen"
			}
		}
		return []string{fmt.Sprintf("%sno overflow report from the folded %s strip%s", when, surface, layout)}
	}
	if !s.Folded {
		return []string{fmt.Sprintf("%sthe %s surface says it is not folded, its panel %v wide", when, surface, panel.W)}
	}
	var out []string
	for _, o := range s.Overflowing {
		out = append(out, fmt.Sprintf("%sin the folded %s strip %s is %v wide for %v, from %v to %v", when, surface, o.Element, o.ScrollWidth, o.ClientWidth, o.Left, o.Right))
	}
	if s.ScrollWidth > s.Width+lineSlack {
		out = append(out, fmt.Sprintf("%sthe folded %s strip's page is %v wide in %v: it scrolls sideways", when, surface, s.ScrollWidth, s.Width))
	}
	u := s.Unfold
	switch {
	case u == nil:
		out = append(out, fmt.Sprintf("%sthe folded %s strip shows no unfold control", when, surface))
	case !u.Reachable:
		out = append(out, fmt.Sprintf("%sa press on the folded %s strip's unfold control reaches something else", when, surface))
	case u.Left < -lineSlack || u.Right > s.Width+lineSlack:
		out = append(out, fmt.Sprintf("%sthe folded %s strip's unfold control at %v..%v is outside the strip %v wide", when, surface, u.Left, u.Right, s.Width))
	}
	// The operator asked for the unfold control as a round glass button; the
	// only way back to a folded panel keeps a target no smaller than the
	// bordered one it replaced (26.2 by 40 on run 34949576998).
	if u != nil {
		if w, h := u.Right-u.Left, u.Bottom-u.Top; w < minUnfoldTarget-lineSlack || h < minUnfoldTarget-lineSlack {
			out = append(out, fmt.Sprintf("%sthe folded %s strip's unfold control is %v by %v: its round target has to be at least %v pt each way", when, surface, math.Round(w*10)/10, math.Round(h*10)/10, minUnfoldTarget))
		}
	}
	if u != nil && buttons {
		b := box{X: panel.X + u.Left, Y: panel.Y + u.Top, W: u.Right - u.Left, H: u.Bottom - u.Top}
		for _, button := range []struct {
			name string
			b    box
		}{{"close", f.Close}, {"minimize", f.Minimize}, {"zoom", f.Zoom}} {
			if overlaps(b, button.b) {
				out = append(out, fmt.Sprintf("%sthe folded %s strip's unfold control at %s lies under the window's %s button at %s", when, surface, b.span(), button.name, button.b.span()))
			}
		}
	}
	return out
}

// underButtonProblems is each capsule that lies under one of the window's
// buttons, out of full screen. v0.11.0's dev build laid the tabs under the zoom
// button beside the folded orchestrator strip (the operator's frame 1374).
func underButtonProblems(when string, f frameReport) []string {
	var out []string
	for _, c := range f.Capsules {
		for _, button := range []struct {
			name string
			b    box
		}{{"close", f.Close}, {"minimize", f.Minimize}, {"zoom", f.Zoom}} {
			if overlaps(c.box, button.b) {
				out = append(out, fmt.Sprintf("%s%s at %s lies under the window's %s button at %s", when, c.Name, c.span(), button.name, button.b.span()))
			}
		}
	}
	return out
}

// barLineProblems is each capsule of the bar off the line the window's buttons
// are centred on, out of full screen (T-226). v0.10.1 had the brand and the
// fleet picker lower than the buttons; they are the bar's capsules now.
func barLineProblems(f frameReport) []string {
	_, cy, ok := closeCentre(f)
	if !ok {
		return nil
	}
	var out []string
	for _, c := range f.Capsules {
		if mid := c.Y + c.H/2; math.Abs(mid-cy) > lineSlack {
			out = append(out, fmt.Sprintf("the bar's %s is centred %v pt down, the window's buttons %v", c.Name, mid, cy))
		}
	}
	return out
}
