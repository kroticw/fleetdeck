import Foundation
import Testing
@testable import FleetdeckCore

// The orchestrator panel's choices (web/js/orchestrator.js) and the wheel
// (followWheel in web/js/liveterminal.js, web/tests/liveterminal.test.js).

private let t = Strings(language: "en")

// --- what fills the panel -----------------------------------------------------------

@Test func thePanelShowsTheTerminalOnlyOfAPinListedAndOpen() {
    let listed = snapshot(#"{"orchestratorSession":"a1","sessions":[{"short":"a1"},{"short":"b2"}]}"#)
    #expect(OrchestratorScreen.of(listed, folded: false) == .terminal(short: "a1"))
    #expect(OrchestratorScreen.of(listed, folded: true) == .folded, "a folded panel holds no terminal")
    #expect(OrchestratorScreen.of(nil, folded: false) == .connecting)
    #expect(OrchestratorScreen.of(snapshot(#"{"sessions":[{"short":"a1"}]}"#), folded: false) == .empty(reason: "no_orchestrator_thread"))
    #expect(OrchestratorScreen.of(snapshot(#"{"orchestratorSession":"","sessions":[]}"#), folded: false) == .empty(reason: "no_orchestrator_thread"))
    #expect(OrchestratorScreen.of(snapshot(#"{"orchestratorSession":"zz","sessions":[{"short":"a1"}]}"#), folded: false)
        == .empty(reason: "session_not_listed"))
    #expect(OrchestratorScreen.session(listed)?.short == "a1")
}

// --- the notes over the terminal ----------------------------------------------------

@Test func aMissingBriefIsSaidWithItsPathAndBeatsAForeignOne() {
    let missing = snapshot(#"{"orchestratorBriefMissing":true,"orchestratorBriefForeign":true,"orchestratorBriefPath":"/b/o.md"}"#)
    #expect(OrchestratorNotes.brief(missing, strings: t) == "\(t["orchestrator_brief_missing"]): /b/o.md")
    let foreign = snapshot(#"{"orchestratorBriefForeign":true}"#)
    #expect(OrchestratorNotes.brief(foreign, strings: t) == t["orchestrator_brief_foreign"])
    #expect(OrchestratorNotes.brief(snapshot("{}"), strings: t) == "")
    #expect(OrchestratorNotes.brief(nil, strings: t) == "")
}

@Test func theNotesAreTheLostStreamThenTheBrief() {
    let snap = snapshot(#"{"orchestratorBriefMissing":true}"#)
    #expect(OrchestratorNotes.of(snap, connected: true, everConnected: true, strings: t)
        == [OrchestratorNote(text: t["orchestrator_brief_missing"], problem: true)])
    #expect(OrchestratorNotes.of(snap, connected: false, everConnected: true, strings: t).map(\.text)
        == [t["offline"], t["orchestrator_brief_missing"]])
    #expect(OrchestratorNotes.of(nil, connected: false, everConnected: false, strings: t).isEmpty, "not lost before it ever came")
}

@Test func theWizardIsTheFleetsOwn() {
    #expect(OrchestratorNotes.wizard(origin: "http://127.0.0.1:7777", fleet: "work") == "http://127.0.0.1:7777/setup.html?fleet=work")
    #expect(OrchestratorNotes.wizard(origin: "http://127.0.0.1:7777", fleet: "a b&c") == "http://127.0.0.1:7777/setup.html?fleet=a%20b%26c")
    #expect(OrchestratorNotes.wizard(origin: "http://127.0.0.1:7777", fleet: nil) == "http://127.0.0.1:7777/setup.html")
}

// --- the wheel ----------------------------------------------------------------------

private let cell = 14.0

@Test func howFarAWheelEventAsksToMoveInLines() {
    #expect(WheelFollower.lines(delta: 70, mode: .pixel, cellHeight: cell, rows: 24) == 5)
    #expect(WheelFollower.lines(delta: -7, mode: .pixel, cellHeight: cell, rows: 24) == -0.5)
    #expect(WheelFollower.lines(delta: 3, mode: .line, cellHeight: cell, rows: 24) == 3)
    #expect(WheelFollower.lines(delta: -1, mode: .page, cellHeight: cell, rows: 24) == -24)
}

@Test func aWheelEventMovesAsFarAsAPageWouldOneReportPerLine() {
    var w = WheelFollower()
    #expect(w.take(delta: -100, mode: .pixel, cellHeight: cell, rows: 24) == -7, "100 pt over 14 pt cells is 7 lines up")
    var notch = WheelFollower()
    #expect(notch.take(delta: 3, mode: .line, cellHeight: cell, rows: 24) == 3, "an accelerated notch is all its lines, not one")
}

@Test func smallStepsAddUpWithNothingDamped() {
    var w = WheelFollower()
    let total = (0..<20).reduce(0) { sum, _ in sum + w.take(delta: -7, mode: .pixel, cellHeight: cell, rows: 24) }
    #expect(total == -10)
}

@Test func theTailOfAFlickCarriesTheViewAsFarAsAPage() {
    var w = WheelFollower()
    var total = 0.0, lines = 0
    for k in 0..<60 {
        let step = 20 * pow(0.93, Double(k))
        total += step
        lines += w.take(delta: -step, mode: .pixel, cellHeight: cell, rows: 24)
    }
    #expect(lines == -Int(total / cell))
}

@Test func turningBackStartsFromNothing() {
    var w = WheelFollower()
    let lines = [13.0, -1, -13].reduce(0) { $0 + w.take(delta: $1, mode: .pixel, cellHeight: cell, rows: 24) }
    #expect(lines == -1, "the line down that never happened ate the line up")
}

@Test func oneEventMovesAScreenAtMost() {
    var w = WheelFollower()
    #expect(w.take(delta: 5, mode: .page, cellHeight: cell, rows: 24) == 24)
}

@Test func nothingToMeasureMovesNothing() {
    var w = WheelFollower()
    #expect(w.take(delta: -100, mode: .pixel, cellHeight: 0, rows: 24) == 0)
    #expect(w.take(delta: 0, mode: .pixel, cellHeight: cell, rows: 24) == 0)
}

// --- the reports a wheel line becomes -----------------------------------------------

@Test func theMouseEncodingFollowsTheStreamAcrossChunks() {
    var m = MouseEncodingTracker()
    #expect(m.encoding == .x10)
    m.feed(Array("\u{1b}[?1000;10".utf8))
    m.feed(Array("06h".utf8))
    #expect(m.encoding == .sgr)
    m.feed(Array("\u{1b}[?1015h".utf8))
    #expect(m.encoding == .urxvt)
    m.feed(Array("\u{1b}[?1006l".utf8))
    #expect(m.encoding == .urxvt, "turning off a mode not in force changes nothing")
    m.feed(Array("\u{1b}[?1015l".utf8))
    #expect(m.encoding == .x10)
    m.feed(Array("\u{1b}[?1006h text \u{1b}c".utf8))
    #expect(m.encoding == .x10, "a full reset is X10 again")
    m.feed(Array("\u{1b}[?1006h\u{1b}[!p".utf8))
    #expect(m.encoding == .x10, "a soft reset too")
    m.feed(Array("\u{1b}[31m\u{1b}[?25h".utf8))
    #expect(m.encoding == .x10)
}

@Test func aWheelLineIsTheReportXtermWouldSend() {
    #expect(String(decoding: WheelReport.bytes(up: true, col: 4, row: 9, encoding: .sgr), as: UTF8.self) == "\u{1b}[<64;5;10M")
    #expect(String(decoding: WheelReport.bytes(up: false, col: 0, row: 0, meta: true, encoding: .sgr), as: UTF8.self) == "\u{1b}[<73;1;1M")
    #expect(WheelReport.bytes(up: true, col: 4, row: 9, encoding: .x10) == [0x1b, 0x5b, 0x4d, 96, 37, 42])
    #expect(String(decoding: WheelReport.bytes(up: false, col: 4, row: 9, encoding: .urxvt), as: UTF8.self) == "\u{1b}[97;5;10M")
    #expect(String(decoding: WheelReport.bytes(up: true, col: 0, row: 0, pixelX: 30, pixelY: 40, encoding: .sgrPixels), as: UTF8.self) == "\u{1b}[<64;31;41M")
}

@Test func stoppedOrchestratorOffersResumeInsteadOfAttaching() {
    let snap = snapshot(#"{"orchestratorSession":"codex:a","sessions":[{"short":"codex:a","lifecycle":"stopped"}]}"#)
    #expect(OrchestratorScreen.of(snap, folded: false) == .stopped(short: "codex:a"))
    #expect(OrchestratorScreen.of(snap, folded: true) == .folded)
}
