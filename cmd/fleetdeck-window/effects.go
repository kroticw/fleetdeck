//go:build darwin

package main

import "encoding/json"

// natives is what carries the controller's effects out: AppKit and the web
// views. glasswindow.go is the real one; effects_test.go has a recording one.
// Every method runs on the main thread.
type natives interface {
	createSurface(kind, url string, glass glassMode, gen int)
	destroySurfaces()
	send(surface string, msg map[string]any)
	focus(surface string)
	navigateBoard(url string)
	openExternal(url string)
	reloadSurface(surface string)
	showWindowPage(page string)
	setAppearance(choice string)
	applyGeometry(g geometry)
	saveWidths(w panelWidths)
	setCapsules(model json.RawMessage)
	setFrameMode(m glassMode)
	reloadBoard()
	setDragBand(height float64)
	showToolbar(visible bool)
	// boardInsets tells the board its insets for the frame as it is now:
	// the controller's boardInsetsNow, carried out.
	boardInsets()
	// openSheet puts the native session sheet over the board on short, named
	// sheetSurface of generation gen, reading the panel at url; closeSheet
	// takes it down. One sheet at a time: a new one replaces the last.
	openSheet(short, url, theme string, gen int)
	// openCardSheet puts the native card sheet (kind cardSurface) on the
	// card at path, on the tab of doc, the reader (kind readerSurface) on the
	// document at path, or the review (kind reviewSurface) of the card at
	// path, over the board in the session sheet's place, named kind of
	// generation gen; closeSheet takes down whichever sheet is open. A new
	// sheet of any kind replaces the last.
	openCardSheet(kind, path, doc, url, theme string, gen int)
	closeSheet()
	// openSettings opens the native Settings window reading the panel at url,
	// or brings it to the front, on section ("" where it was).
	openSettings(url, section string)
}

// runEffects carries effects out in the order the controller gave them.
func runEffects(n natives, effects []effect) {
	for _, e := range effects {
		switch e := e.(type) {
		case createSurfaces:
			for _, kind := range sideSurfaces {
				n.createSurface(kind, e.URL, e.Glass, e.Gen)
			}
			// The board between them, over the board's page.
			n.createSurface(nativeBoardSurface, e.URL, e.Glass, e.Gen)
		case destroySurfaces:
			n.destroySurfaces()
		case sendTo:
			n.send(e.Surface, e.Message)
		case focusSurface:
			n.focus(e.Surface)
		case navigateBoard:
			n.navigateBoard(e.URL)
		case openExternal:
			n.openExternal(e.URL)
		case reloadSurface:
			n.reloadSurface(e.Surface)
		case showWindowPage:
			n.showWindowPage(e.HTML)
		case setAppearance:
			n.setAppearance(e.Choice)
		case applyGeometry:
			n.applyGeometry(e.G)
		case saveWidths:
			n.saveWidths(e.W)
		case setCapsules:
			n.setCapsules(e.Model)
		case setFrameMode:
			n.setFrameMode(e.Mode)
		case reloadBoard:
			n.reloadBoard()
		case setDragBand:
			n.setDragBand(e.Height)
		case showToolbar:
			n.showToolbar(e.Visible)
		case sendBoardInsets:
			n.boardInsets()
		case openSheet:
			n.openSheet(e.Short, e.URL, e.Theme, e.Gen)
		case openCardSheet:
			n.openCardSheet(e.Kind, e.Path, e.Doc, e.URL, e.Theme, e.Gen)
		case closeSheet:
			n.closeSheet()
		case openSettings:
			n.openSettings(e.URL, e.Section)
		}
	}
}
