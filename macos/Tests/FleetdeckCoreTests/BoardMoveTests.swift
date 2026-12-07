import Foundation
import Synchronization
import Testing
@testable import FleetdeckCore

// --- web/tests/boardmove.test.js ---------------------------------------------------------

private let russian = Strings(language: "ru")

/// What the fake routes were asked, and what they answer.
final class Routes: Sendable {
    struct Patch: Equatable { var path, field, value, expect: String }

    let patched = Mutex<[Patch]>([])
    let started = Mutex<[String]>([])
    let patchAnswer = Mutex<Result<CardWrite, Refusal>>(.success(CardWrite(committed: true)))
    let startAnswer = Mutex<Result<StartWork, Refusal>>(.success(StartWork(ok: true, session: "abc12345")))

    var calls: MoveCalls {
        MoveCalls(patch: { path, field, value, expect throws(Refusal) in
            self.patched.withLock { $0.append(Patch(path: path, field: field, value: value, expect: expect)) }
            return try self.patchAnswer.withLock { $0 }.get()
        }, start: { card throws(Refusal) in
            self.started.withLock { $0.append(card) }
            return try self.startAnswer.withLock { $0 }.get()
        })
    }
}

/// The operator: answers every question with go, and keeps what was asked.
final class Operator {
    var asked: [MoveQuestion] = []
    var begun: [(MoveKind, patched: Int, started: Int)] = []
    let go: Bool
    init(go: Bool) { self.go = go }
}

@Suite struct BoardMoveTests {
    let routes = Routes()

    private func move(_ m: MoveRequest, go: Bool = true, canStart: Bool = true) async -> (MoveOutcome, Operator) {
        let op = Operator(go: go)
        let outcome = await moveCard(m, canStartWork: canStart, strings: russian, calls: routes.calls, ask: { q in
            op.asked.append(q)
            return op.go
        }, begin: { kind in
            op.begun.append((kind, self.routes.patched.withLock(\.count), self.routes.started.withLock(\.count)))
        })
        return (outcome, op)
    }

    private var patched: [Routes.Patch] { routes.patched.withLock { $0 } }
    private var started: [String] { routes.started.withLock { $0 } }

    @Test func aPlainMoveWritesTheStageAgainstTheOneTheBoardDrew() async {
        let (outcome, op) = await move(MoveRequest(path: "/b/c.md", from: "new", to: "blocked"))
        #expect(patched == [.init(path: "/b/c.md", field: "stage", value: "blocked", expect: "new")])
        #expect(outcome.drawn == "blocked")
        #expect(op.asked.isEmpty)
    }

    @Test func aRefusedWriteSaysTheBoardsOwnWordsAndTheCardStaysPut() async {
        routes.patchAnswer.withLock { $0 = .failure(Refusal("cannot set stage to review while session is empty")) }
        let (outcome, _) = await move(MoveRequest(path: "/b/c.md", from: "new", to: "review"))
        #expect(outcome.drawn == nil)
        #expect(outcome.refused?.contains("session is empty") == true)
    }

    @Test func aRuleRefusalIsSaidByItsCodeInThePagesLanguage() async {
        routes.patchAnswer.withLock {
            $0 = .failure(Refusal("cannot set stage to review while session is empty: the board requires a session at stage review", code: "session_required"))
        }
        let (outcome, _) = await move(MoveRequest(path: "/b/c.md", from: "new", to: "review"))
        #expect(outcome.drawn == nil)
        #expect(outcome.refused == russian["card_refused_session_required"])
        #expect(outcome.refused?.contains("session is empty") == false)
    }

    @Test func aRefusalWithAnUnknownCodeFallsBackToTheServersWords() async {
        routes.patchAnswer.withLock { $0 = .failure(Refusal("the board refused this for a reason of its own", code: "nobody_knows")) }
        let (outcome, _) = await move(MoveRequest(path: "/b/c.md", from: "new", to: "review"))
        #expect(outcome.refused == "the board refused this for a reason of its own")
    }

    @Test func aCardItsSessionIsKeepingIsNotMovedUntilTheOperatorSaysSo() async {
        let (outcome, op) = await move(MoveRequest(path: "/b/c.md", from: "active", to: "review", session: "abc12345", live: true))
        #expect(op.asked == [.held(session: "abc12345")])
        #expect(op.asked[0].text(russian).hasSuffix("abc12345"), "the operator must be told which session")
        #expect(op.begun.map(\.patched) == [0], "the write waits for the answer")
        #expect(outcome.drawn == "review")
        #expect(patched == [.init(path: "/b/c.md", field: "stage", value: "review", expect: "active")])
    }

    @Test func leavingAnAgentsCardAloneWritesNothing() async {
        let (outcome, op) = await move(MoveRequest(path: "/b/c.md", from: "active", to: "blocked", session: "abc12345", live: true), go: false)
        #expect(outcome == MoveOutcome())
        #expect(patched.isEmpty)
        #expect(op.begun.isEmpty)
    }

    @Test func aCardWhoseSessionIsNotAliveMovesWithoutAQuestion() async {
        let (outcome, op) = await move(MoveRequest(path: "/b/c.md", from: "active", to: "blocked", session: "abc12345", live: false))
        #expect(outcome.drawn == "blocked")
        #expect(patched.count == 1)
        #expect(op.asked.isEmpty)
    }

    @Test func aCardWithNoSessionDroppedIntoActiveIsOfferedOne() async {
        let (outcome, op) = await move(MoveRequest(path: "/b/c.md", from: "new", to: "active"))
        #expect(op.asked == [.start(canStart: true)])
        #expect(op.asked[0].goEnabled)
        #expect(patched.isEmpty, "the stage is the dispatch's to write")
        #expect(outcome.drawn == "active")
        #expect(started == ["/b/c.md"])
    }

    @Test func aPanelThatStartsNoSessionsSaysSoAndOffersNoStart() async {
        let (outcome, op) = await move(MoveRequest(path: "/b/c.md", from: "new", to: "active"), go: false, canStart: false)
        #expect(op.asked == [.start(canStart: false)])
        #expect(!op.asked[0].goEnabled)
        #expect(op.asked[0].text(russian) == russian["start_session_none"])
        #expect(outcome == MoveOutcome())
        #expect(started.isEmpty)
    }

    @Test func aDispatchThatGotPartOfTheWayIsNotDrawnAsAMove() async {
        routes.startAnswer.withLock {
            $0 = .success(StartWork(ok: false, session: "abc12345", steps: [CardWriteStep(name: "session", note: "started abc12345"),
                                                                             CardWriteStep(name: "card", error: "the card has moved on")]))
        }
        let (outcome, _) = await move(MoveRequest(path: "/b/c.md", from: "new", to: "active"))
        #expect(outcome.drawn == nil)
        #expect(outcome.begun == .start)
        #expect(outcome.refused == "the card has moved on")
    }

    @Test func aDispatchRefusedOutrightSaysWhy() async {
        routes.startAnswer.withLock { $0 = .failure(Refusal("this panel is not wired to starting a session for a card")) }
        let (outcome, _) = await move(MoveRequest(path: "/b/c.md", from: "new", to: "active"))
        #expect(outcome.drawn == nil)
        #expect(outcome.refused?.contains("not wired") == true)
    }

    @Test func aCardThatAlreadyNamesASessionIsMovedIntoActiveNotGivenAnother() async {
        let (outcome, _) = await move(MoveRequest(path: "/b/c.md", from: "blocked", to: "active", session: "abc12345"))
        #expect(outcome.drawn == "active")
        #expect(started.isEmpty)
        #expect(patched.count == 1)
    }

    @Test func acceptingACardAsksFirstAndNamesWhatItDoesToTheSession() async {
        let (outcome, op) = await move(MoveRequest(path: "/b/c.md", from: "review", to: "done", session: "abc12345", live: true))
        #expect(op.asked == [.accept(session: "abc12345")], "one question, not two")
        #expect(op.asked[0].text(russian).hasSuffix("abc12345"))
        #expect(op.asked[0].title(russian) == russian["move_done_title"])
        #expect(outcome.drawn == "done")
        #expect(patched == [.init(path: "/b/c.md", field: "stage", value: "done", expect: "review")])
    }

    @Test func decliningToAcceptACardWritesNothing() async {
        let (outcome, _) = await move(MoveRequest(path: "/b/c.md", from: "review", to: "done", session: "abc12345", live: true), go: false)
        #expect(outcome.drawn == nil)
        #expect(patched.isEmpty)
    }

    @Test func acceptingACardWhoseSessionIsNotRunningAsksNothing() async {
        let (outcome, op) = await move(MoveRequest(path: "/b/c.md", from: "review", to: "done", session: "abc12345", live: false))
        #expect(outcome.drawn == "done")
        #expect(op.asked.isEmpty)
    }

    @Test func aCardWithNoSessionIsAcceptedWithoutAQuestion() async {
        let (outcome, op) = await move(MoveRequest(path: "/b/c.md", from: "review", to: "done"))
        #expect(outcome.drawn == "done")
        #expect(op.asked.isEmpty)
    }

    @Test func aStepThatFailedAroundTheMoveIsShownAndTheCardStillMoves() async {
        routes.patchAnswer.withLock {
            $0 = .success(CardWrite(committed: true, steps: [
                CardWriteStep(name: "words", note: "read 40 characters"),
                CardWriteStep(name: "session", error: "there was nothing to put out: this fleet does not list abc12345 as running"),
            ]))
        }
        let (outcome, _) = await move(MoveRequest(path: "/b/c.md", from: "review", to: "done", session: "abc12345"))
        #expect(outcome.drawn == "done")
        #expect(outcome.report == "session: there was nothing to put out: this fleet does not list abc12345 as running")
    }

    @Test func aMoveWhereEverythingWorkedShowsNoReport() async {
        routes.patchAnswer.withLock { $0 = .success(CardWrite(committed: true, steps: [CardWriteStep(name: "session", note: "abc12345 is out")])) }
        let (outcome, _) = await move(MoveRequest(path: "/b/c.md", from: "review", to: "done"))
        #expect(outcome.report == nil)
    }

    @Test func everyQuestionHasItsWords() {
        for q in [MoveQuestion.held(session: "s"), .accept(session: "s"), .start(canStart: true)] {
            for text in [q.title(russian), q.text(russian), q.go(russian), q.cancel(russian)] {
                #expect(!text.isEmpty && !text.hasPrefix("move_") && !text.hasPrefix("start_session"))
            }
        }
    }

    // The move drawn before the server answers.

    @Test func aPlainMoveIsBegunBeforeItsWrite() async {
        let (_, op) = await move(MoveRequest(path: "/b/c.md", from: "new", to: "blocked"))
        #expect(op.begun.map { "\($0.0) \($0.patched) \($0.started)" } == ["move 0 0"])
        #expect(patched.count == 1)
    }

    @Test func aMoveTheOperatorDeclinesIsNeverBegun() async {
        for m in [MoveRequest(path: "/b/c.md", from: "active", to: "blocked", session: "abc12345", live: true),
                  MoveRequest(path: "/b/c.md", from: "review", to: "done", session: "abc12345", live: true),
                  MoveRequest(path: "/b/c.md", from: "new", to: "active")] {
            let (outcome, op) = await move(m, go: false)
            #expect(op.begun.isEmpty)
            #expect(outcome.begun == nil)
        }
    }

    @Test func aStartIsBegunAsAStartBeforeTheDispatch() async {
        let (_, op) = await move(MoveRequest(path: "/b/c.md", from: "new", to: "active"))
        #expect(op.begun.map { "\($0.0) \($0.patched) \($0.started)" } == ["start 0 0"])
    }

    // web/tests/boardpending.test.js "a move that threw goes back too": the
    // flow catches, and the board draws the refusal.
    @Test func aMoveThatFailedGoesBackOnTheBoard() async throws {
        routes.patchAnswer.withLock { $0 = .failure(Refusal("network")) }
        let m = MoveRequest(path: "/b/c.md", from: "new", to: "blocked")
        var state = BoardState()
        let outcome = await moveCard(m, canStartWork: true, strings: russian, calls: routes.calls, ask: { _ in true }, begin: { _ in })
        state.begin(path: m.path, to: m.to, kind: .move)
        state.finish(m, outcome)
        let snap = try Snapshot.decode(Data(#"{"cards": [{"path": "/b/c.md", "stage": "new"}]}"#.utf8))
        guard case .columns(let columns) = state.view(snap, folded: []) else { Issue.record("no columns"); return }
        let tile = columns.flatMap(\.tiles).first
        #expect(tile?.stage == "new")
        #expect(tile?.status == .failed)
    }
}

// --- the board's routes ---------------------------------------------------------------

extension PanelAPITests {
    private func json(_ request: StubProtocol.Seen?) -> NSDictionary? {
        request?.raw.flatMap { try? JSONSerialization.jsonObject(with: $0) as? NSDictionary }
    }

    @Test func aStartIsAPostOfTheCardAndTheLanguageInTheFleet() async throws {
        answer(200, #"{"ok": true, "session": "abc12345", "steps": [{"name": "session", "note": "started"}]}"#)
        let result = try await client.startWork(card: "/b/c.md", lang: "ru")
        #expect(result == StartWork(ok: true, session: "abc12345", steps: [CardWriteStep(name: "session", note: "started")]))
        let request = try #require(seen.first)
        #expect(request.method == "POST")
        #expect(request.url == "http://127.0.0.1:7777/api/sessions?fleet=work%20one")
        #expect(request.contentType == "application/json")
        #expect(json(request) == ["card": "/b/c.md", "lang": "ru"] as NSDictionary)
    }

    @Test func aStartThatGotPartOfTheWayIsOkFalse() async throws {
        answer(200, #"{"ok": false, "steps": [{"name": "card", "error": "moved on"}]}"#)
        let result = try await client.startWork(card: "/b/c.md", lang: "en")
        #expect(result.ok == false)
        #expect(result.steps.first?.error == "moved on")
    }

    @Test func aRefusedStartCarriesTheServersWords() async {
        answer(503, #"{"error": "this panel is not wired to starting a session for a card"}"#)
        await #expect(throws: Refusal("this panel is not wired to starting a session for a card", status: 503)) {
            try await client.startWork(card: "/b/c.md", lang: "en")
        }
    }

    @Test func retryIsAnEmptyPostAnsweredWith204() async throws {
        answer(204)
        try await client.retryCommits()
        #expect(seen.first?.method == "POST")
        #expect(seen.first?.url == "http://127.0.0.1:7777/api/board/commits/retry?fleet=work%20one")
        #expect(json(seen.first) == [:] as NSDictionary)
    }

    @Test func aRefusedRetrySaysWhy() async {
        answer(409, #"{"error": "this panel has no board commit queue"}"#)
        await #expect(throws: Refusal("this panel has no board commit queue", status: 409)) {
            try await client.retryCommits()
        }
    }

    @Test func aNewCardIsPostedAndItsCommitReadBack() async throws {
        answer(201, #"{"path": "/b/cards/T-002.md", "committed": false, "queued": true, "reason": ""}"#)
        let made = try await client.createCard(title: "Fix", zone: "urgent", repo: "src/x", description: "why",
                                               attachments: [CardAttachment(name: "a.png", data: Data("png".utf8))], executor: "codex")
        #expect(made == CreatedCard(path: "/b/cards/T-002.md", committed: false, queued: true))
        let request = try #require(seen.first)
        #expect(request.url == "http://127.0.0.1:7777/api/cards?fleet=work%20one")
        #expect(json(request) == ["title": "Fix", "zone": "urgent", "repo": "src/x", "description": "why", "executor": "codex",
                                  "attachments": [["name": "a.png", "data": "cG5n"]]] as NSDictionary)
    }

    @Test func aNewCardSendsNoExecutorOrAttachmentsUnlessThereAreAny() async throws {
        answer(201, #"{"path": "/b/cards/T-002.md", "committed": true}"#)
        let made = try await client.createCard(title: "Fix", zone: "unplanned")
        #expect(made.committed)
        #expect(json(seen.first) == ["title": "Fix", "zone": "unplanned", "repo": "", "description": ""] as NSDictionary)
    }

    @Test func aRefusedCardCarriesItsCode() async {
        answer(400, #"{"error": "repo /x: no such file", "code": "repo_not_a_directory"}"#)
        await #expect(throws: Refusal("repo /x: no such file", code: "repo_not_a_directory", status: 400)) {
            try await client.createCard(title: "x", zone: "planned")
        }
    }

    @Test func theFolderDialogIsAskedOfThePanelOutsideAnyFleet() async throws {
        answer(200, #"{"repo": "src/picked"}"#)
        #expect(try await client.pickDirectory(prompt: "Choose") == "src/picked")
        #expect(seen.first?.url == "http://127.0.0.1:7777/api/pick-directory")
        #expect(json(seen.first) == ["prompt": "Choose"] as NSDictionary)
    }

    @Test func aCancelledFolderDialogIsNoFolder() async throws {
        answer(200, #"{"repo": ""}"#)
        #expect(try await client.pickDirectory(prompt: "Choose") == "")
    }
}
