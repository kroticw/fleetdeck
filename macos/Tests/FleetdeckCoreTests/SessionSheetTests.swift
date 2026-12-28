import Foundation
import Testing
@testable import FleetdeckCore

// The session sheet's rules (web/js/session.js and requests.js, and their
// tests web/tests/session.test.js and requests.test.js).

private let t = Strings(language: "en")

private func cards(_ json: String) -> [SessionCard] { try! JSONDecoder().decode([SessionCard].self, from: Data(json.utf8)) }
private func requests(_ json: String) -> [CodexRequest] { try! JSONDecoder().decode([CodexRequest].self, from: Data(json.utf8)) }

// --- the head ------------------------------------------------------------------------

@Test func theHeadNamesTheSessionWithItsVerdictFolderCostAndContext() {
    let snap = snapshot(#"{"sessions":[{"short":"ab12","label":"Fix it","name":"x","model":"opus","cwd":"/Users/me/src/app","waiting":"yes","costUSD":1.234,"context":{"tokens":50,"window":200}}]}"#)
    let head = SessionHead.of(snap, short: "ab12")
    #expect(head.title == "Fix it", "the operator's label first")
    #expect(head.mark == "FI")
    #expect(head.state == .waiting)
    #expect(t[head.state.wordKey] == "waiting for an answer")
    #expect(head.meta == "opus · ~/src/app")
    #expect(head.cost == "$1.23")
    #expect(head.context == "25%")
}

@Test func aSessionNotListedIsNamedByItsShortIdNeverByNothing() {
    let head = SessionHead.of(snapshot(#"{"sessions":[]}"#), short: "ab12cd")
    #expect(head.title == "ab12cd")
    #expect(head.mark == "AB")
    #expect(head.state == .working)
    #expect(head.meta.isEmpty && head.cost.isEmpty && head.context.isEmpty)
    #expect(SessionHead.of(nil, short: "zz").title == "zz")
}

@Test func anIdleSessionIsIdleAndAnyOtherIsWorking() {
    let snap = snapshot(#"{"sessions":[{"short":"a","state":"idle","waiting":"no"},{"short":"b","state":"busy","waiting":"unknown"}]}"#)
    #expect(SessionHead.of(snap, short: "a").state == .idle)
    #expect(SessionHead.of(snap, short: "b").state == .working)
}

@Test func theMetaLineWritesTheHomeAsTildeAndLeavesTheRest() {
    #expect(metaLine(model: "sonnet", cwd: "/home/u/x") == "sonnet · ~/x")
    #expect(metaLine(model: nil, cwd: "/opt/Users/me") == "/opt/Users/me")
    #expect(metaLine(model: "m", cwd: nil) == "m")
    #expect(metaLine(model: nil, cwd: nil) == "")
}

// --- the cards row --------------------------------------------------------------------

@Test func theRowReadsFirstThenTheChainNoneOrTheFailure() {
    var h = CardsHistory()
    #expect(h.row == .loading, "a history on its way says so, never a blank row")
    let first = h.snapshot(snapshot(#"{"sessions":[]}"#), short: "ab")
    #expect(first == 1)
    h.answered(1, .success([]))
    #expect(h.row == .none)
    let chain = cards(#"[{"id":"T-1","title":"a","stage":"done","archived":true},{"id":"T-2","path":"/b/T-2.md"}]"#)
    h.answered(1, .success(chain))
    #expect(h.row == .chain(chain))
    h.answered(1, .failure(Refusal("board unreadable")))
    #expect(h.row == .failed("board unreadable"))
}

@Test func theHistoryIsAskedAgainWhenTheSessionsCardsChangeAndAfterAFailure() {
    var h = CardsHistory()
    let one = snapshot(#"{"cards":[{"path":"/b/T-1.md","session":"ab","stage":"active"},{"path":"/b/T-9.md","session":"zz"}]}"#)
    #expect(h.snapshot(one, short: "ab") == 1)
    h.answered(1, .success([]))
    #expect(h.snapshot(one, short: "ab") == nil, "not on every snapshot")
    let otherMoved = snapshot(#"{"cards":[{"path":"/b/T-1.md","session":"ab","stage":"active"},{"path":"/b/T-9.md","session":"zz","stage":"done"}]}"#)
    #expect(h.snapshot(otherMoved, short: "ab") == nil, "another session's card is not this one's history")
    let closed = snapshot(#"{"cards":[{"path":"/b/T-1.md","session":" ab ","stage":"done"}]}"#)
    #expect(h.snapshot(closed, short: "ab") == 2)
    h.answered(2, .failure(Refusal("x")))
    #expect(h.snapshot(closed, short: "ab") == 3, "a failed history is asked for again with the next snapshot")
}

@Test func snapshotsDoNotDisplaceASlowHistoryRetry() throws {
    var history = CardsHistory()
    let snap = snapshot(#"{"cards":[{"path":"/a","session":"ab"}]}"#)
    let firstRequest = history.snapshot(snap, short: "ab")
    let first = try #require(firstRequest)
    history.answered(first, .failure(Refusal("offline")))
    let retryRequest = history.snapshot(snap, short: "ab")
    let retry = try #require(retryRequest)
    #expect(history.snapshot(snap, short: "ab") == nil)
    history.answered(retry, .failure(Refusal("busy")))
    #expect(history.row == .failed("busy"))
    let nextRequest = history.snapshot(snap, short: "ab")
    let next = try #require(nextRequest)
    #expect(history.snapshot(snap, short: "ab") == nil)
    let chain = cards(#"[{"path":"/a"}]"#)
    history.answered(next, .success(chain))
    #expect(history.row == .chain(chain))
    #expect(history.snapshot(snap, short: "ab") == nil)
}

@Test func changedCardsAndReopeningSupersedeAPendingRetry() throws {
    var history = CardsHistory()
    let before = snapshot(#"{"cards":[]}"#)
    let after = snapshot(#"{"cards":[{"path":"/a","session":"ab"}]}"#)
    let firstRequest = history.snapshot(before, short: "ab")
    let first = try #require(firstRequest)
    history.answered(first, .failure(Refusal("offline")))
    let retryRequest = history.snapshot(before, short: "ab")
    let retry = try #require(retryRequest)
    let changedRequest = history.snapshot(after, short: "ab")
    let changed = try #require(changedRequest)
    history.answered(retry, .success([]))
    #expect(history.row == .failed("offline"))
    #expect(history.snapshot(after, short: "ab") == nil)
    history.cancel()
    let reopenedRequest = history.snapshot(after, short: "ab")
    let reopened = try #require(reopenedRequest)
    history.answered(changed, .failure(Refusal("late")))
    #expect(history.row == .failed("offline"))
    history.answered(reopened, .success([]))
    #expect(history.row == .none)
}

@Test func anOlderAnswerIsNeverDrawnOverANewerOne() {
    var h = CardsHistory()
    _ = h.snapshot(snapshot(#"{"cards":[]}"#), short: "ab")
    _ = h.snapshot(snapshot(#"{"cards":[{"path":"/p","session":"ab"}]}"#), short: "ab")
    let newer = cards(#"[{"id":"T-2"}]"#)
    h.answered(2, .success(newer))
    h.answered(1, .success([]))
    #expect(h.row == .chain(newer))
    h.cancel()
    h.answered(2, .success([]))
    #expect(h.row == .chain(newer), "nothing is drawn once the sheet goes")
}

@Test func aCardOnTheBoardOpensAndAnArchivedOneIsText() {
    let both = cards(#"[{"id":"T-1","title":"Fix","stage":"done","created":"2026-01-02","archived":true},{"path":"/b/T-2.md","stage":"active"}]"#)
    #expect(!both[0].openable)
    #expect(both[1].openable)
    #expect(both[0].label == "Fix")
    #expect(both[1].label == "/b/T-2.md")
    #expect(both[0].hint(t) == "T-1 Fix — done, 2026-01-02 — archived")
    #expect(both[1].hint(t) == "active")
}

// --- a Codex session's requests ---------------------------------------------------------

@Test func aCommandIsShownAsItWillRunWithItsThreeAnswers() {
    let r = requests(#"[{"kind":"command","token":"k1","command":"rm -rf build","cwd":"/w","reason":"clean"}]"#)[0]
    #expect(r.shape(t) == .approval(title: "Codex asks to run", command: "rm -rf build", details: ["in: /w", "why: clean"]))
    #expect(CodexRequest.decisions == ["accept", "decline", "cancel"])
    let file = requests(#"[{"kind":"fileChange","token":"k2","grantRoot":"/w"}]"#)[0]
    #expect(file.shape(t) == .approval(title: "Codex asks to change files", command: nil, details: ["write access to: /w"]))
}

@Test func questionsWithOptionsAreChosenAndAnsweredTogether() throws {
    let r = requests(#"[{"kind":"userInput","token":"k","questions":[{"id":"a","question":"one?","options":["x","y"]},{"id":"b","header":"Two","options":["z"]}]}]"#)[0]
    guard case .choose(let qs) = r.shape(t) else { Issue.record("not a choice"); return }
    #expect(qs.map(\.id) == ["a", "b"])
    var c = RequestChoices()
    c["a", in: r] = "x"
    #expect(c.answer(for: r) == nil)
    c["a", in: r] = "y"
    #expect(c.answer(for: r) == nil)
    c["b", in: r] = "z"
    let answer = c.answer(for: r)
    #expect(answer == RequestAnswer(token: "k", answers: ["a": ["y"], "b": ["z"]]))
    let body = try JSONSerialization.jsonObject(with: JSONEncoder().encode(answer)) as? [String: Any]
    #expect(body?["decision"] == nil, "an answer carries the choices only")
    let decided = try JSONSerialization.jsonObject(with: JSONEncoder().encode(RequestAnswer(token: "k", decision: "accept"))) as? [String: Any]
    #expect(decided?["decision"] as? String == "accept" && decided?["answers"] == nil)
}

@Test func freeTextUsesTheSessionAndUnknownRequestsStayInTerminal() {
    let free = requests(#"[{"kind":"userInput","token":"k","questions":[{"id":"a","question":"why?","options":[]}]}]"#)[0]
    #expect(free.shape(t) == .choose(free.questions))
    var choices = RequestChoices()
    choices["a", in: free] = "because"
    #expect(choices.answer(for: free) == RequestAnswer(token: "k", answers: ["a": ["because"]]))
    let other = requests(#"[{"kind":"mcp","token":"k","method":"elicit"}]"#)[0]
    #expect(other.shape(t) == .inTerminal(["\(t["request_in_terminal"]): elicit"]))
}

@Test func aBlankAnswerAndAnAnswerForAnotherTokenCannotCompleteARequest() {
    let entries = requests(#"[{"kind":"userInput","token":"old","questions":[{"id":"a","options":[]}]},{"kind":"userInput","token":"new","questions":[{"id":"a","options":[]}]}]"#)
    var draft = RequestChoices()
    draft["a", in: entries[0]] = " \n "
    #expect(draft.answer(for: entries[0]) == nil)
    draft["a", in: entries[0]] = " old "
    #expect(draft.answer(for: entries[0])?.answers == ["a": [" old "]])
    #expect(draft["a", in: entries[1]].isEmpty)
    #expect(draft.answer(for: entries[1]) == nil)
    draft["a", in: entries[1]] = "new answer"
    #expect(draft.answer(for: entries[0]) == nil)
    #expect(draft.answer(for: entries[1]) == RequestAnswer(token: "new", answers: ["a": ["new answer"]]))
}

@Test func theRequestsAreAskedForWhileTheSessionWaitsAtMostEveryThreeSeconds() {
    let now = Date()
    #expect(RequestPoll.due(waits: true, shown: false, now: now, last: nil))
    #expect(!RequestPoll.due(waits: false, shown: false, now: now, last: nil), "nothing waits and nothing shown")
    #expect(RequestPoll.due(waits: false, shown: true, now: now, last: now.addingTimeInterval(-5)), "shown ones can go")
    #expect(!RequestPoll.due(waits: true, shown: true, now: now, last: now.addingTimeInterval(-1)))
    #expect(RequestPoll.due(waits: true, shown: true, now: now, last: now.addingTimeInterval(-3)))
}

// --- the addresses ------------------------------------------------------------------------

@Test func theSheetsAddressesAreTheSessionsInItsFleet() {
    let e = PanelEndpoints(page: "http://127.0.0.1:7777/?fleet=work")!
    #expect(e.cards(short: "ab12").absoluteString == "http://127.0.0.1:7777/api/sessions/ab12/cards?fleet=work")
    #expect(e.requests(id: "codex:x").absoluteString == "http://127.0.0.1:7777/api/sessions/codex:x/requests")
    #expect(e.respond(id: "codex:x").absoluteString == "http://127.0.0.1:7777/api/sessions/codex:x/requests/respond")
}

@Test func requestsOpenOnlyByHandAndNeverCarryOverToANewQuestion() {
    var panel = RequestDisclosure()
    panel.update(tokens: ["first"], failed: false)
    #expect(panel.available && !panel.expanded)
    panel.toggle()
    panel.update(tokens: ["first"], failed: false)
    #expect(panel.expanded)
    panel.update(tokens: ["second"], failed: false)
    #expect(panel.available && !panel.expanded)
    panel.toggle()
    panel.update(tokens: [], failed: false)
    #expect(!panel.available && !panel.expanded)
    panel.update(tokens: [], failed: true)
    #expect(panel.available && !panel.expanded)
    panel.toggle()
    #expect(panel.expanded)
    panel.toggle()
    #expect(!panel.expanded)
}

@Test func helperCardIsFoundByParticipantAndDoesNotBecomeItsOwner() throws {
    let snap = snapshot(#"{"cards":[{"path":"/a","id":"task","session":"owner","stage":"active"}],"teams":{"task":{"jobs":[{"id":"job","owner":"owner","provider":"junie","task":"test","state":"running","pendingDelivery":true,"session":"helper","base":"","worktree":"/tree","result":""}]}}}"#)
    let link = try #require(snap.participation(of: "helper"))
    #expect(link.card.path == "/a")
    #expect(link.card.session == "owner")
    #expect(link.job.needsDelivery)
    #expect(snap.participation(of: "owner") == nil)
    #expect(snap.participation(of: "") == nil)
    #expect(!CardsHistory.key(snap, short: "helper").isEmpty)
}

@Test func deliveryActionsRespectPermissionAndKeepFailureVisible() throws {
    var snap = snapshot(#"{"cards":[{"path":"/a","id":"task","session":"owner","stage":"active"}],"teams":{"task":{"allowed":["junie"],"jobs":[{"id":"job","owner":"owner","provider":"junie","task":"test","state":"running","pendingDelivery":true,"session":"helper","base":"","worktree":"/tree","result":""}]}}}"#)
    #expect(snap.canResend("helper"))
    snap.cards[0].stage = "done"
    #expect(!snap.canResend("helper"))
    snap.cards[0].stage = "active"
    snap.teams["task"]?.allowed = []
    #expect(!snap.canResend("helper"))
    #expect(snap.participation(of: "helper")?.job.needsDelivery == true)
    snap.teams["task"]?.jobs?[0].pendingDelivery = false
    snap.teams["task"]?.jobs?[0].state = "unknown"
    snap.teams["task"]?.jobs?[0].result = "delivery unknown"
    #expect(snap.deliveryWarning("helper", error: "delivery error") == "delivery error")
    #expect(snap.deliveryWarning("helper", error: "") == "delivery unknown")
    #expect(!snap.canResend("helper"))
}

@Test func waitingTransferPollsAfterAnEmptyInitialRead() throws {
    let now = Date()
    for id in ["antigravity:worker", "codex:worker"] {
        let snap = snapshot(#"{"sessions":[{"short":"\#(id)","state":"working"}]}"#)
        let json = #"{"operationId":"one","source":"\#(id)","revision":"r","state":"waiting","target":"","summary":"","warning":"","canInterrupt":false}"#
        let transfer = try JSONDecoder().decode(TransferView.self, from: Data(json.utf8))
        let last = now.addingTimeInterval(-3)
        #expect(!RequestPoll.due(session: id, snapshot: snap, transfer: nil, shown: false, now: now, last: last))
        #expect(!RequestPoll.due(session: id, snapshot: snap, transfer: transfer, shown: false, now: now, last: now))
        #expect(RequestPoll.due(session: id, snapshot: snap, transfer: transfer, shown: false, now: now, last: last))
    }
}

@Test func unansweredChatPollsWithoutANeedsBadge() {
    let now = Date()
    for id in ["codex:one", "antigravity:two"] {
        #expect(RequestPoll.due(session: id, snapshot: nil, transfer: nil, shown: false, now: now, last: now.addingTimeInterval(-4)))
    }
}

@Test func lateQuestionNeedsAnExplicitChoiceAndSend() throws {
    let q = requests(#"[{"kind":"userInput","token":"color","questions":[{"id":"c","question":"Цвет?","options":["Синий","Зелёный"]}]}]"#)[0]
    var choice = RequestChoices()
    #expect(choice.answer(for: q) == nil)
    choice["c", in: q] = "Синий"
    #expect(choice.answer(for: q)?.answers == ["c":["Синий"]])
    #expect(!Strings(language: "ru")["chat_question"].contains("Codex"))
}

@Test func secretQuestionsStayInTheTerminal() {
    let request = requests(#"[{"kind":"userInput","token":"s","questions":[{"id":"s","question":"Private","isSecret":true}]}]"#)[0]
    guard case .inTerminal = request.shape(Strings(language: "en")) else {
        Issue.record("Secret input must not become a visible chat draft")
        return
    }
}

@Test func junieProjectTrustShowsTheFolderAndTheSessionScope() {
    let request = requests(#"[{"kind":"projectTrust","token":"k","cwd":"/sample","command":"Trust this project?"}]"#)[0]
    #expect(request.shape(t) == .approval(title: "Junie asks to trust this project for this session", command: "Trust this project?", details: ["in: /sample"]))
}
