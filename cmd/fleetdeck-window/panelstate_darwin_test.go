package main

// The window's own pages and the notice are put up once, on the main thread,
// inside probeSurfacesForTest (surface_darwin.go); the tests below only read
// what they showed.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

type screenReport struct {
	Report        string  `json:"report"`
	State         string  `json:"state"`
	Heading       string  `json:"heading"`
	Text          string  `json:"text"`
	Button        string  `json:"button"`
	ButtonEnabled bool    `json:"buttonEnabled"`
	LogPath       string  `json:"logPath"`
	Shown         bool    `json:"shown"`
	Width         float64 `json:"width"`
	Height        float64 `json:"height"`
}

type screensShown struct {
	State  *screenReport `json:"state"`
	Notice *screenReport `json:"notice"`
	Band   float64       `json:"band"`
}

func screensAt(t *testing.T, step string) screensShown {
	t.Helper()
	text := surfaceResult.panelScreens.states[step]
	var s screensShown
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		t.Fatalf("%s: %v in %q", step, err, text)
	}
	return s
}

// Each of the window's own pages is drawn, over the whole window, with its
// words and its button; the Swift layer knows every state the Go side names.
func TestEachOfTheWindowsOwnPagesIsDrawnNatively(t *testing.T) {
	want := map[string]struct{ heading, says, button string }{
		ownStarting:    {"Starting the panel", probePanelURL, ""},
		ownTakingOver:  {"Taking over the panel", "starts its own at " + probePanelURL, ""},
		ownReplacing:   {"Replacing the panel", "pid 7, left by window 6", ""},
		ownNotLoaded:   {"The panel's page did not load", "waited 2.9 s", "Open again"},
		ownProcessLost: {"The panel's page keeps crashing", probePanelURL + "?fleet=work", "Open again"},
		ownFailed:      {"The panel did not start", "fleetdeck: config: unknown field", "Start again"},
	}
	for _, p := range probeOwnPages() {
		s := screensAt(t, p.State).State
		w := want[p.State]
		if s == nil || s.State != p.State || s.Report != "panelState" {
			t.Errorf("%s: %+v, want it up", p.State, s)
			continue
		}
		if s.Heading != w.heading || !strings.Contains(s.Text, w.says) || s.Button != w.button || s.ButtonEnabled != (w.button != "") {
			t.Errorf("%s: %+v, want %+v", p.State, s, w)
		}
		if !s.Shown || s.Width != 1512 || s.Height < 982 {
			t.Errorf("%s: shown %v at %vx%v, want over the whole window", p.State, s.Shown, s.Width, s.Height)
		}
	}
	if s := screensAt(t, ownFailed).State; s.LogPath != "/tmp/fleetdeck.log" || !strings.Contains(s.Text, "the panel ended: exit status 1") {
		t.Errorf("the failed start: %+v, want why and the log", s)
	}
}

// Nothing is up until the window puts a page up, and with a page up the
// window can still be dragged by its title bar.
func TestAPageOfTheWindowsKeepsTheTitleBarsBand(t *testing.T) {
	if s := screensAt(t, "none"); s.State != nil || s.Notice != nil || s.Band != 0 {
		t.Errorf("before any page: %+v, want nothing up and no band", s)
	}
	if s := screensAt(t, ownStarting); s.Band < 20 {
		t.Errorf("with a page up the band is %v pt, want the title bar's", s.Band)
	}
	if s := screensAt(t, "down"); s.State != nil || s.Notice != nil || s.Band != 0 {
		t.Errorf("taken down: %+v, want nothing up and the page's band again", s)
	}
}

// A button asks the window once: pressed, it waits for the window's next
// page, and a page put up anew offers it again.
func TestTheButtonsAskTheWindowOnce(t *testing.T) {
	if s := screensAt(t, "pressed").State; s.ButtonEnabled || s.Button != "Starting…" {
		t.Errorf("pressed: %+v, want the button waiting", s)
	}
	if s := screensAt(t, "again").State; s.ButtonEnabled || s.Button != "Opening…" {
		t.Errorf("a new page, pressed: %+v, want the button waiting again", s)
	}
	want := []string{`{"action":"retry"}`, `{"action":"reload"}`, `{"action":"replace","pid":4242}`}
	if got := surfaceResult.panelScreens.said; !reflect.DeepEqual(got, want) {
		t.Errorf("the buttons said %q, want %q", got, want)
	}
	for _, raw := range want {
		var m panelStateMessage
		if err := json.Unmarshal([]byte(raw), &m); err != nil || m.Action == "" {
			t.Errorf("%s does not read as an action: %+v, %v", raw, m, err)
		}
	}
}

// The notice lies over whatever is up, across the window's bottom, and stays
// when the page under it goes.
func TestTheNoticeLiesAcrossTheWindowsBottom(t *testing.T) {
	s := screensAt(t, "notice")
	n := s.Notice
	if n == nil || n.Report != "panelNotice" || s.State == nil {
		t.Fatalf("notice: %+v, want it up over the page", s)
	}
	if !strings.Contains(n.Heading, "another build") || !strings.Contains(n.Text, "Panel: v0.9.0, started from /tmp/fleetdeck. App: v1.0.0.") {
		t.Errorf("notice: %+v", n)
	}
	if n.Button != "Replacing…" || n.ButtonEnabled || !n.Shown || n.Width != 1512 || n.Height <= 0 || n.Height > 200 {
		t.Errorf("notice pressed: %+v, want a strip across the bottom, its button waiting", n)
	}
	if s := screensAt(t, "noticeOnly"); s.State != nil || s.Notice == nil {
		t.Errorf("the page taken down: %+v, want the notice left", s)
	}
}

// Put up and taken down again and again, no screen is left alive.
func TestNoScreenOutlivesItsPage(t *testing.T) {
	if left := surfaceResult.panelScreens.left; left != 0 {
		t.Errorf("%d screens left alive after every page and notice was taken down", left)
	}
}

// What a screen reports is logged on a stand under a line of its own, which
// scripts/standcheck reads.
func TestTheScreensReportsAreLoggedUnderTheirOwnLines(t *testing.T) {
	raw := `{"report":"panelState","state":"failed"}`
	if got := panelStateReportLine(panelStateMessage{Report: "panelState"}, raw); got != panelStateReportPrefix+raw {
		t.Errorf("state report line %q", got)
	}
	if got := panelStateReportLine(panelStateMessage{Report: "panelNotice"}, raw); !strings.HasPrefix(got, panelNoticeReportPrefix) {
		t.Errorf("notice report line %q", got)
	}
	if got := panelStateReportLine(panelStateMessage{Action: "retry"}, raw); got != "" {
		t.Errorf("an action logged as a report: %q", got)
	}
}
