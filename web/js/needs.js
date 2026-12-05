// Whether a session is waiting for a person, or stalled.
//
// The panel judges both on every snapshot (internal/state, StalledTracker) and
// sends the verdicts with each session: `waiting` is "yes", "no" or "unknown",
// `stalled` is true once the session counts as stalled. This file only reads
// them. It used to restate the rules themselves, a copy of Go that had to be
// re-synchronised by hand; a native client would have made a third. See
// docs/protocol/daemon-control-socket.md section 5 for the rules.

// The three answers `waiting` can give, mirroring daemon.Verdict in Go. Strings rather
// than booleans-plus-null on purpose: every one of them is truthy, so a call site that
// forgets to compare gets an obvious bug on its first render rather than a quiet one
// where "no" reads as yes.
export const WAITING_YES = "yes";
export const WAITING_NO = "no";
export const WAITING_UNKNOWN = "unknown";

// waiting: does a person have to answer before this session can move -- yes, no, or
// "nobody can tell"? A session the panel sent no verdict for is unknown, never no:
// announcing "not waiting" about a session nobody judged is the one error here that
// never gets corrected.
export function waiting(s) {
  return s.waiting === WAITING_YES || s.waiting === WAITING_NO ? s.waiting : WAITING_UNKNOWN;
}

// How long a session may owe its next move, saying nothing, before the daemon's "no
// question outstanding" stops counting as an answer. Copied from state.UnansweredLimit,
// where the measurement behind the number is written up;
// internal/state/unanswered_browser_test.go reads this line and fails if the two differ.
export const UNANSWERED_LIMIT_MS = 16 * 60 * 1000;

// unansweredFor crosses the wire as a Go time.Duration, in nanoseconds.
const NS_PER_MS = 1e6;

// isLeftUnanswered: the session has owed its next move and said nothing for at least
// UNANSWERED_LIMIT_MS. It does not decide the verdict -- the panel did -- it only tells
// a row which words to put on an "unknown": left unanswered, or never reported.
export function isLeftUnanswered(s) {
  return s.unansweredFor > 0 && s.unansweredFor / NS_PER_MS >= UNANSWERED_LIMIT_MS;
}

// isWaiting is `waiting` narrowed to a plain predicate: true only for a definite yes.
// An unknown session must not be counted among those a person has to answer, and must
// not be counted as answered either, which is what isWaitingUnknown is for.
export function isWaiting(s) {
  return waiting(s) === WAITING_YES;
}

export function isWaitingUnknown(s) {
  return waiting(s) === WAITING_UNKNOWN;
}

// isStalled: the panel counts the session as stalled now -- stopped for a reason no
// answer fixes, or on a bare blocked flag that has settled.
export function isStalled(s) {
  return s.stalled === true;
}
