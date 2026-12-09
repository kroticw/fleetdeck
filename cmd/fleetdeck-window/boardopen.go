//go:build darwin

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Everything the window shows is drawn natively and reads the panel itself,
// so the window loads no page: since phase 5c it has no web view at all. An
// address is asked of the panel's API instead, and the screen for it comes up
// on the answer:
//
//   - a fleet's board -- "/?fleet=<name>" on the panel's origin, asked for by
//     the screen, a switch of fleet, a fleet chosen on the start screen, the
//     wizard done -- is asked for with the fleet's snapshot (askBoard), and
//     the frame comes up with the native board (nativeboard_darwin.go). A
//     fleet the panel does not have falls back to the start address;
//   - the wizard's address, "/setup.html" with or without "?fleet=", is the
//     wizard (wizard_darwin.go), which asks the panel itself which step it is
//     at;
//   - anything else on the panel's origin is its start address, "/" naming no
//     fleet (askStart): a panel that is set up has its start screen drawn
//     (startscreen_darwin.go), and one being set up answers 503 and has the
//     wizard.

// boardAnswer is what the panel said when asked for a fleet's board.
type boardAnswer int

const (
	// boardFound: the panel answered with the fleet's snapshot.
	boardFound boardAnswer = iota + 1
	// boardNone: something answered, with neither a board nor a start screen:
	// something that is no fleetdeck panel.
	boardNone
	// boardUnreachable: nothing answered in time. Asked again, and in the end
	// said so (screen.boardUnanswered).
	boardUnreachable
	// startFound: asked for the start address, a panel that is set up
	// answered with its snapshot: the start screen comes up natively
	// (startscreen_darwin.go).
	startFound
	// wizardFound: the wizard's address, or the start address of a panel
	// being set up, which answers 503: the wizard comes up natively
	// (wizard_darwin.go).
	wizardFound
)

func (a boardAnswer) String() string {
	switch a {
	case boardFound:
		return "the fleet's board"
	case boardNone:
		return "no board"
	case boardUnreachable:
		return "nothing"
	case startFound:
		return "the start screen"
	case wizardFound:
		return "the wizard"
	}
	return fmt.Sprintf("boardAnswer(%d)", int(a))
}

// boardAskTimeout is how long the panel has to answer for a board.
const boardAskTimeout = 3 * time.Second

// boardFleet is the fleet target names when it is a fleet's board on the panel
// at panelURL -- "" for "/?fleet=", which the panel reads as its first fleet --
// and whether it is one.
func boardFleet(panelURL, target string) (string, bool) {
	p, err := url.Parse(panelURL)
	if err != nil {
		return "", false
	}
	t, err := url.Parse(target)
	if err != nil || t.Scheme != p.Scheme || t.Host != p.Host || (t.Path != "/" && t.Path != "") {
		return "", false
	}
	q := t.Query()
	if !q.Has("fleet") {
		return "", false
	}
	return q.Get("fleet"), true
}

// startAddress says whether target is the panel's start address -- "/" on
// the panel's origin naming no fleet at all, which the panel serves its start
// page at (internal/server/static.go) -- and whether it asks for the new fleet
// form, "#new" (the bar's "New fleet…").
func startAddress(panelURL, target string) (openNew, ok bool) {
	p, err := url.Parse(panelURL)
	if err != nil {
		return false, false
	}
	t, err := url.Parse(target)
	if err != nil || t.Scheme != p.Scheme || t.Host != p.Host || (t.Path != "/" && t.Path != "") || t.Query().Has("fleet") {
		return false, false
	}
	return t.Fragment == "new", true
}

// wizardAddress says whether target is the wizard's address on the panel at
// panelURL -- "/setup.html", which the native orchestrator's wizard button
// asks for (OrchestratorNotes.wizard) -- and the fleet it names, "" for the
// panel's first.
func wizardAddress(panelURL, target string) (string, bool) {
	p, err := url.Parse(panelURL)
	if err != nil {
		return "", false
	}
	t, err := url.Parse(target)
	if err != nil || t.Scheme != p.Scheme || t.Host != p.Host || t.Path != "/setup.html" {
		return "", false
	}
	return t.Query().Get("fleet"), true
}

// startOf is the start address of the panel at panelURL.
func startOf(panelURL string) string {
	u, err := url.Parse(panelURL)
	if err != nil {
		return panelURL
	}
	u.Path, u.RawQuery, u.Fragment = "/", "", ""
	return u.String()
}

// askStart asks the panel at panelURL for its snapshot, the one the start
// screen reads (its first fleet's, every session tagged with the fleets
// claiming it): a panel that is set up answers with one, even before its first
// collect cycle; one being set up answers 503 -- this panel is not set up yet
// (internal/server/setup.go) -- and has the wizard; anything else that
// answers is no panel.
func askStart(ctx context.Context, client *http.Client, panelURL string) boardAnswer {
	u, err := url.Parse(panelURL)
	if err != nil {
		return boardNone
	}
	u.Path, u.RawQuery, u.Fragment = "/api/snapshot", "", ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return boardNone
	}
	resp, err := client.Do(req)
	if err != nil {
		return boardUnreachable
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusServiceUnavailable {
		return wizardFound
	}
	var snap map[string]json.RawMessage
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&snap) != nil {
		return boardNone
	}
	return startFound
}

// askBoard asks the panel at panelURL for fleet's snapshot, the one the
// native board reads: the board is there when the answer names its fleet, as
// the page's layout report did (web/js/surfaces.js before phase 4d). It says
// the fleet's name, which for "" is the panel's first.
//
// A snapshot of no fleet is what a panel just started serves until its first
// collect cycle, so that one is asked again for as long as settle before it
// counts as no board.
func askBoard(ctx context.Context, client *http.Client, panelURL, fleet string, settle time.Duration) (string, boardAnswer) {
	start := time.Now()
	for {
		name, a, early := askBoardOnce(ctx, client, panelURL, fleet)
		if !early || time.Since(start) >= settle {
			return name, a
		}
		select {
		case <-ctx.Done():
			return name, a
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// askBoardOnce is one ask; early says the answer was a snapshot of no fleet.
func askBoardOnce(ctx context.Context, client *http.Client, panelURL, fleet string) (string, boardAnswer, bool) {
	u, err := url.Parse(panelURL)
	if err != nil {
		return "", boardNone, false
	}
	u.Path, u.RawQuery, u.Fragment = "/api/snapshot", url.Values{"fleet": {fleet}}.Encode(), ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", boardNone, false
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", boardUnreachable, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", boardNone, false
	}
	var snap struct {
		Fleet *string `json:"fleet"`
	}
	if json.NewDecoder(resp.Body).Decode(&snap) != nil {
		return "", boardNone, false
	}
	if snap.Fleet == nil {
		return "", boardNone, true
	}
	return *snap.Fleet, boardFound, false
}

// boardOpener takes the window to an address, on the UI thread: what the
// address is, is asked of the panel off it.
type boardOpener struct {
	panelURL string
	// ask asks the panel for fleet's board, off the UI thread (askBoard).
	ask func(fleet string) (string, boardAnswer)
	// askStart asks the panel whether its start screen or the wizard is to
	// come up, off the UI thread (askStart).
	askStart func() boardAnswer
	// dispatch runs on the UI thread.
	dispatch func(func())
	// answered is the panel's answer for target, on the UI thread.
	answered func(target, fleet string, a boardAnswer)
	// asks counts the asks: an answer to any but the last is not the one
	// wanted any more.
	asks int
}

// open takes the window to target: the wizard's address at once, anything
// else asked of the panel.
func (o *boardOpener) open(target string) {
	o.asks++
	n := o.asks
	answer := func(target, fleet string, a boardAnswer) {
		o.dispatch(func() {
			if n == o.asks {
				o.answered(target, fleet, a)
			}
		})
	}
	if fleet, ok := wizardAddress(o.panelURL, target); ok {
		answer(target, fleet, wizardFound)
		return
	}
	go func() {
		defer panics.in("in the goroutine asking the panel for a board").guard()
		if fleet, ok := boardFleet(o.panelURL, target); ok {
			name, a := o.ask(fleet)
			if a != boardNone {
				answer(target, name, a)
				return
			}
			// A fleet the panel does not have: its start screen instead.
			target = startOf(o.panelURL)
		}
		answer(target, "", o.askStart())
	}()
}

// drop is the window given something else to show: an answer still to come
// is no longer wanted.
func (o *boardOpener) drop() { o.asks++ }
