import Testing
@testable import FleetdeckCore

@MainActor @Test func completedActionsLeaveOnlyThePendingRequest() async {
    let tasks = PanelTasks()
    let (stream, continuation) = AsyncStream<Void>.makeStream()
    let pending = tasks.run { for await _ in stream {} }
    var completed = 0
    for _ in 0..<100 {
        let task = tasks.run { completed += 1 }
        await task.value
    }
    #expect(completed == 100)
    #expect(tasks.count == 1)
    continuation.finish()
    await pending.value
    #expect(tasks.count == 0)
}

@MainActor @Test func stoppingAPanelCancelsPendingActionsWithoutDroppingNewOnes() async {
    let tasks = PanelTasks()
    let previous = tasks.generation
    let (started, signal) = AsyncStream<Void>.makeStream()
    let (slow, release) = AsyncStream<Void>.makeStream()
    var results = [String]()
    let first = tasks.run {
        signal.finish()
        for await _ in slow {}
        if !Task.isCancelled { results.append("old") }
    }
    for await _ in started {}
    let immediate = tasks.run { results.append("not started") }
    tasks.cancelAll()
    #expect(tasks.count == 0)
    #expect(tasks.generation != previous)
    let (next, finish) = AsyncStream<Void>.makeStream()
    let current = tasks.run {
        for await _ in next {}
        results.append("new")
    }
    release.finish()
    await first.value
    await immediate.value
    #expect(first.isCancelled)
    #expect(tasks.count == 1)
    finish.finish()
    await current.value
    #expect(results == ["new"])
    #expect(tasks.count == 0)
}
