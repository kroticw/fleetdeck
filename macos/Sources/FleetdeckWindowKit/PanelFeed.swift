import Foundation
import FleetdeckCore
import FleetdeckGoExports

// What every native panel of the window shares: the panel's light snapshot
// stream (/ws?fleet=…&cards=heads) and the way a panel calls the window, as a
// page's binding call through fleetdeckSurfaceMessage.

/// Each panel holds one subscription. Terminal sockets are never pooled.
@MainActor
final class SnapshotFeed {
    private static let pool = SnapshotPool(connect: { url, apply, lost in
        let stream = SnapshotStream()
        stream.start(url, apply: apply, lost: lost)
        return { stream.stop() }
    })
    private var unsubscribe: SnapshotPool.Stop?

    func start(_ url: URL, apply: @escaping @MainActor (Snapshot) -> Void, lost: @escaping @MainActor () -> Void) {
        stop()
        unsubscribe = Self.pool.subscribe(url, apply: apply, lost: lost)
    }

    func stop() {
        unsubscribe?()
        unsubscribe = nil
    }

    isolated deinit { unsubscribe?() }
}

/// The snapshot stream, reconnected with a backoff of 1 to 5 seconds.
@MainActor
private final class SnapshotStream {
    private var task: Task<Void, Never>?
    private var socket: URLSessionWebSocketTask?

    /// Follows url: apply gets every snapshot, lost every connection that ended.
    func start(_ url: URL, apply: @escaping @MainActor (Snapshot) -> Void, lost: @escaping @MainActor () -> Void) {
        task = Task { [weak self] in
            var backoff = 1
            while !Task.isCancelled {
                let socket = URLSession.shared.webSocketTask(with: url)
                socket.maximumMessageSize = TerminalProtocol.maxMessageBytes
                self?.socket = socket
                socket.resume()
                do {
                    while !Task.isCancelled {
                        let data: Data
                        switch try await socket.receive() {
                        case .string(let text): data = Data(text.utf8)
                        case .data(let bytes): data = bytes
                        @unknown default: continue
                        }
                        let snap = try await Task.detached { try Snapshot.decode(data) }.value
                        guard !Task.isCancelled else { return }
                        apply(snap)
                        backoff = 1
                    }
                } catch {
                    socket.cancel(with: .goingAway, reason: nil)
                    guard !Task.isCancelled else { return }
                    lost()
                }
                try? await Task.sleep(for: .seconds(backoff))
                backoff = min(backoff * 2, 5)
            }
        }
    }

    func stop() {
        task?.cancel()
        socket?.cancel(with: .goingAway, reason: nil)
        task = nil
        socket = nil
    }
}

/// A panel's binding calls to the window, as a page makes them: under the
/// panel's surface name, from the panel's origin.
@MainActor
final class SurfaceCaller {
    let name: String
    var origin: String?
    private var next = 0

    init(name: String) { self.name = name }

    /// Calls binding with args; the call's id, which a reply names (0 when
    /// there is no origin to call from yet).
    @discardableResult
    func call(_ binding: String, _ args: Any) -> Int {
        guard let origin else { return 0 }
        next += 1
        let body: [String: Any] = ["id": next, "name": binding, "args": args]
        guard let data = try? JSONSerialization.data(withJSONObject: body, options: [.fragmentsAllowed]),
              let json = String(data: data, encoding: .utf8) else { return 0 }
        name.withCString { name in
            json.withCString { json in
                origin.withCString { origin in
                    fleetdeckSurfaceMessage(UnsafeMutablePointer(mutating: name), UnsafeMutablePointer(mutating: json),
                                            UnsafeMutablePointer(mutating: origin), 1)
                }
            }
        }
        return next
    }
}
