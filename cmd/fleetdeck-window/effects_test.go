//go:build darwin

package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
)

type fakeNatives struct{ calls []string }

func (f *fakeNatives) createSurface(kind, url string, glass glassMode, gen int) {
	f.calls = append(f.calls, fmt.Sprintf("create %s %s %s %d", kind, url, glass, gen))
}
func (f *fakeNatives) destroySurfaces() { f.calls = append(f.calls, "destroy") }
func (f *fakeNatives) send(surface string, msg map[string]any) {
	f.calls = append(f.calls, "send "+surface+" "+msg["type"].(string))
}
func (f *fakeNatives) focus(surface string)         { f.calls = append(f.calls, "focus "+surface) }
func (f *fakeNatives) navigateBoard(url string)     { f.calls = append(f.calls, "navigate "+url) }
func (f *fakeNatives) openExternal(url string)      { f.calls = append(f.calls, "external "+url) }
func (f *fakeNatives) reloadSurface(surface string) { f.calls = append(f.calls, "reload "+surface) }
func (f *fakeNatives) showWindowPage(page string)   { f.calls = append(f.calls, "page "+page) }
func (f *fakeNatives) setAppearance(choice string)  { f.calls = append(f.calls, "appearance "+choice) }
func (f *fakeNatives) applyGeometry(geometry)       { f.calls = append(f.calls, "geometry") }
func (f *fakeNatives) saveWidths(panelWidths)       { f.calls = append(f.calls, "save") }
func (f *fakeNatives) setCapsules(json.RawMessage)  { f.calls = append(f.calls, "capsules") }
func (f *fakeNatives) setFrameMode(m glassMode)     { f.calls = append(f.calls, "frame "+string(m)) }
func (f *fakeNatives) reloadBoard()                 { f.calls = append(f.calls, "reload board") }
func (f *fakeNatives) setDragBand(h float64) {
	f.calls = append(f.calls, fmt.Sprintf("drag band %v", h))
}
func (f *fakeNatives) boardInsets() { f.calls = append(f.calls, "board insets") }
func (f *fakeNatives) openSheet(short, url, theme string, gen int) {
	f.calls = append(f.calls, fmt.Sprintf("sheet %s %s %q %d", short, url, theme, gen))
}
func (f *fakeNatives) closeSheet() { f.calls = append(f.calls, "close sheet") }
func (f *fakeNatives) openSettings(url, section string) {
	f.calls = append(f.calls, fmt.Sprintf("settings %s %q", url, section))
}
func (f *fakeNatives) openCardSheet(kind, path, doc, url, theme string, gen int) {
	f.calls = append(f.calls, fmt.Sprintf("%s sheet %s %q %s %q %d", kind, path, doc, url, theme, gen))
}
func (f *fakeNatives) showToolbar(visible bool) {
	f.calls = append(f.calls, fmt.Sprintf("toolbar %v", visible))
}

func TestCreatingSurfacesMakesBothColumnsAndTheBoardOnTheSameAddress(t *testing.T) {
	f := &fakeNatives{}
	runEffects(f, []effect{createSurfaces{Fleet: "work", URL: "http://127.0.0.1:7777/?fleet=work", Glass: glassModeGlass, Gen: 3}})
	// All three are of the generation the controller gave them: the native
	// board between the columns, over the board's page.
	want := []string{
		"create orchestrator http://127.0.0.1:7777/?fleet=work glass 3",
		"create sessions http://127.0.0.1:7777/?fleet=work glass 3",
		"create nativeboard http://127.0.0.1:7777/?fleet=work glass 3",
	}
	if !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("calls = %v", f.calls)
	}
}

func TestEffectsRunInTheOrderTheControllerGaveThem(t *testing.T) {
	f := &fakeNatives{}
	runEffects(f, []effect{
		destroySurfaces{},
		navigateBoard{URL: "u"},
		openExternal{URL: "https://x"},
		reloadSurface{Surface: "sessions"},
		showWindowPage{HTML: "<h1>x</h1>"},
		setAppearance{Choice: "dark"},
		applyGeometry{},
		saveWidths{},
		setCapsules{},
		setFrameMode{Mode: glassModeOpaque},
		sendTo{Surface: "board", Message: map[string]any{"type": "insets"}},
		focusSurface{Surface: "board"},
		reloadBoard{},
		setDragBand{Height: 40},
		sendBoardInsets{},
		openSheet{Short: "abc", URL: "u", Theme: "dark", Gen: 2},
		openCardSheet{Kind: cardSurface, Path: "/b/T-1.md", Doc: "report", URL: "u", Theme: "", Gen: 3},
		closeSheet{},
		openCardSheet{Kind: reviewSurface, Path: "/b/T-1.md", Doc: "", URL: "u", Theme: "dark", Gen: 4},
		openSettings{URL: "u", Section: "panel"},
	})
	want := []string{
		"destroy", "navigate u", "external https://x", "reload sessions", "page <h1>x</h1>", "appearance dark",
		"geometry", "save", "capsules", "frame opaque", "send board insets", "focus board", "reload board", "drag band 40",
		"board insets", `sheet abc u "dark" 2`, `card sheet /b/T-1.md "report" u "" 3`, "close sheet", `review sheet /b/T-1.md "" u "dark" 4`,
		`settings u "panel"`,
	}
	if !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("calls = %v", f.calls)
	}
}
