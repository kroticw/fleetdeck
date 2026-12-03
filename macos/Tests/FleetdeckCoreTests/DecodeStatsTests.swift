import Testing
@testable import FleetdeckCore

@Test func decodeStatsAverageRecentSamples() {
    var stats = DecodeStats(window: 2)
    stats.record(milliseconds: 1, bytes: 100)
    stats.record(milliseconds: 3, bytes: 300)
    stats.record(milliseconds: 5, bytes: 500)
    #expect(stats.averageMilliseconds == 4)
    #expect(stats.lastBytes == 500)
}
