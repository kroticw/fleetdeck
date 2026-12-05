package state

import (
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/daemon"
)

func needs(s string) *string { return &s }

func view(short string, mod func(*SessionView)) SessionView {
	v := SessionView{Session: daemon.Session{Short: short}}
	mod(&v)
	return v
}

// The snapshot carries the waiting verdict the views already compute, as the
// words web/js/needs.js used to work out for itself.
func TestJudgeCarriesTheWaitingVerdict(t *testing.T) {
	views := []SessionView{
		view("a", func(v *SessionView) { v.Needs = needs("approve the edit") }),
		view("b", func(v *SessionView) { v.Needs = needs("") }),
		view("c", func(*SessionView) {}),
		view("d", func(v *SessionView) { v.Needs = needs(""); v.UnansweredFor = UnansweredLimit }),
	}
	var tr StalledTracker
	tr.Judge(views, time.Unix(0, 0))
	for i, want := range []string{"yes", "no", "unknown", "unknown"} {
		if views[i].WaitingVerdict != want {
			t.Errorf("%s: waiting = %q, want %q", views[i].Short, views[i].WaitingVerdict, want)
		}
	}
}

// A stall the daemon names is a stall at once.
func TestAStallTheDaemonNamesIsStalledAtOnce(t *testing.T) {
	views := []SessionView{view("a", func(v *SessionView) { v.Needs = needs("usage limit reached until 5pm") })}
	var tr StalledTracker
	tr.Judge(views, time.Unix(0, 0))
	if !views[0].StalledNow {
		t.Fatal("a needs-based stall was not counted at once")
	}
}

// A blocked flag with no words is what a session looks like for the length of
// one message delivery: it counts only once the session has been silent for
// BlockedSettle, measured by silentFor when there is one.
func TestABlockedFlagCountsOnlyAfterItsSilenceSettles(t *testing.T) {
	short := view("a", func(v *SessionView) { v.State = "blocked"; v.SilentFor = BlockedSettle - time.Second })
	long := view("b", func(v *SessionView) { v.State = "blocked"; v.SilentFor = BlockedSettle })
	views := []SessionView{short, long}
	var tr StalledTracker
	tr.Judge(views, time.Unix(0, 0))
	if views[0].StalledNow {
		t.Error("a blocked flag silent less than BlockedSettle was counted as stalled")
	}
	if !views[1].StalledNow {
		t.Error("a blocked flag silent for BlockedSettle was not counted as stalled")
	}
}

// With no silence measured, the flag's own age decides, held across calls, and
// a session that leaves the flag starts afresh when it comes back to it.
func TestAnUnmeasuredBlockedFlagIsTimedFromWhenItWasFirstSeen(t *testing.T) {
	blocked := func() []SessionView {
		return []SessionView{view("a", func(v *SessionView) { v.Tempo = "blocked" })}
	}
	start := time.Unix(1000, 0)
	var tr StalledTracker
	views := blocked()
	tr.Judge(views, start)
	if views[0].StalledNow {
		t.Fatal("a blocked flag first seen now was counted as stalled")
	}
	views = blocked()
	tr.Judge(views, start.Add(BlockedSettle))
	if !views[0].StalledNow {
		t.Fatal("a blocked flag seen for BlockedSettle was not counted as stalled")
	}
	tr.Judge([]SessionView{view("a", func(*SessionView) {})}, start.Add(BlockedSettle+time.Second))
	views = blocked()
	tr.Judge(views, start.Add(BlockedSettle+2*time.Second))
	if views[0].StalledNow {
		t.Fatal("a session back on the flag kept the clock of its earlier stall")
	}
}

// A dying session needs nobody: never waiting, never stalled.
func TestADyingSessionIsNeitherWaitingNorStalled(t *testing.T) {
	views := []SessionView{view("a", func(v *SessionView) { v.Dying = true; v.Needs = needs("approve"); v.State = "blocked" })}
	var tr StalledTracker
	tr.Judge(views, time.Unix(0, 0))
	if views[0].WaitingVerdict != "no" || views[0].StalledNow {
		t.Fatalf("dying: waiting %q, stalled %v; want no, false", views[0].WaitingVerdict, views[0].StalledNow)
	}
}
