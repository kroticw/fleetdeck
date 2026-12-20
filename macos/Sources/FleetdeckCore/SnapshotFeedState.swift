import Foundation

/// Shares decoded snapshots only within one complete endpoint URL.
@MainActor
package final class SnapshotPool {
    package typealias Apply = @MainActor (Snapshot) -> Void
    package typealias Lost = @MainActor () -> Void
    package typealias Stop = @MainActor () -> Void
    package typealias Connect = @MainActor (URL, @escaping Apply, @escaping Lost) -> Stop

    private let connect: Connect
    private let schedule: @MainActor (@escaping @MainActor () -> Void) -> Void

    package init(connect: @escaping Connect,
                 schedule: @escaping @MainActor (@escaping @MainActor () -> Void) -> Void = { action in
                     Task { @MainActor in action() }
                 }) {
        self.connect = connect
        self.schedule = schedule
    }

    package func subscribe(_ url: URL, apply: @escaping Apply, lost: @escaping Lost) -> Stop {
        let key = url.absoluteString
        let stream = streams[key] ?? Stream()
        let id = UUID()
        stream.listeners[id] = (apply, lost)
        if streams[key] == nil {
            streams[key] = stream
            stream.stop = connect(url, { [weak stream] in stream?.publish($0) },
                                  { [weak stream] in stream?.disconnected() })
        } else if stream.latest != nil {
            // The owner finishes setting up its terminal after start returns.
            // A newer message, disconnect or unsubscribe supersedes this replay.
            let revision = stream.revision
            schedule { [weak stream] in
                guard let stream, stream.revision == revision, let latest = stream.latest else { return }
                stream.listeners[id]?.apply(latest)
            }
        }
        return { [weak self, weak stream] in
            guard let self, let stream, streams[key] === stream else { return }
            stream.listeners[id] = nil
            if stream.listeners.isEmpty {
                streams[key] = nil
                stream.stop?()
            }
        }
    }

    private var streams = [String: Stream]()

    @MainActor private final class Stream {
        var listeners = [UUID: (apply: Apply, lost: Lost)]()
        var stop: Stop?
        var latest: Snapshot?
        var revision = 0

        func publish(_ snap: Snapshot) {
            latest = snap
            revision += 1
            // A callback may unsubscribe itself or another listener. Keep
            // delivering identical frames: they trigger retries after errors.
            for id in listeners.keys { listeners[id]?.apply(snap) }
        }

        func disconnected() {
            latest = nil
            revision += 1
            for id in listeners.keys { listeners[id]?.lost() }
        }
    }
}
