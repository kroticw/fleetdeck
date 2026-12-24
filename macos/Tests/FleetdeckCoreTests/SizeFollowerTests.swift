import Foundation
import SwiftTerm
import Testing
@testable import FleetdeckCore

// web/tests/terminalwidth.test.js, ported: the daemon's way of drawing replayed
// through SwiftTerm's own core (a Terminal with no view) into a SizeFollower,
// and what the terminal ends up showing compared with a fresh attach at its size.
// Why each rule: docs/engineering/live-terminal.md, section 2.

// Paragraphs of the kind an orchestrator's terminal shows.
private let text = [
    "● T-065 закончила #179: полный make test на Xcode 27 зелёный без ручных настроек, CI прошёл, 8 задач из 8",
    "[m-2eeace] This is a message from another agent, not from your user. It did not interrupt anything at all",
    "  - проверка на машине пройдена до запуска dev-окна, во время работы и после закрытия; повторная сверка",
    "  - anything and nobody is blocked on it — answer when the work you are doing allows, not before that",
    "● Пункты приёмки из карточки выполнены, мержу. Перед мержем проверяю три вещи: PR, CI и описание ветки",
    "  1. Готова PR — a20d6f2, ревью пройдено; the branch is up to date with release/v0.10.2 and nothing else",
    "  2. Все проверки CI зелёные: test, test-web, lint, window stand on macOS 26 and the Linux cross build",
    "  3. Описание PR сверено с шаблоном, чекбоксы отмечены только за сделанное, private details left out",
    "⎿ Interrupted · What should Claude do instead? The orchestrator waits for the operator to say what next",
]

/// A screen as the daemon draws it for a size: cleared, every word at its
/// absolute column, each line reached by CR and a cursor down.
private func paint(_ cols: Int, _ rows: Int) -> String {
    var lines: [[(Int, String)]] = []
    for paragraph in text {
        var line: [(Int, String)] = []
        var col = 1
        for word in paragraph.split(separator: " ").map(String.init) {
            if col > 3 && col + word.utf16.count - 1 > cols {
                lines.append(line)
                line = []
                col = 3
            }
            line.append((col, word))
            col += word.utf16.count + 1
        }
        lines.append(line)
    }
    lines.append([(1, String(repeating: "─", count: cols))])
    lines.append([(3, "⏸"), (5, "manual"), (12, "mode")])
    while lines.count < rows { lines.insert([], at: 0) }
    return "\u{1b}[2J\u{1b}[H" + lines.suffix(rows).map { $0.map { "\u{1b}[\($0.0)G\($0.1)" }.joined() }.joined(separator: "\r\u{1b}[1B")
}

private final class Quiet: TerminalDelegate, Sendable {
    func send(source: Terminal, data: ArraySlice<UInt8>) {}
}

private let quiet = Quiet()

private func makeTerminal(_ cols: Int, _ rows: Int) -> Terminal {
    Terminal(delegate: quiet, options: TerminalOptions(cols: cols, rows: rows, convertEol: true, scrollback: 2000))
}

private func feed(_ terminal: Terminal, _ bytes: ArraySlice<UInt8>) {
    terminal.terminalLock.withLock { terminal.feed(buffer: bytes) }
}

/// The rows a terminal shows, as text.
private func screen(_ terminal: Terminal) -> [String] {
    terminal.contentSnapshot(region: .viewport).rows.map(\.text)
}

/// What a fresh attach at this size shows in a terminal of termCols × termRows.
private func freshAttach(_ cols: Int, _ rows: Int, _ termCols: Int? = nil, _ termRows: Int? = nil) -> [String] {
    let terminal = makeTerminal(termCols ?? cols, termRows ?? rows)
    feed(terminal, Array(paint(cols, rows).utf8)[...])
    return screen(terminal)
}

private func bytes(_ text: String) -> [UInt8] { Array(text.utf8) }

/// Timers that fire when a test says: all at once (tick, as fakeTimers), the
/// oldest (fireOldest, as steppedTimers), or by a clock (advance, as clockTimers).
@MainActor
private final class Clock: TerminalTimers {
    var now = 0
    var next = 1
    var pending: [Int: (at: Int, fire: @MainActor () -> Void)] = [:]
    var armed: [Int] = []
    let keepsTime: Bool

    init(keepsTime: Bool = false) { self.keepsTime = keepsTime }

    func after(_ ms: Int, _ fire: @escaping @MainActor () -> Void) -> Int {
        let id = next
        next += 1
        pending[id] = (now + ms, fire)
        armed.append(ms)
        return id
    }

    func cancel(_ id: Int) { pending[id] = nil }
    var count: Int { pending.count }

    /// Every armed timer once, a clock that keeps time a second on.
    func tick() {
        if keepsTime { return advance(1000) }
        for id in pending.keys.sorted() {
            guard let timer = pending.removeValue(forKey: id) else { continue }
            timer.fire()
        }
    }

    func fireOldest() {
        guard let id = pending.keys.min(), let timer = pending.removeValue(forKey: id) else { return }
        timer.fire()
    }

    func advance(_ ms: Int) {
        let end = now + ms
        while let (id, timer) = pending.filter({ $0.value.at <= end }).min(by: { ($0.value.at, $0.key) < ($1.value.at, $1.key) }) {
            pending[id] = nil
            now = timer.at
            timer.fire()
        }
        now = end
    }
}

/// One socket: the size it attached at and the resizes sent through it.
@MainActor
private final class Socket {
    let at: Geometry
    var sent: [Geometry] = []
    var open = true
    init(at: Geometry) { self.at = at }
}

/// A terminal in a pane, as LiveTerminal drives its follower.
@MainActor
private final class Client {
    var pane: (cols: Int, rows: Int, hidden: Bool)
    let terminal: Terminal
    let timers: Clock
    var follower: SizeFollower!
    var socket: Socket
    var standing = 0
    /// Arrived, not drawn yet: xterm reads a moment after a piece arrives.
    var inbox: [(Int, [UInt8])] = []

    init(cols: Int, rows: Int, timers: Clock) {
        pane = (cols, rows, false)
        terminal = makeTerminal(cols, rows)
        self.timers = timers
        socket = Socket(at: Geometry(cols: cols, rows: rows))
        follower = SizeFollower(timers: timers, host: .init(
            fit: { [unowned self] in
                guard let size = TerminalSizing.fitted(width: pane.hidden ? 0 : 1, height: 1, cols: pane.cols, rows: pane.rows) else {
                    return nil
                }
                if size.cols != terminal.cols || size.rows != terminal.rows {
                    terminal.terminalLock.withLock { terminal.resize(cols: size.cols, rows: size.rows) }
                }
                return size
            },
            screen: { [unowned self] in Geometry(cols: terminal.cols, rows: terminal.rows) },
            widest: { [unowned self] in
                SizeFollower.widestRow(terminal.contentSnapshot(region: .history(maximumScrollbackRows: 0)).rows.map {
                    $0.cells.map { TerminalCell(text: $0.text, width: $0.width) }
                })
            },
            send: { [unowned self] size in socket.sent.append(size) },
            standing: { [unowned self] in standing += 1 }))
        follower.connected(at: socket.at)
    }

    var resizes: [Geometry] { socket.sent }

    /// What the daemon sends through `on`, by default the current socket: a
    /// socket closed or replaced delivers nothing.
    func serverSend(_ data: [UInt8], on: Socket? = nil) {
        guard (on ?? socket) === socket, socket.open else { return }
        inbox.append((follower.arrived(), data))
    }

    func drawn() {
        for (piece, data) in inbox {
            feed(terminal, data[...])
            follower.parse(data[...], piece: piece)
        }
        inbox = []
    }

    func close() {
        socket.open = false
        follower.closed()
    }

    /// A new socket, as a reconnect opens: attached at the pane's size.
    func reconnect() {
        follower.closed()
        socket = Socket(at: Geometry(cols: terminal.cols, rows: terminal.rows))
        follower.connected(at: socket.at)
    }

    func stop() {
        socket.open = false
        follower.stop()
    }
}

/// The daemon reduced to one size for the session, set by an attach and a
/// resize, and a repaint for every attacher whenever it changes.
@MainActor
private final class Daemon {
    var cols = 0
    var rows = 0
    var piece = 4096
    var repaints = 0
    var attached: [(client: Client, socket: Socket, read: Int)] = []

    func repaint() {
        repaints += 1
        let painted = bytes(paint(cols, rows))
        for entry in attached {
            for at in stride(from: 0, to: painted.count, by: piece) {
                entry.client.serverSend(Array(painted[at..<min(at + piece, painted.count)]), on: entry.socket)
            }
        }
    }

    func attach(_ client: Client, repaint: Bool = true) {
        cols = client.socket.at.cols
        rows = client.socket.at.rows
        attached.append((client, client.socket, 0))
        client.follower.ready()
        if repaint { self.repaint() }
    }

    func another(_ cols: Int, _ rows: Int) {
        self.cols = cols
        self.rows = rows
        repaint()
    }

    /// The session goes to the size of the attacher that attached last: the
    /// last resize of its the daemon took in, or its attach's.
    func restoreLast() {
        guard let last = attached.last else { return }
        let told = last.socket.sent.prefix(last.read).last ?? last.socket.at
        cols = told.cols
        rows = told.rows
        repaint()
    }

    func visit(_ cols: Int, _ rows: Int) -> () -> Void {
        another(cols, rows)
        return { self.restoreLast() }
    }

    func passing(_ cols: Int, _ rows: Int) { visit(cols, rows)() }

    func leave(_ client: Client) {
        attached.removeAll { $0.client === client }
        restoreLast()
    }

    func pump() {
        var resized = false
        for i in attached.indices {
            let sent = attached[i].socket.sent
            if attached[i].read < sent.count {
                cols = sent[sent.count - 1].cols
                rows = sent[sent.count - 1].rows
                attached[i].read = sent.count
                resized = true
            }
        }
        if resized { repaint() }
    }

    var size: [Int] { [cols, rows] }
}

@MainActor
private func attach(_ daemon: Daemon, _ cols: Int, _ rows: Int, timers: Clock = Clock()) -> Client {
    let client = Client(cols: cols, rows: rows, timers: timers)
    daemon.attach(client)
    // xterm draws every terminal's stream while the test awaits; here, by hand.
    for entry in daemon.attached { entry.client.drawn() }
    return client
}

/// Every armed timer fires, the daemon takes in what was sent, every terminal draws.
@MainActor
private func round(_ daemon: Daemon, _ clients: Client...) {
    for client in clients { client.timers.tick() }
    daemon.pump()
    for client in clients { client.drawn() }
}

private func g(_ cols: Int, _ rows: Int) -> Geometry { Geometry(cols: cols, rows: rows) }

// --- the scanner ------------------------------------------------------------------------

@Test func scannerReadsSequencesCutBetweenPieces() {
    var scanner = CsiScanner()
    var found: [String] = []
    let record: (UInt8, [Int]) -> Void = { found.append("\(Character(UnicodeScalar($0)))\($1)") }
    for piece in ["x\u{1b}", "[1", "2;", "34H\u{1b}[", "?25h\u{1b}[2J\u{1b}]0;[9G", "\u{7}\u{1b}[", "4:3m\u{1b}[ q\u{1b}[B"] {
        scanner.scan(Array(piece.utf8)[...], record)
    }
    // ?25h has a prefix, the [9G inside the OSC is its title, " q" has an intermediate.
    #expect(found == ["H[12, 34]", "J[2]", "m[4]", "B[0]"])
}

@Test func widestRowSkipsBlanksAndCountsWideCells() {
    let rows = [
        [TerminalCell(text: "a", width: 1), TerminalCell(text: " ", width: 1), TerminalCell(text: "", width: 1)],
        [TerminalCell(text: "", width: 1), TerminalCell(text: "中", width: 2), TerminalCell(text: "", width: 0)],
    ]
    #expect(SizeFollower.widestRow(rows) == 3)
    #expect(SizeFollower.widestRow([]) == 0)
}

// --- terminalwidth.test.js ----------------------------------------------------------------

@MainActor @Test func aWiderSessionIsTakenBackAndTheScreenIsAFreshAttach() {
    let daemon = Daemon()
    let column = attach(daemon, 76, 40)
    let expected = freshAttach(76, 40)
    #expect(screen(column.terminal) == expected, "the terminal starts right")

    daemon.another(120, 40)
    column.drawn()
    #expect(screen(column.terminal) != expected, "a frame for 120 columns drawn into 76 is wrong")
    #expect(column.resizes.isEmpty)
    #expect(column.timers.armed == [150])

    round(daemon, column)
    #expect(column.resizes == [g(76, 40)])
    #expect(daemon.size == [76, 40])
    #expect(screen(column.terminal) == expected)

    for _ in 0..<3 { round(daemon, column) }
    #expect(column.resizes.count == 1, "a screen that fits asks for nothing more")
    #expect(column.timers.count == 0, "and leaves no timer behind")
}

@MainActor @Test func aTallerSessionIsTakenBackToo() {
    let daemon = Daemon()
    let column = attach(daemon, 76, 40)
    let expected = freshAttach(76, 40)
    daemon.another(76, 60)
    column.drawn()
    #expect(screen(column.terminal) != expected, "a frame for 60 rows drawn into 40 is wrong at the bottom")
    round(daemon, column)
    #expect(column.resizes == [g(76, 40)])
    #expect(screen(column.terminal) == expected)
}

@MainActor @Test func aScreenThatArrivedBeforeASizeWasSentSendsNoOther() {
    let daemon = Daemon()
    let column = attach(daemon, 76, 40)
    column.pane.cols = 70
    column.follower.paneMoved()
    daemon.another(120, 40)
    column.timers.tick()
    #expect(column.resizes == [g(70, 40)], "the pane's size went out before the wide screen was read")
    column.drawn()
    for _ in 0..<3 { column.timers.tick() }
    #expect(column.resizes.count == 1, "a screen from before the size went out was taken back")
    daemon.pump()
    column.drawn()
    for _ in 0..<3 { round(daemon, column) }
    #expect(column.resizes.count == 1)
    #expect(screen(column.terminal) == freshAttach(70, 40))
}

@MainActor @Test func aWideFrameInManyPiecesTakesTheSizeBackOnce() {
    let daemon = Daemon()
    let column = attach(daemon, 76, 40)
    daemon.piece = 64
    daemon.another(120, 40)
    column.drawn()
    round(daemon, column)
    #expect(column.resizes.count == 1)
}

@MainActor @Test func aSessionKeptBiggerIsTakenBackThreeTimesThenAfterPausesOf10_30_60() {
    let daemon = Daemon()
    let timers = Clock(keepsTime: true)
    let column = attach(daemon, 76, 40, timers: timers)
    var bySecond: [Int] = []
    for _ in 0..<300 {
        daemon.another(120, 40)
        column.drawn()
        timers.advance(1000)
        daemon.pump()
        column.drawn()
        bySecond.append(column.resizes.count)
    }
    let said = Comment(rawValue: "resizes by second: \(bySecond)")
    #expect(Array(bySecond.prefix(4)) == [1, 2, 3, 3], said)
    #expect([bySecond[11], bySecond[12], bySecond[14]] == [3, 4, 6], said)
    #expect([bySecond[43], bySecond[44], bySecond[46]] == [6, 7, 9], said)
    #expect([bySecond[105], bySecond[106]] == [9, 10], said)
    let total = column.resizes.count
    #expect(total == 21, said)

    column.pane.cols = 70
    column.follower.paneMoved()
    timers.advance(1000)
    daemon.pump()
    column.drawn()
    #expect(column.resizes.last == g(70, 40), "the pane's new size is sent")
    daemon.another(120, 40)
    column.drawn()
    timers.advance(1000)
    daemon.pump()
    column.drawn()
    #expect(column.resizes.count == total + 2, "a pane of a new size takes the session back again at once")
}

private let fitting: [(String, String)] = [
    ("the last column itself", "\u{1b}[5;76H|\u{1b}[76G|"),
    ("a row past the bottom", "\u{1b}[41;1Hx\u{1b}[999;1Hstatus"),
    ("the alternate screen", "\u{1b}[?1049h\u{1b}[2J\u{1b}[1;1Htop\u{1b}[40;76Hz\u{1b}[?1049l"),
    ("wide characters at the right edge", "\u{1b}[1;75H中文🟢\u{1b}[2;76H🟢"),
    ("an application asking where the corner is", "\u{1b}[999;999H\u{1b}[6n"),
    ("a cursor moved right past the edge", "\u{1b}[1G\u{1b}[200Cx"),
    ("a cursor moved down onto the last row", "\u{1b}[38;1H\u{1b}[1Bx\u{1b}[1;1H\u{1b}[39B"),
    ("an application finding the bottom", "\u{1b}[1;1H\u{1b}[999B"),
    ("colours and private modes", "\u{1b}[38;2;255;120;0mred\u{1b}[0m\u{1b}[?2026h\u{1b}[?25l\u{1b}[?2026l"),
]

@MainActor @Test func positionsThatFitAreNoReason() {
    let daemon = Daemon()
    let column = attach(daemon, 76, 40)
    for (what, sequence) in fitting {
        column.serverSend(bytes(sequence))
        column.drawn()
        round(daemon, column)
        round(daemon, column)
        #expect(column.resizes.isEmpty, "\(what) sent a resize")
        #expect(column.timers.count == 0, "\(what) left a timer armed")
    }
}

@MainActor @Test func aColumnPastTheEdgeSplitAcrossPiecesIsRead() {
    for (what, first, second) in [("CHA", "\u{1b}[1", "20Gx"), ("CUP", "\u{1b}[1;1", "20Hx"), ("HVP", "\u{1b}[1;1", "20fx"), ("HPA", "\u{1b}[12", "0`x")] {
        let daemon = Daemon()
        let column = attach(daemon, 76, 40)
        column.serverSend(bytes(first))
        column.serverSend(bytes(second))
        column.drawn()
        round(daemon, column)
        #expect(column.resizes == [g(76, 40)], "\(what)")
        column.stop()
    }
}

@MainActor @Test func twoTerminalsOfDifferentWidthsSettleOnTheNarrowerWithoutTakingTurns() {
    let daemon = Daemon()
    let column = attach(daemon, 76, 40)
    let wide = attach(daemon, 120, 40)
    #expect(daemon.size == [120, 40])
    for _ in 0..<8 { round(daemon, column, wide) }
    #expect(column.resizes.count == 1)
    #expect(wide.resizes.isEmpty)
    #expect(daemon.size == [76, 40])
    #expect(screen(column.terminal) == freshAttach(76, 40))
    #expect(screen(wide.terminal) == freshAttach(76, 40, 120))

    for visit in 1...3 {
        daemon.passing(120, 40)
        for _ in 0..<4 { round(daemon, column, wide) }
        #expect(column.resizes.count == 1 + visit, "after visit \(visit)")
        #expect(wide.resizes.isEmpty)
        #expect(screen(column.terminal) == freshAttach(76, 40))
    }

    let leave = daemon.visit(120, 40)
    for _ in 0..<4 { round(daemon, column, wide) }
    #expect(column.resizes.count == 5, "taken back while the visitor is still attached")
    leave()
    for _ in 0..<4 { round(daemon, column, wide) }
    #expect(column.resizes.count == 6, "and again once it has left")
    #expect(wide.resizes.isEmpty)
    #expect(screen(column.terminal) == freshAttach(76, 40))

    let second = Daemon()
    let wideFirst = attach(second, 120, 40)
    let narrowLast = attach(second, 76, 40)
    for _ in 0..<8 { round(second, wideFirst, narrowLast) }
    #expect(wideFirst.resizes.count + narrowLast.resizes.count == 0)
}

// addon-fit's NaN for a display: none element has no Swift counterpart: a pane
// with no layout is no room at all (TerminalSizing.fitted).
@MainActor @Test func aTerminalThatCannotBeMeasuredTakesNothingBack() {
    for (what, change) in [("no layout", { (c: Client) in c.pane.hidden = true }), ("no room", { (c: Client) in c.pane = (2, 1, false) })] {
        let daemon = Daemon()
        let column = attach(daemon, 76, 40)
        change(column)
        daemon.another(120, 40)
        column.drawn()
        for _ in 0..<3 { round(daemon, column) }
        #expect(column.resizes.isEmpty, "\(what) sent a resize")
        #expect(column.terminal.cols == 76, "\(what) changed the terminal's columns")
        column.stop()
    }
}

@MainActor @Test func aTerminalBackInViewTakesBackWhatItCouldNotWhileHidden() {
    let daemon = Daemon()
    let column = attach(daemon, 76, 40)
    column.pane.hidden = true
    daemon.another(120, 40)
    column.drawn()
    for _ in 0..<3 { round(daemon, column) }
    #expect(column.resizes.isEmpty)
    column.pane.hidden = false
    column.follower.paneMoved()
    for _ in 0..<3 { round(daemon, column) }
    #expect(column.resizes == [g(76, 40)])
    #expect(screen(column.terminal) == freshAttach(76, 40))
}

@MainActor @Test func aPaneWithNoRoomIsNotSentAsASize() {
    let daemon = Daemon()
    let column = attach(daemon, 76, 40)
    column.pane = (2, 1, false)
    column.follower.paneMoved()
    for _ in 0..<3 { round(daemon, column) }
    #expect(column.resizes.isEmpty)
}

@MainActor @Test func aStreamThatEndsDropsItsTakeBack() {
    let daemon = Daemon()
    let column = attach(daemon, 76, 40)
    daemon.another(120, 40)
    column.drawn()
    #expect(column.timers.count == 1)
    column.close()
    #expect(column.timers.count == 0, "a take-back outlived its stream")
}

@MainActor @Test func aWideScreenReadAfterTheStreamClosedArmsNothing() {
    let daemon = Daemon()
    let column = attach(daemon, 76, 40)
    daemon.another(120, 40)
    column.close()
    column.drawn()
    #expect(column.timers.count == 0, "armed \(column.timers.armed)")
}

@MainActor @Test func aWideScreenFromBeforeAReconnectSendsNoSize() {
    let daemon = Daemon()
    let column = attach(daemon, 76, 40)
    daemon.another(120, 40)
    column.close()
    column.reconnect()
    daemon.attach(column, repaint: false)
    column.drawn()
    for _ in 0..<3 { column.timers.tick() }
    #expect(column.resizes.isEmpty)
    daemon.repaint()
    column.drawn()
    for _ in 0..<3 {
        column.timers.tick()
        daemon.pump()
        column.drawn()
    }
    #expect(column.resizes.isEmpty)
    #expect(screen(column.terminal) == freshAttach(76, 40))
}

@MainActor @Test func aWideningNoticedWhileThePaneMovesIsTakenBackOnceAtWhereItStops() {
    let daemon = Daemon()
    let column = attach(daemon, 76, 40)
    daemon.another(120, 40)
    column.drawn()
    column.pane.cols = 72
    column.follower.paneMoved()
    column.timers.fireOldest()
    #expect(column.resizes.isEmpty, "the wait ended mid-drag and sent a size the pane only passed through")
    column.pane.cols = 70
    column.follower.paneMoved()
    for _ in 0..<3 { round(daemon, column) }
    #expect(column.resizes == [g(70, 40)])
    #expect(screen(column.terminal) == freshAttach(70, 40))
}

@MainActor @Test func aTakeBackThatCannotMeasureSaysSo() {
    let daemon = Daemon()
    let column = attach(daemon, 76, 40)
    let before = column.standing
    column.pane.hidden = true
    daemon.another(120, 40)
    column.drawn()
    round(daemon, column)
    #expect(column.follower.unfitted)
    #expect(column.standing > before)
}

@MainActor @Test func twoTerminalsThatDifferSettleOnTheSmallerOfEach() {
    for (what, cols, rows) in [("wider and taller", 120, 60), ("wider and shorter", 120, 24), ("narrower and taller", 60, 60),
                               ("narrower and shorter", 60, 24)] {
        let daemon = Daemon()
        let column = attach(daemon, 76, 40)
        let other = attach(daemon, cols, rows)
        var history: [String] = []
        for _ in 0..<8 {
            round(daemon, column, other)
            history.append("\(daemon.cols)×\(daemon.rows)")
        }
        let fit = [min(76, cols), min(40, rows)]
        let said = Comment(rawValue: "\(what): \(history); this \(column.resizes), the other \(other.resizes)")
        #expect(daemon.size == fit, said)
        #expect(column.resizes.count + other.resizes.count <= 1, said)
        #expect(screen(column.terminal) == freshAttach(fit[0], fit[1], 76, 40), said)
        #expect(screen(other.terminal) == freshAttach(fit[0], fit[1], cols, rows), said)
        column.stop()
        other.stop()
    }
}

@MainActor @Test func aTallAndAWideTerminalSettleOn76By40() {
    let daemon = Daemon()
    let tall = attach(daemon, 76, 60)
    let wide = attach(daemon, 120, 40)
    var history: [String] = []
    for _ in 0..<12 {
        round(daemon, tall, wide)
        history.append("\(daemon.cols)×\(daemon.rows)")
    }
    #expect(Array(history.prefix(2)) == ["76×40", "76×40"], "\(history)")
    #expect(tall.resizes.count + wide.resizes.count == 1)
    #expect(screen(tall.terminal) == freshAttach(76, 40, 76, 60))
    #expect(screen(wide.terminal) == freshAttach(76, 40, 120, 40))
}

@MainActor @Test func threeTerminalsSettleOnTheSmallestAndAgainWhenTheLastLeaves() {
    let daemon = Daemon()
    var terms = [attach(daemon, 76, 60), attach(daemon, 120, 40), attach(daemon, 100, 50)]
    let sent = { terms.map(\.resizes.count).reduce(0, +) }
    var history: [String] = []
    for _ in 0..<8 {
        for t in terms { t.timers.tick() }
        daemon.pump()
        for t in terms { t.drawn() }
        history.append("\(daemon.cols)×\(daemon.rows)")
    }
    #expect(daemon.size == [76, 40], "\(history)")
    #expect(sent() <= 3)
    for t in terms { #expect(screen(t.terminal) == freshAttach(76, 40, t.pane.cols, t.pane.rows)) }
    #expect(Array(history.suffix(4)) == ["76×40", "76×40", "76×40", "76×40"])

    let before = terms[0].resizes.count + terms[1].resizes.count
    let last = terms.removeLast()
    daemon.leave(last)
    last.stop()
    history = []
    for _ in 0..<8 {
        round(daemon, terms[0], terms[1])
        history.append("\(daemon.cols)×\(daemon.rows)")
    }
    #expect(daemon.size == [76, 40], "\(history)")
    #expect(sent() - before <= 1)
    for t in terms { #expect(screen(t.terminal) == freshAttach(76, 40, t.pane.cols, t.pane.rows)) }
}

@MainActor @Test func theRowsATakeBackReadsStartOverWhenASizeIsSent() {
    let daemon = Daemon()
    let column = attach(daemon, 76, 80)
    daemon.another(76, 60)
    column.drawn()
    column.pane.rows = 70
    column.follower.paneMoved()
    column.timers.tick()
    #expect(column.resizes == [g(76, 70)])
    column.serverSend(bytes("\u{1b}[H" + String(repeating: "x\r\u{1b}[1B", count: 39) + "x\u{1b}[1;100Hx"))
    column.drawn()
    column.timers.tick()
    #expect(column.resizes.last == g(76, 40), "rows from a screen for 60 rows outlived the size sent after it")
}

@MainActor
private func afterOwnSize() -> Client {
    let daemon = Daemon()
    let column = attach(daemon, 76, 40)
    column.pane.cols = 70
    column.follower.paneMoved()
    column.timers.tick()
    #expect(column.resizes == [g(70, 40)])
    return column
}

@MainActor @Test func withNothingPlacedATakeBackKeepsItsOwnRows() {
    let column = afterOwnSize()
    column.serverSend(bytes("\u{1b}[120Gx"))
    column.drawn()
    column.timers.tick()
    #expect(column.resizes.last == g(70, 40))
}

@MainActor @Test func rowsPast200MovesByMoreAndRowsBelowTheTerminalAreNotRead() {
    let column = afterOwnSize()
    column.serverSend(bytes("\u{1b}[10;1Hx\u{1b}[60;1Hx\u{1b}[1;1H\u{1b}[10;1H\u{1b}[999;1Hx\u{1b}[1Bx\u{1b}[250Bx\u{1b}[1Bx\u{1b}[120Gx"))
    column.drawn()
    column.timers.tick()
    #expect(column.resizes.last == g(70, 12))
}

@MainActor @Test func aTakeBackDueMidScreenWaitsForTheWholeScreen() {
    let daemon = Daemon()
    let column = attach(daemon, 76, 40)
    let painted = bytes(paint(120, 24))
    let half = painted.count / 2
    column.serverSend(Array(painted[..<half]))
    column.drawn()
    column.serverSend(Array(painted[half...]))
    column.timers.tick()
    #expect(column.resizes.isEmpty, "a take-back read the session's size from half a screen")
    column.drawn()
    column.timers.tick()
    #expect(column.resizes == [g(76, 24)])
}

@MainActor @Test func aTakeBackWaitsForWhatHadArrivedNotForAStreamThatKeepsArriving() {
    let clock = Clock(keepsTime: true)
    let daemon = Daemon()
    let column = attach(daemon, 76, 40, timers: clock)
    daemon.another(120, 40)
    column.drawn()
    var elapsed = 0
    while column.resizes.isEmpty && elapsed < 3000 {
        column.serverSend(bytes("\u{1b}[?25l"))
        clock.advance(50)
        elapsed += 50
        column.drawn()
    }
    #expect(column.resizes == [g(76, 40)])
    #expect(elapsed <= 500, "taken back only after \(elapsed) ms")
}

@MainActor @Test func twoQuietMinutesStartThePausesOver() {
    for (quiet, pause) in [(110, 60), (125, 10)] {
        let clock = Clock(keepsTime: true)
        let daemon = Daemon()
        let column = attach(daemon, 76, 40, timers: clock)
        let second = { (widen: Bool) -> Int in
            if widen {
                daemon.another(120, 40)
                column.drawn()
            }
            clock.advance(1000)
            daemon.pump()
            column.drawn()
            return column.resizes.count
        }
        for _ in 0..<15 { _ = second(true) }
        #expect(column.resizes.count == 6)
        for _ in 0..<quiet { _ = second(false) }
        let counts = (0..<80).map { _ in second(true) }
        let said = Comment(rawValue: "after \(quiet) s, by second: \(counts)")
        #expect(Array(counts.prefix(3)) == [7, 8, 9], said)
        #expect((counts.firstIndex(of: 10) ?? -1) - (counts.firstIndex(of: 9) ?? 0) == pause, said)
        column.stop()
    }
}

@MainActor @Test func theColumnsATakeBackReadsAreTheScreenNotScrolledBackHistory() {
    let daemon = Daemon()
    let column = attach(daemon, 76, 40)
    daemon.another(120, 40)
    column.drawn()
    round(daemon, column)
    #expect(column.resizes == [g(76, 40)])

    // History as wide as the terminal, as a wide screen wrapped earlier leaves.
    column.serverSend(bytes(String(repeating: String(repeating: "h", count: 76) + "\r\n", count: 50)))
    daemon.another(60, 60)
    column.drawn()
    let buffer = column.terminal.buffer
    buffer.yDisp = max(0, buffer.yDisp - 30)
    let shown = column.terminal.contentSnapshot(region: .viewport)
    #expect(shown.capturedRange.lowerBound < shown.liveTopRow, "the view shows history")
    column.timers.tick()
    #expect(column.resizes.last == g(60, 40), "a take-back read its columns from the history in view")
}

@MainActor @Test func aPausedColumnTakesTheSessionBackWhenThePauseIsOver() {
    let clock = Clock(keepsTime: true)
    let daemon = Daemon()
    let column = attach(daemon, 76, 40, timers: clock)
    let passive = attach(daemon, 120, 40, timers: clock)
    let run = { (ms: Int) in
        for _ in stride(from: 0, to: ms, by: 250) {
            clock.advance(250)
            daemon.pump()
            column.drawn()
            passive.drawn()
        }
    }
    run(2000)
    #expect(column.resizes.count == 1)
    var leave = daemon.visit(120, 40)
    run(1500)
    leave()
    run(3000)
    #expect(column.resizes.count == 3, "the third take-back pauses")
    leave = daemon.visit(120, 40)
    run(1500)
    leave()
    run(3000)
    #expect(column.resizes.count == 3, "nothing is taken back in the pause")
    #expect(screen(column.terminal) != freshAttach(76, 40), "and the screen is broken meanwhile")
    run(30000)
    #expect(column.resizes.count == 4, "the pause over, the session is taken back once")
    #expect(daemon.size == [76, 40])
    #expect(screen(column.terminal) == freshAttach(76, 40))
    #expect(passive.resizes.isEmpty)
}

@MainActor @Test func aSessionThatFitsAgainByThePauseEndIsNotTakenBack() {
    let clock = Clock(keepsTime: true)
    let daemon = Daemon()
    let column = attach(daemon, 76, 40, timers: clock)
    for _ in 0..<3 {
        daemon.another(120, 40)
        column.drawn()
        clock.advance(1000)
        daemon.pump()
        column.drawn()
    }
    #expect(column.resizes.count == 3)
    daemon.another(120, 40)
    column.drawn()
    daemon.another(76, 40)
    column.drawn()
    clock.advance(20000)
    daemon.pump()
    column.drawn()
    #expect(column.resizes.count == 3)
}

@MainActor @Test func theRowsATakeBackReadsCountFromOneAndKeepTheLowest() {
    let column = afterOwnSize()
    column.serverSend(bytes("\u{1b}[10;1Hx\u{1b}[5Bx\u{1b}[3Ax\u{1b}[20dx\u{1b}[2Ax\u{1b}[120Gx"))
    column.drawn()
    column.timers.tick()
    #expect(column.resizes.last == g(70, 20))
}

@MainActor @Test func afterASmallerAttacherLeavesUsingTheTerminalGivesThePaneBackOnce() {
    for what in ["focus", "typing"] {
        let daemon = Daemon()
        let column = attach(daemon, 44, 39)
        let leave = daemon.visit(120, 24)
        for _ in 0..<4 { round(daemon, column) }
        #expect(column.resizes == [g(44, 24)], "\(what)")
        leave()
        for _ in 0..<4 { round(daemon, column) }
        #expect(daemon.size == [44, 24], "\(what)")

        column.follower.used() // LiveTerminal: the focus, and every byte the terminal sends
        for _ in 0..<4 { round(daemon, column) }
        #expect(column.resizes.last == g(44, 39), "\(what)")
        #expect(daemon.size == [44, 39])
        #expect(screen(column.terminal) == freshAttach(44, 39))

        for _ in 0..<3 {
            column.follower.used()
            column.follower.used()
            round(daemon, column)
        }
        #expect(column.resizes.count == 2, "\(what): \(column.resizes)")
        column.stop()
    }
}

@MainActor @Test func aSmallerAttacherStillThereCostsOneRoundNotALoop() {
    let daemon = Daemon()
    let column = attach(daemon, 44, 39)
    let small = attach(daemon, 120, 24)
    for _ in 0..<8 { round(daemon, column, small) }
    #expect(daemon.size == [44, 24])
    #expect(column.resizes.count == 1)

    for _ in 0..<4 {
        column.follower.used()
        column.follower.used()
        for _ in 0..<4 { round(daemon, column, small) }
    }
    let said = Comment(rawValue: "this \(column.resizes), the smaller \(small.resizes)")
    #expect(column.resizes.count == 2, said)
    #expect(small.resizes.count == 1, said)
    #expect(daemon.size == [44, 24], said)
    #expect(screen(column.terminal) == freshAttach(44, 24, 44, 39), said)
    #expect(screen(small.terminal) == freshAttach(44, 24, 120, 24), said)

    daemon.leave(small)
    small.stop()
    for _ in 0..<4 { round(daemon, column) }
    #expect(daemon.size == [44, 39])
    #expect(column.resizes.count == 2)
}

@MainActor @Test func aStoppedFollowerLeavesNoTimer() {
    let daemon = Daemon()
    let column = attach(daemon, 76, 40)
    daemon.another(120, 40)
    column.drawn()
    round(daemon, column)
    column.follower.paneMoved()
    #expect(column.timers.count > 0)
    column.stop()
    #expect(column.timers.count == 0)
}

@MainActor @Test func takingInputSendsTheObserversSizeOnceWithoutARepaint() {
    let client = Client(cols: 80, rows: 24, timers: Clock())
    client.follower.ready(writable: false)
    #expect(client.resizes.isEmpty)
    client.follower.ready(writable: true)
    client.follower.ready(writable: true)
    client.follower.paneMoved()
    client.timers.tick()
    #expect(client.resizes == [Geometry(cols: 80, rows: 24)])
}

@MainActor @Test func aHiddenObserverSendsItsGeometryWhenVisibleAndForgetsThePreviousLeaseOnReconnect() {
    let client = Client(cols: 80, rows: 24, timers: Clock())
    client.follower.ready(writable: false)
    client.pane.hidden = true
    client.follower.ready(writable: true)
    #expect(client.resizes.isEmpty)
    client.pane.hidden = false
    client.follower.paneMoved()
    client.timers.tick()
    #expect(client.resizes == [Geometry(cols: 80, rows: 24)])
    client.follower.ready(writable: false)
    client.reconnect()
    client.follower.ready(writable: true)
    #expect(client.resizes.isEmpty)
}

@Test func streamedCyrillicUpdatesSurviveDockResize() {
    let sentence = "Дизайнера не завезли, зато работаю. Если серьёзно — терминал Antigravity выглядит как есть, а если это проверка возврата в чат, то сообщение дошло, всё на месте."
    let terminal = makeTerminal(51, 16)
    for cols in [51, 144, 56] {
        terminal.terminalLock.withLock { terminal.resize(cols: cols, rows: 16) }
        let width = cols - 1
        let cells = Array(sentence)
        let starts = stride(from: 0, to: cells.count, by: width)
        for start in starts {
            let line = start / width + 1
            feed(terminal, bytes("\u{1b}[\(line);1H\u{1b}[2K" + String(repeating: "?", count: min(cells.count - start, width)))[...])
        }
        for start in starts {
            let end = min(cells.count, start + width)
            for offset in stride(from: start, to: end, by: 7) {
                let patch = String(cells[offset..<min(end, offset + 7)])
                let address = "\u{1b}[\(start / width + 1);\(offset - start + 1)H"
                for byte in (address + patch).utf8 { feed(terminal, [byte][...]) }
            }
        }
        #expect(screen(terminal).prefix((cells.count + width - 1) / width).joined() == sentence)
    }
}

@Test func terminalResizesAfterSplitSynchronizedPaint() {
    var paint = CsiScanner()
    for byte in "\u{1b}[?2026h".utf8 { paint.scan([byte][...]) { _, _ in } }
    #expect(paint.synchronized)
    for byte in "Дизайнера\u{1b}[2;5Hтекст".utf8 { paint.scan([byte][...]) { _, _ in } }
    #expect(paint.synchronized)
    for byte in "\u{1b}[?2026l".utf8 { paint.scan([byte][...]) { _, _ in } }
    #expect(!paint.synchronized)
    #expect(paint.completedPaints == 1)
    paint.scan(bytes("\u{1b}[?2026hтекст\u{1b}[?2026l")[...]) { _, _ in }
    #expect(paint.completedPaints == 2)
}

@Test func resizeResponseKeepsByteOrderUntilTheFrameIsComplete() {
    var paint = GridRepaint()
    let parts = bytes("\u{1b}[?2026h\u{1b}[3;1HДизайнера не завезли\u{1b}[?2026l")
    for i in parts.indices {
        let ready = paint.append([parts[i]][...])
        #expect(ready == (i == parts.count - 1))
    }
    #expect(paint.bytes == parts)
    var plain = GridRepaint()
    let ready = plain.append(bytes("ready")[...])
    #expect(ready)
}
