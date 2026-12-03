import Foundation

/// A terminal size, clamped to what the panel's terminal bridge accepts
/// (maxTerminalCols and maxTerminalRows in internal/server/pty.go).
public struct Geometry: Equatable, Sendable {
    public static let maxCols = 500
    public static let maxRows = 200

    public let cols: Int
    public let rows: Int

    public init(cols: Int, rows: Int) {
        self.cols = min(max(cols, 1), Geometry.maxCols)
        self.rows = min(max(rows, 1), Geometry.maxRows)
    }
}

/// Remembers the geometry the session last heard from this attach. Every resize
/// reshapes the session for everyone watching it, so a repeat is never sent.
public struct ResizeGate: Sendable {
    private var sent: Geometry

    public init(attachedAt: Geometry) { sent = attachedAt }

    public mutating func next(_ geometry: Geometry) -> Geometry? {
        guard geometry != sent else { return nil }
        sent = geometry
        return geometry
    }
}

/// The frames of GET /api/sessions/{id}/pty (internal/server/pty.go).
public enum TerminalProtocol {
    /// URLSession's WebSocket refuses messages over 1 MB by default; the
    /// snapshot alone was 3.4 MB on 2026-12-03, and a paste is bounded only by
    /// the panel's body limit.
    public static let maxMessageBytes = 64 << 20

    public enum Control: Equatable, Sendable {
        case ready(writable: Bool)
        case error(String)
        case unknown
    }

    public static func ptyURL(port: Int, short: String, geometry: Geometry) -> URL {
        var allowed = CharacterSet.urlPathAllowed
        allowed.remove("/")
        let id = short.addingPercentEncoding(withAllowedCharacters: allowed) ?? short
        return URL(string: "ws://127.0.0.1:\(port)/api/sessions/\(id)/pty?cols=\(geometry.cols)&rows=\(geometry.rows)")!
    }

    public static func authFrame(token: String) -> String {
        encode(["type": "auth", "token": token])
    }

    public static func resizeFrame(_ geometry: Geometry) -> String {
        encode(["type": "resize", "cols": geometry.cols, "rows": geometry.rows])
    }

    public static func control(_ text: String) -> Control {
        guard let object = try? JSONSerialization.jsonObject(with: Data(text.utf8)) as? [String: Any] else {
            return .unknown
        }
        switch object["type"] as? String {
        case "ready": return .ready(writable: object["writable"] as? Bool ?? false)
        case "error": return .error(object["error"] as? String ?? "")
        default: return .unknown
        }
    }

    private static let endings: [Int: String] = [
        4000: "the session has ended",
        4001: "the session was opened in another window",
        4002: "the daemon closed this terminal's connection, but the session is still running — reopen the session to reconnect",
        4003: "the terminal stream ended and the daemon could not say whether the session is still running — reopen the session to find out",
        4401: "the daemon refused the control key",
        4403: "the panel did not accept this terminal's token — reopen the session to try again",
        4404: "there is no such session any more",
        4503: "the daemon is not running",
    ]

    /// What a stream's end says on screen, as closeMessage in web/js/liveterminal.js.
    public static func closeMessage(code: Int, reason: String) -> String {
        if code == 4001 {
            let words = reason.hasPrefix("kicked:")
                ? reason.dropFirst("kicked:".count).trimmingCharacters(in: .whitespaces)
                : reason
            return words.isEmpty ? endings[4001]! : "\(endings[4001]!): \(words)"
        }
        if let known = endings[code] { return known }
        let lost = "the terminal connection was lost — reopen the session to reconnect"
        return reason.isEmpty ? lost : "\(lost): \(reason)"
    }

    private static func encode(_ object: [String: Any]) -> String {
        let data = try! JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])
        return String(decoding: data, as: UTF8.self)
    }
}
