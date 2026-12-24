import Foundation

// Following the pane and taking the session's size back from a bigger
// attacher: followPane, followSize, takeSizeBack and growBack of
// web/js/liveterminal.js, without a view, a socket or a clock. Why each rule
// is what it is: docs/engineering/live-terminal.md, section 2. The spec is
// web/tests/terminalwidth.test.js, ported in SizeFollowerTests.swift.

/// Timers the follower arms, so that tests can keep the time.
@MainActor
public protocol TerminalTimers: AnyObject {
    /// Calls `fire` once after `ms` milliseconds; the id cancels it.
    func after(_ ms: Int, _ fire: @escaping @MainActor () -> Void) -> Int
    func cancel(_ id: Int)
}

/// TerminalTimers on the main actor's clock.
@MainActor
public final class TaskTimers: TerminalTimers {
    private var tasks: [Int: Task<Void, Never>] = [:]
    private var last = 0

    public init() {}

    public func after(_ ms: Int, _ fire: @escaping @MainActor () -> Void) -> Int {
        last += 1
        let id = last
        tasks[id] = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(ms))
            guard !Task.isCancelled, let self, tasks.removeValue(forKey: id) != nil else { return }
            fire()
        }
        return id
    }

    public func cancel(_ id: Int) { tasks.removeValue(forKey: id)?.cancel() }

    public var count: Int { tasks.count }
}

/// Reads the CSI sequences in a stream of bytes, a sequence cut between two
/// pieces as one, the way xterm's parser hands them to registerCsiHandler:
/// only sequences with no private prefix and no intermediates, parameters
/// missing as 0, sub-parameters (after ":") dropped.
public struct CsiScanner: Sendable {
    private enum State { case ground, escape, csi, string }

    private var state = State.ground
    private var params: [Int] = []
    private var current = 0
    private var sub = false
    private var plain = true
    private var privateMode = false
    public private(set) var synchronized = false
    public private(set) var completedPaints = 0

    public init() {}

    public mutating func scan(_ bytes: ArraySlice<UInt8>, _ found: (UInt8, [Int]) -> Void) {
        for byte in bytes {
            switch state {
            case .ground:
                if byte == 0x1B { state = .escape }
            case .escape:
                switch byte {
                case 0x5B: // [
                    state = .csi
                    params.removeAll(keepingCapacity: true)
                    current = 0
                    sub = false
                    plain = true
                    privateMode = false
                case 0x1B: break
                case 0x5D, 0x50, 0x58, 0x5E, 0x5F: state = .string // OSC, DCS, SOS, PM, APC
                default: state = .ground
                }
            case .string:
                // BEL ends an OSC; ESC starts the ST (or anything else, as xterm does).
                if byte == 0x07 || byte == 0x18 || byte == 0x1A { state = .ground } else if byte == 0x1B { state = .escape }
            case .csi:
                switch byte {
                case 0x30...0x39:
                    if !sub { current = min(current * 10 + Int(byte - 0x30), 1_000_000) }
                case 0x3B: // ;
                    params.append(current)
                    current = 0
                    sub = false
                case 0x3A: sub = true // :
                case 0x3F:
                    privateMode = plain && current == 0 && params.isEmpty
                    plain = false
                case 0x3C...0x3E, 0x20...0x2F: plain = false // a private prefix or an intermediate
                case 0x40...0x7E:
                    state = .ground
                    params.append(current)
                    if plain { found(byte, params) }
                    if privateMode && params.contains(2026) {
                        if byte == 0x68 { synchronized = true }
                        if byte == 0x6C && synchronized {
                            synchronized = false
                            completedPaints &+= 1
                        }
                    }
                case 0x1B: state = .escape
                case 0x18, 0x1A: state = .ground
                case 0x00...0x1F, 0x7F: break // executed or ignored, the sequence goes on
                default: state = .ground
                }
            }
        }
    }
}

/// Follows a terminal's pane and the session's size for one live terminal.
@MainActor
public final class SizeFollower {
    // The widest and tallest a session can be (Geometry): a column past it or a
    // move down by more is an application finding its corner.
    static let maxCols = Geometry.maxCols
    static let maxRows = Geometry.maxRows

    // PANE_SETTLE_MS and the RECLAIM_* constants of web/js/liveterminal.js.
    public static let settleMs = 150
    public static let waitMs = 150
    public static let everyMs = 1000
    public static let windowMs = 10000
    public static let limit = 3
    public static let pausesMs = [10000, 30000, 60000]
    public static let calmMs = 120_000
    public static let readWaitMs = 50

    /// What the follower needs of the view.
    public struct Host {
        /// The pane's size, the terminal fitted to it; nil when it cannot be measured.
        public var fit: () -> Geometry?
        /// The size the terminal draws at now.
        public var screen: () -> Geometry
        /// How far across the session's screen anything is drawn (widestRow).
        public var widest: () -> Int
        /// A resize frame through the attached stream.
        public var send: (Geometry) -> Void
        /// `unfitted` changed.
        public var standing: () -> Void
        /// The pane settled and was followed.
        public var settled: () -> Void

        public init(fit: @escaping () -> Geometry?, screen: @escaping () -> Geometry, widest: @escaping () -> Int,
                    send: @escaping (Geometry) -> Void, standing: @escaping () -> Void = {}, settled: @escaping () -> Void = {}) {
            self.fit = fit
            self.screen = screen
            self.widest = widest
            self.send = send
            self.standing = standing
            self.settled = settled
        }
    }

    /// The pane cannot be measured, so the session was given no size from it.
    public private(set) var unfitted = false

    private let timers: TerminalTimers
    private let host: Host

    private enum Stream { case connecting, open }
    private var stream: Stream?
    /// The pane's size the session was last given, by attach, by a resize, or
    /// under a take-back: a pane that settles where it was sends nothing.
    private var gate: ResizeGate?
    private var observer = false
    private var settle: Int?
    private var reclaim: Int?
    private var wider = false
    private var taller = false
    private var takes: [Int: Int] = [:]
    private var takeCount = 0
    private var pause: Int?
    private var pauseStep = 0
    private var calm: Int?
    /// The size last given is smaller than the pane (growBack).
    private var shortOfPane = false
    /// Pieces of the stream that arrived, the last one parsed, and the last
    /// one that had arrived when a size was last given: what was drawn before
    /// a size is behind the repaint for it.
    private var received = 0
    private var parsed = 0
    private var staleThrough = 0
    private var readUntil: Int?
    /// The row the stream means the cursor to be on, and the lowest such row
    /// since the screen was cleared or a size given.
    private var streamRow = 0
    private var streamLowest: Int?
    private var scanner = CsiScanner()
    public var painting: Bool { scanner.synchronized }
    public var completedPaints: Int { scanner.completedPaints }

    public init(timers: TerminalTimers, host: Host) {
        self.timers = timers
        self.host = host
    }

    // --- the stream ---------------------------------------------------------------------

    /// A socket that attaches at `size` was opened.
    public func connected(at size: Geometry) {
        stream = .connecting
        observer = false
        gate = ResizeGate(attachedAt: size)
        shortOfPane = false
        forgetSize()
        standUp()
    }

    /// The bridge attached: sizes can go through.
    public func ready(writable: Bool = true) {
        // The Codex runtime ignores a viewer's initial size and all resizes
        // until it owns input. A hidden pane must still send its first fit.
        if observer && writable { gate = nil }
        observer = !writable
        stream = .open
        tellSession()
    }

    /// The stream ended, or was closed here.
    public func closed() {
        stream = nil
        gate = nil
        dropReclaim()
    }

    /// Nothing is left armed.
    public func stop() {
        closed()
        cancel(&settle)
    }

    /// A piece of the stream arrived; its number goes to parse once it is drawn.
    public func arrived() -> Int {
        received += 1
        return received
    }

    /// The terminal has drawn piece `piece`, which held `bytes`.
    public func parse(_ bytes: ArraySlice<UInt8>, piece: Int) {
        let fresh = piece > staleThrough
        let made = host.screen()
        scanner.scan(bytes) { final, params in
            let first = params[0] > 0 ? params[0] : 1
            let second = params.count > 1 && params[1] > 0 ? params[1] : 1
            switch final {
            case UInt8(ascii: "G"), UInt8(ascii: "`"): column(first, made, piece)
            case UInt8(ascii: "H"), UInt8(ascii: "f"):
                place(first, made, fresh)
                column(second, made, piece)
            case UInt8(ascii: "d"): place(first, made, fresh)
            case UInt8(ascii: "A"): move(-first, made, fresh)
            case UInt8(ascii: "B"):
                if first <= Self.maxRows && streamRow + first > made.rows - 1 { noticeBigger(rows: true, piece: piece) }
                move(first, made, fresh)
            case UInt8(ascii: "J"):
                // A full clear starts a new screen, which says again whether the session is bigger.
                if params[0] == 2 && fresh {
                    streamLowest = nil
                    wider = false
                    taller = false
                }
            default: break
            }
        }
        parsed = piece
    }

    private func column(_ col: Int, _ made: Geometry, _ piece: Int) {
        if col > made.cols && col <= Self.maxCols { noticeBigger(rows: false, piece: piece) }
    }

    // A row past maxRows, or a move by more, is an application finding the
    // bottom; a row below the terminal's own last row is no estimate.
    private func place(_ row: Int, _ made: Geometry, _ fresh: Bool) {
        guard row <= Self.maxRows else { return }
        streamRow = row - 1
        if fresh && streamRow <= made.rows - 1 { streamLowest = max(streamLowest ?? 0, streamRow) }
    }

    private func move(_ rows: Int, _ made: Geometry, _ fresh: Bool) {
        guard abs(rows) <= Self.maxRows else { return }
        streamRow = max(0, streamRow + rows)
        if fresh, let lowest = streamLowest, streamRow <= made.rows - 1 { streamLowest = max(lowest, streamRow) }
    }

    // A screen from before the last size given is not a reason, and neither is
    // one read after the stream closed. In a pause it is kept for the pause's end.
    private func noticeBigger(rows: Bool, piece: Int) {
        guard stream != nil, piece > staleThrough else { return }
        if rows { taller = true } else { wider = true }
        if pause == nil && reclaim == nil { reclaim = timers.after(Self.waitMs) { [weak self] in self?.takeSizeBack() } }
    }

    // --- the pane -----------------------------------------------------------------------

    /// The pane changed size: followed once it has been still for settleMs.
    /// Ask a synchronized application to paint the target grid before the
    /// local emulator discards the columns in its current frame.
    public func requestGrid(_ size: Geometry) -> Bool {
        guard stream == .open, !observer, gate?.next(size) != nil else { return false }
        cancel(&settle)
        sendSize(size)
        shortOfPane = false
        standUp()
        return true
    }

    public func paneMoved() {
        cancel(&settle)
        settle = timers.after(Self.settleMs) { [weak self] in self?.followPane() }
    }

    /// The terminal took the focus or was typed into: the pane's whole size
    /// goes back to the session after a take-back gave it less, once.
    public func used() {
        guard shortOfPane, settle == nil, !unfitted, stream == .open, let size = host.fit() else { return }
        shortOfPane = false
        sendSize(size)
        gate = ResizeGate(attachedAt: size)
    }

    private func followPane() {
        settle = nil
        let wasUnfitted = unfitted
        setUnfitted(host.fit() == nil)
        // A pane back in view starts over, as a pane of a new size does.
        if wasUnfitted && !unfitted { standUp() }
        if !unfitted {
            tellSession()
            if (wider || taller) && reclaim == nil { reclaim = timers.after(Self.waitMs) { [weak self] in self?.takeSizeBack() } }
        }
        host.settled()
    }

    private func tellSession() {
        guard stream == .open, let size = host.fit() else { return }
        if gate == nil {
            gate = ResizeGate(attachedAt: size)
        } else if gate?.next(size) == nil {
            return
        }
        sendSize(size)
        shortOfPane = false
        standUp()
    }

    private func setUnfitted(_ value: Bool) {
        guard value != unfitted else { return }
        unfitted = value
        host.standing()
    }

    // --- taking the size back -----------------------------------------------------------

    private func sendSize(_ size: Geometry) {
        host.send(size)
        forgetSize()
    }

    private func forgetSize() {
        wider = false
        taller = false
        staleThrough = received
        streamLowest = nil
    }

    private func standUp() {
        forgetTakes()
        cancel(&pause)
        cancel(&calm)
        pauseStep = 0
    }

    private func forgetTakes() {
        for id in takes.values { timers.cancel(id) }
        takes.removeAll()
    }

    private func dropReclaim() {
        cancel(&reclaim)
        readUntil = nil
        wider = false
        taller = false
        standUp()
    }

    private func pauseTakes() {
        forgetTakes()
        let ms = Self.pausesMs[min(pauseStep, Self.pausesMs.count - 1)]
        pauseStep += 1
        pause = timers.after(ms) { [weak self] in
            guard let self else { return }
            pause = nil
            if (wider || taller) && reclaim == nil { reclaim = timers.after(Self.waitMs) { [weak self] in self?.takeSizeBack() } }
        }
    }

    /// In the dimension the session outgrew, the pane's size; in the other, the
    /// smaller of the pane's and the session's, read from what it drew.
    private func takeSizeBack() {
        reclaim = nil
        guard wider || taller, settle == nil, pause == nil else { return }
        // Only whole screens: what had arrived when this fell due, not what keeps arriving.
        if readUntil == nil && parsed < received { readUntil = received }
        if let until = readUntil, parsed < until {
            reclaim = timers.after(Self.readWaitMs) { [weak self] in self?.takeSizeBack() }
            return
        }
        readUntil = nil
        let fit = host.fit()
        setUnfitted(fit == nil)
        guard let pane = fit, stream == .open else { return }
        let widest = host.widest()
        let cols = wider ? pane.cols : min(pane.cols, widest > 0 ? widest : pane.cols)
        let rows = taller || streamLowest == nil ? pane.rows : min(pane.rows, streamLowest! + 1)
        sendSize(Geometry(cols: cols, rows: rows))
        gate = ResizeGate(attachedAt: pane)
        shortOfPane = cols < pane.cols || rows < pane.rows
        takeCount += 1
        let key = takeCount
        takes[key] = timers.after(Self.windowMs) { [weak self] in self?.takes[key] = nil }
        cancel(&calm)
        calm = timers.after(Self.calmMs) { [weak self] in
            self?.calm = nil
            self?.pauseStep = 0
        }
        if takes.count >= Self.limit {
            pauseTakes()
        } else {
            reclaim = timers.after(Self.everyMs) { [weak self] in self?.takeSizeBack() }
        }
    }

    private func cancel(_ id: inout Int?) {
        if let id { timers.cancel(id) }
        id = nil
    }

    /// How far across the screen anything is drawn, in cells: rows of the
    /// session's screen (not the scrolled-back viewport), as cells.
    public nonisolated static func widestRow(_ rows: [[TerminalCell]]) -> Int {
        var widest = 0
        for row in rows {
            for x in stride(from: row.count - 1, through: widest, by: -1) {
                let cell = row[x]
                if !cell.text.isEmpty && cell.text != " " && cell.text != "\u{0}" {
                    widest = x + max(1, cell.width)
                    break
                }
            }
        }
        return widest
    }
}

/// A resize response can split the synchronized-output marker, a character,
/// or both. Hold only this first frame. Plain output needs no buffering.
public struct GridRepaint {
    public private(set) var bytes: [UInt8] = []
    private var scanner = CsiScanner()
    private static let start = Array("\u{1b}[?2026h".utf8)

    public init() {}

    public mutating func append(_ part: ArraySlice<UInt8>) -> Bool {
        bytes.append(contentsOf: part)
        if bytes.count >= 1 << 20 { return true }
        scanner.scan(part) { _, _ in }
        return !scanner.synchronized && !Self.start.starts(with: bytes)
    }
}
