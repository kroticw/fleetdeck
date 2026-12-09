//go:build darwin

package main

import (
	"encoding/json"
	"fmt"
	"log"
	"time"

	appconfig "github.com/kroticw/fleetdeck/internal/config"
)

// glassWindow is the glass frame at work in the running window: the controller
// deciding, and the frame, the surfaces and the capsules carrying its effects
// out (natives). Its state is the main thread's; reports from anywhere else
// reach it through the window's Dispatch.
type glassWindow struct {
	w        AppWindow
	panelURL string
	frame    *frame
	bridge   *bridge
	ctl      *controller
	mode     glassMode

	surfaces map[string]*surface
	framed   bool
	model    json.RawMessage
	// settings is the native Settings window, made on its first opening and
	// kept for the app's life: no frame or fleet is its.
	settings *nativeSettings

	// askBoard asks the panel again for what the window shows, with no
	// fleet's board up; goTo takes the window to an address, asked of the
	// panel (boardopen.go).
	askBoard func()
	goTo     func(url string)

	// The drag on a panel's edge under way: which panel, the width it began
	// at, and the pointer's x at the press.
	dragSide  string
	dragWidth float64
	dragX     float64

	// On a stand: its trip into full screen, and the frame as the window last
	// said it measured it.
	standFS   *standFullScreen
	frameSaid string
}

func newGlassWindow(w AppWindow, panelURL string, askBoard func(), goTo func(url string)) *glassWindow {
	mode := currentGlassMode()
	g := &glassWindow{
		w:        w,
		panelURL: panelURL,
		frame:    installFrame(w.Window()),
		bridge:   newBridge(),
		mode:     mode,
		surfaces: map[string]*surface{},
		askBoard: askBoard,
		goTo:     goTo,
		standFS:  newStandFullScreen(hostOnStand && standFullScreenOn),
	}
	g.ctl = newController(panelURL, panelWidthsForStand(loadPanelWidths(), standFold), mode)
	g.frame.setMode(mode)
	logFrameMode(mode)
	width, height := windowContentSize(w.Window())
	g.run(g.ctl.resized(width, height, windowIsFullscreen(w.Window())))
	g.run(g.ctl.titlebarButtons(g.frame.titlebarInset()))

	// A side panel says it is drawn.
	g.bridge.handle(pageLoadedBindingName, func(surface string, args json.RawMessage) (any, error) {
		var state string
		if err := json.Unmarshal(args, &state); err != nil {
			return nil, err
		}
		g.w.Dispatch(func() { g.pageLoaded(surface, state) })
		return nil, nil
	})
	// The native board's word on the room above it, which the window is
	// dragged by.
	g.bridge.handleNative(topBandBindingName, func(_ string, args json.RawMessage) (any, error) {
		var height float64
		if err := json.Unmarshal(args, &height); err != nil {
			return nil, err
		}
		g.later(g.ctl.nativeTopBand(height))
		return nil, nil
	})
	g.bridge.handle("fleetdeckOpen", func(_ string, args json.RawMessage) (any, error) {
		var open struct {
			Kind  string `json:"kind"`
			Path  string `json:"path"`
			Short string `json:"short"`
			// Doc is the tab a card opens on: a link name or a document's path.
			Doc string `json:"doc"`
		}
		if err := json.Unmarshal(args, &open); err != nil {
			return nil, err
		}
		g.later(g.ctl.open(open.Kind, open.Path, open.Short, open.Doc))
		return nil, nil
	})
	// The orchestrator panel's wizard button: the address goes where a link to
	// it went (navigationDecision), the panel's other addresses to the window
	// with the frame taken down -- the wizard's to the wizard.
	g.bridge.handle(navigateBindingName, func(surface string, args json.RawMessage) (any, error) {
		var target string
		if err := json.Unmarshal(args, &target); err != nil {
			return nil, err
		}
		_, effects := g.ctl.navigateFrom(surface, target)
		g.later(effects)
		return nil, nil
	})
	// A native sheet's own close (✕, Esc, a press on the scrim). The argument
	// says which; nothing turns on it.
	g.bridge.handle(sheetBindingName, func(string, json.RawMessage) (any, error) {
		g.later(g.ctl.sheetClosed())
		return nil, nil
	})
	g.bridge.handle("fleetdeckSwitchFleet", func(_ string, args json.RawMessage) (any, error) {
		var name string
		if err := json.Unmarshal(args, &name); err != nil {
			return nil, err
		}
		g.later(g.ctl.switchFleet(name))
		return nil, nil
	})
	// The bar's model, the native board's: the theme and the glass the
	// panel's settings name come with it.
	g.bridge.handleNative("fleetdeckCapsules", func(_ string, args json.RawMessage) (any, error) {
		g.later(g.ctl.capsules(args))
		return nil, nil
	})
	g.bridge.handle("fleetdeckPanel", func(_ string, args json.RawMessage) (any, error) {
		var fold struct {
			Side   string `json:"side"`
			Folded bool   `json:"folded"`
		}
		if err := json.Unmarshal(args, &fold); err != nil {
			return nil, err
		}
		g.later(g.ctl.panel(fold.Side, fold.Folded))
		return nil, nil
	})

	handleStandReports(g.bridge, hostOnStand, log.Printf)
	setSurfaceEvents(g.surfaceMessage)
	setCapsuleEvents(func(action string) { g.run(g.ctl.capsuleAction(action)) })
	setWindowEvents(g.windowChanged)
	setMenuReload(func() { g.run(g.ctl.reload()) })
	setMenuSettings(func() { g.run(g.ctl.settings()) })
	setResizeEvents(g.resize)
	observeWindow(w.Window())
	return g
}

// topBandBindingName is how the native board tells the window the room above
// it, which it draws nothing in (NativeBoard.swift).
const topBandBindingName = "fleetdeckTopBand"

// share puts a binding of the window's into the registry, for the surfaces:
// the update button lives in the orchestrator's panel.
func (g *glassWindow) share(name string, f func() (any, error)) {
	g.bridge.handle(name, func(string, json.RawMessage) (any, error) { return f() })
}

// later carries effects out on the main thread, after whatever callback
// produced them has returned: a surface is never taken down inside its own.
func (g *glassWindow) later(effects []effect) {
	if len(effects) == 0 {
		return
	}
	g.w.Dispatch(func() { g.run(effects) })
}

func (g *glassWindow) run(effects []effect) { runEffects(g, effects) }

// boardShowsOwnPage is main.go's show putting a page of the window's own up:
// no board, so no frame, and the start screen and the wizard go with it.
func (g *glassWindow) boardShowsOwnPage() {
	g.frame.showStart("")
	g.frame.showWizard("")
	g.run(g.ctl.boardShowsOwnPage())
}

// boardUp is the panel answering for fleet's board (boardopen.go): the frame
// comes up on the window's wall. The fleet is the one the start screen marks
// from now on.
func (g *glassWindow) boardUp(fleet string) {
	g.showState(nil)
	g.frame.showStart("")
	g.frame.showWizard("")
	setDefaultsString(lastFleetKey, fleet)
	g.run(g.ctl.boardUp(fleet))
}

// startUp is the panel answering for its start address at target
// (boardopen.go): the start screen comes up natively on the window's wall,
// with no frame, or, up already, reads the panel afresh.
func (g *glassWindow) startUp(target string) {
	openNew, _ := startAddress(g.panelURL, target)
	g.showState(nil)
	g.frame.showWizard("")
	g.run(g.ctl.boardShowsOwnPage())
	raw, _ := json.Marshal(startPage{
		URL: target, OpenNew: openNew, Last: defaultsString(lastFleetKey),
		Language: uiLanguage(appconfig.DefaultPath()), Glass: string(g.mode),
	})
	g.frame.showStart(string(raw))
}

// wizardUp is the wizard asked for at target, for fleet (boardopen.go): it
// comes up natively on the window's wall, with no frame, or, up already, asks
// the panel afresh which step it is at.
func (g *glassWindow) wizardUp(target, fleet string) {
	g.showState(nil)
	g.frame.showStart("")
	g.run(g.ctl.boardShowsOwnPage())
	raw, _ := json.Marshal(wizardPage{
		URL: target, Fleet: fleet, Language: uiLanguage(appconfig.DefaultPath()), Glass: string(g.mode),
	})
	g.frame.showWizard(string(raw))
}

// showState puts one of the window's own pages up natively over the window's
// wall (panelstate_darwin.h), in the operator's language; nil takes it down.
func (g *glassWindow) showState(p *ownPage) {
	if p == nil {
		g.frame.showState("")
		return
	}
	shown := *p
	shown.Language = uiLanguage(appconfig.DefaultPath())
	raw, _ := json.Marshal(shown)
	g.frame.showState(string(raw))
}

// showNotice puts the notice about the panel up across the window's bottom,
// over whatever is up; nil takes it down.
func (g *glassWindow) showNotice(n *notice) {
	v := n.view()
	if v == nil {
		g.frame.showNotice("")
		return
	}
	v.Language = uiLanguage(appconfig.DefaultPath())
	raw, _ := json.Marshal(v)
	g.frame.showNotice(string(raw))
}

// surfaceMessage is a native surface calling a binding, on the main thread: it
// joins that surface's queue (callQueue), answered in order off the main
// thread.
func (g *glassWindow) surfaceMessage(surface, message, origin string, mainFrame bool) {
	if !acceptSurfaceMessage(g.panelURL, origin, mainFrame) {
		log.Printf("fleetdeck-window: a binding call in the %s surface from %q (main frame: %v) is not the panel's page, and is refused", surfaceKind(surface), origin, mainFrame)
		return
	}
	// Only into the queue of the surface of its generation: a call from a
	// surface taken down is not the one shown now's (surfacename.go).
	if s := surfaceNamed(g.surfaces, surface); s != nil && s.calls != nil {
		s.calls.push(message)
	}
}

// answerCalls is what a surface's queue does with each call: answers it, under
// the surface's name so a binding tells its generation (pageLoaded), and sends
// the answer back as a message if the surface is still the one shown. A call
// with nothing to say goes unanswered.
func (g *glassWindow) answerCalls(kind string, s *surface) func(message string) {
	return func(message string) {
		reply := answerNativeCall(g.bridge, surfaceName(kind, s.gen), message)
		if reply == nil {
			return
		}
		g.w.Dispatch(func() {
			if replyGoesTo(g.surfaces, kind, s) {
				s.send(reply)
			}
		})
	}
}

// pageLoaded is a side panel saying it is drawn. A word from a surface not
// shown now is not about the one shown now: it is not logged as that
// surface's, which scripts/ci-window-stand.sh waits for, and a stand does not
// count it toward entering full screen.
func (g *glassWindow) pageLoaded(name, state string) {
	surface, shown := g.ctl.current(name)
	if !shown {
		return
	}
	log.Printf("fleetdeck-window: %s", surfacePageSays(surface, state))
	g.run(g.ctl.pageLoadedFrom(name, state))
	if state != pagePanel {
		return
	}
	if after, ok := g.standFS.surfaceLoaded(surface); ok {
		log.Printf("fleetdeck-window: on this stand the window enters full screen in %v", after)
		g.toggleFullScreenAfter(after)
	}
}

// revealOnStand measures the frame in full screen a few times before the window
// leaves, while the stand's script brings the pointer to the top of the screen
// and away (scripts/standpointer): what it brings out over the content need not
// tell the window anything. Each step is logged and the frame measured after
// it.
func (g *glassWindow) revealOnStand(trip int) {
	at := func(after time.Duration, what string, do func()) {
		time.AfterFunc(after, func() {
			g.w.Dispatch(func() {
				log.Printf("fleetdeck-window: on this stand, full screen %d: %s", trip, what)
				do()
				g.reportFrame()
			})
		})
	}
	for _, after := range standRevealMeasures {
		at(after, "the frame is measured", func() {})
	}
}

func (g *glassWindow) toggleFullScreenAfter(after time.Duration) {
	time.AfterFunc(after, func() { g.w.Dispatch(func() { toggleFullScreen(g.w.Window()) }) })
}

// reportFrame puts what the frame measures natively in the window's log, on a
// stand only: once AppKit has laid the window out, and only when it changed
// (standframe_darwin.go).
func (g *glassWindow) reportFrame() {
	if !hostOnStand {
		return
	}
	g.w.Dispatch(func() {
		if !g.framed {
			return
		}
		line := frameReportLine(measureFrame(g.frame, g.w.Window(), g.mode))
		if line == g.frameSaid {
			return
		}
		g.frameSaid = line
		log.Print(line)
	})
}

// surfacePageSays is the window's log line for a side panel's word about
// itself, worded as its page's once was. scripts/ci-window-stand.sh waits for it; glasswindow_test.go holds
// both sides.
func surfacePageSays(surface, state string) string {
	return fmt.Sprintf("the %s surface's page says %q", surface, state)
}

func (g *glassWindow) windowChanged(kind string) {
	switch kind {
	case "glass":
		g.run(g.ctl.glassChanged(currentGlassMode()))
	default:
		width, height := windowContentSize(g.w.Window())
		fullscreen := windowIsFullscreen(g.w.Window())
		g.run(g.ctl.resized(width, height, fullscreen))
		g.run(g.ctl.titlebarButtons(g.frame.titlebarInset()))
		if kind == "fullscreen" {
			if after, ok := g.standFS.changed(fullscreen); ok {
				verb := "leaves"
				if !fullscreen {
					verb = "enters again"
				}
				log.Printf("fleetdeck-window: on this stand the window %s full screen in %v", verb, after)
				g.toggleFullScreenAfter(after)
				if fullscreen {
					g.revealOnStand(g.standFS.trip())
				}
			}
		}
		g.reportFrame()
	}
}

// resize is the width strip at a panel's edge (frame_darwin.c), on the main
// thread: the frame follows every drag in this process, and the board hears of
// the new width on release.
func (g *glassWindow) resize(side string, phase int, x float64) {
	switch phase {
	case 0:
		width, ok := g.ctl.resizeStart(side)
		if !ok {
			g.dragSide = ""
			return
		}
		g.dragSide, g.dragWidth, g.dragX = side, width, x
	case 1:
		if g.dragSide == side {
			g.run(g.ctl.resizeTo(side, g.dragWidth, x-g.dragX))
		}
	case 2:
		g.dragSide = ""
		g.run(g.ctl.resizeEnd())
	}
}

// --- natives ---------------------------------------------------------------------

func (g *glassWindow) createSurface(kind, url string, glass glassMode, gen int) {
	if old := g.surfaces[kind]; old != nil {
		old.close()
	}
	// Both side panels and the board are drawn natively
	// (nativesessions_darwin.h, nativeorchestrator_darwin.h,
	// nativeboard_darwin.h).
	open := ""
	if hostOnStand {
		open = hostStandOpen
	}
	var s *surface
	switch kind {
	case "sessions":
		s = newNativeSessions(g.frame.panelContent(kind), gen, glass, hostOnStand)
	case nativeBoardSurface:
		s = newNativeBoard(g.frame.boardLayer(), gen, glass, hostOnStand, open)
	default:
		s = newNativeOrchestrator(g.frame.panelContent(kind), gen, glass, hostOnStand, open)
	}
	s.calls = newCallQueue(g.answerCalls(kind, s))
	g.surfaces[kind] = s
	g.framed = true
	s.load(url)
	g.redrawCapsules()
}

func (g *glassWindow) destroySurfaces() {
	for _, s := range g.surfaces {
		s.close()
	}
	g.surfaces = map[string]*surface{}
	g.framed = false
	g.frame.showSheet(false)
	// No board, no frame (spec 5.5): the panels and the capsules fold away
	// until the panel answers for a board again.
	g.frame.layout(geometry{})
	clearCapsules(g.frame.capsules())
}

// sheetBindingName is how a native sheet's ✕, Esc and scrim close it.
const sheetBindingName = "fleetdeckSheet"

// openSheet puts the native session sheet over the board on short, in place
// of any sheet open, and gives its terminal the keys.
func (g *glassWindow) openSheet(short, url, theme string, gen int) {
	g.dropSheets()
	g.showNativeSheet(newNativeSheet(g.frame.sheet(), gen, short, theme, hostOnStand), url)
}

// openCardSheet puts the native card sheet, the reader or the review over
// the board, in place of any sheet open, and gives it the keys.
func (g *glassWindow) openCardSheet(kind, path, doc, url, theme string, gen int) {
	g.dropSheets()
	if kind == reviewSurface {
		g.showNativeSheet(newNativeReview(g.frame.sheet(), gen, path, doc, theme), url)
		return
	}
	standOpen := ""
	if hostOnStand {
		standOpen = hostStandOpen
	}
	g.showNativeSheet(newNativeCard(g.frame.sheet(), kind, gen, path, doc, theme, hostOnStand, standOpen), url)
}

func (g *glassWindow) showNativeSheet(s *surface, url string) {
	s.calls = newCallQueue(g.answerCalls(s.kind, s))
	g.surfaces[s.kind] = s
	g.frame.showSheet(true)
	s.load(url)
	s.focus()
	g.reportFrame()
}

// dropSheets takes down every native sheet: one is open at a time.
func (g *glassWindow) dropSheets() {
	for _, kind := range nativeSheets {
		if s := g.surfaces[kind]; s != nil {
			s.close()
			delete(g.surfaces, kind)
		}
	}
}

func (g *glassWindow) closeSheet() {
	g.dropSheets()
	g.frame.showSheet(false)
	g.reportFrame()
}

// openSettings opens the native Settings window on the panel at url, made
// the first time, and brings it to the front on section.
func (g *glassWindow) openSettings(url, section string) {
	if g.settings == nil {
		g.settings = newNativeSettings()
	}
	g.settings.load(url)
	g.settings.show(section)
}

func (g *glassWindow) send(surface string, msg map[string]any) {
	if s := g.surfaces[surface]; s != nil {
		s.send(msg)
	}
}

func (g *glassWindow) focus(surface string) {
	if surface == "board" {
		// The native board while the frame is up, the wall otherwise.
		if s := g.surfaces[nativeBoardSurface]; s != nil && s.takeFocus() {
			return
		}
		focusView(g.frame.board())
		return
	}
	if s := g.surfaces[surface]; s != nil {
		s.focus()
	}
}

func (g *glassWindow) navigateBoard(url string) { g.goTo(url) }
func (g *glassWindow) openExternal(url string)  { openExternalURL(url) }

func (g *glassWindow) reloadSurface(surface string) {
	if s := g.surfaces[surface]; s != nil {
		s.reload()
	}
}

// setAppearance is the app's theme changing: the capsules are drawn again in it,
// whether or not the native board has sent their model again first.
func (g *glassWindow) setAppearance(choice string) {
	applyAppearance(choice)
	g.redrawCapsules()
}
func (g *glassWindow) applyGeometry(geo geometry) {
	g.frame.layout(geo)
	g.run(g.ctl.laidOut(geo))
	g.reportFrame()
}
func (g *glassWindow) saveWidths(w panelWidths) {
	if storesWidths(standFold) {
		storePanelWidths(w)
	}
}

func (g *glassWindow) setCapsules(model json.RawMessage) {
	g.model = model
	g.redrawCapsules()
}

func (g *glassWindow) setFrameMode(m glassMode) {
	g.mode = m
	// The wall under the frame is flat with no glass to show it through.
	g.frame.setMode(m)
	logFrameMode(m)
	g.redrawCapsules()
}

// logFrameMode is the window's log line for what the frame is drawn in: glass,
// or vibrancy or opaque when the system has no glass or asks for less
// transparency or more contrast. A stand's screenshot cannot tell them apart.
func logFrameMode(m glassMode) {
	log.Printf("fleetdeck-window: the frame is drawn in %s", m)
}

func (g *glassWindow) reloadBoard() { g.askBoard() }

func (g *glassWindow) setDragBand(height float64) {
	g.frame.setDragBand(height)
	// The band is what the window is dragged by, and the native board's word
	// about it comes after the frame is first laid out: a stand measures the
	// frame again with it (standframe_darwin.go).
	g.reportFrame()
}

func (g *glassWindow) showToolbar(visible bool) { setToolbarVisible(g.w.Window(), visible) }

func (g *glassWindow) redrawCapsules() {
	if !g.framed || g.model == nil {
		return
	}
	drawCapsuleRow(g.frame, g.model, g.mode, g.ctl, g.run)
	g.reportFrame()
}

// drawCapsuleRow draws the board's capsule model into the frame's row and gives
// the controller the row's minimum, whose effects run carries out. The window's
// stand probe (capsulestand_darwin.go) draws the row the same way.
func drawCapsuleRow(f *frame, model json.RawMessage, mode glassMode, ctl *controller, run func([]effect)) {
	m, err := parseCapsuleModel(model)
	if err != nil {
		log.Printf("fleetdeck-window: the capsules are not drawn: %v", err)
		return
	}
	run(ctl.capsuleRow(drawCapsules(f.capsules(), m, mode)))
}

// tellUpdate hands one of the update's reports, from any goroutine, to the
// native board, whose bar offers a version found, and to the orchestrator's
// native panel, where the update button lives.
func (g *glassWindow) tellUpdate(r report) {
	g.w.Dispatch(func() {
		for _, s := range g.surfaces {
			// The native board's bar offers the version found.
			if s.kind == "orchestrator" || s.kind == nativeBoardSurface {
				s.send(map[string]any{"type": "updateProgress", "step": r.Step, "reason": r.Reason, "detail": r.Detail})
			}
		}
	})
}
