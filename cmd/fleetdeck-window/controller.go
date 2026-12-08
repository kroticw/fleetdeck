//go:build darwin

package main

import (
	"encoding/json"
	"math"
	"net/url"
	"slices"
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
	// openCardSheet is the native card sheet (Kind cardSurface) opened on the
	// card at Path, on the tab of Doc ("" the card's own), the reader (Kind
	// readerSurface) on the document at Path, or the card's review (Kind
	// reviewSurface) of the card at Path, its way back to the tab of Doc,
	// named as surface Kind of generation Gen, in the theme Theme. It
	// replaces any sheet open.
	openCardSheet struct {
		Kind, Path, Doc, URL, Theme string
		Gen                         int
	}
	// closeSheet is whichever native sheet is open taken down: the session's,
	// the card's, the reader or the review.
	closeSheet struct{}
	// openSettings is the native Settings window opened, or brought to the
	// front, reading the panel at URL, on Section ("" where it was).
	openSettings struct{ URL, Section string }
)

// sheetSurface is the native session sheet's kind among the surfaces: it is
// no side surface, has no page to watch, and comes and goes on its own.
const sheetSurface = "session"

// cardSurface, readerSurface and reviewSurface are the native card sheet,
// the document reader and a card's review among the surfaces: like the
// session sheet they have no page, lie in its place over the board, and only
// one of them is open at a time.
const (
	cardSurface   = "card"
	readerSurface = "reader"
	reviewSurface = "review"
)

// nativeBoardSurface is the native board among the surfaces: made with the
// side surfaces and taken down with them, in the board's room between the
// panels, with no page of its own to watch. It draws the domain windows too.
// The board's page still loads under it.
const nativeBoardSurface = "nativeboard"

// The centre's sections (web/js/sections.js), both the native board's.
// Settings are a window of their own (openSettings).
const (
	sectionBoard = "board"
	sectionDocs  = "docs"
)

// nativeSheets is every kind that lies in the sheet's place over the board.
var nativeSheets = []string{sheetSurface, cardSurface, readerSurface, reviewSurface}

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
	// pageBand is how far down from the top the board's page says nothing is
	// (topBand), nativeBand the native board's word on the same (nativeTopBand):
	// the band the window is dragged by, out of full screen, is the word of
	// whichever of the two is shown (shownBand).
	pageBand, nativeBand float64
	// section is the centre's section shown, sectionBoard until a tab says
	// otherwise; pageOver says the page shows a window of its own over the
	// board (the limits'). The native board is shown while the page shows
	// nothing over it (nativeShown).
	section  string
	pageOver bool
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
	// paper is the kind of the card sheet, reader or review open in the
	// sheet's place (cardSurface, readerSurface, reviewSurface), "" with none;
	// it counts its generations with the session sheet's.
	paper string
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
	return &controller{baseURL: base, widths: widths, glass: glass, system: glass, loads: map[string]*pageWatch{}, now: time.Now,
		section: sectionBoard}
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
	c.paper = ""
	c.section = sectionBoard
	c.pageOver = false
	c.nativeBand = 0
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
		// and glass again. The surfaces are still there.
		return append(c.boardInsets(), c.glassMessage("board")...)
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
	return out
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
	// The sheets and the native board have no page: nothing of a page's load
	// or navigation is theirs.
	if !ok || slices.Contains(nativeSheets, kind) || kind == nativeBoardSurface {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return kind, c.framed && gen == c.generation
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
func (c *controller) navigateFrom(name, target string) (allow bool, effects []effect) {
	if _, ok := c.current(name); !ok {
		return false, nil
	}
	return c.navigate(target)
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

// open is opening something from any surface. A session opens in the native
// session sheet over the board, a card in the native card sheet (on the tab
// of doc, a link name or a document's path, when given), a document in the
// native reader, a card's review in the native review sheet (its way back
// opening the card on the tab of doc): one sheet at a time, each replacing
// the last. A domain's window ("" a new domain) opens in the native board,
// the sheet over it going first. Settings open in their own window, on the
// section path names. The orchestrator's pinned session is its own panel: its
// callers send it there.
func (c *controller) open(kind, path, short, doc string) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.framed {
		return nil
	}
	switch kind {
	case "card", "doc", "review":
		if path == "" {
			return nil
		}
		paper := cardSurface
		switch kind {
		case "doc":
			paper, doc = readerSurface, ""
		case "review":
			paper = reviewSurface
		}
		c.sheet, c.paper = "", paper
		c.sheetGen++
		return []effect{openCardSheet{Kind: paper, Path: path, Doc: doc, URL: c.pageURL(c.fleet), Theme: c.themeChoice, Gen: c.sheetGen}}
	case "domain":
		out := append(c.sheetGone(), c.toNative(map[string]any{"type": "domain", "name": path})...)
		return append(out, focusSurface{Surface: "board"})
	case "settings":
		return []effect{openSettings{URL: c.baseURL, Section: path}}
	case "session":
		if short == "" {
			return nil
		}
		if short == c.sheet {
			return []effect{focusSurface{Surface: sheetSurface}}
		}
		c.sheet, c.paper = short, ""
		c.sheetGen++
		return []effect{openSheet{Short: short, URL: c.pageURL(c.fleet), Theme: c.themeChoice, Gen: c.sheetGen}}
	case "orchestrator":
		return append([]effect{focusSurface{Surface: "orchestrator"}}, c.to("orchestrator", map[string]any{"type": "focusTerminal"})...)
	}
	return nil
}

// sheetClosed is a native sheet's own close -- the session's, the card's, the
// reader's or the review's: the sheet goes, and the keys go back to the board.
func (c *controller) sheetClosed() []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.sheetGone()
	if len(out) == 0 {
		return nil
	}
	return append(out, focusSurface{Surface: "board"})
}

// sheetGone takes the native sheet down, if one is open. The caller holds c.mu.
func (c *controller) sheetGone() []effect {
	if c.sheet == "" && c.paper == "" {
		return nil
	}
	c.sheet, c.paper = "", ""
	return []effect{closeSheet{}}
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
	// The native board draws the bar's colours for it.
	out = append(out, c.toNative(map[string]any{"type": "theme", "choice": choice})...)
	if c.framed && c.sheet != "" {
		out = append(out, sendTo{Surface: sheetSurface, Message: map[string]any{"type": "theme", "choice": choice}})
	}
	if c.framed && c.paper != "" {
		out = append(out, sendTo{Surface: c.paper, Message: map[string]any{"type": "theme", "choice": choice}})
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
	case "limits":
		return c.to("board", map[string]any{"type": action})
	case "settings":
		return []effect{openSettings{URL: c.baseURL}}
	case "limitSources":
		// "Sources…" in the limits capsule's menu: the settings the limits
		// come from, the panel's section.
		return []effect{openSettings{URL: c.baseURL, Section: "panel"}}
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
	return append(out, c.dragBand(), showToolbar{Visible: !fullscreen})
}

// topBand is the board page's word on how far down from its top nothing is
// (web/js/topband.js), whatever page it shows: the band the window is dragged
// by, never taller than the board's top inset.
func (c *controller) topBand(height float64) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pageBand = math.Max(0, math.Min(height, boardInsetTop))
	return []effect{c.dragBand()}
}

// nativeTopBand is the native board's word on the room above it, which it
// draws nothing in: the band while the native board is shown.
func (c *controller) nativeTopBand(height float64) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nativeBand = math.Max(0, math.Min(height, boardInsetTop))
	return []effect{c.dragBand()}
}

// nativeShown is whether the native board is on screen: the frame up, and
// nothing of the page's over it. The caller holds c.mu.
func (c *controller) nativeShown() bool {
	return c.framed && !c.pageOver
}

// settings is the app menu's Settings… (Cmd+,): the native Settings window,
// opened or brought to the front where it was. The panel's settings are no
// fleet's, so it opens with the frame down too.
func (c *controller) settings() []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	return []effect{openSettings{URL: c.baseURL}}
}

// toNative is a message for the native board, while the frame is up. The
// caller holds c.mu.
func (c *controller) toNative(message map[string]any) []effect {
	if !c.framed {
		return nil
	}
	return []effect{sendTo{Surface: nativeBoardSurface, Message: message}}
}

// sectionChosen is a tab pressed: in the native board's tab row (native) or in
// the page's own under it. The other is told, and the band is the one shown's.
func (c *controller) sectionChosen(native bool, id string) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.framed || (id != sectionBoard && id != sectionDocs) || id == c.section {
		return nil
	}
	c.section = id
	message := map[string]any{"type": "section", "id": id}
	var out []effect
	if native {
		out = c.to("board", message)
	} else {
		out = c.toNative(message)
	}
	return append(out, c.dragBand())
}

// pageOverChanged is the page showing a window of its own over the board, or
// closing it: the native board steps aside for it and comes back after.
func (c *controller) pageOverChanged(over bool) []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.framed || over == c.pageOver {
		return nil
	}
	c.pageOver = over
	return append(c.toNative(map[string]any{"type": "pageOver", "over": over}), c.dragBand())
}

// dragBand is the band as the window shows it: none in full screen, where a
// window is not moved.
func (c *controller) dragBand() effect {
	if c.fullscreen {
		return setDragBand{Height: 0}
	}
	if c.nativeShown() {
		return setDragBand{Height: c.nativeBand}
	}
	return setDragBand{Height: c.pageBand}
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
	return append(out, c.toNative(map[string]any{"type": "glass", "glass": string(mode)})...)
}

// reload is every web view's page asked for again, as a person's reload: the
// board, and the surfaces, their tries counted afresh.
func (c *controller) reload() []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]effect{reloadBoard{}}, c.surfacesAskedAgain()...)
}

// reloadSurfaces is the board's page reloading: the surfaces go with it.
func (c *controller) reloadSurfaces() []effect {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.surfacesAskedAgain()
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

// navigate is a side surface going to target (spec 6.7): allow says whether
// it is the surface's own page, anything else is carried out as effects.
func (c *controller) navigate(target string) (allow bool, effects []effect) {
	c.mu.Lock()
	defer c.mu.Unlock()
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
