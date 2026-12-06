package main

// The native orchestrator panel is run once, on the main thread, inside
// probeSurfacesForTest (surface_darwin.go); the tests below only read what it
// found.

import (
	"encoding/json"
	"strings"
	"testing"
)

type orchestratorState struct {
	Screen   string   `json:"screen"`
	Terminal bool     `json:"terminal"`
	InWindow bool     `json:"inWindow"`
	Focused  bool     `json:"focused"`
	Notes    []string `json:"notes"`
	Update   string   `json:"update"`
	Folded   bool     `json:"folded"`
}

func orchestratorStep(t *testing.T, step string) orchestratorState {
	t.Helper()
	text := surfaceResult.orchestrator.states[step]
	var s orchestratorState
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		t.Fatalf("%s: %v in %q", step, err, text)
	}
	return s
}

func TestTheOrchestratorPanelHoldsTheTerminalOfAListedPinWhileOpen(t *testing.T) {
	if s := orchestratorStep(t, "made"); s.Screen != "connecting" || s.Terminal {
		t.Errorf("before a snapshot: %+v, want nothing shown yet", s)
	}
	if s := orchestratorStep(t, "laid out"); s.Screen != "terminal:0c7e1a2b" || !s.Terminal || !s.InWindow {
		t.Errorf("the pin listed: %+v, want its terminal, in the window", s)
	}
	if s := orchestratorStep(t, "folded"); s.Terminal || !s.Folded {
		t.Errorf("folded: %+v, want no terminal held", s)
	}
	if s := orchestratorStep(t, "unfolded"); !s.Terminal || !s.InWindow {
		t.Errorf("unfolded again: %+v, want the terminal attached anew", s)
	}
	if s := orchestratorStep(t, "unlisted"); s.Screen != "empty:session_not_listed" || s.Terminal {
		t.Errorf("the pin not listed: %+v", s)
	}
	if s := orchestratorStep(t, "unpinned"); s.Screen != "empty:no_orchestrator_thread" || s.Terminal {
		t.Errorf("nothing pinned: %+v", s)
	}
}

func TestTheOrchestratorPanelGivesItsTerminalTheKeys(t *testing.T) {
	if s := orchestratorStep(t, "focused"); !s.Focused {
		t.Errorf("the window's focus of the panel: %+v, want the terminal first responder", s)
	}
	if s := orchestratorStep(t, "focusTerminal"); !s.Focused {
		t.Errorf("focusTerminal after unfolding: %+v, want the new terminal first responder", s)
	}
}

func TestTheOrchestratorPanelSaysAMissingBriefAndTheUpdatesWords(t *testing.T) {
	// Last: the stream to a panel that is not there is said lost before it.
	s := orchestratorStep(t, "laid out")
	if len(s.Notes) == 0 || !strings.Contains(s.Notes[len(s.Notes)-1], "/b/orchestrator.md") {
		t.Errorf("the notes over the terminal: %v, want the missing brief with its path", s.Notes)
	}
	if !strings.Contains(s.Update, "v1.0.0") {
		t.Errorf("a stand held in check-latest says %q", s.Update)
	}
	if s := orchestratorStep(t, "checking"); s.Update != "Checking for updates…" && !strings.Contains(s.Update, "Проверяю") {
		t.Errorf("an updateProgress message: %q", s.Update)
	}
}

func orchestratorReports(t *testing.T, state string) map[string]map[string]any {
	t.Helper()
	text := surfaceResult.orchestrator.reports[state]
	out := nativeStandReports(t, state, text)
	// Two reports carry no report field: the fit says "overflow", the
	// terminal's edges none.
	var all []map[string]any
	_ = json.Unmarshal([]byte(text), &all)
	for _, r := range all {
		if _, ok := r["viewportScrollbarWidth"]; ok {
			out["terminal"] = r
		}
	}
	return out
}

// On a stand the panel says what the orchestrator page said, in its shapes
// (scripts/ci-window-stand.sh terminal_at_rest, scripts/standcheck): neither
// bar down its terminal at rest, a fit nothing overflows, a folded strip with
// a round unfold control a press reaches, and the update panel held over the
// terminal's top.
func TestTheNativeOrchestratorPanelReportsWhatTheOrchestratorPageDidOnAStand(t *testing.T) {
	for _, state := range []string{"open", "opaque"} {
		r := orchestratorReports(t, state)
		term := r["terminal"]
		if term == nil || term["surface"] != "orchestrator" || term["viewportScrollbarWidth"] != 0.0 || term["ownBarOpacity"] != 0.0 {
			t.Errorf("%s: the terminal's edges %v, want neither bar at rest", state, term)
		}
		fit := r["overflow"]
		if fit == nil || fit["surface"] != "orchestrator" || fit["folded"] != false {
			t.Fatalf("%s: no open overflow report from the orchestrator: %v", state, surfaceResult.orchestrator.reports[state])
		}
		if w, s := fit["width"].(float64), fit["scrollWidth"].(float64); s > w+1 {
			t.Errorf("%s: the panel is %v wide in %v", state, s, w)
		}
		update := r["update"]
		if update == nil || update["shown"] != true || update["clipped"] != false || !strings.Contains(update["text"].(string), "v1.0.0") {
			t.Fatalf("%s: the update panel %v, want it shown whole with the stand's words", state, update)
		}
		box, _ := update["box"].(map[string]any)
		termTop, _ := update["termTop"].(float64)
		if box == nil || box["top"].(float64) < termTop-0.5 || box["left"].(float64) < 0 || box["right"].(float64) > update["pageWidth"].(float64) {
			t.Errorf("%s: the update panel lies at %v, the terminal's top %v: it must lie over the terminal, inside the panel", state, box, termTop)
		}
	}
	folded := orchestratorReports(t, "folded")["overflow"]
	if folded == nil || folded["folded"] != true {
		t.Fatalf("no folded overflow report: %v", surfaceResult.orchestrator.reports["folded"])
	}
	// Folded, the panel has no terminal, and says it has no bar down one: the
	// stand's terminal_at_rest waits for the report in every mode (CI found it
	// missing with the panel folded).
	if term := orchestratorReports(t, "folded")["terminal"]; term == nil || term["viewportScrollbarWidth"] != 0.0 || term["ownBarOpacity"] != 0.0 {
		t.Errorf("folded, the terminal's edges %v, want a report of neither bar", term)
	}
	if o, _ := folded["overflowing"].([]any); len(o) != 0 {
		t.Errorf("views overflow the folded strip: %v", o)
	}
	unfold, _ := folded["unfold"].(map[string]any)
	if unfold == nil || unfold["reachable"] != true {
		t.Fatalf("the folded strip's unfold control is %v, want one a press at its middle reaches", folded["unfold"])
	}
	if l, r := unfold["left"].(float64), unfold["right"].(float64); r-l < 36 || l < 0 || r > foldedWidth {
		t.Errorf("the unfold control at %v..%v is not a 36 pt target inside the strip", l, r)
	}
}

func TestANativeOrchestratorPanelLeavesNothingBehind(t *testing.T) {
	r := surfaceResult.orchestrator
	for step, left := range r.leftBy {
		if left != 0 {
			t.Errorf("a panel %s and taken down left %d alive", step, left)
		}
	}
	if r.left != 0 || r.terminalsLeft != 0 {
		t.Errorf("after the shown panel and twenty more: %d panels and %d terminals alive", r.left, r.terminalsLeft)
	}
}
