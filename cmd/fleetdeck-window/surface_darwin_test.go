package main

// Surfaces are made and taken down once, on the main thread, in TestMain
// (menu_darwin_test.go), on a window never put on screen; the tests below only
// read what was found.

import (
	"encoding/json"
	"testing"
)

var surfaceResult surfaceProbe

func collectSurfaceResults() {
	surfaceResult = probeSurfacesForTest()
}

func TestASurfaceIsATransparentWebViewSharingTheBoardsProcess(t *testing.T) {
	r := surfaceResult
	if r.drawsBackground {
		t.Fatal("a surface web view must not paint a background over the glass")
	}
	if !r.sharesStore {
		t.Fatal("the store is not shared: a surface on its own store splits localStorage")
	}
	if r.userScripts != 3 {
		t.Fatalf("user scripts = %d, want the host, page load and build mark scripts", r.userScripts)
	}
	if r.liveAfterCreate != 1 {
		t.Fatalf("live message handlers with one surface = %d, want 1", r.liveAfterCreate)
	}
	if !r.eventsSet {
		t.Fatal("the surfaces' events have nowhere to go")
	}
}

// The frame takes the board out of the window's content view, where T-059's
// navigation delegate first looked for it: without WebKit's word the board's
// page would be asked for again on the old short waits. The delegate is set by
// installFrame, the code main.go runs, so a delegate set on anything but the
// board fails here.
func TestTheBoardUnderTheFrameStillHasWebKitsWordOnItsNavigations(t *testing.T) {
	if !surfaceResult.boardObserved {
		t.Fatal("the board's web view under the glass frame takes no navigation delegate")
	}
}

// A surface's delegate reports what WebKit says of its navigations, as the
// board's does: with a delegate set, WebKit no longer reloads a page whose
// process went away, and a surface would stay blank.
func TestASurfaceReportsItsNavigationsAsTheBoardDoes(t *testing.T) {
	if !surfaceResult.reportsNavigation {
		t.Fatal("a surface's navigation delegate does not report commits, failures and a lost web content process")
	}
}

func TestAClickInThePanelReachesItsSurfaceAndOnlyTheEdgeIsTheStrips(t *testing.T) {
	if !surfaceResult.clickInPanelReachesSurface {
		t.Fatalf("a click in the middle of the sessions panel does not reach its web view: it lands on %s; the web view's frame is %+v",
			surfaceResult.clickInPanelLandsOn, surfaceResult.surfaceFrame)
	}
	if !surfaceResult.clickOnEdgeReachesStrip {
		t.Fatal("a click on the sessions panel's edge does not reach the width strip")
	}
}

func TestSurfacesCreatedAndDestroyedManyTimesLeaveNothingBehind(t *testing.T) {
	r := surfaceResult
	if r.liveAfterChurn != 0 {
		t.Fatalf("live message handlers after 20 rounds = %d, want 0", r.liveAfterChurn)
	}
	if left := r.webViewsAfterChurn - r.webViewsBeforeChurn; left != 0 {
		t.Fatalf("web views not freed after 20 rounds = %d, want 0: destroy keeps a WKWebView, and its web content process, alive", left)
	}
	if r.subviewsAfterChurn != 0 {
		t.Fatalf("subviews left in the panels = %d, want 0", r.subviewsAfterChurn)
	}
	if r.classRegistrations != 1 {
		t.Fatalf("handler class registered %d times, want once per process", r.classRegistrations)
	}
}

// The sessions panel is native: made, sent the window's messages and taken
// down twenty times over, it leaves no panel alive and no view in its panel.
func TestTheNativeSessionsPanelLeavesNothingBehind(t *testing.T) {
	r := surfaceResult
	if r.nativeLiveAfterCreate != 1 {
		t.Fatalf("live native panels with one made = %d, want 1", r.nativeLiveAfterCreate)
	}
	for step, left := range r.nativeLeftBy {
		if left != 0 {
			t.Errorf("a native panel only %s and destroyed is still alive (%d)", step, left)
		}
	}
	if r.nativeLiveAfterFirst != 0 {
		t.Errorf("live native panels after the one shown, focused and measured was destroyed = %d, want 0", r.nativeLiveAfterFirst)
	}
	if r.nativeLiveAfterChurn != 0 {
		t.Errorf("live native panels after 21 made and destroyed = %d, want 0: destroy leaves the panel, and its snapshot stream, alive", r.nativeLiveAfterChurn)
	}
}

// nativeStandReports is the native panel's reports in one of its states, by
// what each is of: "scrolling" for the one with no report field.
func nativeStandReports(t *testing.T, state, text string) map[string]map[string]any {
	t.Helper()
	var reports []map[string]any
	if err := json.Unmarshal([]byte(text), &reports); err != nil {
		t.Fatalf("the native panel's reports %s are not a JSON array: %v: %s", state, err, text)
	}
	out := map[string]map[string]any{}
	for _, r := range reports {
		kind, _ := r["report"].(string)
		if kind == "" {
			kind = "scrolling"
		}
		out[kind] = r
	}
	return out
}

// On a stand the native panel says what the sessions page said, in its
// shapes (scripts/ci-window-stand.sh, scripts/standcheck): its list's bar no
// wider than the islands' thin one, whatever pointing device the machine has;
// on glass no view painting a ground, a corner or a shadow, and opaque only
// its own ground, the page's body; and folded, a strip nothing overflows with
// a round unfold control a press at its middle reaches.
func TestTheNativeSessionsPanelReportsWhatTheSessionsPageDidOnAStand(t *testing.T) {
	open := nativeStandReports(t, "open on glass", surfaceResult.nativeStandOpen)
	scrolling, ok := open["scrolling"]
	if !ok {
		t.Fatalf("no scrolling report from the open list: %s", surfaceResult.nativeStandOpen)
	}
	if w, _ := scrolling["scrollbarWidth"].(float64); w > 8 || scrolling["scrollerStyle"] != "overlay" {
		t.Errorf("the list's bar takes %v pt in style %v, want overlay and at most 8", scrolling["scrollbarWidth"], scrolling["scrollerStyle"])
	}
	// A machine with a mouse, as CI's runners are, gives scroll views the
	// legacy style, and SwiftUI's scroll view takes it again after the panel
	// asked for overlay: the panel must ask again.
	legacy := nativeStandReports(t, "given the legacy style", surfaceResult.nativeStandLegacy)
	if s := legacy["scrolling"]; s == nil || s["scrollerStyle"] != "overlay" {
		t.Errorf("the list given the legacy style kept it: %v", legacy["scrolling"])
	} else if w, _ := s["scrollbarWidth"].(float64); w > 8 {
		t.Errorf("the list given the legacy style takes %v pt for its bar, want at most 8", w)
	}
	for state, text := range map[string]string{"open on glass": surfaceResult.nativeStandOpen, "open and opaque": surfaceResult.nativeStandOpaque} {
		g := nativeStandReports(t, state, text)["grounds"]
		elements, _ := g["elements"].([]any)
		if len(elements) < 2 {
			t.Fatalf("%s: grounds of %d views, want the ground and the hosting view at least: %s", state, len(elements), text)
		}
		opaque := g["glass"] == "opaque"
		bodyPaints := false
		for _, e := range elements {
			el, _ := e.(map[string]any)
			if el["radius"] != "0px" || el["image"] != "none" || el["shadow"] != "none" {
				t.Errorf("%s: %v draws a corner, image or shadow: %v", state, el["selector"], el)
			}
			if el["background"] == "rgba(0, 0, 0, 0)" {
				continue
			}
			if opaque && el["selector"] == "body" {
				bodyPaints = true
				continue
			}
			t.Errorf("%s: %v paints %v", state, el["selector"], el["background"])
		}
		if opaque != bodyPaints {
			t.Errorf("%s: the panel's ground paints %v, want it painted only when opaque", state, bodyPaints)
		}
	}
	folded := nativeStandReports(t, "folded", surfaceResult.nativeStandFolded)["overflow"]
	if folded == nil || folded["folded"] != true || folded["surface"] != "sessions" {
		t.Fatalf("no folded overflow report from the sessions surface: %s", surfaceResult.nativeStandFolded)
	}
	if w, _ := folded["width"].(float64); w != foldedWidth {
		t.Errorf("the folded strip is %v wide, want %v", w, foldedWidth)
	}
	if o, _ := folded["overflowing"].([]any); len(o) != 0 {
		t.Errorf("views overflow the folded strip: %v", o)
	}
	unfold, _ := folded["unfold"].(map[string]any)
	if unfold == nil || unfold["reachable"] != true {
		t.Fatalf("the folded strip's unfold control is %v, want one a press at its middle reaches", folded["unfold"])
	}
	left, right := unfold["left"].(float64), unfold["right"].(float64)
	top, bottom := unfold["top"].(float64), unfold["bottom"].(float64)
	if right-left < 36 || bottom-top < 36 || left < 0 || right > foldedWidth {
		t.Errorf("the unfold control at %v..%v by %v..%v is not a 36 pt target inside the strip", left, right, top, bottom)
	}
}
