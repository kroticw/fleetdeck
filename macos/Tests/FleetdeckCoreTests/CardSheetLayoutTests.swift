import Foundation
import Testing
@testable import FleetdeckCore

// --- web/tests/carddock.test.js ----------------------------------------------------------

@Suite struct CardDockTests {
    @Test func besideOnlyWhenChosenAndTheStageHasRoom() {
        #expect(CardDock.effective(.right, width: 640) == .right)
        #expect(CardDock.effective(.right, width: 639) == .bottom)
        #expect(CardDock.effective(.bottom, width: 2000) == .bottom)
    }

    @Test func aShareIsHeldToItsPlacesRange() {
        #expect(CardDock.clamp(.bottom, 10) == 25)
        #expect(CardDock.clamp(.bottom, 95) == 80)
        #expect(CardDock.clamp(.right, 10) == 30)
        #expect(CardDock.clamp(.right, 95) == 60)
        #expect(CardDock.clamp(.right, 50) == 50)
    }

    @Test func nothingReadableIsThePlacesDefault() {
        #expect(CardDock.clamp(.bottom, nil) == 55)
        #expect(CardDock.clamp(.right, .nan) == 45)
    }

    @Test func theGripSizesFromTheStagesFarEdge() {
        let stage = CGRect(x: 100, y: 50, width: 800, height: 400)
        // A quarter of the way in from the bottom: 25 % of the height.
        #expect(CardDock.size(at: CGPoint(x: 0, y: 350), in: stage, place: .bottom) == 25)
        // 40 % in from the right edge.
        #expect(CardDock.size(at: CGPoint(x: 580, y: 0), in: stage, place: .right) == 40)
        // Past the range on either side: held to it.
        #expect(CardDock.size(at: CGPoint(x: 0, y: 60), in: stage, place: .bottom) == 80)
        #expect(CardDock.size(at: CGPoint(x: 880, y: 0), in: stage, place: .right) == 30)
    }

    @Test func thePrefsAreReadAndWrittenAsThePageDid() throws {
        let defaults = try #require(UserDefaults(suiteName: "fleetdeck-carddock-tests-\(UUID().uuidString)"))
        #expect(CardDock.read(defaults) == CardDock.Prefs(place: .bottom, height: 55, width: 45))
        CardDock.write(CardDock.placeKey, "right", defaults)
        CardDock.write(CardDock.heightKey, "70", defaults)
        CardDock.write(CardDock.widthKey, "99", defaults)
        #expect(CardDock.read(defaults) == CardDock.Prefs(place: .right, height: 70, width: 60))
        CardDock.write(CardDock.placeKey, "sideways", defaults)
        #expect(CardDock.read(defaults).place == .bottom)
    }

    @Test func onlyALiveSessionThatIsNotTheOrchestratorHasATerminal() {
        #expect([AuthorState.waiting, .working, .stalled].allSatisfy(CardDock.hasTerminal))
        #expect(![AuthorState.orchestrator, .unknown, .dead, .stopped].contains(where: CardDock.hasTerminal))
    }

    @Test func aStandsCardDocOpeningForcesThePlace() {
        #expect(StandCardDoc.of("carddoc-bottom") == StandCardDoc(chosen: .bottom, expand: true, flip: false))
        #expect(StandCardDoc.of("session,carddoc-right") == StandCardDoc(chosen: .right, expand: true, flip: false))
        #expect(StandCardDoc.of("carddoc-rail") == StandCardDoc(chosen: .right, expand: false, flip: false))
        #expect(StandCardDoc.of("carddoc-flip") == StandCardDoc(chosen: .right, expand: true, flip: true))
        #expect(StandCardDoc.of("session") == nil)
        #expect(StandCardDoc.of("") == nil)
    }
}

// --- web/tests/cardtabs.test.js ------------------------------------------------------------

@Suite struct CardTabOverflowTests {
    let tabs: [CardTab] = [.card, .doc(Doc(path: "/d/a.md", title: "a.md", root: "/d")),
                           .doc(Doc(path: "/d/b.md", title: "b.md", root: "/d"))]

    @Test func theTabsEndingPastTheRowAreCounted() {
        #expect(CardTab.hidden(ends: [80, 200, 330], row: 300) == 1)
        #expect(CardTab.hidden(ends: [80, 200, 300], row: 300) == 0)
        #expect(CardTab.hidden(ends: [], row: 0) == 0)
        #expect(CardTab.moreLabel(2, Strings(language: "en")) == "2 more")
    }

    @Test func theArrowsMoveBetweenTabsAndStopAtTheEnds() {
        #expect(CardTab.step(from: "card", by: 1, in: tabs) == "/d/a.md")
        #expect(CardTab.step(from: "/d/b.md", by: -1, in: tabs) == "/d/a.md")
        #expect(CardTab.step(from: "card", by: -1, in: tabs) == nil)
        #expect(CardTab.step(from: "/d/b.md", by: 1, in: tabs) == nil)
        #expect(CardTab.step(from: "gone", by: 1, in: tabs) == nil)
    }
}

// --- a link in a body (card.js onLinkClick, reader.js onClick) --------------------------------

@Suite struct SheetLinkTests {
    let docs = [Doc(path: "/d/own.md", title: "own.md", root: "/d"), Doc(path: "/d/other.md", title: "other.md", root: "/d")]
    let card = Card(path: "/b/active/T-1.md", id: "T-1", title: "One", links: ["own", "T-2"])
    var cards: [Card] { [card, Card(path: "/b/new/T-2.md", id: "T-2", title: "Two")] }

    @Test func aCardLinkMovesTheSheetToThatCard() {
        #expect(CardSheet.follow(card: "T-2", cards: cards) == .card("/b/new/T-2.md"))
        #expect(CardSheet.follow(card: "T-9", cards: cards) == nil)
    }

    @Test func theCardsOwnDocumentOpensItsTabAndAnyOtherTheReader() {
        #expect(CardSheet.follow(doc: "own", card: card, cards: cards, docs: docs) == .tab("/d/own.md"))
        #expect(CardSheet.follow(doc: "other", card: card, cards: cards, docs: docs) == .reader("/d/other.md"))
        // In the reader there is no card: every document is the reader's.
        #expect(CardSheet.follow(doc: "own", card: nil, cards: cards, docs: docs) == .reader("/d/own.md"))
        #expect(CardSheet.follow(doc: "missing", card: card, cards: cards, docs: docs) == nil)
        #expect(CardSheet.follow(doc: "own", card: card, cards: cards, docs: nil) == nil)
    }
}

// --- web/tests/findbar.test.js -----------------------------------------------------------------

@Suite struct FindMatchesTests {
    @Test func everyMatchIsFoundIgnoringCase() {
        #expect(FindMatches.ranges(in: "Find the find, FIND", "find") == [
            NSRange(location: 0, length: 4), NSRange(location: 9, length: 4), NSRange(location: 15, length: 4),
        ])
    }

    @Test func matchesNeverOverlap() {
        #expect(FindMatches.ranges(in: "aaaa", "aa") == [NSRange(location: 0, length: 2), NSRange(location: 2, length: 2)])
    }

    @Test func nothingAskedFindsNothing() {
        #expect(FindMatches.ranges(in: "text", "").isEmpty)
        #expect(FindMatches.ranges(in: "", "x").isEmpty)
    }

    @Test func rangesAreUTF16() {
        #expect(FindMatches.ranges(in: "🙂 Отчёт", "отчёт") == [NSRange(location: 3, length: 5)])
    }

    @Test func theCountSaysWhereTheCurrentMatchIs() {
        let t = Strings(language: "en")
        #expect(FindMatches.count(total: 5, current: 1, query: "x", t) == "2 of 5")
        #expect(FindMatches.count(total: 0, current: 0, query: "x", t) == "0")
        #expect(FindMatches.count(total: 0, current: 0, query: "", t) == "")
    }
}

// --- a table's columns -------------------------------------------------------------------------

@Suite struct MarkdownTableTests {
    @Test func eachColumnHasOneStopByItsAlignment() {
        let laid = MarkdownTable.stops(widths: [40, 60, 20], alignments: [.none, .center, .right], gap: 16)
        let want: [MarkdownTable.Stop] = [
            .init(location: 8, alignment: .none),
            .init(location: 94, alignment: .center),
            .init(location: 160, alignment: .right),
        ]
        #expect(laid.stops == want)
        #expect(laid.width == 168)
    }

    @Test func aColumnWithNoAlignmentGivenIsLeft() {
        #expect(MarkdownTable.stops(widths: [10, 10], alignments: [.left], gap: 4).stops.map(\.alignment) == [.left, .none])
    }
}
