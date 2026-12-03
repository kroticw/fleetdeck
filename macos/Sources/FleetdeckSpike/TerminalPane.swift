import AppKit
import FleetdeckCore
import SwiftTerm
import SwiftUI

/// One session's live terminal: SwiftTerm over GET /api/sessions/{id}/pty.
struct TerminalPane: View {
    let port: Int
    let short: String
    @State private var bridge = TerminalBridge()

    var body: some View {
        VStack(spacing: 0) {
            TerminalHost(bridge: bridge, port: port, short: short)
            Text(bridge.status)
                .font(.caption)
                .foregroundStyle(.secondary)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 8)
                .padding(.vertical, 4)
        }
        .onDisappear { bridge.close() }
    }
}

struct TerminalHost: NSViewRepresentable {
    let bridge: TerminalBridge
    let port: Int
    let short: String

    func makeNSView(context: Context) -> TerminalView {
        let view = TerminalView(frame: NSRect(x: 0, y: 0, width: 800, height: 500))
        view.font = NSFont(name: "JetBrains Mono", size: 13)
            ?? NSFont.monospacedSystemFont(ofSize: 13, weight: .regular)
        view.terminalDelegate = bridge
        // Attach once the view has its real size: attaching at a geometry
        // resizes the session for everyone watching it.
        DispatchQueue.main.async { bridge.open(view: view, port: port, short: short) }
        return view
    }

    func updateNSView(_ nsView: TerminalView, context: Context) {}
}

@MainActor @Observable
final class TerminalBridge: TerminalViewDelegate {
    private(set) var status = "connecting…"
    @ObservationIgnored private weak var view: TerminalView?
    @ObservationIgnored private var socket: URLSessionWebSocketTask?
    @ObservationIgnored private var writable = false
    @ObservationIgnored private var gate: ResizeGate?
    @ObservationIgnored private var pendingResize: Task<Void, Never>?

    func open(view: TerminalView, port: Int, short: String) {
        self.view = view
        let size = view.terminalDimensions
        let geometry = Geometry(cols: size.cols, rows: size.rows)
        Task { await connect(port: port, short: short, geometry: geometry) }
    }

    func close() {
        pendingResize?.cancel()
        socket?.cancel(with: .normalClosure, reason: nil)
        socket = nil
    }

    private func connect(port: Int, short: String, geometry: Geometry) async {
        let token: String
        do {
            token = try await fetchToken(port: port)
        } catch {
            status = "no terminal token: \(error.localizedDescription)"
            return
        }
        let socket = URLSession.shared.webSocketTask(
            with: TerminalProtocol.ptyURL(port: port, short: short, geometry: geometry))
        socket.maximumMessageSize = TerminalProtocol.maxMessageBytes
        self.socket = socket
        gate = ResizeGate(attachedAt: geometry)
        socket.resume()
        do {
            try await socket.send(.string(TerminalProtocol.authFrame(token: token)))
            status = "attaching at \(geometry.cols)×\(geometry.rows)…"
            while true {
                switch try await socket.receive() {
                case .data(let bytes):
                    view?.feed(byteArray: ArraySlice(bytes))
                case .string(let text):
                    switch TerminalProtocol.control(text) {
                    case .ready(let canWrite):
                        writable = canWrite
                        status = canWrite ? "attached" : "attached read-only"
                    case .error(let message):
                        status = "refused: \(message)"
                    case .unknown:
                        break
                    }
                @unknown default:
                    break
                }
            }
        } catch {
            writable = false
            guard self.socket === socket else { return }
            let reason = socket.closeReason.map { String(decoding: $0, as: UTF8.self) } ?? ""
            status = TerminalProtocol.closeMessage(code: socket.closeCode.rawValue, reason: reason)
        }
    }

    private func fetchToken(port: Int) async throws -> String {
        let url = URL(string: "http://127.0.0.1:\(port)/api/terminal-token")!
        let (data, _) = try await URLSession.shared.data(from: url)
        struct Body: Decodable { let token: String }
        return try JSONDecoder().decode(Body.self, from: data).token
    }

    // MARK: TerminalViewDelegate

    func send(source: TerminalView, data: ArraySlice<UInt8>) {
        guard writable, let socket else { return }
        socket.send(.data(Data(data))) { _ in }
    }

    func sizeChanged(source: TerminalView, newCols: Int, newRows: Int) {
        // A window drag is one resize when it stops, not one per frame.
        pendingResize?.cancel()
        pendingResize = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(200))
            guard !Task.isCancelled, let self, let socket = self.socket,
                  let next = self.gate?.next(Geometry(cols: newCols, rows: newRows)) else { return }
            socket.send(.string(TerminalProtocol.resizeFrame(next))) { _ in }
        }
    }

    func requestOpenLink(source: TerminalView, link: String, params: [String: String]) {
        if let url = URL(string: link) { NSWorkspace.shared.open(url) }
    }

    func clipboardCopy(source: TerminalView, content: Data) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(String(decoding: content, as: UTF8.self), forType: .string)
    }

    func setTerminalTitle(source: TerminalView, title: String) {}
    func hostCurrentDirectoryUpdate(source: TerminalView, directory: String?) {}
    func scrolled(source: TerminalView, position: Double) {}
    func rangeChanged(source: TerminalView, startY: Int, endY: Int) {}
}
