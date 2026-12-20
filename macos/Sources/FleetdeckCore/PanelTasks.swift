/// A panel owns only unfinished work. All registration and completion
/// happens on the main actor, so even immediate work is registered first.
@MainActor
package final class PanelTasks {
    private var tasks = [Int: Task<Void, Never>]()
    private var last = 0
    var count: Int { tasks.count }

    /// Rejects callbacks scheduled outside the originating task after a stop.
    package private(set) var generation = 0

    package init() {}

    @discardableResult
    package func run(_ work: @escaping @MainActor () async -> Void) -> Task<Void, Never> {
        last += 1
        let id = last
        let task = Task { @MainActor [weak self] in
            defer { self?.tasks[id] = nil }
            guard !Task.isCancelled else { return }
            await work()
        }
        tasks[id] = task
        return task
    }

    package func cancelAll() {
        generation += 1
        for task in tasks.values { task.cancel() }
        tasks.removeAll()
    }

    isolated deinit { cancelAll() }
}
