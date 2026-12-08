//go:build darwin

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestABoardIsAFleetsAddressOnThePanelsOrigin(t *testing.T) {
	const panel = "http://127.0.0.1:7777/"
	for target, want := range map[string]struct {
		fleet string
		ok    bool
	}{
		"http://127.0.0.1:7777/?fleet=work":             {"work", true},
		"http://127.0.0.1:7777/?fleet=home+life":        {"home life", true},
		"http://127.0.0.1:7777?fleet=work":              {"work", true},
		"http://127.0.0.1:7777/?fleet=":                 {"", true},
		"http://127.0.0.1:7777/?fleet=work#new":         {"work", true},
		"http://127.0.0.1:7777/":                        {},
		"http://127.0.0.1:7777/#new":                    {},
		"http://127.0.0.1:7777/setup.html?fleet=w":      {},
		"http://127.0.0.1:7778/?fleet=work":             {},
		"https://127.0.0.1:7777/?fleet=work":            {},
		"about:blank":                                   {},
		"https://github.com/kroticw/fleetdeck/?fleet=x": {},
	} {
		fleet, ok := boardFleet(panel, target)
		if fleet != want.fleet || ok != want.ok {
			t.Errorf("%s: %q %v, want %q %v", target, fleet, ok, want.fleet, want.ok)
		}
	}
	// The window opened on a fleet's page asks for the panel's other fleets too.
	if fleet, ok := boardFleet("http://127.0.0.1:7791/?fleet=stand", "http://127.0.0.1:7791/?fleet=other"); !ok || fleet != "other" {
		t.Fatalf("from a fleet's page: %q %v", fleet, ok)
	}
}

// The board is there when the panel's snapshot names its fleet; anything else
// that answers has none, and nothing answering is asked again.
func TestThePanelIsAskedForTheFleetsSnapshot(t *testing.T) {
	var asked []string
	status, body := http.StatusOK, `{"fleet":"work","sessions":[]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	ask := func(fleet string) (string, boardAnswer) {
		return askBoard(context.Background(), srv.Client(), srv.URL+"/?fleet=stand", fleet, 0)
	}
	if name, a := ask("work"); a != boardFound || name != "work" {
		t.Fatalf("a fleet's snapshot: %q %v", name, a)
	}
	// "" is the panel's first fleet, named by its answer.
	body = `{"fleet":"first"}`
	if name, a := ask(""); a != boardFound || name != "first" {
		t.Fatalf("no fleet named: %q %v", name, a)
	}
	if want := []string{"/api/snapshot?fleet=work", "/api/snapshot?fleet="}; strings.Join(asked, " ") != strings.Join(want, " ") {
		t.Fatalf("asked %q, want %q", asked, want)
	}
	for _, c := range []struct {
		status int
		body   string
	}{
		{http.StatusServiceUnavailable, `{"error":"this panel is not set up yet"}`},
		{http.StatusNotFound, `{"error":"no fleet \"x\""}`},
		{http.StatusOK, `<!doctype html><title>something else</title>`},
		{http.StatusOK, `{"sessions":[]}`},
	} {
		status, body = c.status, c.body
		if name, a := ask("work"); a != boardNone || name != "" {
			t.Errorf("%d %s: %q %v, want no board", c.status, c.body, name, a)
		}
	}
	srv.Close()
	if _, a := ask("work"); a != boardUnreachable {
		t.Fatalf("nothing answering: %v, want unreachable", a)
	}
}

// A panel just started answers with a snapshot of no fleet until its first
// collect cycle (state.ForFleet): that is asked again, for as long as settle,
// rather than taken for no board -- on the stand the window asked 24 ms after
// the panel answered and loaded the board's page instead.
func TestASnapshotOfNoFleetYetIsAskedAgain(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		if hits < 3 {
			_, _ = w.Write([]byte(`{"sessions":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"fleet":"stand"}`))
	}))
	defer srv.Close()
	if name, a := askBoard(context.Background(), srv.Client(), srv.URL, "stand", 2*time.Second); a != boardFound || name != "stand" {
		t.Fatalf("after %d asks: %q %v, want the fleet's board", hits, name, a)
	}
	// Still none once settle is over: then it is no board.
	hits = -1000
	start := time.Now()
	if _, a := askBoard(context.Background(), srv.Client(), srv.URL, "stand", 300*time.Millisecond); a != boardNone {
		t.Fatalf("never a fleet: %v, want no board", a)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("gave up after %v, want about settle", took)
	}
}

// opened is a boardOpener whose web view and UI thread are a record: the
// panel's answers come from answer, and wait waits for the one asked.
type opened struct {
	o         *boardOpener
	navigated []string
	answers   []string
	done      chan struct{}
}

func newOpened(answer func(fleet string) (string, boardAnswer)) *opened {
	r := &opened{done: make(chan struct{}, 8)}
	r.o = &boardOpener{
		panelURL: "http://127.0.0.1:7777/",
		ask:      answer,
		dispatch: func(f func()) { f(); r.done <- struct{}{} },
		navigate: func(u string) { r.navigated = append(r.navigated, u) },
		answered: func(target, fleet string, a boardAnswer) {
			r.answers = append(r.answers, target+" "+fleet+" "+a.String())
		},
	}
	return r
}

func (r *opened) wait(t *testing.T) {
	t.Helper()
	select {
	case <-r.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the panel's answer never reached the UI thread")
	}
}

func TestABoardIsAskedOfThePanelAndAnythingElseLoaded(t *testing.T) {
	r := newOpened(func(fleet string) (string, boardAnswer) { return fleet, boardFound })
	r.o.open("http://127.0.0.1:7777/")
	if len(r.navigated) != 1 || len(r.answers) != 0 {
		t.Fatalf("the start page: navigated %q, answers %q", r.navigated, r.answers)
	}
	r.o.open("http://127.0.0.1:7777/?fleet=work")
	r.wait(t)
	if len(r.navigated) != 1 || len(r.answers) != 1 || r.answers[0] != "http://127.0.0.1:7777/?fleet=work work the fleet's board" {
		t.Fatalf("a board: navigated %q, answers %q", r.navigated, r.answers)
	}
}

// A panel with no board for the address -- being set up, the wizard its page
// -- has the address loaded as a page, and the web view's own navigation to it
// let through once.
func TestAnAddressWithNoBoardIsLoadedAsAPage(t *testing.T) {
	const target = "http://127.0.0.1:7777/?fleet=stand"
	r := newOpened(func(string) (string, boardAnswer) { return "", boardNone })
	if !r.o.takes(target) {
		t.Fatal("a board's address from the page is not taken")
	}
	r.o.open(target)
	r.wait(t)
	if len(r.navigated) != 1 || r.navigated[0] != target || len(r.answers) != 1 {
		t.Fatalf("navigated %q, answers %q", r.navigated, r.answers)
	}
	if r.o.takes(target) {
		t.Fatal("the address let through was taken again")
	}
	if !r.o.takes(target) {
		t.Fatal("let through more than once")
	}
	if r.o.takes("http://127.0.0.1:7777/setup.html?fleet=stand") {
		t.Fatal("the wizard's own page was taken")
	}
}

// An answer to an ask the window has moved on from -- a page of its own put
// up, another address asked for -- is not taken.
func TestAnAnswerNoLongerWantedIsDropped(t *testing.T) {
	release := make(chan struct{})
	r := newOpened(func(fleet string) (string, boardAnswer) {
		<-release
		return fleet, boardFound
	})
	r.o.open("http://127.0.0.1:7777/?fleet=work")
	r.o.drop()
	close(release)
	r.wait(t)
	if len(r.answers) != 0 {
		t.Fatalf("answers after a drop: %q", r.answers)
	}
}

func TestTheWallFollowsTheAppearanceAndTheGlass(t *testing.T) {
	glass := wallPage(glassModeGlass)
	if !strings.Contains(glass, "radial-gradient") || !strings.Contains(glass, "prefers-color-scheme: dark") {
		t.Fatalf("the glass wall: %s", glass)
	}
	opaque := wallPage(glassModeOpaque)
	if strings.Contains(opaque, "radial-gradient") || !strings.Contains(opaque, "#0b0c10") || !strings.Contains(opaque, "#ececf1") {
		t.Fatalf("the opaque wall: %s", opaque)
	}
	if pageHeading(glass) != "" {
		t.Fatal("the wall has a heading: the log would name it a page of the window's")
	}
}
