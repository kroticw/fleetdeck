import FleetdeckCore
import Foundation
import Observation

/// Connects to a panel that is already running.
///
/// The spike never starts a panel of its own: a panel started on the operator's
/// config adopts the Claude Code daemon the installed panel recorded and stops
/// it on exit, taking every background session down with it, and two panels on
/// one config file lose each other's changes. Owning the panel is phase 1's job.
@MainActor @Observable
final class SpikeModel {
    private(set) var status = "looking for the panel…"
    private(set) var port: Int?
    let feed = SnapshotFeed()

    func start() async {
        let port = ProcessInfo.processInfo.environment["FLEETDECK_PANEL_PORT"].flatMap(Int.init) ?? 7777
        var request = URLRequest(url: URL(string: "http://127.0.0.1:\(port)/api/snapshot")!)
        request.timeoutInterval = 5
        guard let (_, response) = try? await URLSession.shared.data(for: request),
              (response as? HTTPURLResponse)?.statusCode == 200 else {
            status = "no panel answers on port \(port): open fleetdeck first, or set FLEETDECK_PANEL_PORT"
            return
        }
        self.port = port
        status = "pick a session"
        feed.connect(port: port)
    }
}

/// The /ws snapshot stream: the whole snapshot once a second.
@MainActor @Observable
final class SnapshotFeed {
    private(set) var sessions: [Session] = []
    private(set) var stats = DecodeStats(window: 30)
    private(set) var error: String?

    var statsLine: String {
        if let error { return error }
        return String(format: "snapshot %.1f KB, decode %.2f ms avg",
                      Double(stats.lastBytes) / 1024, stats.averageMilliseconds)
    }

    func connect(port: Int) {
        Task { await run(url: URL(string: "ws://127.0.0.1:\(port)/ws")!) }
    }

    private func run(url: URL) async {
        while !Task.isCancelled {
            let socket = URLSession.shared.webSocketTask(with: url)
            socket.maximumMessageSize = TerminalProtocol.maxMessageBytes
            socket.resume()
            do {
                while true {
                    let data: Data
                    switch try await socket.receive() {
                    case .string(let text): data = Data(text.utf8)
                    case .data(let bytes): data = bytes
                    @unknown default: continue
                    }
                    let started = ContinuousClock.now
                    let snapshot = try Snapshot.decode(data)
                    let took = ContinuousClock.now - started
                    stats.record(milliseconds: Double(took.components.attoseconds) / 1e15
                                     + Double(took.components.seconds) * 1000,
                                 bytes: data.count)
                    if snapshot.sessions != sessions { sessions = snapshot.sessions }
                    error = nil
                }
            } catch {
                self.error = "snapshot stream: \(error.localizedDescription)"
                socket.cancel(with: .goingAway, reason: nil)
                try? await Task.sleep(for: .seconds(1))
            }
        }
    }
}
