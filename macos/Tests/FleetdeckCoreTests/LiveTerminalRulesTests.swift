import Foundation
import Testing
@testable import FleetdeckCore

@Test func imageOnlyPasteAsksLocalCodexToReadTheClipboard() {
    for type in ["public.png", "public.tiff", "public.jpeg"] {
        #expect(TerminalPaste.action(session: "codex:probe", types: [type]) == .send(0x16))
    }
    #expect(TerminalPaste.action(session: "codex:probe", types: ["public.svg-image"]) == .unsupported)
}

@Test func textAndFilePastesKeepTheirTerminalSemantics() {
    for types in [[], ["public.utf8-plain-text"], ["public.png", "public.utf8-plain-text"], ["public.file-url", "public.tiff"]] {
        #expect(TerminalPaste.action(session: "codex:probe", types: types) == .standard)
    }
    #expect(TerminalPaste.action(session: "ab12cd34", types: ["public.png"]) == .standard)
}

// --- reconnecting ---------------------------------------------------------------------

@Test func reconnectWaitsOneTwoFiveThenTen() {
    let waits = (0..<6).map { TerminalReconnect.delay(afterFailures: $0) }
    #expect(waits == [.seconds(1), .seconds(2), .seconds(5), .seconds(10), .seconds(10), .seconds(10)])
}

@Test func reconnectGivesUpOnlyOnEndingsItCannotFix() {
    #expect([4000, 4001, 4404].allSatisfy(TerminalReconnect.isFinal))
    #expect(![4002, 4003, 4401, 4403, 4503, 1006, 1000].contains(where: TerminalReconnect.isFinal))
}

@Test func retriedEndingsDoNotAdviseReopening() {
    let en = Strings(language: "en")
    #expect(en[TerminalReconnect.retriedKey(4403)] == "the panel did not accept this terminal's token")
    #expect(en[TerminalReconnect.retriedKey(4503)] == "the daemon is not running")
    #expect(en[TerminalReconnect.retriedKey(1006)] == "the terminal lost its connection")
}

// --- close words ----------------------------------------------------------------------

@Test func closeMessagesSpeakRussian() {
    let ru = Strings(language: "ru")
    #expect(TerminalProtocol.closeMessage(code: 4000, reason: "", strings: ru) == "сессия завершилась")
    #expect(TerminalProtocol.closeMessage(code: 4001, reason: "kicked: tty 3", strings: ru) == "сессию открыли в другом окне: tty 3")
    #expect(TerminalProtocol.closeMessage(code: 1011, reason: "boom", strings: ru)
        == "связь с терминалом потеряна — откройте сессию заново, чтобы переподключиться: boom")
}

@Test func everyCloseCodeHasWordsInBothLanguages() {
    for code in [4000, 4001, 4002, 4003, 4401, 4403, 4404, 4503] {
        for language in ["en", "ru"] {
            let said = TerminalProtocol.closeMessage(code: code, reason: "", strings: Strings(language: language))
            #expect(!said.hasPrefix("terminal_"), "code \(code) in \(language)")
        }
    }
}

// --- the token ------------------------------------------------------------------------

@Test func tokenAnswers() {
    #expect(TerminalProtocol.token(status: 200, body: Data(#"{"token":"abc"}"#.utf8)) == .token("abc"))
    #expect(TerminalProtocol.token(status: 200, body: Data(#"{"token":""}"#.utf8))
        == .refused("the panel answered without a terminal token"))
    #expect(TerminalProtocol.token(status: 503, body: Data(#"{"error":"no terminal token"}"#.utf8)) == .refused("no terminal token"))
    #expect(TerminalProtocol.token(status: 503, body: Data("nope".utf8)) == .refused("HTTP 503"))
}

@Test func endpointsForTheTerminal() throws {
    let local = try #require(PanelEndpoints(page: "http://127.0.0.1:7779/?fleet=x"))
    #expect(local.terminalToken.absoluteString == "http://127.0.0.1:7779/api/terminal-token")
    #expect(local.settings.absoluteString == "http://127.0.0.1:7779/api/settings")
    #expect(local.pty(short: "a/b", geometry: Geometry(cols: 80, rows: 24)).absoluteString
        == "ws://127.0.0.1:7779/api/sessions/a%2Fb/pty?cols=80&rows=24")
    let secure = try #require(PanelEndpoints(page: "https://panel.example"))
    #expect(secure.pty(short: "fed9", geometry: Geometry(cols: 100, rows: 30)).absoluteString
        == "wss://panel.example/api/sessions/fed9/pty?cols=100&rows=30")
}

// --- the type -------------------------------------------------------------------------

@Test func fontStepsStayInRange() {
    #expect(TerminalFont.next(from: 12, step: 1) == 13)
    #expect(TerminalFont.next(from: 24, step: 1) == 24)
    #expect(TerminalFont.next(from: 9, step: -1) == 9)
    #expect(TerminalFont.next(from: 20, step: 0) == 12)
    #expect(TerminalFont.clamp(100) == 24)
    #expect(TerminalFont.clamp(-3) == 9)
    #expect(TerminalFont.clamp(.nan) == 12)
}

@Test func fontKeysAreCommandAlone() {
    #expect(TerminalFont.step(key: "=", command: true, control: false, option: false) == 1)
    #expect(TerminalFont.step(key: "+", command: true, control: false, option: false) == 1)
    #expect(TerminalFont.step(key: "-", command: true, control: false, option: false) == -1)
    #expect(TerminalFont.step(key: "0", command: true, control: false, option: false) == 0)
    #expect(TerminalFont.step(key: "=", command: false, control: true, option: false) == nil)
    #expect(TerminalFont.step(key: "=", command: true, control: true, option: false) == nil)
    #expect(TerminalFont.step(key: "-", command: true, control: false, option: true) == nil)
    #expect(TerminalFont.step(key: "f", command: true, control: false, option: false) == nil)
}

@Test func storedFontSizeIsTrustedOnlyWhenItIsANumber() {
    #expect(TerminalFont.stored(nil) == nil)
    #expect(TerminalFont.stored("garbage") == nil)
    #expect(TerminalFont.stored(" 14 ") == 14)
    #expect(TerminalFont.stored(NSNumber(value: 40)) == 24)
    #expect(TerminalFont.configValue(12) == 0)
    #expect(TerminalFont.configValue(15) == 15)
}

// --- following the pane ---------------------------------------------------------------

@Test func noSizeIsSentForAPaneWithNothingToMeasure() {
    #expect(TerminalSizing.fitted(width: 0, height: 0, cols: 80, rows: 25) == nil)
    #expect(TerminalSizing.fitted(width: 30, height: 300, cols: 2, rows: 20) == nil)
    #expect(TerminalSizing.fitted(width: 300, height: 10, cols: 40, rows: 1) == nil)
    #expect(TerminalSizing.fitted(width: 300, height: 200, cols: 3, rows: 2) == Geometry(cols: 3, rows: 2))
}

@Test func sizeNoteNamesTheSession() {
    #expect(TerminalSizing.sizeNote(fontSize: 13, atLimit: false, cols: 76, rows: 25, strings: Strings(language: "en"))
        == "13 px · session 76 × 25")
    #expect(TerminalSizing.sizeNote(fontSize: 24, atLimit: true, cols: 40, rows: 12, strings: Strings(language: "ru"))
        == "24 px (предел) · сессия 40 × 12")
}

// --- wiki links -----------------------------------------------------------------------

private func cells(_ text: String) -> [TerminalCell] {
    // A wide character takes its cell and a continuation cell of width 0.
    text.flatMap { ch -> [TerminalCell] in
        (ch.unicodeScalars.first?.value ?? 0) >= 0x2E80 ? [TerminalCell(text: String(ch), width: 2), TerminalCell(text: "", width: 0)]
            : [TerminalCell(text: String(ch), width: 1)]
    }
}

@Test func wikiLinkTargetsFollowLinkParts() {
    #expect(WikiLinks.target("T-12 fix#part") == "T-12 fix")
    #expect(WikiLinks.target(" name | label ") == "name")
    #expect(WikiLinks.find(in: "see [[a]] and [[b|B]] but not [[]] or [[ |x]]").map(\.target) == ["a", "b"])
    #expect(WikiLinks.find(in: "[[a\nb]] [[c[d]]").map(\.target) == [])
}

@Test func wikiLinksAreCountedInCells() {
    let row = WikiLinks.inRow(cells("ok [[T-1 card]] x"))
    #expect(row == [CellLink(start: 3, end: 15, target: "T-1 card")])
    // Two wide characters before the link push it two cells further.
    let wide = WikiLinks.inRow(cells("漢字 [[name]]"))
    #expect(wide == [CellLink(start: 5, end: 13, target: "name")])
    // A wide character inside the link counts its two cells.
    let inside = WikiLinks.inRow(cells("[[漢]]"))
    #expect(inside == [CellLink(start: 0, end: 6, target: "漢")])
}

@Test func unwrittenCellsReadAsSpaces() {
    var row = cells("[[a]]")
    row.append(TerminalCell(text: "", width: 1))
    row += cells("[[b]]")
    #expect(WikiLinks.inRow(row) == [CellLink(start: 0, end: 5, target: "a"), CellLink(start: 6, end: 11, target: "b")])
}

@Test func cardsAreFoundByNoteName() {
    let cards = [CardHead(path: "/b/active/T-1 fix.md", id: "T-1", title: nil), CardHead(path: nil, id: "x", title: nil),
                 CardHead(path: "/b/done/notes.md.md", id: nil, title: nil)]
    #expect(WikiLinks.cardPath(for: "T-1 fix", in: cards) == "/b/active/T-1 fix.md")
    #expect(WikiLinks.cardPath(for: "notes.md", in: cards) == "/b/done/notes.md.md")
    #expect(WikiLinks.cardPath(for: "T-1", in: cards) == nil)
    #expect(WikiLinks.noteName("x/y.md") == "y")
    #expect(WikiLinks.noteName("plain") == "plain")
}

// --- colours --------------------------------------------------------------------------

@Test func paletteFollowsAppCSS() {
    let light = TerminalPalette(dark: false)
    #expect([light.background, light.foreground, light.cursor, light.selection] == ["#fbfbfc", "#1b1c20", "#4f56d9", "#f1f1f4"])
    let dark = TerminalPalette(dark: true, accent: "teal")
    #expect([dark.background, dark.foreground, dark.cursor, dark.selection] == ["#0c0d11", "#e6e7ea", "#2dd4bf", "#1f2126"])
    let darkGround = TerminalPalette(dark: false, accent: "rose", terminalBackground: "dark")
    #expect([darkGround.background, darkGround.foreground, darkGround.cursor] == ["#0c0d11", "#e6e7ea", "#d6336c"])
    #expect(TerminalPalette(dark: false, accent: "nope").cursor == "#4f56d9")
    let rgb = TerminalPalette.rgb("#ff8000")
    #expect(rgb?.0 == 1 && rgb?.2 == 0)
    #expect(TerminalPalette.rgb("red") == nil)
}

@Test func snapshotCarriesTheTerminalLook() throws {
    let snap = try Snapshot.decode(Data(#"{"terminalFontSize":15,"accent":"blue","terminalBackground":"dark"}"#.utf8))
    #expect(snap.terminalFontSize == 15 && snap.accent == "blue" && snap.terminalBackground == "dark")
    #expect(try Snapshot.decode(Data("{}".utf8)).terminalFontSize == 0)
}

@Test func terminalThemeFollowsTheSystemOnlyWithoutAnExplicitChoice() throws {
    let snap = try Snapshot.decode(Data(#"{"accent":"teal","terminalBackground":"dark"}"#.utf8))
    let light = TerminalPalette(dark: false, accent: "teal", terminalBackground: "dark")
    let dark = TerminalPalette(dark: true, accent: "teal", terminalBackground: "dark")
    #expect(TerminalPalette(themeChoice: "light", systemDark: true, snapshot: snap) == light)
    #expect(TerminalPalette(themeChoice: "dark", systemDark: false, snapshot: snap) == dark)
    #expect(TerminalPalette(themeChoice: "", systemDark: true, snapshot: snap) == dark)
    #expect(TerminalPalette(themeChoice: "", systemDark: false, snapshot: snap) == light)
}

@Test func agyExpansionUsesControlOAcrossLayouts() {
    for character in ["o", "O", "щ"] {
        #expect(TerminalShortcut.expand(session: "antigravity:probe", key: character, physicalO: true, controlOnly: true) == 0x0f)
    }
    #expect(TerminalShortcut.expand(session: "codex:probe", key: "o", physicalO: true, controlOnly: true) == nil)
    #expect(TerminalShortcut.expand(session: "antigravity:probe", key: "0", physicalO: false, controlOnly: true) == nil)
    #expect(TerminalShortcut.expand(session: "antigravity:probe", key: "o", physicalO: true, controlOnly: false) == nil)
}
