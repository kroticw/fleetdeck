import Foundation
import Testing
@testable import FleetdeckCore

// A trimmed /ws frame as internal/state.Snapshot marshals it: fields the client
// does not model must not break decoding.
let snapshotFrame = """
{
  "sessions": [
    {"short": "fed9a5b5", "name": "native spike", "label": "Spike", "state": "busy",
     "cwd": "/Users/x/fleetdeck", "lifecycle": "live", "dying": false, "pid": 42,
     "context": {"used": 1}, "silentFor": 1000},
    {"short": "00ca667c", "name": "", "state": "idle", "cwd": "/tmp",
     "needs": "permission to run make", "dying": true}
  ],
  "cards": [{"id": "T-1"}],
  "at": "2026-12-03T10:00:00Z"
}
"""

@Test func decodesSessionsAndIgnoresUnknownFields() throws {
    let snapshot = try Snapshot.decode(Data(snapshotFrame.utf8))
    #expect(snapshot.sessions.map(\.short) == ["fed9a5b5", "00ca667c"])
    #expect(snapshot.sessions[0].state == "busy")
    #expect(snapshot.sessions[1].needs == "permission to run make")
    #expect(snapshot.sessions[1].dying)
}

@Test func titlePrefersLabelThenNameThenShort() throws {
    let snapshot = try Snapshot.decode(Data(snapshotFrame.utf8))
    #expect(snapshot.sessions[0].title == "Spike")
    #expect(snapshot.sessions[1].title == "00ca667c")
}

@Test func decodesSnapshotWithNoSessions() throws {
    let snapshot = try Snapshot.decode(Data(#"{"sessions": null, "cards": []}"#.utf8))
    #expect(snapshot.sessions.isEmpty)
}

// Everything the session list reads, under the names internal/state marshals.
let listFrame = """
{
  "sessions": [
    {"short": "aa", "sessionId": "uuid-aa", "name": "worker", "label": "", "state": "blocked",
     "tempo": "active", "needs": "", "detail": "<agent-message from=\\"x\\">hi</agent-message>",
     "dying": false, "lifecycle": "stopped", "lastState": "done", "cwd": "/w", "repo": "opensource/fleetdeck",
     "cardPath": "/b/cards/T-1.md", "cardId": "T-1", "fleets": ["work"], "silentFor": 90000000000,
     "unansweredFor": 0, "inCall": {"tool": "Bash", "since": "2026-12-04T10:00:00Z"},
     "context": {"tokens": 50000, "window": 200000, "estimated": true}, "costUSD": 1.25,
     "waiting": "unknown", "stalled": true}
  ],
  "cards": [{"path": "/b/cards/T-2.md", "id": "T-2", "title": "Second", "body": ""}],
  "starting": [{"card": "/b/cards/T-2.md", "since": "2026-12-04T10:00:00Z"}],
  "domains": [{"name": "infra", "dir": "infra", "repos": ["infra/a"]}, {"name": "empty"}],
  "orchestratorSession": "oo", "fleet": "work", "fleets": ["work", "home"],
  "daemonError": "no daemon", "jobsError": "no store", "language": "ru", "theme": "dark", "glass": "glass"
}
"""

@Test func decodesEverythingTheListReads() throws {
    let snap = try Snapshot.decode(Data(listFrame.utf8))
    let s = try #require(snap.sessions.first)
    #expect(s.sessionId == "uuid-aa" && s.tempo == "active" && s.detail?.hasPrefix("<agent-message") == true)
    #expect(s.lifecycle == "stopped" && s.lastState == "done" && s.repo == "opensource/fleetdeck")
    #expect(s.cardPath == "/b/cards/T-1.md" && s.cardId == "T-1" && s.fleets == ["work"])
    #expect(s.silentFor == 90_000_000_000 && s.unansweredFor == 0 && s.inCall?.tool == "Bash")
    #expect(s.context?.tokens == 50000 && s.context?.window == 200000 && s.context?.estimated == true)
    #expect(s.costUSD == 1.25 && s.waiting == .unknown && s.stalled)
    #expect(snap.cards.map(\.id) == ["T-2"] && snap.cards[0].title == "Second")
    #expect(snap.starting.map(\.card) == ["/b/cards/T-2.md"])
    #expect(snap.domains.map(\.name) == ["infra", "empty"] && snap.domains[0].repos == ["infra/a"] && snap.domains[1].repos.isEmpty)
    #expect(snap.orchestratorSession == "oo" && snap.fleet == "work" && snap.fleets == ["work", "home"])
    #expect(snap.daemonError == "no daemon" && snap.jobsError == "no store" && snap.language == "ru")
}

// A verdict the panel did not send is unknown, never "no": nobody judged it.
@Test func aMissingVerdictIsUnknown() throws {
    let snap = try Snapshot.decode(Data(#"{"sessions": [{"short": "a"}]}"#.utf8))
    #expect(snap.sessions[0].waiting == .unknown)
    #expect(!snap.sessions[0].stalled)
    #expect(snap.cards.isEmpty && snap.starting.isEmpty && snap.domains.isEmpty && snap.fleets.isEmpty)
}
