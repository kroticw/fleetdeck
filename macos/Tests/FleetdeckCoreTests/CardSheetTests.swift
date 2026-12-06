import Foundation
import Testing
@testable import FleetdeckCore

private func decoded(_ json: String) throws -> Snapshot { try Snapshot.decode(Data(json.utf8)) }

private let english = Strings(language: "en")
private let russian = Strings(language: "ru")

// --- web/tests/docbody.test.js ---------------------------------------------------------

@Suite struct DocBodyTests {
    @Test func aDocumentsFrontmatterIsNotPartOfItsBody() {
        #expect(documentBody("---\nsession: e62e1d58\ncards: [T-090]\n---\n\n# Report\n\nThe questions.\n") == "\n# Report\n\nThe questions.\n")
    }

    @Test(arguments: ["# Report\n\nText.\n", "First line\n---\nnot a frontmatter\n---\n", ""])
    func aDocumentWithoutAFrontmatterKeepsEveryLine(text: String) {
        #expect(documentBody(text) == text)
    }

    @Test func aRuleLongerThanThreeDashesOpensNoFrontmatter() {
        let text = "----\nsession: e62e1d58\n----\n# Report\n"
        #expect(documentBody(text) == text)
    }

    @Test func aFrontmatterNeverClosedIsLeftIn() {
        let text = "---\nsession: e62e1d58\n# Report\n"
        #expect(documentBody(text) == text)
    }

    @Test func crlfAndAFrontmatterThatEndsTheFileAreCutToo() {
        #expect(documentBody("---\r\nsession: e62e1d58\r\n---\r\n# Report\r\n") == "# Report\r\n")
        #expect(documentBody("---\nsession: e62e1d58\n---") == "")
    }

    @Test func onlyTheFrontmatterAtTheVeryTopIsCut() {
        let text = "# Report\n\n---\nsession: e62e1d58\n---\n"
        #expect(documentBody(text) == text)
    }

    @Test func noTextIsAnEmptyBody() {
        #expect(documentBody(nil) == "")
    }
}

// --- web/tests/docauthor.test.js -------------------------------------------------------

private func doc(session: String?) -> Doc { Doc(path: "/d/x.md", title: "x.md", root: "/d", session: session) }
private func card(session: String?) -> Card { Card(path: "/b/T-1.md", id: "T-1", title: nil, session: session) }

private func sessions(_ list: String, pin: String = "") throws -> Snapshot {
    try decoded(#"{"sessions": \#(list), "orchestratorSession": "\#(pin)"}"#)
}

@Suite struct DocAuthorTests {
    @Test func aDocumentThatNamesItsSessionIsAuthoredByIt() {
        #expect(DocAuthor.of(doc(session: "a41c09d2"), card: card(session: "909bf9b2")) == DocAuthor(short: "a41c09d2", from: .document))
    }

    @Test func aDocumentWithoutASessionFallsBackToTheCard() {
        #expect(DocAuthor.of(doc(session: nil), card: card(session: "909bf9b2")) == DocAuthor(short: "909bf9b2", from: .card))
        #expect(DocAuthor.of(doc(session: ""), card: card(session: "909bf9b2")) == DocAuthor(short: "909bf9b2", from: .card))
    }

    @Test func theCardTabIsAuthoredByTheCardsSession() {
        #expect(DocAuthor.of(nil, card: card(session: "909bf9b2")) == DocAuthor(short: "909bf9b2", from: .card))
    }

    @Test func nobodyToAnswerWhenNeitherNamesASession() {
        #expect(DocAuthor.of(doc(session: nil), card: card(session: nil)) == nil)
        #expect(DocAuthor.of(nil, card: card(session: "")) == nil)
        #expect(DocAuthor.of(nil, card: nil) == nil)
    }

    @Test func theAuthorLineSaysWhereItWasLearnt() {
        #expect(DocAuthor(short: "ab12", from: .document).line(english) == "written by ab12 · from the document")
        #expect(DocAuthor(short: "ab12", from: .card).line(russian) == "написала ab12 · из карточки")
    }

    @Test func theOrchestratorsPinnedSessionIsTheOrchestratorEvenWhileItWaits() throws {
        #expect(AuthorState.of("0c7e1a2b", in: try sessions(#"[{"short": "0c7e1a2b", "needs": "answer: x?", "waiting": "yes"}]"#, pin: "0c7e1a2b")) == .orchestrator)
    }

    @Test func aSessionTheSnapshotDoesNotListIsUnknown() throws {
        #expect(AuthorState.of("a41c09d2", in: try sessions("[]")) == .unknown)
        #expect(AuthorState.of("", in: try sessions("[]")) == .unknown)
        #expect(AuthorState.of("", in: nil) == .unknown)
    }

    @Test func whereASessionIsInItsLifeComesBeforeWhatItLastSaid() throws {
        #expect(AuthorState.of("a", in: try sessions(#"[{"short": "a", "lifecycle": "dead", "waiting": "yes"}]"#)) == .dead)
        #expect(AuthorState.of("a", in: try sessions(#"[{"short": "a", "lifecycle": "stopped", "waiting": "yes"}]"#)) == .stopped)
    }

    @Test func stalledWaitingAndWorkingFollowThePanelsVerdicts() throws {
        #expect(AuthorState.of("a", in: try sessions(#"[{"short": "a", "needs": "usage limit reached", "waiting": "no", "stalled": true}]"#)) == .stalled)
        #expect(AuthorState.of("a", in: try sessions(#"[{"short": "a", "needs": "", "state": "blocked", "waiting": "no", "stalled": true}]"#)) == .stalled)
        #expect(AuthorState.of("a", in: try sessions(#"[{"short": "a", "needs": "answer: first?", "waiting": "yes"}]"#)) == .waiting)
        #expect(AuthorState.of("a", in: try sessions(#"[{"short": "a", "needs": "", "waiting": "no"}]"#)) == .working)
        #expect(AuthorState.of("a", in: try sessions(#"[{"short": "a", "lifecycle": "live", "needs": "", "waiting": "no"}]"#)) == .working)
    }

    @Test func everyStateHasWords() {
        for state in [AuthorState.orchestrator, .unknown, .dead, .stopped, .stalled, .waiting, .working] {
            #expect(english[state.wordKey] != state.wordKey)
            #expect(russian[state.wordKey] != english[state.wordKey])
        }
    }

    @Test func aLiveStateIsTheBoardsBadge() throws {
        let snap = try sessions(#"[{"short": "w", "waiting": "yes"}, {"short": "s", "waiting": "no", "stalled": true}, {"short": "k", "waiting": "no"}]"#)
        #expect(LiveState.of("w", in: snap) == .waiting)
        #expect(LiveState.of("s", in: snap) == .stalled)
        #expect(LiveState.of("k", in: snap) == .working)
        #expect(LiveState.of("gone", in: snap) == nil)
        #expect(english[LiveState.waiting.wordKey] == "waiting for an answer")
    }
}

// --- web/tests/cardtabs.test.js, the parts that are not the row's drawing ---------------

private let tabDocs = [
    Doc(path: "/d/reports/doc-a.md", title: "reports/doc-a.md", root: "/d", session: "a41c09d2"),
    Doc(path: "/d/reports/doc-b.md", title: "reports/doc-b.md", root: "/d"),
    Doc(path: "/d/reports/doc-c.md", title: "reports/doc-c.md", root: "/d"),
]
private let tabCard = Card(path: "/b/cards/T-085.md", id: nil, title: nil, session: "909bf9b2",
                           links: ["doc-b", "missing", "doc-a", "doc-b", "T-001"])
private let tabCards = [tabCard, Card(path: "/b/cards/T-001.md", id: "T-001", title: nil)]

@Suite struct CardTabsTests {
    @Test func theCardComesFirstThenItsDocumentsInLinkOrderOnceEach() {
        let tabs = CardTab.of(tabCard, cards: tabCards, docs: tabDocs)
        #expect(tabs.map(\.key) == ["card", "/d/reports/doc-b.md", "/d/reports/doc-a.md"])
        #expect(tabs[1].doc == tabDocs[1])
    }

    @Test func aLinkToNothingAndALinkToAnotherCardIsNotATab() {
        let keys = CardTab.of(tabCard, cards: tabCards, docs: tabDocs).map(\.key)
        #expect(!keys.contains { $0.contains("missing") })
        #expect(!keys.contains { $0.contains("T-001") })
    }

    @Test func beforeTheDocumentsAreListedTheCardIsTheOnlyTab() {
        #expect(CardTab.of(tabCard, cards: tabCards, docs: nil).map(\.key) == ["card"])
    }

    @Test func aTabIsNamedAfterItsDocumentAndTheOverflowIsCounted() {
        #expect(CardTab.card.label(english) == "Card")
        #expect(CardTab.doc(tabDocs[0]).label(english) == "doc-a")
        #expect(CardTab.moreLabel(3, english) == "3 more")
        #expect(CardTab.moreLabel(3, russian) == "ещё 3")
    }
}

// --- card.js --------------------------------------------------------------------------

@Suite struct CardFieldTests {
    @Test(arguments: [
        ("~", ""), ("$HOME", ""), ("${HOME}", ""), ("  ~  ", ""),
        ("~/src/fleetdeck", "src/fleetdeck"), ("$HOME/src/x/", "src/x"), ("${HOME}/a//", "a"),
        ("src/fleetdeck", "src/fleetdeck"), ("/", "/"), ("//", "//"), ("~/", ""), ("", ""),
        ("~user/x", "~user/x"),
    ])
    func aTypedRepoIsWrittenAsTheBoardWritesIt(typed: String, written: String) {
        #expect(CardSheet.repoFromHome(typed) == written)
    }

    @Test func aValueTheBoardDoesNotAllowIsShownFirstAndNotChoosable() {
        #expect(CardSheet.choices(CardSheet.progress, current: "40").allSatisfy { $0.enabled })
        let odd = CardSheet.choices(CardSheet.progress, current: "35")
        #expect(odd.first == CardSheet.Choice(value: "35", enabled: false))
        #expect(odd.dropFirst().map(\.value) == CardSheet.progress)
    }

    @Test func backlinksAreTheOtherCardsLinkingThisOne() {
        let me = Card(path: "/b/T-1 a.md", id: "T-1", title: "A", links: ["T-1 a"])
        let other = Card(path: "/b/T-2.md", id: "T-2", title: "B", links: ["x", "T-1 a"])
        let none = Card(path: "/b/T-3.md", id: "T-3", title: "C")
        #expect(CardSheet.backlinks(to: "/b/T-1 a.md", in: [me, other, none]) == [other])
    }

    @Test func aCardsSessionIsDeadOrStoppedNeverBoth() throws {
        let snap = try decoded(#"{"orphanCards": ["/b/1.md", "/b/2.md"], "stoppedCards": ["/b/2.md", "/b/3.md"]}"#)
        #expect(CardSheet.standing(of: "/b/1.md", in: snap) == (true, false))
        #expect(CardSheet.standing(of: "/b/2.md", in: snap) == (true, false))
        #expect(CardSheet.standing(of: "/b/3.md", in: snap) == (false, true))
        #expect(CardSheet.standing(of: "/b/4.md", in: nil) == (false, false))
    }

    @Test func theSessionIsAJumpOnlyWhileTheWorkIsUnderWayAndTheSessionLives() {
        let active = Card(path: "/b/1.md", id: "T-1", title: nil, session: "ab", stage: "active")
        #expect(CardSheet.canJump(active, orphan: false, stopped: false))
        #expect(!CardSheet.canJump(active, orphan: true, stopped: false))
        #expect(!CardSheet.canJump(active, orphan: false, stopped: true))
        var done = active
        done.stage = "done"
        #expect(!CardSheet.canJump(done, orphan: false, stopped: false))
        var lone = active
        lone.session = ""
        #expect(!CardSheet.canJump(lone, orphan: false, stopped: false))
    }

    @Test func aCardWithoutANumberSaysSo() {
        #expect(CardSheet.number(Card(path: "/b/x.md", id: "T-9", title: nil), english).text == "T-9")
        let none = CardSheet.number(Card(path: "/b/x.md", id: "", title: nil), english)
        #expect(none.text == "no number")
        #expect(!none.numbered)
    }

    @Test func aCardIsCalledByItsTitleOrItsNoteName() {
        #expect(Card(path: "/b/T-1 fix.md", id: nil, title: "").displayTitle == "T-1 fix")
        #expect(Card(path: "/b/T-1 fix.md", id: nil, title: "Fix").displayTitle == "Fix")
    }
}

@Suite struct FieldOutcomeTests {
    @Test func aCommittedWriteSaysNothing() {
        #expect(FieldOutcome.of(.success(CardWrite(committed: true)), english) == nil)
    }

    @Test func aWriteWithoutItsCommitIsANoticeWithTheReason() throws {
        let outcome = try #require(FieldOutcome.of(.success(CardWrite(committed: false, reason: "gpg: no pinentry")), english))
        #expect(outcome.written)
        #expect(outcome.lines(field: "progress", english).map(\.text)
            == ["progress: the change is in the card file and did not reach the git history: gpg: no pinentry"])
        #expect(outcome.lines(field: "progress", english).map(\.error) == [false])
    }

    @Test func onlyTheFailedStepsAreSaidAndNeverAsErrors() throws {
        let write = CardWrite(committed: true, steps: [CardWriteStep(name: "tell", note: "sent"), CardWriteStep(name: "tidy", error: "busy")])
        let outcome = try #require(FieldOutcome.of(.success(write), english))
        #expect(outcome.kind == nil)
        #expect(outcome.lines(field: "stage", english).map(\.text) == ["stage: tidy: busy"])
        #expect(outcome.lines(field: "stage", english).map(\.error) == [false])
    }

    @Test func aRefusalByARuleIsSaidInThisBuildsWords() throws {
        let outcome = try #require(FieldOutcome.of(.failure(Refusal("board says no", code: "session_required", status: 422)), russian))
        #expect(!outcome.written)
        let line = try #require(outcome.lines(field: "stage", russian).first)
        #expect(line.error)
        #expect(line.text == "stage: правка отклонена, ничего не записано: у карточки нет сессии, а без неё принимается только стадия new. Чтобы поднять сессию, перетащите карточку в колонку active на доске.")
    }

    @Test func aRefusalWithoutWordsHereKeepsTheBoardsOwn() throws {
        let unknown = try #require(FieldOutcome.of(.failure(Refusal("newer rule", code: "from_the_future", status: 422)), english))
        #expect(unknown.reason == "newer rule")
        let bare = try #require(FieldOutcome.of(.failure(Refusal("HTTP 500", status: 500)), english))
        #expect(bare.lines(field: "repo", english).map(\.text) == ["repo: the change was refused and nothing was written: HTTP 500"])
    }

    @Test(arguments: ["session_required", "done_holds_progress_100", "repo_outside_home", "repo_not_a_directory"])
    func everyCodeTheBoardSendsHasWords(code: String) {
        #expect(!english.reason("card_refused", code: code).isEmpty)
        #expect(russian.reason("card_refused", code: code) != english.reason("card_refused", code: code))
    }

    @Test func noCodeIsNoSentence() {
        #expect(english.reason("card_refused", code: nil) == "")
        #expect(english.reason("card_refused", code: "") == "")
    }
}

// --- the full snapshot -------------------------------------------------------------------

@Suite struct FullSnapshotTests {
    @Test func theFixtureDecodesWhole() throws {
        let snap = try fixtureSnapshot()
        let card = try #require(snap.cards.first { $0.path == "/board/fleet-ui.md" })
        #expect(card.id == "T-004")
        #expect(card.zone == "planned")
        #expect(card.progress == 40)
        #expect(card.executor == "claude")
        #expect(card.created == "2026-09-01")
        #expect(card.links.contains("card-keeping"))
        #expect(!card.body.isEmpty)
        #expect(snap.limits != nil)
        #expect(!snap.orphanCards.isEmpty)
    }

    @Test func everythingTheSheetAndTheBoardReadDecodes() throws {
        let snap = try decoded("""
        {"sessions": [], "cards": [{"path": "/b/T-1.md", "id": "T-1", "zone": "work", "stage": "review", "progress": 80,
          "session": "ab12", "executor": "codex", "repo": "src/x", "worktree": "/w", "created": "2026-12-01",
          "title": "T", "body": "# T\\n[[x]]", "links": ["x"], "parseError": "bad yaml", "extra": 1}],
         "orphanCards": ["/b/T-1.md"], "stoppedCards": null, "boardError": "no board",
         "boardCommits": {"queued": 2, "failed": 1, "error": "gpg"}, "canStartWork": true, "codexEnabled": true,
         "defaultExecutor": "codex", "docsRevision": "r1",
         "limits": {"fiveHour": {"utilization": 41.5, "resetsAt": "2026-12-01T10:00:00Z"}, "sevenDay": {"utilization": 3},
                    "fetchedAt": "2026-12-01T09:00:00Z"},
         "codexLimits": {"fiveHour": {"utilization": 1}}, "limitsSource": "file", "limitsLabels": {"opus": "file"},
         "usageError": "rate", "usageErrorKind": "rate_limited",
         "build": {"web": "abc", "version": "v1.2.3", "revision": "deadbeef", "modified": true, "owner": 501},
         "at": "2026-12-01T09:00:01Z"}
        """)
        let card = try #require(snap.cards.first)
        #expect(card == Card(path: "/b/T-1.md", id: "T-1", title: "T", session: "ab12", stage: "review", zone: "work",
                             progress: 80, executor: "codex", repo: "src/x", worktree: "/w", created: "2026-12-01",
                             body: "# T\n[[x]]", links: ["x"], parseError: "bad yaml"))
        #expect(snap.orphanCards == ["/b/T-1.md"])
        #expect(snap.stoppedCards == [])
        #expect(snap.boardError == "no board")
        #expect(snap.boardCommits?.queued == 2 && snap.boardCommits?.failed == 1)
        #expect(snap.canStartWork && snap.codexEnabled)
        #expect(snap.defaultExecutor == "codex")
        #expect(snap.docsRevision == "r1")
        #expect(snap.limits?.fiveHour?.utilization == 41.5)
        #expect(snap.limits?.sevenDay?.resetsAt == nil)
        #expect(snap.codexLimits?.fiveHour?.utilization == 1)
        #expect(snap.limitsLabels == ["opus": "file"])
        #expect(snap.usageErrorKind == "rate_limited")
        #expect(snap.build?.version == "v1.2.3" && snap.build?.owner == 501)
        #expect(snap.at == "2026-12-01T09:00:01Z")
    }

    @Test func headsAndAnEmptySnapshotStillDecode() throws {
        let heads = try decoded(#"{"cards": [{"path": "/b/T-1.md", "id": "T-1", "title": "T", "body": "", "links": null, "progress": 0}]}"#)
        #expect(heads.cards.first?.body == "")
        #expect(heads.cards.first?.links == [])
        let empty = try decoded("{}")
        #expect(empty.cards.isEmpty && empty.orphanCards.isEmpty && !empty.canStartWork && empty.limits == nil)
    }
}
