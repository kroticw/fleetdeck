//go:build darwin

package main

import (
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/supervisor"
)

// An ask is a request, not a screen. On 2026-09-14 the window took the panel's
// first answer for its page being shown, and the update restarted that panel a
// moment later, while the page was still loading. Since phase 5c the window
// loads no page: it asks the panel's API for what it shows (boardopen.go), and
// a screen is up only once the panel answers for it. Until it has, the window
// asks again.

// screenClock is a screen's time, moved by hand.
type screenClock struct{ t time.Time }

func (c *screenClock) now() time.Time { return c.t }

func newScreen(takingOver bool) (*screen, *screenClock) {
	c := &screenClock{t: time.Date(2026, 9, 14, 10, 51, 44, 0, time.UTC)}
	return &screen{url: testURL, logPath: "/log", takingOver: takingOver, now: c.now}, c
}

// The new window of an update does not ask the panel while the handover is
// still restarting it: the answer would be cut off under it. It asks once,
// when the handover is done.
func TestTheNewWindowAsksThePanelOnlyOnceTheHandoverIsDone(t *testing.T) {
	s, _ := newScreen(true)
	for _, e := range []supervisor.Event{
		{State: supervisor.Starting, PID: 7439},
		{State: supervisor.Answering, Ours: true, PID: 7439},
		{State: supervisor.Starting, PID: 7449},
		{State: supervisor.Answering, Ours: true, PID: 7449},
	} {
		if ask, _ := s.on(e); ask {
			t.Fatalf("on(%s) asked the panel during the handover", e.State)
		}
	}
	if !s.handedOver() || !s.asked || s.tries != 1 {
		t.Fatalf("the handover done: asked %v, tries %d; want one ask", s.asked, s.tries)
	}
}

func TestTheNewWindowAsksWhenThePanelAnswersAfterTheHandoverIsDone(t *testing.T) {
	s, _ := newScreen(true)
	s.on(supervisor.Event{State: supervisor.Starting, PID: 1})
	if s.handedOver() {
		t.Fatal("asked with no panel answering")
	}
	if ask, _ := s.on(supervisor.Event{State: supervisor.Answering, Ours: true, PID: 1}); !ask {
		t.Fatal("a panel answering after the handover is not asked")
	}
}

func TestTheHandoverPageIsNotPutUpAgainForTheSecondStart(t *testing.T) {
	s, _ := newScreen(true)
	if _, page := s.on(supervisor.Event{State: supervisor.Starting, PID: 1}); page.String() != ownTakingOver {
		t.Fatalf("first start: %q, want the handover page", page)
	}
	if _, page := s.on(supervisor.Event{State: supervisor.Starting, PID: 2}); page != nil {
		t.Fatalf("second start: %q, want the page left up", page)
	}
}

// Nothing answering an ask is asked again, askTries in a row, and then said:
// the page names the address and how long the window waited from the first
// ask, and its button asks afresh.
func TestAnUnansweredAskIsAskedAgainAndThenSaidSo(t *testing.T) {
	s, c := newScreen(false)
	s.goTo(testURL + "?fleet=work")
	for try := 1; try < askTries; try++ {
		c.t = c.t.Add(time.Second)
		if again, page := s.boardUnanswered(); !again || page != nil {
			t.Fatalf("try %d unanswered: again %v, page %q; want to ask again", try, again, page)
		}
		s.ask()
	}
	c.t = c.t.Add(time.Second)
	again, page := s.boardUnanswered()
	if again || page.String() != ownNotLoaded {
		t.Fatalf("the last try unanswered: again %v, page %q; want the page", again, page)
	}
	if page.URL != testURL+"?fleet=work" || page.WaitedMs != int64(askTries)*1000 {
		t.Fatalf("the page names %s after %d ms", page.URL, page.WaitedMs)
	}
	if s.asked {
		t.Fatal("still asking once the page is up")
	}
	// A late answer of nothing, the page up, changes nothing.
	if again, page := s.boardUnanswered(); again || page != nil {
		t.Fatalf("over the page: again %v, page %q", again, page)
	}
	s.reopen()
	if !s.asked || s.tries != 1 {
		t.Fatalf("the button: asked %v, tries %d; want a first try", s.asked, s.tries)
	}
}

// An answered ask is a screen up: the keeper's next word about the same panel
// asks for nothing, and a restart after a crash covers nothing -- the native
// surfaces say they are offline and reconnect by themselves.
func TestAScreenUpIsLeftAloneWhenThePanelRestarts(t *testing.T) {
	s, _ := newScreen(false)
	s.on(supervisor.Event{State: supervisor.Answering})
	s.boardShown(testURL + "?fleet=work")
	if ask, page := s.on(supervisor.Event{State: supervisor.Answering, Ours: true}); ask || page != nil {
		t.Fatalf("answering again: %v, %q", ask, page)
	}
	if ask, page := s.on(supervisor.Event{State: supervisor.Starting, PID: 3}); ask || page != nil {
		t.Fatalf("a restart: %v, %q", ask, page)
	}
	if s.target() != testURL+"?fleet=work" {
		t.Fatalf("asks next at %s, want where it was answered", s.target())
	}
}

// Asked and not yet answered when the panel restarts, it is asked again.
func TestAnAskNotYetAnsweredIsAskedAgainWhenThePanelAnswersAgain(t *testing.T) {
	s, _ := newScreen(false)
	s.on(supervisor.Event{State: supervisor.Answering})
	s.on(supervisor.Event{State: supervisor.Starting, PID: 4})
	if ask, _ := s.on(supervisor.Event{State: supervisor.Answering, Ours: true}); !ask || s.tries != 1 {
		t.Fatalf("answering again: asked %v, tries %d", ask, s.tries)
	}
}
