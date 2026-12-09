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

// opened is a boardOpener whose UI thread is a record: the panel's answers
// come from answer and start, and wait waits for the one asked.
type opened struct {
	o       *boardOpener
	answers []string
	done    chan struct{}
}

func newOpened(answer func(fleet string) (string, boardAnswer), start boardAnswer) *opened {
	r := &opened{done: make(chan struct{}, 8)}
	r.o = &boardOpener{
		panelURL: "http://127.0.0.1:7777/",
		ask:      answer,
		askStart: func() boardAnswer { return start },
		dispatch: func(f func()) { f(); r.done <- struct{}{} },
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

func (r *opened) last() string { return r.answers[len(r.answers)-1] }

// Every address is asked of the panel, or, the wizard's, answered at once:
// there is no page to load.
func TestEveryAddressIsAskedOfThePanel(t *testing.T) {
	r := newOpened(func(fleet string) (string, boardAnswer) { return fleet, boardFound }, startFound)
	for _, c := range []struct{ target, want string }{
		{"http://127.0.0.1:7777/?fleet=work", "http://127.0.0.1:7777/?fleet=work work the fleet's board"},
		{"http://127.0.0.1:7777/", "http://127.0.0.1:7777/  the start screen"},
		{"http://127.0.0.1:7777/#new", "http://127.0.0.1:7777/#new  the start screen"},
		// Any other address on the panel is its start.
		{"http://127.0.0.1:7777/index.html", "http://127.0.0.1:7777/index.html  the start screen"},
		{"http://127.0.0.1:7777/setup.html?fleet=work", "http://127.0.0.1:7777/setup.html?fleet=work work the wizard"},
		{"http://127.0.0.1:7777/setup.html", "http://127.0.0.1:7777/setup.html  the wizard"},
	} {
		r.o.open(c.target)
		r.wait(t)
		if r.last() != c.want {
			t.Errorf("%s: %q, want %q", c.target, r.last(), c.want)
		}
	}
}

// A panel being set up answers 503 for its start: the wizard comes up there.
func TestAPanelBeingSetUpHasTheWizardAtItsStart(t *testing.T) {
	r := newOpened(func(string) (string, boardAnswer) { return "", boardNone }, wizardFound)
	r.o.open("http://127.0.0.1:7777/")
	r.wait(t)
	if r.last() != "http://127.0.0.1:7777/  the wizard" {
		t.Fatalf("answers %q", r.answers)
	}
}

// A fleet the panel does not have falls back to its start screen, asked at the
// start address.
func TestAFleetThePanelDoesNotHaveIsItsStartScreen(t *testing.T) {
	r := newOpened(func(string) (string, boardAnswer) { return "", boardNone }, startFound)
	r.o.open("http://127.0.0.1:7777/?fleet=gone")
	r.wait(t)
	if r.last() != "http://127.0.0.1:7777/  the start screen" {
		t.Fatalf("answers %q", r.answers)
	}
	// Nothing answering for the fleet is said so, not taken for its start.
	r = newOpened(func(string) (string, boardAnswer) { return "", boardUnreachable }, startFound)
	r.o.open("http://127.0.0.1:7777/?fleet=work")
	r.wait(t)
	if r.last() != "http://127.0.0.1:7777/?fleet=work  nothing" {
		t.Fatalf("answers %q", r.answers)
	}
}

// An answer to an ask the window has moved on from -- a page of its own put
// up, another address asked for -- is not taken.
func TestAnAnswerNoLongerWantedIsDropped(t *testing.T) {
	release := make(chan struct{})
	r := newOpened(func(fleet string) (string, boardAnswer) {
		<-release
		return fleet, boardFound
	}, startFound)
	r.o.open("http://127.0.0.1:7777/?fleet=work")
	r.o.drop()
	close(release)
	r.wait(t)
	if len(r.answers) != 0 {
		t.Fatalf("answers after a drop: %q", r.answers)
	}
}

func TestTheStartAddressIsSlashNamingNoFleetOnThePanelsOrigin(t *testing.T) {
	const panel = "http://127.0.0.1:7777/"
	for target, want := range map[string]struct{ openNew, ok bool }{
		"http://127.0.0.1:7777/":               {false, true},
		"http://127.0.0.1:7777":                {false, true},
		"http://127.0.0.1:7777/#new":           {true, true},
		"http://127.0.0.1:7777/#other":         {false, true},
		"http://127.0.0.1:7777/?fleet=":        {},
		"http://127.0.0.1:7777/?fleet=work":    {},
		"http://127.0.0.1:7777/setup.html":     {},
		"http://127.0.0.1:7778/":               {},
		"https://127.0.0.1:7777/":              {},
		"about:blank":                          {},
		"https://github.com/kroticw/fleetdeck": {},
	} {
		openNew, ok := startAddress(panel, target)
		if openNew != want.openNew || ok != want.ok {
			t.Errorf("%s: %v %v, want %v %v", target, openNew, ok, want.openNew, want.ok)
		}
	}
}

func TestTheWizardIsSetupHTMLOnThePanelsOrigin(t *testing.T) {
	const panel = "http://127.0.0.1:7777/?fleet=stand"
	for target, want := range map[string]struct {
		fleet string
		ok    bool
	}{
		"http://127.0.0.1:7777/setup.html":                {"", true},
		"http://127.0.0.1:7777/setup.html?fleet=work":     {"work", true},
		"http://127.0.0.1:7777/setup.html?fleet=a%20b":    {"a b", true},
		"http://127.0.0.1:7777/":                          {},
		"http://127.0.0.1:7777/?fleet=work":               {},
		"http://127.0.0.1:7778/setup.html":                {},
		"https://example.com/setup.html":                  {},
		"http://127.0.0.1:7777/js/setup.js":               {},
		"http://127.0.0.1:7777/setup.html/../?fleet=work": {},
	} {
		fleet, ok := wizardAddress(panel, target)
		if fleet != want.fleet || ok != want.ok {
			t.Errorf("%s: %q %v, want %q %v", target, fleet, ok, want.fleet, want.ok)
		}
	}
	if got := startOf("http://127.0.0.1:7777/?fleet=stand#x"); got != "http://127.0.0.1:7777/" {
		t.Fatalf("the start of a fleet's address: %s", got)
	}
}

// A panel that is set up answers its snapshot, and the start screen comes up;
// one being set up answers 503, and the wizard does.
func TestThePanelIsAskedWhetherItsStartScreenComesUp(t *testing.T) {
	var asked []string
	status, body := http.StatusOK, `{"sessions":[]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	ask := func() boardAnswer { return askStart(context.Background(), srv.Client(), srv.URL+"/#new") }
	// A snapshot of no fleet yet is a panel just started: still its start screen.
	if a := ask(); a != startFound {
		t.Fatalf("a snapshot: %v", a)
	}
	if strings.Join(asked, " ") != "/api/snapshot" {
		t.Fatalf("asked %q", asked)
	}
	status, body = http.StatusServiceUnavailable, `{"error":"this panel is not set up yet"}`
	if a := ask(); a != wizardFound {
		t.Fatalf("a panel being set up: %v, want the wizard", a)
	}
	status, body = http.StatusOK, `<!doctype html><title>something else</title>`
	if a := ask(); a != boardNone {
		t.Errorf("something else: %v, want no start screen", a)
	}
	srv.Close()
	if a := ask(); a != boardUnreachable {
		t.Fatalf("nothing answering: %v", a)
	}
}
