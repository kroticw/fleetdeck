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
