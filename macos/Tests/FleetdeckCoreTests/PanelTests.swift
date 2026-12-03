import Testing
@testable import FleetdeckCore

// Mirrors panelArgs in cmd/fleetdeck-window/owner.go: the panel refuses to run
// unless its parent is the owner it was given.
@Test func panelArgumentsNameOwnerAndPort() {
    #expect(Panel.arguments(ownerPID: 4242, port: 7779) == ["--owner-pid", "4242", "--port", "7779"])
}

@Test func decodeStatsAverageRecentSamples() {
    var stats = DecodeStats(window: 2)
    stats.record(milliseconds: 1, bytes: 100)
    stats.record(milliseconds: 3, bytes: 300)
    stats.record(milliseconds: 5, bytes: 500)
    #expect(stats.averageMilliseconds == 4)
    #expect(stats.lastBytes == 500)
}
