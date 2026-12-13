import Foundation

// What the orchestrator's panel shows, decided without a view: ported from
// web/js/orchestrator.js (resolveOrchestrator, syncTerminal, emptyScreen,
// briefWarning). The view is FleetdeckWindowKit/NativeOrchestrator.swift.

/// What fills the panel below its head.
public enum OrchestratorScreen: Equatable, Sendable {
    /// No snapshot yet: nothing is known to show.
    case connecting
    /// The pinned session's live terminal.
    case terminal(short: String)
    /// An existing pin that can be resumed on request.
    case stopped(short: String)
    /// No terminal to show, the Strings key of why, and the wizard to appoint one.
    case empty(reason: String)
    /// Folded to its strip: no terminal is held.
    case folded

    /// A terminal for the pinned session while it is listed and the panel is
    /// open; otherwise why there is none. Nothing pinned and a pin the daemon
    /// does not list read the same otherwise, and are different facts.
    public static func of(_ snap: Snapshot?, folded: Bool) -> OrchestratorScreen {
        if folded { return .folded }
        guard let snap else { return .connecting }
        let short = snap.orchestratorSession ?? ""
        if short.isEmpty { return .empty(reason: "no_orchestrator_thread") }
        guard let pin = session(snap) else { return .empty(reason: "session_not_listed") }
        if pin.isResumable { return .stopped(short: short) }
        return .terminal(short: short)
    }

    /// The pinned session, when it is listed.
    public static func session(_ snap: Snapshot?) -> Session? {
        guard let short = snap?.orchestratorSession, !short.isEmpty else { return nil }
        return snap?.sessions.first { $0.short == short }
    }
}

/// A line laid over the top of the terminal: never a row beside it, which
/// would resize the session for everyone watching it (live-terminal.md §6).
public struct OrchestratorNote: Equatable, Sendable {
    public var text: String
    public var problem: Bool
}

public enum OrchestratorNotes {
    /// The pin stands for a working order that is not on disk, or for a file
    /// at its place fleetdeck did not write; "" when there is nothing to say.
    /// Missing is checked first, so a snapshot saying both still says it.
    public static func brief(_ snap: Snapshot?, strings: Strings) -> String {
        guard let snap else { return "" }
        let key: String
        if snap.orchestratorBriefMissing { key = "orchestrator_brief_missing" }
        else if snap.orchestratorBriefForeign { key = "orchestrator_brief_foreign" }
        else { return "" }
        let path = snap.orchestratorBriefPath ?? ""
        return path.isEmpty ? strings[key] : "\(strings[key]): \(path)"
    }

    /// The notes over the terminal's top, in order: the stream of snapshots
    /// lost, then the brief. The terminal says its own stream's state, a key's
    /// failure and its standing facts in its own overlay (LiveTerminal.notice).
    public static func of(_ snap: Snapshot?, connected: Bool, everConnected: Bool, strings: Strings) -> [OrchestratorNote] {
        var notes: [OrchestratorNote] = []
        if everConnected && !connected { notes.append(OrchestratorNote(text: strings["offline"], problem: false)) }
        let brief = brief(snap, strings: strings)
        if !brief.isEmpty { notes.append(OrchestratorNote(text: brief, problem: true)) }
        return notes
    }

    /// The wizard of the panel's fleet (withFleet("/setup.html", fleet)).
    public static func wizard(origin: String, fleet: String?) -> String {
        guard let fleet, !fleet.isEmpty else { return "\(origin)/setup.html" }
        var allowed = CharacterSet.alphanumerics
        allowed.insert(charactersIn: "-_.!~*'()")
        return "\(origin)/setup.html?fleet=\(fleet.addingPercentEncoding(withAllowedCharacters: allowed) ?? fleet)"
    }
}

// --- the wheel ----------------------------------------------------------------------

/// What a wheel event's delta counts: pixels (a trackpad's precise deltas),
/// lines (a notched wheel) or pages, as a browser's deltaMode.
public enum WheelDeltaMode: Sendable {
    case pixel, line, page
}

/// The wheel over a terminal whose application tracks the mouse, ported from
/// followWheel in web/js/liveterminal.js. The distance an event asks for is
/// counted in lines, what is left of a line is kept for the next event, and
/// the session is sent one single-line wheel report per whole line, at most a
/// screen's worth per event. SwiftTerm sends one report per notch however far
/// it asks to go; Claude Code moves its view one line per report.
public struct WheelFollower: Sendable {
    /// The part of a line asked for and not yet moved, signed: down positive.
    public private(set) var owed: Double = 0

    public init() {}

    /// How far an event asks to move, in lines, down positive.
    public static func lines(delta: Double, mode: WheelDeltaMode, cellHeight: Double, rows: Int) -> Double {
        switch mode {
        case .line: delta
        case .page: delta * Double(rows)
        case .pixel: delta / cellHeight
        }
    }

    /// The single-line reports to send for one event: their count, signed
    /// (down positive). A hand that turns back starts from nothing.
    public mutating func take(delta: Double, mode: WheelDeltaMode, cellHeight: Double, rows: Int) -> Int {
        guard delta != 0, cellHeight > 0, rows > 0 else { return 0 }
        let asked = WheelFollower.lines(delta: delta, mode: mode, cellHeight: cellHeight, rows: rows)
        if asked.sign != owed.sign || owed == 0 { owed = 0 }
        owed += asked
        let whole = owed.rounded(.towardZero)
        owed -= whole
        let count = min(Int(abs(whole)), rows)
        return whole < 0 ? -count : count
    }
}

/// How the application asked for mouse reports to be encoded (DECSET 1005,
/// 1006, 1015, 1016). SwiftTerm does not say, so the panel follows the stream.
public enum MouseEncoding: Sendable, Equatable {
    case x10, utf8, sgr, urxvt, sgrPixels
}

/// Follows the DEC private modes that choose the mouse encoding through a
/// stream of output, sequences split across chunks included. A full reset
/// (ESC c) and a soft one (CSI ! p) put it back to X10.
public struct MouseEncodingTracker: Sendable {
    public private(set) var encoding: MouseEncoding = .x10
    /// An escape sequence begun in one chunk and not ended in it.
    private var pending: [UInt8] = []

    public init() {}

    public mutating func feed<S: Sequence>(_ bytes: S) where S.Element == UInt8 {
        for b in bytes { step(b) }
    }

    private mutating func step(_ b: UInt8) {
        if pending.isEmpty {
            if b == 0x1b { pending = [b] }
            return
        }
        pending.append(b)
        if pending.count == 2 {
            if b == UInt8(ascii: "c") { encoding = .x10 }
            if b != UInt8(ascii: "[") { pending = [] }
            return
        }
        // A CSI ends with its final byte, 0x40-0x7e; one this long is no mode.
        guard (0x40...0x7e).contains(b) || pending.count > 64 else { return }
        let csi = pending
        pending = []
        guard csi.count > 3, b == UInt8(ascii: "h") || b == UInt8(ascii: "l") else {
            if csi.count == 4, csi[2] == UInt8(ascii: "!"), b == UInt8(ascii: "p") { encoding = .x10 }
            return
        }
        guard csi[2] == UInt8(ascii: "?") else { return }
        let set = b == UInt8(ascii: "h")
        let params = String(decoding: csi[3..<(csi.count - 1)], as: UTF8.self).split(separator: ";")
        for p in params {
            let mode: MouseEncoding?
            switch p {
            case "1005": mode = .utf8
            case "1006": mode = .sgr
            case "1015": mode = .urxvt
            case "1016": mode = .sgrPixels
            default: mode = nil
            }
            guard let mode else { continue }
            if set { encoding = mode } else if encoding == mode { encoding = .x10 }
        }
    }
}

/// One wheel report as xterm encodes it: button 64 up or 65 down, with the
/// keys held, at a cell counted from 0 (and its pixel, for SGR-pixels).
public enum WheelReport {
    public static func bytes(up: Bool, col: Int, row: Int, pixelX: Int = 0, pixelY: Int = 0,
                             shift: Bool = false, meta: Bool = false, control: Bool = false,
                             encoding: MouseEncoding) -> [UInt8] {
        var button = up ? 64 : 65
        if shift { button |= 4 }
        if meta { button |= 8 }
        if control { button |= 16 }
        let x = col + 1, y = row + 1
        switch encoding {
        case .sgr: return Array("\u{1b}[<\(button);\(x);\(y)M".utf8)
        case .sgrPixels: return Array("\u{1b}[<\(button);\(pixelX + 1);\(pixelY + 1)M".utf8)
        case .urxvt: return Array("\u{1b}[\(button + 32);\(x);\(y)M".utf8)
        case .utf8:
            let chars = [button + 32, min(x, 2015) + 32, min(y, 2015) + 32].compactMap(Unicode.Scalar.init).map(Character.init)
            return Array("\u{1b}[M".utf8) + Array(String(chars).utf8)
        case .x10:
            return [0x1b, UInt8(ascii: "["), UInt8(ascii: "M"), UInt8(button + 32), UInt8(min(x, 223) + 32), UInt8(min(y, 223) + 32)]
        }
    }
}
