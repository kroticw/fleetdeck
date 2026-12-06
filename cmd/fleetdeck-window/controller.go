//go:build darwin

package main

import (
	"encoding/json"
	"math"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The window's decisions about the glass frame, kept apart from AppKit: each
// method takes what happened -- a page's report, a press, a resize -- and
// answers with effects, which effects.go carries out on the main thread. What
// the rules are is in the spec (sections 6.6, 6.7 and 8) and pinned by
// controller_test.go.

type effect interface{}

type (
	createSurfaces struct {
		Fleet, URL string
		Glass      glassMode
		// Gen is the pair's generation (surfacename.go): a word from a surface
		// of another generation is not about these.
		Gen int
	}
	destroySurfaces struct{}
	sendTo          struct {
		Surface string
		Message map[string]any
	}
	focusSurface   struct{ Surface string }
	navigateBoard  struct{ URL string }
	openExternal   struct{ URL string }
	reloadSurface  struct{ Surface string }
	showWindowPage struct{ HTML string }
	setAppearance  struct{ Choice string }
	applyGeometry  struct{ G geometry }
	saveWidths     struct{ W panelWidths }
	setCapsules    struct{ Model json.RawMessage }
	setFrameMode   struct{ Mode glassMode }
	reloadBoard    struct{}
	setDragBand    struct{ Height float64 }
	// showToolbar is the window's empty toolbar shown or hidden: it places the
	// buttons out of full screen, and in full screen would only make the strip
	// a pointer at the top of the screen brings out twice as tall.
	showToolbar struct{ Visible bool }
	// sendBoardInsets is the board told its insets for the frame as it is when
	// the effect is carried out (boardInsetsNow), not as it was when the effect
	// was decided: a capsule row drawn in between narrows the panels. In
	// v0.10.1 the insets decided before the row was drawn reached the board
	// after the ones decided after it, and the board kept the panels' widths.
	sendBoardInsets struct{}
	// openSheet is the native session sheet opened over the board on Short,
	// named as surface sheetSurface of generation Gen, in the theme Theme ("",
	// the system's, until the board says one).
	openSheet struct {
		Short, URL, Theme string
		Gen               int
	}
	// closeSheet is the native session sheet taken down.
	closeSheet struct{}
	// openDock is the native terminal of a card's docked session made on
	// Short, named as surface dockSurface of generation Gen, in the theme
	// Theme; it attaches nothing until placeDock says so. It replaces any dock
	// made before.
	openDock struct {
		Short, URL, Theme string
		Gen               int
	}
	// placeDock lays the dock's terminal over Rect, the box the board's page
	// keeps for it, in the board page's CSS px from its top left; Attached
	// false lets the terminal go and hides it.
	placeDock struct {
		Rect     rect
		Attached bool
	}
	// closeDock is the dock's native terminal taken down.
	closeDock struct{}
)

// dockSurface is the native terminal over a card's docked session (web/js/
// carddock.js nativeTerminal) among the surfaces: like the session sheet it
// has no page, and comes and goes on the board page's word.
const dockSurface = "dock"

// dockReport is the board page's word on a card's docked terminal: whose it
// is, the box kept for it, and whether it should be attached and whether the
// place is folded.
type dockReport struct {
	Short    string `json:"short"`
	Rect     rect   `json:"rect"`
	Attached bool   `json:"attached"`
	Folded   bool   `json:"folded"`
}

// sheetSurface is the native session sheet's kind among the surfaces: it is
// no side surface, has no page to watch, and comes and goes on its own.
const sheetSurface = "session"

// hostVersion is the layout report's version this window frames; a page of
// another version stays one plain web view (web/js/host.js HOST_VERSION).
const hostVersion = 1

var sideSurfaces = []string{"orchestrator", "sessions"}

type controller struct {
	mu sync.Mutex

	baseURL string
	widths  panelWidths
	glass   glassMode
	// system is the glass the system allows; pageOpaque the operator's
	// setting asking for none. glass is the two together.
	system     glassMode
	pageOpaque bool
	width      float64
	height     float64
	fullscreen bool

	// framed: the board reported a panel page and the frame is up for fleet.
	framed bool
	fleet  string
	// themeChoice is the board's theme once it has said it; "" until then.
	themeChoice string
	// loads is each side surface's page asked for, by WebKit's word and the
	// page's, as the board's is (pageWatch, spec 6.6): nothing is sent to a
	// surface whose page has not said it loaded. now is the controller's clock.
	loads map[string]*pageWatch
	now   func() time.Time
	// generation is that of the surfaces made last (layout): the side surfaces'
	// words are taken only from it (current).
	generation int
	// dragging is the panel whose edge is being dragged, "" when none.
	dragging string
	// band is how far down from the top the board's page says nothing is
	// (topBand): the band the window is dragged by, out of full screen.
	band float64
	// rowMin is the capsule row's narrowest form as last drawn (capsuleRow),
	// 0 until the row is drawn.
	rowMin float64
	// titlebar is where the title bar's zoom button ends (titlebar.go).
	titlebar float64
	// sheet is the session open in the native sheet over the board, "" with
	// none; sheetGen counts the sheets opened, each a surface name of its own.
	// The sheet is the window's, so a reload of the board's page keeps it.
	sheet    string
	sheetGen int
	// dock is the session whose native terminal lies over a card's dock, ""
	// with none; dockGen counts the docks made. The dock is the board page's:
	// a reload of the page takes it down.
	dock    string
	dockGen int
}

// newController frames the panel at panelURL. The window may be opened on a
// fleet's page -- a stand opens /?fleet=stand, the start page naming no fleet
// -- so the surfaces' address is built on the panel's address without its
// query.
func newController(panelURL string, widths panelWidths, glass glassMode) *controller {
	base := panelURL
	if u, err := url.Parse(panelURL); err == nil {
		u.RawQuery, u.Fragment = "", ""
		base = u.String()
	}
	return &controller{baseURL: base, widths: widths, glass: glass, system: glass, loads: map[string]*pageWatch{}, now: time.Now}
}

func (c *controller) pageURL(fleet string) string {
	return c.baseURL + "?fleet=" + url.QueryEscape(fleet)
}

// to is a message for surface, or nothing: the board gets messages while the
// frame is up, a side surface only once its page has loaded.
func (c *controller) to(surface string, message map[string]any) []effect {
	if !c.framed || (surface != "board" && (c.loads[surface] == nil || !c.loads[surface].showingPanel)) {
		return nil
	}
	return []effect{sendTo{Surface: surface, Message: message}}
}

// boardInsets is the board to be told its insets, once the effects before it
// have been carried out; nothing while the frame is down.
func (c *controller) boardInsets() []effect {
	if !c.framed {
		return nil
	}
	return []effect{sendBoardInsets{}}
}

// boardInsetsNow is the board's insets for the frame as it is now: what
// sendBoardInsets becomes when it is carried out.
func (c *controller) boardInsetsNow() []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	g := c.geometry()
	return c.to("board", map[string]any{
		"type": "insets", "top": g.Board.Top, "left": g.Board.Left, "right": g.Board.Right, "contentRight": g.Board.ContentRight,
	})
}

func (c *controller) glassMessage(surface string) []effect {
	return c.to(surface, map[string]any{"type": "glass", "glass": string(c.glass)})
}

func (c *controller) folded(side string) bool {
	if side == "sessions" {
		return c.widths.SessionsFolded
	}
	return c.widths.OrchestratorFolded
}

// takeDown drops the frame; the caller says what replaces it.
func (c *controller) takeDown() {
	c.framed = false
	c.loads = map[string]*pageWatch{}
	c.sheet = ""
	c.dock = ""
}

// layout is the board's report of what page it is (spec 8).
func (c *controller) layout(version int, mode, fleet string) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	if version != hostVersion || mode != "panel" {
		if !c.framed {
			return nil
		}
		c.takeDown()
		return []effect{destroySurfaces{}}
	}
	if c.framed && fleet == c.fleet {
		// The same page loaded again: a new document, which needs its insets
		// and glass again. The surfaces are still there; a dock over the old
		// document's card is not.
		out := append(c.dockGone(), c.boardInsets()...)
		return append(out, c.glassMessage("board")...)
	}
	var out []effect
	if c.framed {
		out = append(out, destroySurfaces{})
	}
	c.takeDown()
	c.framed, c.fleet = true, fleet
	for _, side := range sideSurfaces {
		c.loads[side] = &pageWatch{}
		c.loads[side].ask(c.now())
	}
	c.generation++
	out = append(out, createSurfaces{Fleet: fleet, URL: c.pageURL(fleet), Glass: c.glass, Gen: c.generation}, applyGeometry{G: c.geometry()})
	out = append(out, c.boardInsets()...)
	return append(out, c.glassMessage("board")...)
}

// pageLoaded is a side surface's page saying where its load is (spec 6.6),
// taken as the board's page's word is: a page that loaded broken is asked for
// again after a pause, by tick; a document that has begun is given its wait.
func (c *controller) pageLoaded(surface, state string) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	w := c.loads[surface]
	if !c.framed || w == nil || !w.pageSays(state, "", c.now()) || state != pagePanel {
		return nil
	}
	var out []effect
	if c.themeChoice != "" {
		out = append(out, c.to(surface, map[string]any{"type": "theme", "choice": c.themeChoice})...)
	}
	out = append(out, c.glassMessage(surface)...)
	out = append(out, c.to(surface, map[string]any{"type": "folded", "folded": c.folded(surface)})...)
	if surface == "orchestrator" {
		out = append(out, c.to(surface, map[string]any{"type": "fullscreen", "on": c.fullscreen})...)
	}
	return out
}

// surfaceNavigated is WebKit's word about a side surface's navigation, taken
// as it is for the board's (navscreen.go).
func (c *controller) surfaceNavigated(surface string, e navEvent) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	w := c.loads[surface]
	if !c.framed || w == nil {
		return nil
	}
	v, waited := w.navSays(e, c.now())
	return c.follow(surface, v, waited)
}

// current is the kind of the side surface name names, and whether it is one of
// the surfaces shown now: of the generation made last, with the frame up. A
// word from a surface taken down, or under a name that is no surface's, is not
// taken.
//
// The check and the word taken after it are not one critical section. They do
// not need to be: every word reaches the controller on the main thread, as the
// board's layout report that makes a new generation does, so no generation is
// made between them.
func (c *controller) current(name string) (string, bool) {
	kind, gen, ok := parseSurfaceName(name)
	// The sheet and the dock have no page: nothing of a page's load or
	// navigation is theirs.
	if !ok || kind == sheetSurface || kind == dockSurface {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return kind, c.framed && gen == c.generation
}

// surfaceNavigatedFrom is surfaceNavigated for the surface named name, and
// nothing for a surface not shown now.
func (c *controller) surfaceNavigatedFrom(name string, e navEvent) []effect {
	kind, ok := c.current(name)
	if !ok {
		return nil
	}
	return c.surfaceNavigated(kind, e)
}

// pageLoadedFrom is pageLoaded for the surface named name, and nothing for a
// surface not shown now.
func (c *controller) pageLoadedFrom(name, state string) []effect {
	kind, ok := c.current(name)
	if !ok {
		return nil
	}
	return c.pageLoaded(kind, state)
}

// navigateFrom is navigate for the surface named name. A surface not shown now
// goes nowhere and does nothing: it is being taken down.
func (c *controller) navigateFrom(name, target string, mainFrame bool) (allow bool, effects []effect) {
	if _, ok := c.current(name); !ok {
		return false, nil
	}
	return c.navigate(target, mainFrame)
}

// tick is time going by for the side surfaces' pages asked for.
func (c *controller) tick() []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []effect
	for _, side := range sideSurfaces {
		// A surface given up on takes the frame down, and the other's watch
		// with it.
		if w := c.loads[side]; c.framed && w != nil {
			v, waited := w.due(c.now())
			out = append(out, c.follow(side, v, waited)...)
		}
	}
	return out
}

// follow does for a side surface what its page watch says. A page given up on
// takes the frame down, and the board says why, the way it does for its own.
func (c *controller) follow(surface string, v loadVerdict, waited time.Duration) []effect {
	switch v {
	case loadAskAgain:
		c.loads[surface].ask(c.now())
		return []effect{reloadSurface{Surface: surface}}
	case loadFailed:
		page := pageFailedPage(c.pageURL(c.fleet), waited)
		c.takeDown()
		return []effect{destroySurfaces{}, showWindowPage{HTML: page}}
	case loadKeepsFalling:
		page := processLostPage(c.pageURL(c.fleet))
		c.takeDown()
		return []effect{destroySurfaces{}, showWindowPage{HTML: page}}
	}
	return nil
}

// open is opening something from any surface: cards, documents and domains
// open in the board and close the session sheet, which would lie over them;
// a session opens in the native sheet over the board. The orchestrator's
// pinned session is its own panel: its callers send it there.
func (c *controller) open(kind, path, short string) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.framed {
		return nil
	}
	switch kind {
	case "card", "doc", "domain":
		out := append(c.sheetGone(), c.to("board", map[string]any{"type": "open", "kind": kind, "path": path})...)
		return append(out, focusSurface{Surface: "board"})
	case "session":
		if short == "" {
			return nil
		}
		if short == c.sheet {
			return []effect{focusSurface{Surface: sheetSurface}}
		}
		c.sheet = short
		c.sheetGen++
		return []effect{openSheet{Short: short, URL: c.pageURL(c.fleet), Theme: c.themeChoice, Gen: c.sheetGen}}
	case "orchestrator":
		return append([]effect{focusSurface{Surface: "orchestrator"}}, c.to("orchestrator", map[string]any{"type": "focusTerminal"})...)
	}
	return nil
}

// sheetClosed is the session sheet's own close, or the board opening a sheet
// of its own (a card, a document, a review) that the session sheet would lie
// over: the sheet goes, and the keys go back to the board.
func (c *controller) sheetClosed() []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.sheetGone()
	if len(out) == 0 {
		return nil
	}
	return append(out, focusSurface{Surface: "board"})
}

// sheetGone takes the session sheet down, if one is open. The caller holds c.mu.
func (c *controller) sheetGone() []effect {
	if c.sheet == "" {
		return nil
	}
	c.sheet = ""
	return []effect{closeSheet{}}
}

// dockTerminal is the board page's word on a card's docked terminal, nil when
// the place is gone: the native terminal is made for its session, laid over
// the box the page keeps for it, attached while the page says so, and taken
// down with the place. Nothing while the frame is down.
func (c *controller) dockTerminal(r *dockReport) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.framed {
		return nil
	}
	if r == nil || r.Short == "" {
		return c.dockGone()
	}
	var out []effect
	if r.Short != c.dock {
		c.dock = r.Short
		c.dockGen++
		out = append(out, openDock{Short: r.Short, URL: c.pageURL(c.fleet), Theme: c.themeChoice, Gen: c.dockGen})
	}
	shown := r.Attached && !r.Folded && r.Rect.W > 0 && r.Rect.H > 0
	return append(out, placeDock{Rect: r.Rect, Attached: shown})
}

// dockAttached is the dock's native terminal saying it has attached to short:
// the board's page is told, and says so on the place, as an xterm's ready did.
func (c *controller) dockAttached(short string) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	if short == "" || short != c.dock {
		return nil
	}
	return c.to("board", map[string]any{"type": "dockAttached", "short": short})
}

// dockGone takes the dock's native terminal down, if there is one. The caller
// holds c.mu.
func (c *controller) dockGone() []effect {
	if c.dock == "" {
		return nil
	}
	c.dock = ""
	return []effect{closeDock{}}
}

func (c *controller) switchFleet(name string) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.leaveFor(c.pageURL(name))
}

// panel is a side surface folding or unfolding its panel.
func (c *controller) panel(side string, folded bool) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch side {
	case "orchestrator":
		c.widths.OrchestratorFolded = folded
	case "sessions":
		c.widths.SessionsFolded = folded
	default:
		return nil
	}
	out := []effect{saveWidths{W: c.widths}}
	if !c.framed {
		return out
	}
	out = append(out, applyGeometry{G: c.geometry()})
	out = append(out, c.boardInsets()...)
	return append(out, c.to(side, map[string]any{"type": "folded", "folded": folded})...)
}

// resizeStart is a press on a panel's edge: the width the drag starts from, or
// false for a panel with no edge to drag.
func (c *controller) resizeStart(side string) (float64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.framed || (side != "orchestrator" && side != "sessions") || c.folded(side) {
		return 0, false
	}
	c.dragging = side
	if side == "sessions" {
		return c.widths.Sessions, true
	}
	return c.widths.Orchestrator, true
}

// resizeTo is the edge dragged dx points from where it was pressed. The frame
// follows the pointer; the board is told its insets once, on release: each is a
// layout of the whole board in its web view, and the glass shows the board
// under the panel meanwhile.
func (c *controller) resizeTo(side string, start, dx float64) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.framed || c.dragging != side {
		return nil
	}
	width := draggedWidth(side, start, dx, c.width)
	if side == "sessions" {
		c.widths.Sessions = c.draggedBeside(width, c.widths.Orchestrator, c.widths.OrchestratorFolded)
	} else {
		c.widths.Orchestrator = c.draggedBeside(width, c.widths.Sessions, c.widths.SessionsFolded)
	}
	return []effect{applyGeometry{G: c.geometry()}}
}

// resizeEnd is the edge let go: the width is kept, and the board learns it.
func (c *controller) resizeEnd() []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dragging == "" {
		return nil
	}
	c.dragging = ""
	out := []effect{saveWidths{W: c.widths}}
	return append(out, c.boardInsets()...)
}

// theme is the board reporting the theme it cycled to.
func (c *controller) theme(choice string) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.themeChoice = choice
	out := []effect{setAppearance{Choice: choice}}
	for _, side := range sideSurfaces {
		out = append(out, c.to(side, map[string]any{"type": "theme", "choice": choice})...)
	}
	if c.framed && c.sheet != "" {
		out = append(out, sendTo{Surface: sheetSurface, Message: map[string]any{"type": "theme", "choice": choice}})
	}
	if c.framed && c.dock != "" {
		out = append(out, sendTo{Surface: dockSurface, Message: map[string]any{"type": "theme", "choice": choice}})
	}
	return out
}

// capsules is the board's model for the capsule row, drawn as it is.
func (c *controller) capsules(model json.RawMessage) []effect {
	out := []effect{setCapsules{Model: model}}
	var wish struct {
		Opaque bool `json:"opaque"`
	}
	if json.Unmarshal(model, &wish) != nil {
		return out
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if wish.Opaque == c.pageOpaque {
		return out
	}
	c.pageOpaque = wish.Opaque
	return append(out, c.applyGlass()...)
}

// capsuleRow is the capsule row drawn, with rowMin its narrowest form. The
// row has the bar to itself (T-226), so the panels do not move for it: the
// window's minimum width keeps its room (capsules_darwin.c).
func (c *controller) capsuleRow(rowMin float64) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rowMin = rowMin
	return nil
}

// geometry is the frame for the window as it is.
func (c *controller) geometry() geometry {
	return layoutPastButtons(c.width, c.height, c.widths, c.buttonsEnd())
}

// buttonsEnd is where the window's buttons end on the capsule row's line: the
// zoom button's right edge out of full screen, and nothing in it, where the
// buttons are not over the row.
func (c *controller) buttonsEnd() float64 {
	if c.fullscreen {
		return 0
	}
	return c.titlebar
}

// draggedBeside is a dragged width stopped where the other panel, at its
// width, and the board's island at its narrowest leave no more room.
func (c *controller) draggedBeside(width, other float64, otherFolded bool) float64 {
	return math.Min(width, roomBeside(c.width, clampPanel(other, c.width, otherFolded)))
}

// laidOut is the frame laid out as g. A geometry decided before the capsule row
// gave its minimum -- effects run in order, and a row is drawn in the middle of
// them -- is not the frame for the window as it is now; that frame is laid out
// again, whatever order the effects came in.
func (c *controller) laidOut(g geometry) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.framed {
		return nil
	}
	now := c.geometry()
	if g == now {
		return nil
	}
	return append([]effect{applyGeometry{G: now}}, c.boardInsets()...)
}

func (c *controller) capsuleAction(action string) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch action {
	case "limits", "limitSources":
		// limitSources: "Sources…" in the limits capsule's menu, the settings
		// the limits come from.
		return c.to("board", map[string]any{"type": action})
	case "update":
		// The orchestrator's page asks about text unsent in its terminal before
		// an update starts, and shows the update's progress over it.
		return c.to("orchestrator", map[string]any{"type": "update"})
	case "theme:light", "theme:dark":
		return c.to("board", map[string]any{"type": "setTheme", "choice": strings.TrimPrefix(action, "theme:")})
	case "theme:system":
		// The page's ui.theme has no word for the system's: it is no choice.
		return c.to("board", map[string]any{"type": "setTheme", "choice": ""})
	case "fleets":
		return c.leaveFor(c.baseURL)
	case "newFleet":
		// The form lives on the start page; the fragment is what opens it there.
		return c.leaveFor(c.baseURL + "#new")
	}
	if name, ok := strings.CutPrefix(action, "fleet:"); ok && name != "" && name != c.fleet {
		return c.leaveFor(c.pageURL(name))
	}
	// The limits capsule with where it is, its left edge and its bottom in the
	// window: the menu opens under it (capsules_darwin.c).
	if at, ok := strings.CutPrefix(action, "limits:"); ok {
		xs, ys, _ := strings.Cut(at, ",")
		x, errX := strconv.ParseFloat(xs, 64)
		y, errY := strconv.ParseFloat(ys, 64)
		if errX == nil && errY == nil {
			return c.to("board", map[string]any{"type": "limits", "left": x, "top": y})
		}
		return c.to("board", map[string]any{"type": "limits"})
	}
	return nil
}

// leaveFor takes the frame down and puts url in the board: a switch changes
// all three web views. The caller holds c.mu.
func (c *controller) leaveFor(url string) []effect {
	var out []effect
	if c.framed {
		out = append(out, destroySurfaces{})
	}
	c.takeDown()
	return append(out, navigateBoard{URL: url})
}

// boardShowsOwnPage is the window putting a page of its own in the board --
// starting, taking over, a failure: no panel page, so no frame.
func (c *controller) boardShowsOwnPage() []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.framed {
		return nil
	}
	c.takeDown()
	return []effect{destroySurfaces{}}
}

func (c *controller) resized(width, height float64, fullscreen bool) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	changed := fullscreen != c.fullscreen
	c.width, c.height, c.fullscreen = width, height, fullscreen
	var out []effect
	if c.framed {
		out = append([]effect{applyGeometry{G: c.geometry()}}, c.boardInsets()...)
	}
	if !changed {
		return out
	}
	out = append(out, c.dragBand(), showToolbar{Visible: !fullscreen})
	if c.framed {
		out = append(out, c.to("orchestrator", map[string]any{"type": "fullscreen", "on": fullscreen})...)
	}
	return out
}

// topBand is the board page's word on how far down from its top nothing is
// (web/js/topband.js), whatever page it shows: the band the window is dragged
// by, never taller than the board's top inset.
func (c *controller) topBand(height float64) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.band = math.Max(0, math.Min(height, boardInsetTop))
	return []effect{c.dragBand()}
}

// dragBand is the band as the window shows it: none in full screen, where a
// window is not moved.
func (c *controller) dragBand() effect {
	if c.fullscreen {
		return setDragBand{Height: 0}
	}
	return setDragBand{Height: c.band}
}

// glassChanged is the system's glass changing (Reduce Transparency).
func (c *controller) glassChanged(mode glassMode) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.system = mode
	return c.applyGlass()
}

// applyGlass frames the window in the system's glass, or opaque while the
// page asks for it, and tells every surface. Called with c.mu held.
func (c *controller) applyGlass() []effect {
	mode := c.system
	if c.pageOpaque {
		mode = glassModeOpaque
	}
	c.glass = mode
	out := append([]effect{setFrameMode{Mode: mode}}, c.glassMessage("board")...)
	for _, side := range sideSurfaces {
		out = append(out, c.glassMessage(side)...)
	}
	return out
}

// reload is every web view's page asked for again, as a person's reload: the
// board, and the surfaces, their tries counted afresh.
func (c *controller) reload() []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]effect{reloadBoard{}}, c.surfacesAskedAgain()...)
}

// reloadSurfaces is the board's page reloading: the surfaces go with it, and
// the dock over the old page's card goes.
func (c *controller) reloadSurfaces() []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append(c.dockGone(), c.surfacesAskedAgain()...)
}

func (c *controller) surfacesAskedAgain() []effect {
	var out []effect
	for _, side := range sideSurfaces {
		if w := c.loads[side]; c.framed && w != nil {
			w.tries = 0
			w.ask(c.now())
			out = append(out, reloadSurface{Surface: side})
		}
	}
	return out
}

// navigate is a side surface's web view about to go to target (spec 6.7).
// allow is the answer its navigation delegate gives at once. The policy is for
// the page itself -- its main frame, or a new window: a frame the page embeds
// navigates as the page's own content does.
func (c *controller) navigate(target string, mainFrame bool) (allow bool, effects []effect) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !mainFrame {
		return true, nil
	}
	if !c.framed {
		return false, nil
	}
	d := navigationDecision(c.baseURL, c.pageURL(c.fleet), target)
	switch {
	case d.Allow:
		return true, nil
	case d.Board != "":
		c.takeDown()
		return false, []effect{destroySurfaces{}, navigateBoard{URL: d.Board}}
	case d.External != "":
		return false, []effect{openExternal{URL: d.External}}
	}
	return false, nil
}
