import Foundation
import SwiftTerm
import Testing
@testable import FleetdeckCore

private final class ReplayDelegate: TerminalDelegate, Sendable {
    func send(source: Terminal, data: ArraySlice<UInt8>) {}
}

private let replayDirectory = ProcessInfo.processInfo.environment["FLEETDECK_REPLAY_DIR"]

private func record(_ scenario: String, _ sample: () throws -> Int) rethrows {
    var times = [UInt64]()
    var checksum = 0
    for i in 0..<110 {
        let start = DispatchTime.now().uptimeNanoseconds
        checksum &+= try sample()
        if i >= 10 { times.append(DispatchTime.now().uptimeNanoseconds - start) }
    }
    let sorted = times.sorted()
    print("replay \(scenario) n=\(times.count) p50_ns=\(sorted[49]) p95_ns=\(sorted[94]) checksum=\(checksum) raw_ns=\(times)")
}

// Consume the same wire representation that the Go server benchmark produces.
@Test(.enabled(if: replayDirectory != nil))
func replayBoardModels() throws {
    let dir = URL(fileURLWithPath: try #require(replayDirectory))
    for (name, count, live) in [("regular", 312, 2), ("large", 1000, 10)] {
        let data = try Data(contentsOf: dir.appendingPathComponent(name + ".json"))
        var snap = try Snapshot.decode(data)
        #expect(snap.cards.count == count)
        #expect(snap.sessions.count == 91)
        #expect(snap.sessions.filter { $0.lifecycle == "live" }.count == live)
        #expect(snap.cards.allSatisfy { $0.body.isEmpty && $0.links == ["design"] })
        try record("\(name).decode") { try Snapshot.decode(data).cards.count }

        var model = BoardState()
        let now = Date(timeIntervalSince1970: 1_700_000_000)
        func column(_ stage: String, folded: Set<String> = []) throws -> BoardColumn {
            guard case .columns(let columns) = model.view(snap, folded: folded, now: now) else {
                throw Refusal("fixture board failed")
            }
            return try #require(columns.first { $0.stage == stage })
        }
        let done = try column("done")
        let expectedRecent = snap.cards.prefix(15).reversed().map(\.id)
        #expect(done.recent.map(\.number) == expectedRecent)
        #expect(done.older.count == count - 32 - 15)
        #expect(!done.olderExpanded)
        #expect(try column("done", folded: ["done"]).folded)
        try record("\(name).board") { try column("done", folded: ["done"]).count }
        let old = try #require(done.older.first)
        model.query = try #require(old.number)
        let match = try column("done", folded: ["done"])
        #expect(!match.folded && match.olderExpanded && match.older.first?.path == old.path)
        model.query = ""
        #expect(try column("done", folded: ["done"]).folded)

        let active = try #require(snap.cards.firstIndex { $0.stage == "active" })
        let path = try #require(snap.cards[active].path)
        #expect(CardsHistory.key(snap, short: try #require(snap.cards[active].session)).contains(path))
        model.begin(path: path, to: "review", kind: .move, now: now)
        #expect(try column("review").tiles.contains { $0.path == path })
        snap.cards[active].stage = "review"
        model.answered(path: path, drawn: "review", now: now)
        #expect(try column("review").tiles.first { $0.path == path }?.status == nil)
    }
}

@Test func replayTerminalStream() {
    let delegate = ReplayDelegate()
    for (cols, rows) in [(80, 24), (120, 40), (180, 60)] {
        let terminal = Terminal(delegate: delegate, options: TerminalOptions(cols: cols, rows: rows, convertEol: true))
        var reports = 0
        var wheel = WheelFollower()
        var bytes = 0
        for i in 0..<100 {
            let frame = Array("\u{1b}[1;1H\u{1b}[2Kframe \(i)\r\noutput • echo \(i)".utf8)
            terminal.terminalLock.withLock { terminal.feed(buffer: frame[...]) }
            bytes += frame.count
            reports += wheel.take(delta: 7, mode: .pixel, cellHeight: 14, rows: rows)
        }
        let screen = terminal.contentSnapshot(region: .viewport)
        #expect(screen.rows.count == rows)
        #expect(screen.rows[0].text.hasPrefix("frame 99"))
        #expect(screen.rows[1].text.hasPrefix("output • echo 99"))
        #expect(reports == 50)
        if replayDirectory != nil {
            print("replay \(cols)x\(rows) batches=100 bytes=\(bytes) wheel=\(reports)")
            record("\(cols)x\(rows).viewport") { terminal.contentSnapshot(region: .viewport).rows.count }
            record("\(cols)x\(rows).input") { terminal.inputStateSnapshot().mouseMode == .off ? 1 : 0 }
        }
    }
}
