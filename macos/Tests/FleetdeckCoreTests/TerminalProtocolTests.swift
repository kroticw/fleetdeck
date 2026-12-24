import Foundation
import Testing
@testable import FleetdeckCore

private func object(_ text: String) throws -> [String: AnyHashable] {
    try #require(JSONSerialization.jsonObject(with: Data(text.utf8)) as? [String: AnyHashable])
}

@Test func authFrameCarriesTheToken() throws {
    #expect(try object(TerminalProtocol.authFrame(token: "s3cr\"et")) == ["type": "auth", "token": "s3cr\"et"])
}

@Test func resizeFrameCarriesGeometry() throws {
    let frame = TerminalProtocol.resizeFrame(Geometry(cols: 120, rows: 40))
    #expect(try object(frame) == ["type": "resize", "cols": 120, "rows": 40])
}

@Test func parsesReadyAndError() {
    #expect(TerminalProtocol.control(#"{"type":"ready","writable":true}"#) == .ready(writable: true))
    #expect(TerminalProtocol.control(#"{"type":"ready"}"#) == .ready(writable: false))
    #expect(TerminalProtocol.control(#"{"type":"error","error":"nope"}"#) == .error("nope"))
    #expect(TerminalProtocol.control("garbage") == .unknown)
}

@Test func ptyURLEncodesShortAndGeometry() {
    let url = TerminalProtocol.ptyURL(port: 7779, short: "a/b", geometry: Geometry(cols: 80, rows: 24))
    #expect(url.absoluteString == "ws://127.0.0.1:7779/api/sessions/a%2Fb/pty?cols=80&rows=24")
}

// The server refuses a geometry outside 1...500 x 1...200 (internal/server/pty.go).
@Test func geometryIsClampedToServerBounds() {
    #expect(Geometry(cols: 0, rows: 0) == Geometry(cols: 1, rows: 1))
    #expect(Geometry(cols: 900, rows: 900) == Geometry(cols: 500, rows: 200))
}

@Test func closeMessagesFollowTheWebPanel() {
    #expect(TerminalProtocol.closeMessage(code: 4000, reason: "") == "the session has ended")
    #expect(TerminalProtocol.closeMessage(code: 4001, reason: "kicked: by tty 3") == "the session was opened in another window: by tty 3")
    #expect(TerminalProtocol.closeMessage(code: 4001, reason: "") == "the session was opened in another window")
    #expect(TerminalProtocol.closeMessage(code: 1006, reason: "") == "the terminal connection was lost — reopen the session to reconnect")
    #expect(TerminalProtocol.closeMessage(code: 1011, reason: "boom") == "the terminal connection was lost — reopen the session to reconnect: boom")
}

// Every resize reshapes the session for everyone watching it, so a geometry
// already sent is never sent again.
@Test func resizeGateSendsOnlyChanges() {
    var gate = ResizeGate(attachedAt: Geometry(cols: 80, rows: 24))
    #expect(gate.next(Geometry(cols: 80, rows: 24)) == nil)
    #expect(gate.next(Geometry(cols: 100, rows: 24)) == Geometry(cols: 100, rows: 24))
    #expect(gate.next(Geometry(cols: 100, rows: 24)) == nil)
}

@Test func terminalIdentityFailuresExplainWhyInputIsRefused() {
    let ru = Strings(language: "ru")
    #expect(TerminalProtocol.closeMessage(code: 4409, reason: "", strings: ru).contains("другую беседу"))
    #expect(TerminalProtocol.closeMessage(code: 4504, reason: "").contains("login"))
}
