package state

import (
	"sync"
	"time"
)

// BlockedSettle is how long a session must sit on a bare blocked flag — state or
// tempo "blocked", no words in Needs — before it counts as stalled. It was
// web/js/header.js's BLOCKED_SETTLE_MS, and the reasoning moved with it:
//
// A bare blocked flag (state or tempo, needs empty) is genuinely ambiguous,
// not just briefly noisy: it covers both a message still mid-delivery
// (transient, clears on its own) and a session truly parked waiting on a
// person (real, does not clear). Dropping either signal to "fix" the
// transient case would silently reintroduce the other: this project already
// caught and fixed the under-reporting side once -- see
// internal/daemon/client_test.go's "e4fa5037" fixture record, an hour-long
// real stall with this exact flag shape (tempo=active, state=blocked) -- and
// under-reporting is the worse of the two failures (it hides someone
// genuinely waiting), so the threshold has to sit clearly above the
// transient case without crowding the real one.
//
// What this threshold measures changed once, and the number did not. It used
// to be the age of the flag itself, counted from the tracker's first sight of
// it; state, however, sticks. A session observed live on 2026-09-12 (fleet
// session 512ed1ad) held state=blocked through 55% of a sampling window while
// writing to its transcript every few seconds, and the badge stayed lit
// through all of it, because the clock had run out during an earlier, real
// stall and the sticky flag never let it restart. So the threshold is now
// measured against silentFor -- how long ago the session last said anything
// in its transcript, the one value in the snapshot that is a measurement rather
// than a flag. "Has been silent continuously for T" is simply silentFor >= T,
// with no clock of our own to accumulate and nothing to reset: a single line
// the session writes itself is the reset. A line someone else writes there --
// a message sent to it -- is not, since 2026-09-13 (internal/transcript.Voice).
//
// The number, 10 minutes, is measured rather than reasoned. Every transcript
// on this machine over the 30 days to 2026-09-12 (103 files, 98 665 gaps
// between consecutive writes while the session was working rather than
// waiting on a person) puts a live session's silence at p99 = 55s,
// p99.9 = 5.5m, p99.99 = 17.8m, longest 34.9m. Ten minutes therefore sits at
// roughly twice the p99.9 knee: 42 of those 98 665 gaps reach it, about 1.4 a
// day across the whole fleet, and each still needs a stuck blocked flag
// alongside it to light anything. The step up to 15 minutes was measured too
// and rejected: it removes about one false badge a day and delays every one
// of the ~10 real stalls a day by a further five minutes. The attested real
// case (e4fa5037, roughly an hour) clears any of these by a wide margin.
const BlockedSettle = 10 * time.Minute

// StalledTracker judges every session of a snapshot: the waiting verdict, and
// whether it counts as stalled now. A stall the daemon names in Needs counts at
// once; a bare blocked flag counts once it has been silent for BlockedSettle,
// measured by SilentFor when there is a measurement and otherwise by how long the
// flag has been seen, which is the one thing the tracker remembers between
// snapshots. The zero value is ready to use and safe for concurrent use.
type StalledTracker struct {
	mu    sync.Mutex
	since map[string]time.Time
}

// Judge fills WaitingVerdict and StalledNow on every view, at now.
func (t *StalledTracker) Judge(views []SessionView, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.since == nil {
		t.since = map[string]time.Time{}
	}
	timed := map[string]bool{}
	for i := range views {
		v := &views[i]
		v.WaitingVerdict = v.Waiting().String()
		v.StalledNow = false
		if !v.Stalled() {
			continue
		}
		if v.Needs != nil && *v.Needs != "" {
			v.StalledNow = true
			continue
		}
		if v.SilentFor > 0 {
			v.StalledNow = v.SilentFor >= BlockedSettle
			continue
		}
		key := v.Short
		if key == "" {
			key = v.SessionID
		}
		timed[key] = true
		first, seen := t.since[key]
		if !seen {
			first = now
			t.since[key] = now
		}
		v.StalledNow = now.Sub(first) >= BlockedSettle
	}
	// A session no longer timed by its flag's age — resolved, gone, carrying
	// words now, or measurable — starts a fresh clock if it comes back to it.
	for key := range t.since {
		if !timed[key] {
			delete(t.since, key)
		}
	}
}
