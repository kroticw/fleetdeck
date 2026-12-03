import FleetdeckCore
import Foundation
import Observation

/// Starts the panel as this process's child and waits until it answers.
@MainActor @Observable
final class SpikeModel {
    private(set) var status = "starting the panel…"
    private(set) var port: Int?
    let feed = SnapshotFeed()
    private var panel: Process?

    func start() async {
        let env = ProcessInfo.processInfo.environment
        let port = env["FLEETDECK_SPIKE_PORT"].flatMap(Int.init) ?? 7779
        guard let binary = env["FLEETDECK_PANEL_BIN"] else {
            status = "set FLEETDECK_PANEL_BIN to the fleetdeck panel binary"
            return
        }
        let process = Process()
        process.executableURL = URL(fileURLWithPath: binary)
        process.arguments = Panel.arguments(ownerPID: getpid(), port: port)
        do {
            try process.run()
        } catch {
            status = "the panel did not start: \(error.localizedDescription)"
            return
        }
        panel = process
        guard await answers(port: port, within: .seconds(15)) else {
            status = "the panel on port \(port) did not answer within 15 s"
            return
        }
        self.port = port
        status = "pick a session"
        feed.connect(port: port)
    }

    private func answers(port: Int, within limit: Duration) async -> Bool {
        let url = URL(string: "http://127.0.0.1:\(port)/api/snapshot")!
        let deadline = ContinuousClock.now + limit
        while ContinuousClock.now < deadline {
            if panel?.isRunning == false { return false }
            var request = URLRequest(url: url)
            request.timeoutInterval = 2
            if let (_, response) = try? await URLSession.shared.data(for: request),
               (response as? HTTPURLResponse)?.statusCode == 200 {
                return true
            }
            try? await Task.sleep(for: .milliseconds(200))
        }
        return false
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
