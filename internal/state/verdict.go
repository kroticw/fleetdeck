package state

import (
	"sync"
	"time"
)

// BlockedSettle is how long a session must sit on a bare blocked flag — state or
// tempo "blocked", no words in Needs — before it counts as stalled. The flag is
// also what a session looks like for the length of one message delivery, and was
// seen to read as stalled twice in one hour on live sessions that were not
// (web/js/header.js, BLOCKED_SETTLE_MS, which this replaces).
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
