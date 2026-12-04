import Foundation
import Testing
@testable import FleetdeckCore

/// A session as the snapshot would carry it, from JSON fields.
func session(_ fields: [String: Any]) -> Session {
    var all = fields
    if all["short"] == nil { all["short"] = "s\(fields.count)" }
    let data = try! JSONSerialization.data(withJSONObject: all)
    return try! JSONDecoder().decode(Session.self, from: data)
}

func snapshot(_ json: String) -> Snapshot { try! Snapshot.decode(Data(json.utf8)) }

let en = Strings(language: "en")
let ru = Strings(language: "ru")

// --- grouping and ordering ---------------------------------------------------------

@Test func reposAreAlphabeticalWithNoRepoLast() {
    let groups = groupByRepo([
        session(["short": "a", "repo": "z/repo"]),
        session(["short": "b"]),
        session(["short": "c", "repo": "a/repo"]),
        session(["short": "d", "repo": "z/repo"]),
    ])
    #expect(groups.map(\.repo) == ["a/repo", "z/repo", ""])
    #expect(groups[1].sessions.map(\.short) == ["a", "d"])
}

@Test func domainsComeFirstEvenEmptyWithOwnFolderAndRepoSubgroups() throws {
    let snap = snapshot("""
    {"domains": [{"name": "work", "dir": "work", "repos": ["work/api", "work/web"]},
                 {"name": "empty", "repos": []}]}
    """)
    let groups = sessionGroups([
        session(["short": "loose", "repo": "other"]),
        session(["short": "own", "repo": "work"]),
        session(["short": "web", "repo": "work/web"]),
        session(["short": "api", "repo": "work/api"]),
    ], domains: snap.domains)
    #expect(groups.map(\.key) == ["domain:work", "domain:empty", "other"])
    let work = groups[0]
    #expect(work.own.map(\.short) == ["own"])
    #expect(work.subs.map(\.repo) == ["work/api", "work/web"])
    #expect(work.sessions.map(\.short) == ["own", "api", "web"])
    #expect(groups[1].sessions.isEmpty)
}

@Test func savedOrderGoesFirstAndUnknownKeysArePassedOver() {
    let out = byOrder(["a", "b", "c", "d"], key: { $0 }, saved: ["c", "gone", "a"])
    #expect(out == ["c", "a", "b", "d"])
}

@Test func moveKeyPutsAKeyBeforeOrAfterItsTarget() {
    #expect(moveKey(["a", "b", "c"], key: "a", target: "c", after: true) == ["b", "c", "a"])
    #expect(moveKey(["a", "b", "c"], key: "c", target: "a", after: false) == ["c", "a", "b"])
    #expect(moveKey(["a", "b"], key: "a", target: "x", after: false) == ["a", "b"])
}

@Test func runningSessionsAreWaitingFirstThenUserOrder() {
    let list = [
        session(["short": "a"]),
        session(["short": "b", "waiting": "yes"]),
        session(["short": "c", "lifecycle": "stopped"]),
        session(["short": "d", "stalled": true]),
    ]
    #expect(sessionOrder(list, key: "g", order: SessionOrder()).map(\.short) == ["b", "a", "d"])
    var order = SessionOrder()
    order.sessions["g"] = ["d", "nope"]
    #expect(sessionOrder(list, key: "g", order: order).map(\.short) == ["d", "b", "a"])
}

@Test func orderedGroupsFollowTheSavedTopAndSubOrders() {
    let snap = snapshot(#"{"domains": [{"name": "w", "repos": ["w/a", "w/b"]}]}"#)
    var order = SessionOrder()
    order.top = ["x", "domain:w"]
    order.subs["domain:w"] = ["w/b"]
    let groups = orderedGroups([
        session(["short": "1", "repo": "w/a"]),
        session(["short": "2", "repo": "w/b"]),
        session(["short": "3", "repo": "x"]),
    ], domains: snap.domains, order: order)
    #expect(groups.map(\.key) == ["x", "domain:w"])
    #expect(groups[1].subs.map(\.repo) == ["w/b", "w/a"])
}

@Test func severalFleetsSplitOwnUnclaimedAndOthers() {
    let snap = snapshot("""
    {"fleet": "a", "fleets": ["a", "b", "c"], "sessions": [
      {"short": "1", "fleets": ["a"]}, {"short": "2"}, {"short": "3", "fleets": ["b", "c"]},
      {"short": "4", "fleets": ["a", "b"]}]}
    """)
    let split = FleetSplit(snap)
    #expect(split.multi)
    #expect(split.own.map(\.short) == ["1", "4"])
    #expect(split.unclaimed.map(\.short) == ["2"])
    #expect(split.others.map(\.name) == ["b", "c"])
    #expect(split.others[0].sessions.map(\.short) == ["3"])
    #expect(split.others[1].sessions.map(\.short) == ["3"])
    #expect(!FleetSplit(snapshot(#"{"fleets": ["a"], "sessions": [{"short": "1"}]}"#)).multi)
}

// --- badges ------------------------------------------------------------------------

@Test func badgePriorityIsWaitingStartingUnansweredStalledNotReported() {
    let sixteenMinutes: Int64 = 16 * 60 * 1_000_000_000
    #expect(badge(session(["waiting": "yes", "stalled": true]), starting: true) == .waiting)
    #expect(badge(session(["waiting": "unknown", "stalled": true]), starting: true) == .starting)
    #expect(badge(session(["waiting": "unknown", "stalled": true, "unansweredFor": sixteenMinutes]), starting: false)
        == .unanswered(tool: nil))
    #expect(badge(session(["waiting": "unknown", "unansweredFor": sixteenMinutes, "inCall": ["tool": "Bash"]]),
                  starting: false) == .unanswered(tool: "Bash"))
    #expect(badge(session(["waiting": "unknown", "stalled": true, "unansweredFor": sixteenMinutes - 1]), starting: false)
        == .stalled)
    #expect(badge(session(["waiting": "no", "stalled": true]), starting: false) == .stalled)
    #expect(badge(session(["waiting": "unknown"]), starting: false) == .notReported)
    #expect(badge(session([:]), starting: false) == .notReported)
    #expect(badge(session(["waiting": "no"]), starting: false) == nil)
}

@Test func rowStateFollowsWaitingStalledStartingIdle() {
    #expect(rowState(session(["waiting": "yes", "stalled": true]), starting: true) == .waiting)
    #expect(rowState(session(["stalled": true]), starting: true) == .stalled)
    #expect(rowState(session(["state": "idle"]), starting: true) == .starting)
    #expect(rowState(session(["state": "idle"]), starting: false) == .idle)
    #expect(rowState(session(["state": "busy"]), starting: false) == .working)
}

@Test func reasonIsNeedsOrDetailWithoutTheEnvelopeAndIncomingAside() {
    let detail = #"<agent-message from="boss" id="m-1" at="10:00">do the thing</agent-message>"#
    let stalled = session(["waiting": "no", "stalled": true, "detail": detail])
    #expect(reason(stalled, strings: en) == RowReason(raw: "", text: "", incoming: "Incoming from boss: do the thing"))
    let words = session(["waiting": "yes", "needs": "permission to run make"])
    #expect(reason(words, strings: en).text == "permission to run make")
    let flag = session(["waiting": "unknown", "detail": "usage limit"])
    #expect(reason(flag, strings: en).text == "usage limit")
    let quiet = session(["waiting": "no", "detail": "hidden"])
    #expect(reason(quiet, strings: en) == RowReason(raw: "", text: "", incoming: ""))
    let wrapped = session(["waiting": "yes", "needs": #"<agent-message from="a">hi</agent-message>"#])
    #expect(reason(wrapped, strings: en).text == "a · hi")
}

// --- formatting ----------------------------------------------------------------------

@Test func silenceIsSecondsMinutesHoursDaysAndZeroIsUnmeasured() {
    let second: Int64 = 1_000_000_000
    #expect(silentLabel(0, strings: en) == "not measured")
    #expect(silentLabel(second / 10, strings: en) == "1s")
    #expect(silentLabel(59 * second, strings: en) == "59s")
    #expect(silentLabel(150 * second, strings: en) == "2m")
    #expect(silentLabel(3 * 3600 * second, strings: en) == "3h")
    #expect(silentLabel(50 * 3600 * second, strings: en) == "2d")
}

@Test func contextIsAPercentWithLevelsAndAnEstimateMark() {
    #expect(contextReading(nil) == nil)
    #expect(contextReading(Session.Context(tokens: 10, window: 0, estimated: nil)) == nil)
    let cool = contextReading(Session.Context(tokens: 49, window: 100, estimated: true))
    #expect(cool == ContextReading(percent: 49, fill: 49, level: .cool, estimated: true))
    #expect(cool?.label == "49% ~")
    #expect(contextReading(Session.Context(tokens: 50, window: 100, estimated: nil))?.level == .warm)
    #expect(contextReading(Session.Context(tokens: 80, window: 100, estimated: nil))?.level == .hot)
    let over = contextReading(Session.Context(tokens: 130, window: 100, estimated: false))
    #expect(over?.fill == 100 && over?.percent == 130 && over?.label == "130%")
}

@Test func costHasTwoDecimals() {
    #expect(costLabel(session(["costUSD": 1.5])) == "$1.50")
    #expect(costLabel(session([:])) == nil)
}

// --- envelopes ---------------------------------------------------------------------

@Test func envelopeTextUnwrapsAgentAndCrossSessionMessages() {
    #expect(envelopeText(#"<agent-message from="boss" at="10:00">hello</agent-message> note"#, strings: en)
        == "boss · 10:00 · hello\n\nnote")
    #expect(envelopeText(#"<cross-session-message from="sock" from-name="Ann">yo"#, strings: en) == "Ann · yo")
    #expect(envelopeText(#"<agent-message at="1">no sender</agent-message>"#, strings: en)
        == #"<agent-message at="1">no sender</agent-message>"#)
    #expect(envelopeText("plain words", strings: en) == "plain words")
    #expect(envelopeText("<task-notification><status>done</status><summary>built</summary></task-notification>",
                         strings: en) == "background task · done · built")
}

@Test func incomingMessageSplitsTypedTextAndEnvelopes() {
    let text = #"typed first<agent-message from="bot" id="m-1" at="t">and this</agent-message>"#
    let message = incomingMessage(text)
    #expect(message?.parts == [IncomingPart(from: "", body: "typed first"), IncomingPart(from: "bot", body: "and this")])
    #expect(incomingText(message!, strings: en) == "Incoming: typed first · Incoming from bot: and this")
    // A tag mid-text without id and at is the session's own words.
    #expect(incomingMessage(#"waiting for <agent-message from="x"> tag"#) == nil)
    #expect(incomingMessage("no tags") == nil)
}

@Test func incomingMessageDropsTheToolNote() {
    let note = "[m-abc123] This is a message from another agent and so on, answering into the void."
    let message = incomingMessage(#"<agent-message from="bot">hi "# + note + " bye")
    #expect(message?.parts.first?.body == "hi  bye")
}

// --- initials ----------------------------------------------------------------------

@Test func marksDropTheProjectPrefixAndSkipNumbers() {
    #expect(sessionMark(session(["short": "ab12", "name": "fleetdeck: колонка сессий — вид"])) == "КС")
    #expect(sessionMark(session(["short": "ab12", "name": "BS-27572 fix login"])) == "BF")
    #expect(sessionMark(session(["short": "ab12", "name": "spike"])) == "SP")
    #expect(sessionMark(session(["short": "ab12", "name": "x"])) == "X")
    #expect(sessionMark(session(["short": "ab12"])) == "AB")
    #expect(sessionMark(session(["short": "ab12", "name": "n", "label": "Deep Work"])) == "DW")
}

@Test func clashingMarksMoveAlongTheNameByShortId() {
    let marks = sessionMarks([
        session(["short": "b", "name": "fix login page"]),
        session(["short": "a", "name": "fix login button"]),
        session(["short": "c", "name": "other thing"]),
    ])
    #expect(marks["a"] == "FL")
    #expect(marks["b"] == "FP")
    #expect(marks["c"] == "OT")
}

// --- addresses ---------------------------------------------------------------------

@Test func endpointsComeFromThePanelPageURL() throws {
    let e = try #require(PanelEndpoints(page: "http://127.0.0.1:7777/?fleet=work"))
    #expect(e.origin == "http://127.0.0.1:7777")
    #expect(e.snapshot.absoluteString == "ws://127.0.0.1:7777/ws?fleet=work&cards=heads")
    #expect(e.label(sessionId: "a b/c").absoluteString == "http://127.0.0.1:7777/api/sessions/a%20b%2Fc/label")
    #expect(e.resume(short: "fed9").absoluteString == "http://127.0.0.1:7777/api/sessions/fed9/resume")
    let plain = try #require(PanelEndpoints(page: "http://127.0.0.1:7777/"))
    #expect(plain.snapshot.absoluteString == "ws://127.0.0.1:7777/ws?cards=heads")
    #expect(PanelEndpoints(page: "about:blank") == nil)
}

// --- starts ------------------------------------------------------------------------

@Test func startsTheDaemonDoesNotListYetAreRowsNamedByTheirCard() throws {
    let snap = snapshot("""
    {"starting": [{"card": "b/T-1.md", "since": "2026-12-04T10:00:00.123456789Z"},
                  {"card": "b/T-2.md", "since": "2026-12-04T10:00:09Z"},
                  {"card": "b/T-3.md", "since": "2026-12-04T10:00:00Z"}],
     "cards": [{"path": "b/T-1.md", "id": "T-1", "title": "First"}],
     "sessions": [{"short": "x", "cardPath": "b/T-3.md"}]}
    """)
    let now = try #require(parseGoTime("2026-12-04T10:00:10Z"))
    let rows = startingRows(snap, now: now)
    #expect(rows == [StartingRow(card: "b/T-1.md", name: "T-1 First", slow: true),
                     StartingRow(card: "b/T-2.md", name: "T-2.md", slow: false)])
}

@Test func languageFollowsTheSnapshotThenTheSystem() {
    #expect(Strings(language: "ru")["waiting"] == "Ждёт")
    #expect(Strings(language: nil, preferred: ["ru-RU"]).russian)
    #expect(!Strings(language: "", preferred: ["en-US"]).russian)
    // A key with no Russian says it in English.
    #expect(ru["waiting_unknown"] == "not reported")
}
