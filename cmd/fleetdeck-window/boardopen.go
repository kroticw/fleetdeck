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

// The board is drawn natively (NativeBoard.swift) and reads the panel itself,
// so the window does not load the board's page. Until phase 4d it did: the
// page loaded under the native board and the frame came up on its word that
// it was a fleet's board (the layout report). Now an address that is a fleet's
// board -- "/?fleet=<name>" on the panel's origin, asked for by the screen, a
// switch of fleet, or a link on the start page -- is asked of the panel's API
// instead (askBoard), and the frame comes up on its answer. The start address,
// "/" naming no fleet, is asked of the panel the same way since phase 5b
// (askStart): a panel that is set up has its start screen drawn natively
// (startscreen_darwin.go), and one being set up answers 503 and has its page,
// the wizard, loaded. Every other page still loads in the board's web view.

// boardAnswer is what the panel said when asked for a fleet's board.
type boardAnswer int

const (
	// boardFound: the panel answered with the fleet's snapshot.
	boardFound boardAnswer = iota + 1
	// boardNone: something answered, with no board: a panel being set up (the
	// wizard is its page), a fleet it does not have, or something that is no
	// fleetdeck panel. The address is loaded as a page, as it is.
	boardNone
	// boardUnreachable: nothing answered in time. Asked again as a page that
	// did not load is (navscreen.go).
	boardUnreachable
	// startFound: asked for the start address, a panel that is set up
	// answered with its snapshot: the start screen comes up natively
	// (startscreen_darwin.go). A panel being set up answers 503, which is
	// boardNone: its page at that address is the wizard.
	startFound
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
	}
	return fmt.Sprintf("boardAnswer(%d)", int(a))
}

// boardAskTimeout is how long the panel has to answer for a board: under
// navSilentWait, so an ask that hangs is over before the screen asks again.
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

// askStart asks the panel at panelURL for its snapshot, the one the start
// screen reads (its first fleet's, every session tagged with the fleets
// claiming it): a panel that is set up answers with one, even before its first
// collect cycle; one being set up answers 503, and anything else that answers
// is no panel's start page either.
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

// wallPage is what the board's web view shows while a board is up: the
// ground the frame's glass samples, the wall the board's page drew under it
// (web/app.css, --wall), in the light or dark the app is drawn in; flat (--bg)
// in an opaque frame.
//
// shortcut: tinted with the default accent, not the panel's ui.accent; hand
// the bar model's accent in if the tint is missed.
func wallPage(mode glassMode) string {
	light := `radial-gradient(55% 55% at 10% 15%, color-mix(in srgb, #4f56d9 32%, transparent), transparent 70%), radial-gradient(45% 45% at 90% 8%, rgb(251 146 160 / 30%), transparent 70%), radial-gradient(55% 50% at 72% 100%, rgb(110 231 183 / 30%), transparent 70%), #e7e8ee`
	dark := `radial-gradient(55% 55% at 10% 15%, color-mix(in srgb, #8b93ff 42%, transparent), transparent 70%), radial-gradient(45% 45% at 90% 8%, rgb(168 85 247 / 28%), transparent 70%), radial-gradient(55% 50% at 72% 100%, rgb(56 189 248 / 22%), transparent 70%), #0a0b10`
	if mode == glassModeOpaque {
		light, dark = "#ececf1", "#0b0c10"
	}
	return `<!doctype html><html><head><meta charset="utf-8"><meta name="color-scheme" content="light dark"><title>fleetdeck</title><style>` +
		`html,body{height:100%;margin:0}body{background:` + light + `}` +
		`@media (prefers-color-scheme: dark){body{background:` + dark + `}}` +
		`</style></head><body></body></html>`
}

// boardOpener takes the board's web view to an address, on the UI thread: a
// fleet's board is asked of the panel, anything else navigated to.
type boardOpener struct {
	panelURL string
	// ask asks the panel for fleet's board, off the UI thread (askBoard).
	ask func(fleet string) (string, boardAnswer)
	// askStart asks the panel whether its start screen is to come up, off the
	// UI thread (askStart); nil loads the start address as a page.
	askStart func() boardAnswer
	// dispatch runs on the UI thread; navigate loads an address in the web view.
	dispatch func(func())
	navigate func(string)
	// answered is the panel's answer for target, on the UI thread, once any
	// address that had no board has been loaded.
	answered func(target, fleet string, a boardAnswer)
	// asks counts the asks: an answer to any but the last is not the one
	// wanted any more.
	asks int
	// through is a board's address the panel answered with no board for,
	// loaded as a page: the web view's navigation to it is let through once.
	through string
}

// open takes the web view to target: a fleet's board and the start screen are
// asked of the panel, anything else loaded.
func (o *boardOpener) open(target string) {
	o.asks++
	ask := o.asker(target)
	if ask == nil {
		o.navigate(target)
		return
	}
	n := o.asks
	go func() {
		defer panics.in("in the goroutine asking the panel for a board").guard()
		name, a := ask()
		o.dispatch(func() {
			if n != o.asks {
				return
			}
			if a == boardNone {
				o.through = target
				o.navigate(target)
			}
			o.answered(target, name, a)
		})
	}()
}

// asker is how target is asked of the panel: a fleet's board, or the start
// screen; nil for an address that is loaded as a page.
func (o *boardOpener) asker(target string) func() (string, boardAnswer) {
	if fleet, ok := boardFleet(o.panelURL, target); ok {
		return func() (string, boardAnswer) { return o.ask(fleet) }
	}
	if _, ok := startAddress(o.panelURL, target); ok && o.askStart != nil {
		return func() (string, boardAnswer) { return "", o.askStart() }
	}
	return nil
}

// drop is the web view given something else to show: an answer still to come
// is no longer wanted.
func (o *boardOpener) drop() { o.asks++ }

// takes says whether the web view's own navigation to target -- the wizard
// done -- is the opener's: a fleet's board or the start screen, other than the
// one let through. The caller opens it instead.
func (o *boardOpener) takes(target string) bool {
	if target == o.through {
		o.through = ""
		return false
	}
	return o.asker(target) != nil
}
