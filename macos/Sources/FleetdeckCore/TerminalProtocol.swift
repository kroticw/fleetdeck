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

    // STREAM_ENDINGS in web/js/liveterminal.js: the Strings key of each close code.
    private static let endings: [Int: String] = [
        4000: "terminal_session_ended",
        4001: "terminal_kicked",
        4002: "terminal_stream_dropped",
        4003: "terminal_stream_unexplained",
        4401: "terminal_key_refused",
        4403: "terminal_token_refused",
        4404: "terminal_no_session",
        4409: "terminal_mismatch",
        4503: "terminal_daemon_unavailable",
        4504: "terminal_unconfirmed",
    ]

    /// What a stream's end says on screen, as closeMessage in web/js/liveterminal.js.
    /// A kick carries the daemon's own words; an unknown code is a lost connection.
    public static func closeMessage(code: Int, reason: String, strings: Strings = Strings(language: "en")) -> String {
        if code == 4001 {
            let words = reason.hasPrefix("kicked:")
                ? reason.dropFirst("kicked:".count).trimmingCharacters(in: .whitespaces)
                : reason
            return words.isEmpty ? strings["terminal_kicked"] : "\(strings["terminal_kicked"]): \(words)"
        }
        if let known = endings[code] { return strings[known] }
        let lost = strings["terminal_connection_lost"]
        return reason.isEmpty ? lost : "\(lost): \(reason)"
    }

    public enum TokenAnswer: Equatable, Sendable {
        case token(String)
        /// Why there is none: the panel's own error text, or its status.
        case refused(String)
    }

    /// The answer of GET /api/terminal-token (fetchTerminalToken in web/js/api.js).
    /// A panel with no token answers 503 with {"error": ...}.
    public static func token(status: Int, body: Data) -> TokenAnswer {
        let object = try? JSONSerialization.jsonObject(with: body) as? [String: Any]
        guard (200..<300).contains(status) else {
            let said = object?["error"] as? String ?? ""
            return .refused(said.isEmpty ? "HTTP \(status)" : said)
        }
        guard let token = object?["token"] as? String, !token.isEmpty else {
            return .refused("the panel answered without a terminal token")
        }
        return .token(token)
    }

    private static func encode(_ object: [String: Any]) -> String {
        let data = try! JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])
        return String(decoding: data, as: UTF8.self)
    }
}
