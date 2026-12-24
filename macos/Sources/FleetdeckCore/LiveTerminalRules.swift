import Foundation
import UniformTypeIdentifiers

public enum TerminalPaste: Equatable {
    case standard
    case send(UInt8)
    case unsupported

    public static func action(session: String, types: [String]) -> Self {
        guard session.hasPrefix("codex:") else { return .standard }
        let offered = types.compactMap { UTType($0) }
        guard !offered.contains(where: { $0.conforms(to: .plainText) || $0.conforms(to: .fileURL) }) else {
            return .standard
        }
        // Codex reads the local pasteboard on Ctrl+V. No file path or
        // clipboard bytes need to travel through the terminal.
        if offered.contains(where: { $0 == .png || $0 == .tiff || $0 == .jpeg }) { return .send(0x16) }
        return offered.contains(where: { $0.conforms(to: .image) }) ? .unsupported : .standard
    }
}

// The rules of a live terminal that need no view and no socket, ported from
// web/js/liveterminal.js, terminalfont.js, terminallinks.js, card.js
// (cardPathForLink) and markdown.js (WIKILINK, linkParts). The view that uses
// them is FleetdeckWindowKit/LiveTerminal.swift.

/// When a terminal that reconnects tries again, and after which endings it
/// does not (RECONNECT_DELAYS_MS, FINAL_ENDINGS, RETRIED_ENDINGS).
public enum TerminalReconnect {
    /// By attempt; the last repeats. A connection that gets through starts over.
    public static let delays: [Duration] = [.seconds(1), .seconds(2), .seconds(5), .seconds(10)]

    public static func delay(afterFailures failures: Int) -> Duration {
        delays[min(max(failures, 0), delays.count - 1)]
    }

    /// The session ended (4000), was taken over (4001) or is not there (4404):
    /// nothing a reconnect fixes. A refused token (4403) is retried with a
    /// fresh one: it is a panel restart between reading the token and opening.
    public static func isFinal(_ code: Int) -> Bool { [4000, 4001, 4404].contains(code) }

    /// The Strings key a retried ending is said with: the close words advise
    /// reopening, which a terminal that reconnects by itself must not.
    public static func retriedKey(_ code: Int) -> String {
        switch code {
        case 4403: "terminal_token_stale"
        case 4503: "terminal_daemon_unavailable"
        default: "terminal_link_lost"
        }
    }
}

/// The size of a terminal's type and the keys that change it (terminalfont.js).
public enum TerminalFont {
    public static let defaultSize = 12
    public static let minSize = 9
    public static let maxSize = 24
    /// A run of steps is written to the panel once the steps stop.
    public static let writeDebounce: Duration = .milliseconds(400)
    /// A size stepped to here wins over snapshots still carrying the old one.
    public static let stepHold: Duration = .seconds(2)

    public static func clamp(_ size: Double) -> Int {
        guard size.isFinite else { return defaultSize }
        return min(maxSize, max(minSize, Int(size.rounded())))
    }

    /// The size a step leads to: 1 bigger, -1 smaller, 0 back to the default.
    public static func next(from size: Int, step: Int) -> Int {
        step == 0 ? defaultSize : clamp(Double(size + step))
    }

    /// What a key press asks of the type, or nil when the key is the
    /// terminal's: Cmd with = or + bigger, - smaller, 0 the default. Ctrl with
    /// these keys is something a program can be sent, and Option is not zoom.
    public static func step(key: String, command: Bool, control: Bool, option: Bool) -> Int? {
        guard command, !control, !option else { return nil }
        switch key {
        case "=", "+": return 1
        case "-": return -1
        case "0": return 0
        default: return nil
        }
    }

    /// A remembered size, or nil when nothing trustworthy is stored.
    public static func stored(_ value: Any?) -> Int? {
        switch value {
        case let number as NSNumber: return clamp(number.doubleValue)
        case let text as String:
            guard let size = Double(text.trimmingCharacters(in: .whitespaces)) else { return nil }
            return clamp(size)
        default: return nil
        }
    }

    /// What is written to the panel's ui.terminal_font_size: 0 for the default.
    public static func configValue(_ size: Int) -> Int { size == defaultSize ? 0 : size }
}

/// Following the pane: when a size is one to give a session, and what the
/// note over the terminal says after a font step.
public enum TerminalSizing {
    public static let sizeNoteShown: Duration = .seconds(2)

    /// The pane's fit as a size to send, or nil when there is nothing to
    /// measure: no room at all, or the floor of 2 columns by 1 row, which is no
    /// size to give a session others watch.
    public static func fitted(width: Double, height: Double, cols: Int, rows: Int) -> Geometry? {
        guard width > 0, height > 0, cols > 2, rows > 1 else { return nil }
        return Geometry(cols: cols, rows: rows)
    }

    /// "13 px · session 76 × 25", with the limit named when a step went past it.
    public static func sizeNote(fontSize: Int, atLimit: Bool, cols: Int, rows: Int, strings: Strings) -> String {
        let type = "\(fontSize) px" + (atLimit ? " (\(strings["terminal_font_limit"]))" : "")
        return "\(type) · \(strings["terminal_font_session"]) \(cols) × \(rows)"
    }
}

/// One terminal cell as a row snapshot gives it: its text (empty for the
/// right half of a wide character) and how many cells it takes.
public struct TerminalCell: Equatable, Sendable {
    public let text: String
    public let width: Int

    public init(text: String, width: Int) {
        self.text = text
        self.width = width
    }
}

/// A wiki link found on one terminal row, in cells: start inclusive, end
/// exclusive, both from 0.
public struct CellLink: Equatable, Sendable {
    public let start: Int
    public let end: Int
    public let target: String
}

/// Wiki links ([[name]], [[name#part|label]]) as markdown.js finds them, and
/// where they sit on a terminal row (terminallinks.js).
public enum WikiLinks {
    // WIKILINK in web/js/markdown.js.
    private static let pattern = try! NSRegularExpression(pattern: #"\[\[([^\[\]\r\n]+?)\]\]"#)

    /// The note name a link's inner text points at: everything up to the first
    /// "#" or "|", trimmed (linkParts).
    public static func target(_ inner: String) -> String {
        let cut = inner.firstIndex { $0 == "#" || $0 == "|" } ?? inner.endIndex
        return inner[..<cut].trimmingCharacters(in: .whitespaces)
    }

    /// Every whole link in text, as UTF-16 offsets (end exclusive) and target.
    public static func find(in text: String) -> [(start: Int, end: Int, target: String)] {
        let ns = text as NSString
        return pattern.matches(in: text, range: NSRange(location: 0, length: ns.length)).compactMap { match in
            let target = target(ns.substring(with: match.range(at: 1)))
            guard !target.isEmpty else { return nil }
            return (match.range.location, match.range.location + match.range.length, target)
        }
    }

    /// The links on one row, counted in cells: a wide character is one
    /// character in two cells, and its right half (width 0) is skipped. Only
    /// links on one row are found; a link the session wrapped is none.
    public static func inRow(_ cells: [TerminalCell]) -> [CellLink] {
        var text = ""
        var cellOf: [Int] = []
        for (x, cell) in cells.enumerated() where cell.width != 0 {
            let chars = cell.text.isEmpty || cell.text == "\u{0}" ? " " : cell.text
            cellOf += Array(repeating: x, count: chars.utf16.count)
            text += chars
        }
        return find(in: text).map { found in
            let last = cellOf[found.end - 1]
            return CellLink(start: cellOf[found.start], end: last + max(1, cells[last].width), target: found.target)
        }
    }

    /// A file's name as a wiki link spells it: no directory, no ".md" (noteName).
    public static func noteName(_ path: String) -> String {
        let base = path.split(separator: "/", omittingEmptySubsequences: false).last.map(String.init) ?? path
        return base.hasSuffix(".md") ? String(base.dropLast(3)) : base
    }

    /// Which card a link names, or nil when no card is called that (cardPathForLink).
    public static func cardPath(for name: String, in cards: [CardHead]) -> String? {
        cards.first { $0.path.map(noteName) == name }?.path
    }
}

/// The terminal's colours, from web/app.css: --term-bg and --term-fg (the
/// theme's, or always dark when ui.terminal_background is "dark"), the cursor
/// the accent, the selection --surface-hover. Hex, "#rrggbb".
public struct TerminalPalette: Equatable, Sendable {
    public let background: String
    public let foreground: String
    public let cursor: String
    public let selection: String

    // --accent-light and --accent-dark by ui.accent; indigo when unset or unknown.
    public static let accents: [String: (light: String, dark: String)] = [
        "indigo": ("#4f56d9", "#8b93ff"),
        "blue": ("#1f6feb", "#5aa2ff"),
        "teal": ("#0f766e", "#2dd4bf"),
        "violet": ("#7c3aed", "#b794ff"),
        "rose": ("#d6336c", "#ff7a9a"),
        "graphite": ("#18191c", "#ecedef"),
    ]

    package init(themeChoice: String, systemDark: Bool, snapshot: Snapshot?) {
        let dark = themeChoice == "dark" || (themeChoice != "light" && systemDark)
        self.init(dark: dark, accent: snapshot?.accent, terminalBackground: snapshot?.terminalBackground)
    }

    public init(dark: Bool, accent: String? = nil, terminalBackground: String? = nil) {
        let groundDark = dark || terminalBackground == "dark"
        background = groundDark ? "#0c0d11" : "#fbfbfc"
        foreground = groundDark ? "#e6e7ea" : "#1b1c20"
        let pair = TerminalPalette.accents[accent ?? ""] ?? TerminalPalette.accents["indigo"]!
        cursor = dark ? pair.dark : pair.light
        selection = dark ? "#1f2126" : "#f1f1f4"
    }

    /// "#rrggbb" as three components in 0...1, or nil for anything else.
    public static func rgb(_ hex: String) -> (Double, Double, Double)? {
        guard hex.count == 7, hex.hasPrefix("#"), let value = UInt32(hex.dropFirst(), radix: 16) else { return nil }
        return (Double(value >> 16 & 0xff) / 255, Double(value >> 8 & 0xff) / 255, Double(value & 0xff) / 255)
    }
}

/// agy expects the C0 byte even when the terminal negotiates extended keys.
/// Preserve printable ASCII remappings such as Dvorak.
public enum TerminalShortcut {
    public static func expand(session: String, key: String, physicalO: Bool, controlOnly: Bool) -> UInt8? {
        guard controlOnly, session.hasPrefix("antigravity:") else { return nil }
        let layoutFallback = physicalO && (key.isEmpty || key == "\u{0f}" || key.unicodeScalars.first?.isASCII == false)
        return key == "O" || key == "o" || layoutFallback ? 0x0f : nil
    }
}
