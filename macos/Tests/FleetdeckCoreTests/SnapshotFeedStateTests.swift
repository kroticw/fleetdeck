import Foundation
import Testing
@testable import FleetdeckCore

@MainActor
private final class Source {
    var outputs = [(apply: SnapshotPool.Apply, lost: SnapshotPool.Lost)]()
    var stops = [SnapshotPool.Stop]()
    private var pending = [@MainActor () -> Void]()
    func schedule(_ action: @escaping @MainActor () -> Void) { pending.append(action) }

    func deliverReplays() {
        let batch = pending
        pending.removeAll()
        for action in batch { action() }
    }

    var closed = 0
    var decodes = 0
    let url = URL(string: "ws://127.0.0.1:7777/ws?fleet=a&cards=heads")!

    func connect(_ url: URL, apply: @escaping SnapshotPool.Apply, lost: @escaping SnapshotPool.Lost) -> SnapshotPool.Stop {
        outputs.append((apply, lost))
        return { self.closed += 1 }
    }

    func send(_ text: String) throws {
        for output in outputs {
            decodes += 1
            output.apply(try Snapshot.decode(Data(text.utf8)))
        }
    }
}

@MainActor @Test func oneSnapshotStreamDecodesOnceAndDeliversEveryMessageToEveryPanel() throws {
    for count in [1, 4, 5] {
        let source = Source()
        let pool = SnapshotPool(connect: source.connect, schedule: source.schedule)
        var calls = Array(repeating: 0, count: count)
        let stops = (0..<count).map { i in
            pool.subscribe(source.url, apply: { _ in calls[i] += 1 }, lost: {})
        }
        #expect(source.outputs.count == 1)
        try source.send("{}")
        try source.send("{}")
        #expect(source.decodes == 2)
        #expect(calls.allSatisfy { $0 == 2 })
        stops[0]()
        #expect(source.closed == (count == 1 ? 1 : 0))
        try source.send("{}")
        #expect(calls[0] == 2)
        #expect(calls.dropFirst().allSatisfy { $0 == 3 })
        for stop in stops { stop() }
        #expect(source.closed == 1)
    }
}

@MainActor @Test func differentFleetsPortsAndCardShapesNeverShareASnapshot() {
    let source = Source()
    let pool = SnapshotPool(connect: source.connect, schedule: source.schedule)
    let urls = [source.url.absoluteString, "ws://127.0.0.1:7778/ws?fleet=a&cards=heads",
                "ws://127.0.0.1:7777/ws?fleet=b&cards=heads", "ws://127.0.0.1:7777/ws?fleet=a&cards=full"]
    var received = [Int]()
    let stops = urls.enumerated().map { i, url in
        pool.subscribe(URL(string: url)!, apply: { _ in received.append(i) }, lost: {})
    }
    #expect(source.outputs.count == urls.count)
    source.outputs.first?.apply(snapshot("{}"))
    #expect(received == [0])
    for stop in stops { stop() }
}

@MainActor @Test func anOldConnectionCannotDeliverAfterReopeningTheSameAddress() {
    let source = Source()
    let pool = SnapshotPool(connect: source.connect, schedule: source.schedule)
    var calls = 0
    let stop = pool.subscribe(source.url, apply: { _ in calls += 1 }, lost: { calls += 1 })
    stop()
    let next = pool.subscribe(source.url, apply: { _ in calls += 1 }, lost: {})
    source.outputs.first?.apply(snapshot("{}"))
    source.outputs.first?.lost()
    #expect(calls == 0)
    source.outputs.last?.apply(snapshot("{}"))
    #expect(calls == 1)
    next()
}

@MainActor @Test func replayWaitsForSetupAndCannotOvertakeAFreshSnapshot() throws {
    let source = Source()
    let pool = SnapshotPool(connect: source.connect, schedule: source.schedule)
    let first = pool.subscribe(source.url, apply: { _ in }, lost: {})
    try source.send(#"{"language":"ru"}"#)
    var replay = [String]()
    let second = pool.subscribe(source.url, apply: { replay.append($0.language ?? "") }, lost: {})
    let removed = pool.subscribe(source.url, apply: { _ in Issue.record("delivered after stop") }, lost: {})
    removed()
    #expect(replay.isEmpty)
    source.deliverReplays()
    #expect(replay == ["ru"])
    var late = [String]()
    let third = pool.subscribe(source.url, apply: { late.append($0.language ?? "") }, lost: {})
    try source.send(#"{"language":"en"}"#)
    source.deliverReplays()
    #expect(late == ["en"])
    #expect(replay == ["ru", "en"])
    first()
    second()
    third()
}

@MainActor @Test func aDisconnectForgetsTheReplayButKeepsSubscriptions() throws {
    let source = Source()
    let pool = SnapshotPool(connect: source.connect, schedule: source.schedule)
    var losses = 0
    var late = 0
    let first = pool.subscribe(source.url, apply: { _ in }, lost: { losses += 1 })
    try source.send("{}")
    let second = pool.subscribe(source.url, apply: { _ in late += 1 }, lost: { losses += 1 })
    source.outputs[0].lost()
    let third = pool.subscribe(source.url, apply: { _ in late += 1 }, lost: {})
    source.deliverReplays()
    #expect(late == 0)
    #expect(losses == 2)
    try source.send("{}")
    #expect(late == 2)
    #expect(source.outputs.count == 1)
    first()
    second()
    third()
}

@MainActor @Test func closingAllPanelsFromACallbackSkipsTheRemainingListeners() throws {
    let source = Source()
    let pool = SnapshotPool(connect: source.connect, schedule: source.schedule)
    var calls = 0
    for _ in 0..<4 {
        source.stops.append(pool.subscribe(source.url, apply: { _ in
            calls += 1
            for stop in source.stops { stop() }
        }, lost: {}))
    }
    try source.send("{}")
    #expect(calls == 1)
    #expect(source.closed == 1)
}
