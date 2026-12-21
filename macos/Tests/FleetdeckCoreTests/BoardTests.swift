import Foundation
import Testing
@testable import FleetdeckCore

private func decoded(_ json: String) throws -> Snapshot { try Snapshot.decode(Data(json.utf8)) }

private let english = Strings(language: "en")

/// A snapshot of cards given as JSON objects.
private func board(_ cards: String, _ extra: String = "") throws -> Snapshot {
    try decoded(#"{"cards": [\#(cards)]\#(extra)}"#)
}

private func columns(_ view: BoardView) -> [BoardColumn] {
    guard case .columns(let columns) = view else { return [] }
    return columns
}

private func column(_ view: BoardView, _ stage: String) -> BoardColumn? {
    columns(view).first { $0.stage == stage }
}

/// The column a card is drawn in, and the card as drawn.
private func columnOf(_ view: BoardView, _ path: String) -> String? {
    columns(view).first { $0.tiles.contains { $0.path == path } }?.stage
}

private func tile(_ view: BoardView, _ path: String) -> BoardTile? {
    columns(view).flatMap(\.tiles).first { $0.path == path }
}

private func card(_ c: String) throws -> Card { try JSONDecoder().decode(Card.self, from: Data(c.utf8)) }

private func tileOf(_ c: String, orphans: Set<String> = [], stopped: Set<String> = [], live: [String: LiveState] = [:]) throws -> BoardTile {
    boardTile(try card(c), orphans: orphans, stopped: stopped, live: live)
}

// --- web/js/_tests/board.test.js -------------------------------------------------------

@Suite struct BoardColumnTests {
    @Test func anEmptyColumnIsMarkedEmpty() {
        #expect(column(boardView(nil), "new")?.empty == true)
    }

    @Test func aColumnCarryingCardsIsNotMarkedEmpty() throws {
        let view = boardView(try board(#"{"path": "a.md", "title": "x", "stage": "done"}"#))
        #expect(column(view, "done")?.empty == false)
    }

    private let numbered = #"{"path": "/b/T-018-x.md", "id": "T-018", "title": "a numbered card", "session": "bb22", "zone": "planned", "progress": 40}"#

    @Test func aCardShowsItsOwnNumberAndItsSessionApart() throws {
        let t = try tileOf(numbered)
        #expect(t.number == "T-018")
        #expect(t.session == "bb22")
    }

    @Test func aCardWithNoNumberSaysSo() throws {
        let t = try tileOf(#"{"path": "/b/no-number.md", "title": "unnumbered work", "zone": "planned"}"#)
        #expect(t.number == nil)
        #expect(english["card_no_number"] == "no number")
    }

    @Test func anUnreadableCardIsNotAccusedOfHavingNoNumber() throws {
        let t = try tileOf(#"{"path": "/b/broken.md", "parseError": "no frontmatter block"}"#)
        #expect(t.broken == "no frontmatter block")
        #expect(t.title == "broken.md")
        #expect(t.number == nil && t.session == nil && t.badge == nil)
    }

    @Test func aCardWithNoTitleIsCalledByItsFile() throws {
        #expect(try tileOf(#"{"path": "/b/cards/T-9-thing.md", "title": ""}"#).title == "T-9-thing.md")
    }

    @Test func columnsStandInStageOrderAndUnknownStagesGoToOther() throws {
        let view = boardView(try board(#"{"path": "/b/a.md", "stage": "someday"}, {"path": "/b/b.md", "stage": "review"}"#))
        #expect(columns(view).map(\.stage) == ["new", "active", "review", "blocked", "done", "other"])
        #expect(columnOf(view, "/b/a.md") == "other")
        #expect(columnOf(view, "/b/b.md") == "review")
    }

    @Test func aBoardThatFailedToLoadIsNoEmptyBoard() throws {
        #expect(boardView(try decoded(#"{"boardError": "no cards directory"}"#)) == .error("no cards directory"))
        #expect(columns(boardView(nil)).allSatisfy { $0.empty })
    }

    @Test func anUnknownZoneIsDrawnAsNone() throws {
        #expect(try tileOf(#"{"path": "/b/a.md", "zone": "someday"}"#).zone == "none")
        #expect(try tileOf(#"{"path": "/b/a.md", "zone": "niceToHave"}"#).zone == "niceToHave")
    }

    @Test func progressOutsideTheRangeIsClamped() throws {
        #expect(try tileOf(#"{"path": "/b/a.md", "session": "s", "progress": 140}"#).progress == 100)
        #expect(try tileOf(#"{"path": "/b/a.md", "session": "s", "progress": -5}"#).progress == 0)
    }
}

// --- web/js/_tests/boardstate.test.js --------------------------------------------------

@Suite struct BoardStateBadgeTests {
    private let base = #"{"path": "/b/T-018-x.md", "id": "T-018", "title": "work", "session": "bb22", "zone": "planned", "progress": 60}"#

    @Test func aCardWhoseSessionWorksSaysSoWithItsProgress() throws {
        let t = try tileOf(base, live: ["bb22": .working])
        #expect(t.badge == .live(.working))
        #expect(english[t.badge!.wordKey] == english["dock_state_working"])
        #expect(t.progress == 60)
    }

    @Test func aWaitingSessionSaysThatInstead() throws {
        #expect(try tileOf(base, live: ["bb22": .waiting]).badge == .live(.waiting))
    }

    @Test func aStalledSessionIsSaidAsStalled() throws {
        #expect(try tileOf(base, live: ["bb22": .stalled]).badge == .live(.stalled))
    }

    @Test func aDeadOrStoppedSessionIsABadgeAndTheShortIdStaysAnId() throws {
        let dead = try tileOf(base, orphans: ["/b/T-018-x.md"])
        #expect(dead.badge == .dead)
        #expect(dead.badge?.wordKey == "session_dead")
        #expect(dead.session == "bb22" && dead.orphan)
        let stopped = try tileOf(base, stopped: ["/b/T-018-x.md"])
        #expect(stopped.badge == .stopped)
        #expect(stopped.badge?.wordKey == "dock_state_stopped")
        #expect(stopped.session == "bb22" && stopped.stopped && !stopped.orphan)
    }

    @Test func aCardWithNoSessionHasNoBadgeAndNoBarUntilItHasProgress() throws {
        let idle = try tileOf(#"{"path": "/b/a.md", "session": "", "progress": 0}"#)
        #expect(idle.badge == nil && !idle.showsBar)
        #expect(try tileOf(#"{"path": "/b/a.md", "session": "", "progress": 20}"#).showsBar)
    }

    @Test func theZoneIsTheCardsDot() throws {
        #expect(try tileOf(#"{"path": "/b/a.md", "zone": "urgent"}"#).zone == "urgent")
    }

    @Test func liveStatesComeFromTheSnapshotWaitingBeforeStalledBeforeWorking() throws {
        let live = liveStates(try decoded(#"{"sessions": [{"short": "a1", "needs": "Which one?", "waiting": "yes"}, {"short": "b2", "needs": "", "state": "blocked", "waiting": "no", "stalled": true}, {"short": "c3", "needs": "", "waiting": "no"}]}"#))
        #expect(live["a1"] == .waiting)
        #expect(live["b2"] == .stalled)
        #expect(live["c3"] == .working)
        #expect(liveStates(nil).isEmpty)
    }

    @Test func aSessionNoListKnowsHasNoBadge() throws {
        #expect(try tileOf(base).badge == nil)
    }
}

// --- web/js/_tests/boardfind.test.js ---------------------------------------------------

@Suite struct BoardFindTests {
    private let found = #"{"path": "/b/T-226.md", "id": "T-226", "title": "Редизайн fleetdeck", "stage": "active", "zone": "planned", "progress": 60}"#

    @Test func aCardIsFoundByItsNumberOrTitleWhateverTheCase() throws {
        let c = try card(found)
        for query in ["T-226", "t-226", "226", "редизайн", "FLEETDECK", "  дизайн  "] {
            #expect(cardMatches(c, query), "\(query)")
        }
        #expect(!cardMatches(c, "диплом"))
    }

    @Test func anEmptyQueryFindsEveryCard() throws {
        #expect(cardMatches(try card(found), ""))
        #expect(cardMatches(try card(found), "   "))
    }

    @Test func aCardWithoutANumberOrTitleIsFoundOnlyByAnEmptyQuery() throws {
        let bare = try card(#"{"path": "/b/x.md"}"#)
        #expect(!cardMatches(bare, "x"))
        #expect(cardMatches(bare, ""))
    }

    @Test func theBoardDrawnWithAQueryShowsOnlyTheCardsFound() throws {
        let snap = try board(found + #", {"path": "/b/T-224.md", "id": "T-224", "title": "Диплом", "stage": "active"}"#)
        let paths = columns(boardView(snap, query: "диплом")).flatMap(\.tiles).map(\.path)
        #expect(paths == ["/b/T-224.md"])
    }
}

// --- web/js/_tests/boardfold.test.js ---------------------------------------------------

@Suite struct BoardFoldTests {
    private func defaults() -> UserDefaults {
        let name = "fleetdeck-tests-\(UUID().uuidString)"
        let d = UserDefaults(suiteName: name)!
        d.removePersistentDomain(forName: name)
        return d
    }

    private let done = #"{"path": "/b/a.md", "title": "finished", "stage": "done"}, {"path": "/b/b.md", "title": "also", "stage": "done"}"#

    @Test func aFoldedColumnIsAStripWithItsCountAndStillADropTarget() throws {
        let c = try #require(column(boardView(try board(done), folded: ["done"]), "done"))
        #expect(c.folded && c.count == 2)
        #expect(dropVerdict(from: "review", session: "s", to: "done") == .open)
    }

    @Test func anOpenDoneColumnOffersToFoldOtherColumnsDoNot() throws {
        let view = boardView(try board(done), folded: [])
        #expect(column(view, "done")?.foldable == true && column(view, "done")?.folded == false)
        #expect(columns(view).filter(\.foldable).map(\.stage) == ["done"])
    }

    @Test func doneIsFoldedUntilTheOperatorOpensItAndTheChoiceIsKept() {
        let d = defaults()
        #expect(BoardFolds.folded(d) == ["done"])
        BoardFolds.toggle("done", d)
        #expect(BoardFolds.folded(d) == [])
        BoardFolds.toggle("done", d)
        #expect(BoardFolds.folded(d) == ["done"])
        BoardFolds.toggle("review", d)
        #expect(BoardFolds.folded(d) == ["done"], "only done folds")
    }

    @Test func aKeptValueThatIsNotAListLeavesDoneFolded() {
        let d = defaults()
        d.set("garbage", forKey: BoardFolds.key)
        #expect(BoardFolds.folded(d) == ["done"])
    }
}

// --- web/tests/boarddrag.test.js, the rules under the gestures ---------------------------

@Suite struct BoardDragTests {
    @Test func theNewColumnCarriesTheAddButtonAndNoOtherDoes() {
        #expect(columns(boardView(nil)).filter(\.carriesAdd).map(\.stage) == ["new"])
    }

    @Test func aCardIsDraggableAndCarriesTheStageADropWritesAgainst() throws {
        let t = try tileOf(#"{"path": "/b/c.md", "title": "x", "stage": "active", "session": "abc12345"}"#)
        #expect(t.draggable && t.stage == "active" && t.session == "abc12345")
    }

    @Test func aDropIsReportedWithWhereItCameFrom() throws {
        let t = try tileOf(#"{"path": "/b/c.md", "stage": "new"}"#)
        #expect(MoveRequest(t, to: "active") == MoveRequest(path: "/b/c.md", from: "new", to: "active", session: "", live: false))
    }

    @Test func aCardDroppedBackIntoItsOwnColumnIsNotAMove() {
        #expect(dropVerdict(from: "new", session: "", to: "new") == .source)
    }

    @Test func aCardAnAgentIsKeepingIsReportedAsHeld() throws {
        let t = try tileOf(#"{"path": "/b/c.md", "stage": "active", "session": "abc12345"}"#, live: ["abc12345": .working])
        #expect(MoveRequest(t, to: "review") == MoveRequest(path: "/b/c.md", from: "active", to: "review", session: "abc12345", live: true))
    }

    @Test func aCardWhoseSessionIsDeadOrStoppedIsNotReportedAsHeld() throws {
        let c = #"{"path": "/b/c.md", "stage": "active", "session": "abc12345"}"#
        for t in [try tileOf(c, orphans: ["/b/c.md"]), try tileOf(c, stopped: ["/b/c.md"])] {
            let m = MoveRequest(t, to: "review")
            #expect(!m.live)
            #expect(m.session == "abc12345", "the id is still said, so the operator can see whose it was")
        }
    }

    @Test func aCardWithNoSessionIsNotReportedAsHeld() throws {
        #expect(!MoveRequest(try tileOf(#"{"path": "/b/c.md", "stage": "new"}"#), to: "active").live)
    }

    @Test func aDragLightsTheColumnsACardCanGoToAndMarksTheOnesTheBoardRefuses() {
        #expect(dropVerdict(from: "new", session: "", to: "new") == .source)
        #expect(dropVerdict(from: "new", session: "", to: "active") == .open)
        for stage in ["review", "blocked", "done"] {
            #expect(dropVerdict(from: "new", session: "", to: stage) == .refused, "\(stage) needs a session")
        }
        #expect(dropVerdict(from: "new", session: "", to: "other") == .refused)
    }

    @Test func aCardWithASessionMayGoToEveryStage() {
        for stage in ["new", "review", "blocked", "done"] {
            #expect(dropVerdict(from: "active", session: "abc12345", to: stage) == .open, "\(stage)")
        }
        #expect(dropVerdict(from: "active", session: "abc12345", to: "active") == .source)
        #expect(dropVerdict(from: "active", session: "abc12345", to: "other") == .refused)
    }

    // pendingView's own cases.

    @Test func aMoveThePanelHasAskedForIsDrawnUntilTheSnapshotAgrees() throws {
        var state = BoardState()
        state.begin(path: "/b/c.md", to: "active", kind: .move, now: Date(timeIntervalSince1970: 0))
        state.answered(path: "/b/c.md", drawn: "active", now: Date(timeIntervalSince1970: 0))
        let stale = try board(#"{"path": "/b/c.md", "stage": "new"}"#)
        #expect(columnOf(state.view(stale, now: Date(timeIntervalSince1970: 0)), "/b/c.md") == "active")
        #expect(stale.cards[0].stage == "new", "the snapshot itself must not be rewritten")
        #expect(state.pending.count == 1)
    }

    @Test func aMoveTheSnapshotHasCaughtUpWithIsForgotten() throws {
        var state = BoardState()
        state.answered(path: "/b/c.md", drawn: "active", now: Date(timeIntervalSince1970: 0))
        #expect(columnOf(state.view(try board(#"{"path": "/b/c.md", "stage": "active"}"#), now: Date(timeIntervalSince1970: 0)), "/b/c.md") == "active")
        #expect(state.pending.isEmpty)
    }

    @Test func aMoveOfACardThatHasLeftTheBoardIsForgottenToo() throws {
        var state = BoardState()
        state.answered(path: "/b/gone.md", drawn: "done", now: Date(timeIntervalSince1970: 0))
        _ = state.view(try board(#"{"path": "/b/c.md", "stage": "new"}"#))
        #expect(state.pending.isEmpty)
    }

    @Test func withNothingPendingTheSnapshotIsDrawnAsItCame() throws {
        var state = BoardState()
        let snap = try board(#"{"path": "/b/c.md", "stage": "new"}"#)
        #expect(state.view(snap, folded: []) == boardView(snap, folded: []))
        #expect(state.view(nil, folded: []) == boardView(nil, folded: []))
    }
}

// --- web/tests/boardpending.test.js ------------------------------------------------------

private let cardPath = "/b/cards/T-001.md"
private func snap(_ stage: String, _ extra: String = "") throws -> Snapshot {
    try board(#"{"path": "\#(cardPath)", "id": "T-001", "title": "first", "stage": "\#(stage)", "zone": "planned", "progress": 0}\#(extra)"#)
}

private func at(_ seconds: TimeInterval) -> Date { Date(timeIntervalSince1970: seconds) }

@Suite struct BoardPendingTests {
    @Test func aCardIsDrawnInItsNewColumnTheMomentTheMoveBegins() throws {
        var state = BoardState()
        state.begin(path: cardPath, to: "blocked", kind: .move, now: at(0))
        let view = state.view(try snap("new"), now: at(0))
        #expect(columnOf(view, cardPath) == "blocked")
        #expect(tile(view, cardPath)?.status == .saving)
        state.answered(path: cardPath, drawn: "blocked", now: at(1))
        let landed = state.view(try snap("blocked"), now: at(1))
        #expect(columnOf(landed, cardPath) == "blocked")
        #expect(tile(landed, cardPath)?.status == nil, "a written move is an ordinary card again")
    }

    @Test func aCardBeingWrittenCannotBeDraggedAgain() throws {
        var state = BoardState()
        state.begin(path: cardPath, to: "blocked", kind: .move, now: at(0))
        #expect(tile(state.view(try snap("new"), now: at(0)), cardPath)?.draggable == false)
    }

    @Test func aStartSaysItIsStartingASession() throws {
        var state = BoardState()
        state.begin(path: cardPath, to: "active", kind: .start, now: at(0))
        let view = state.view(try snap("new"), now: at(0))
        #expect(columnOf(view, cardPath) == "active")
        #expect(tile(view, cardPath)?.status == .starting)
        #expect(english[TileStatus.starting.wordKey] == english["card_starting"])
    }

    @Test func aSnapshotThatAgreesBeforeTheAnswerLeavesTheCardMarkedAsBeingWritten() throws {
        var state = BoardState()
        state.begin(path: cardPath, to: "blocked", kind: .move, now: at(0))
        #expect(tile(state.view(try snap("blocked"), now: at(0)), cardPath)?.status == .saving)
    }

    @Test func aRefusedMoveGoesBackToItsColumnAndSaysSo() throws {
        var state = BoardState()
        let m = MoveRequest(path: cardPath, from: "new", to: "blocked")
        state.begin(path: cardPath, to: "blocked", kind: .move, now: at(0))
        state.finish(m, MoveOutcome(begun: .move, refused: "no"), now: at(0))
        let view = state.view(try snap("new"), now: at(0))
        #expect(columnOf(view, cardPath) == "new")
        #expect(tile(view, cardPath)?.status == .failed)
        #expect(TileStatus.failed.wordKey == "card_move_failed")
        #expect(tile(view, cardPath)?.draggable == true)
    }

    @Test func aCardDroppedAgainRightAfterARefusalIsDrawnAsMovingNotAsRefused() throws {
        var state = BoardState()
        state.refused(path: cardPath, to: "blocked", now: at(0))
        state.begin(path: cardPath, to: "blocked", kind: .move, now: at(0))
        let view = state.view(try snap("new"), now: at(0))
        #expect(columnOf(view, cardPath) == "blocked")
        #expect(tile(view, cardPath)?.status == .saving)
    }

    @Test func aRefusalIsNotSaidOnACardTheSnapshotShowsWhereItWasAskedToGo() throws {
        var state = BoardState()
        state.begin(path: cardPath, to: "active", kind: .start, now: at(0))
        state.finish(MoveRequest(path: cardPath, from: "new", to: "active"), MoveOutcome(begun: .start, refused: "card"), now: at(0))
        let view = state.view(try snap("active"), now: at(0))
        #expect(columnOf(view, cardPath) == "active")
        #expect(tile(view, cardPath)?.status == nil)
    }

    @Test func aMoveTheOperatorDeclinedIsNoFailure() throws {
        var state = BoardState()
        state.finish(MoveRequest(path: cardPath, from: "new", to: "active"), MoveOutcome(), now: at(0))
        let view = state.view(try snap("new"), now: at(0))
        #expect(columnOf(view, cardPath) == "new")
        #expect(tile(view, cardPath)?.status == nil)
    }

    @Test func aRefusalIsSaidForAWhileOnly() throws {
        var state = BoardState()
        state.refused(path: cardPath, to: "blocked", now: at(0))
        #expect(tile(state.view(try snap("new"), now: at(boardFailedShown - 1)), cardPath)?.status == .failed)
        #expect(tile(state.view(try snap("new"), now: at(boardFailedShown + 1)), cardPath)?.status == nil)
    }

    @Test func aWriteThatTakesLongSaysThePanelIsSlow() throws {
        var state = BoardState()
        state.begin(path: cardPath, to: "blocked", kind: .move, now: at(0))
        #expect(tile(state.view(try snap("new"), now: at(boardSlow - 0.001)), cardPath)?.status == .saving)
        #expect(tile(state.view(try snap("new"), now: at(boardSlow + 0.001)), cardPath)?.status == .slow)
        #expect(TileStatus.slow.wordKey == "card_slow")
    }

    @Test func anAnsweredMoveTheSnapshotNeverAgreesWithIsLetGo() throws {
        var state = BoardState()
        state.answered(path: cardPath, drawn: "blocked", now: at(0))
        #expect(columnOf(state.view(try snap("new"), now: at(boardSettle - 0.001)), cardPath) == "blocked")
        #expect(columnOf(state.view(try snap("new"), now: at(boardSettle + 0.001)), cardPath) == "new")
        #expect(state.pending.isEmpty)
    }

    @Test func anUnansweredMoveIsNeverLetGoByTheClock() throws {
        var state = BoardState()
        state.begin(path: cardPath, to: "active", kind: .start, now: at(0))
        #expect(columnOf(state.view(try snap("new"), now: at(boardSettle * 20)), cardPath) == "active")
    }

    @Test func aCardBeingCreatedIsDrawnInTheNewColumnAtOnce() throws {
        var state = BoardState()
        _ = state.creating(title: "second card", zone: "urgent", now: at(0))
        let ghosts = column(state.view(try snap("active"), now: at(0)), "new")?.ghosts ?? []
        #expect(ghosts.map(\.title) == ["second card"])
        #expect(ghosts.first?.zone == "urgent")
        #expect(ghosts.first?.wordKey == "card_creating")
        #expect(columns(state.view(try snap("active"), now: at(0))).filter { !$0.ghosts.isEmpty }.map(\.stage) == ["new"])
    }

    @Test func aPlaceholderSlowToBeWrittenSaysSo() throws {
        var state = BoardState()
        _ = state.creating(title: "second card", zone: "planned", now: at(0))
        #expect(column(state.view(try snap("active"), now: at(boardSlow + 1)), "new")?.ghosts.first?.wordKey == "card_slow")
    }

    @Test func thePlaceholderGivesWayToTheCardWhenTheSnapshotCarriesIt() throws {
        var state = BoardState()
        let id = state.creating(title: "second card", zone: "planned", now: at(0))
        state.created(id, path: "/b/cards/T-002.md", now: at(0))
        #expect(column(state.view(try snap("active"), now: at(1)), "new")?.ghosts.count == 1, "a gap on screen")
        let landed = state.view(try snap("active", #", {"path": "/b/cards/T-002.md", "id": "T-002", "title": "second card", "stage": "new", "zone": "planned"}"#), now: at(1))
        #expect(column(landed, "new")?.ghosts.isEmpty == true)
        #expect(columnOf(landed, "/b/cards/T-002.md") == "new")
    }

    @Test func aWrittenPlaceholderTheBoardNeverReadsIsLetGo() throws {
        var state = BoardState()
        let id = state.creating(title: "second card", zone: "planned", now: at(0))
        state.created(id, path: "/b/cards/T-002.md", now: at(0))
        #expect(column(state.view(try snap("active"), now: at(boardSettle + 1)), "new")?.ghosts.isEmpty == true)
    }

    @Test func aRefusedCardTakesItsPlaceholderWithIt() throws {
        var state = BoardState()
        let id = state.creating(title: "second card", zone: "planned", now: at(0))
        state.createFailed(id)
        #expect(column(state.view(try snap("active"), now: at(0)), "new")?.ghosts.isEmpty == true)
    }

    @Test func placeholdersAreToldApartByTheirOwnNumber() throws {
        var state = BoardState()
        let a = state.creating(title: "same title", zone: "planned")
        let b = state.creating(title: "same title", zone: "planned")
        #expect(a != b)
        #expect(column(state.view(try snap("active")), "new")?.ghosts.map(\.id) == [a, b])
    }

    @Test func theBoardIsDrawnAgainWhenAMarkRunsOut() {
        var state = BoardState()
        #expect(state.nextRedraw(after: at(0)) == nil)
        state.begin(path: cardPath, to: "blocked", kind: .move, now: at(0))
        #expect(state.nextRedraw(after: at(0))! > at(boardSlow))
        #expect(state.nextRedraw(after: at(0))! < at(boardSlow + 1))
        state.answered(path: cardPath, drawn: "blocked", now: at(1))
        #expect(state.nextRedraw(after: at(1))! > at(1 + boardSettle))
    }
}

// --- web/tests/sections.test.js, the parts that are not the tab row's drawing ------------

@Suite struct BoardSectionTests {
    @Test func theFirstSectionIsTheBoard() {
        #expect(BoardSection.allCases.first == .board)
    }

    @Test func oneTabPerSectionLabelled() {
        // Settings are the app's own window (Settings…, Cmd+,), not a tab.
        #expect(BoardSection.allCases.map { english[$0.labelKey] } == ["Board", "Docs"])
    }
}

@Test func boardWidthsFollowStagesAcrossFoldsEmptyColumnsAndRelaunches() throws {
    let suite = "fleetdeck-tests-\(UUID().uuidString)"
    let d = try #require(UserDefaults(suiteName: suite))
    defer { d.removePersistentDomain(forName: suite) }
    var widths = BoardWidths(d)
    #expect(widths.width("active", empty: false) == 214)
    #expect(widths.width("review", empty: true) == 120)
    widths.resize("active", to: 273.8)
    #expect(widths.width("active", empty: true) == 274)
    #expect(BoardWidths(d).width("active", empty: false) == 214, "wait for mouse up")
    widths.save("active", d)
    widths.resize("done", to: 308)
    widths.save("done", d)
    BoardFolds.toggle("done", d)
    let restored = BoardWidths(d)
    #expect(restored.width("active", empty: false) == 274)
    #expect(restored.width("done", empty: true) == 308)
    #expect(restored.width("review", empty: false) == 214)
    widths.resize("active", to: -100)
    #expect(widths.width("active", empty: false) == 120)
}

@Test func doneGroupsByTransitionThenSortsEachGroupByNumber() throws {
    let ids = [1, 2, 3] + Array(990...1004)
    let rows = ids.map { n in
        #"{"path":"\#(n).md","id":"T-\#(n)","stage":"done","doneOrder":\#(n == 1 ? 42 : 0),"title":"task \#(n)"}"#
    }
    let snap = try board((rows + [#"{"path":"x","id":"T-8","stage":"active"}"#, #"{"path":"y","id":"T-9","stage":"active"}"#]).joined(separator: ","))
    var state = BoardState()
    let view = state.view(snap, folded: [])
    let done = try #require(column(view, "done"))
    #expect(done.count == 18)
    #expect(done.recent.map(\.path) == (991...1004).reversed().map { "\($0).md" } + ["1.md"])
    #expect(done.older.map(\.path) == ["990.md", "3.md", "2.md"])
    #expect(!done.olderExpanded)
    #expect(column(view, "active")?.tiles.map(\.path) == ["x", "y"])
    state.query = "task 990"
    let found = try #require(column(state.view(snap), "done"))
    #expect(!found.folded && found.olderExpanded)
    #expect(found.older.map(\.path) == ["990.md"])
    state.query = ""
    #expect(column(state.view(snap), "done")?.folded == true)
    #expect(column(state.view(snap, folded: []), "done")?.olderExpanded == false)
    state.showOlder = true
    #expect(column(state.view(snap, folded: []), "done")?.olderExpanded == true)
}

@Suite struct BoardSnapshotTests {
    private func initial() throws -> Snapshot {
        try decoded(#"{"cards":[{"path":"/a","stage":"active","session":"ab"},{"path":"/b","stage":"done"}],"sessions":[{"short":"ab"}]}"#)
    }

    @Test func timeAndHeaderChangesDoNotRebuildTheColumns() throws {
        var state = BoardState()
        var last: Snapshot?
        var rebuilds = 0
        for i in 0...100 {
            var snap = try initial()
            snap.at = String(i)
            snap.docsRevision = String(i)
            snap.language = i.isMultiple(of: 2) ? "en" : "ru"
            snap.sessions[0].name = "Session \(i)"
            if state.needsColumnUpdate(from: last, to: snap) {
                _ = state.view(snap)
                rebuilds += 1
            }
            last = snap
        }
        #expect(rebuilds == 1)
    }

    @Test func aBadgeRankOrErrorCanChangeWithoutACardMove() throws {
        let original = try initial()
        let state = BoardState()
        func changed(_ edit: (inout Snapshot) -> Void) -> Bool {
            var next = original
            edit(&next)
            return state.needsColumnUpdate(from: original, to: next)
        }
        #expect(changed { $0.sessions[0].waiting = .yes })
        #expect(changed { $0.sessions[0].stalled = true })
        #expect(changed { $0.cards[1].doneOrder += 1 })
        #expect(changed { $0.orphanCards = ["/a"] })
        #expect(changed { $0.stoppedCards = ["/a"] })
        #expect(changed { $0.boardError = "offline" })
        #expect(!changed { _ in })
    }

    @Test func localStateKeepsItsDeadlinesAcrossRepeatedSnapshots() throws {
        let snap = try initial()
        let now = Date(timeIntervalSince1970: 100)
        var state = BoardState()
        state.begin(path: "/a", to: "review", kind: .move, now: now)
        #expect(state.needsColumnUpdate(from: snap, to: snap))
        state.refused(path: "/a", to: "review", now: now)
        #expect(state.needsColumnUpdate(from: snap, to: snap))
        _ = state.view(snap, now: now.addingTimeInterval(boardFailedShown + 1))
        #expect(!state.needsColumnUpdate(from: snap, to: snap))
        let id = state.creating(title: "New", zone: "planned", now: now)
        #expect(state.needsColumnUpdate(from: snap, to: snap))
        state.createFailed(id)
        #expect(!state.needsColumnUpdate(from: snap, to: snap))
    }
}
