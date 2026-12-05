package main

import "testing"

// Every snapshot carries each session's waiting verdict and whether it counts as
// stalled, judged by the panel (state.StalledTracker), so the clients draw one
// verdict instead of restating the rules each.
func TestCollectJudgesEverySession(t *testing.T) {
	writeJobStore(t, map[string]string{})
	snap := collectWith(t, t.TempDir(),
		`{"short":"wait1234","state":"working","needs":"approve the edit"},`+
			`{"short":"stal1234","state":"blocked","needs":"usage limit reached"},`+
			`{"short":"idle1234","state":"idle","needs":""}`,
	)
	for short, want := range map[string]struct {
		waiting string
		stalled bool
	}{
		"wait1234": {"yes", false},
		"stal1234": {"no", true},
		"idle1234": {"no", false},
	} {
		s := sessionByShort(t, snap, short)
		if s.WaitingVerdict != want.waiting || s.StalledNow != want.stalled {
			t.Errorf("%s: waiting %q, stalled %v; want %q, %v", short, s.WaitingVerdict, s.StalledNow, want.waiting, want.stalled)
		}
	}
}
