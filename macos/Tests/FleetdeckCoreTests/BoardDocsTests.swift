import Foundation
import Testing
@testable import FleetdeckCore

// --- web/tests/docsort.test.js, docs.test.js's order, internal/server pickdir ---------

private func doc(_ path: String, _ created: String?) -> Doc { Doc(path: path, title: path, root: "/d", created: created) }

@Suite struct BoardDocsTests {
    @Test func byTaskEachCardIsAGroupAndLooseDocumentsComeLast() {
        let a = Card(path: "/b/T-1.md", id: "T-1", title: "One")
        let b = Card(path: "/b/T-2.md", id: "T-2", title: "Two")
        let docs = [doc("loose", "2026-01-05T00:00:00Z"), doc("a1", "2026-01-01T00:00:00Z"), doc("b1", "2026-01-03T00:00:00Z"),
                    doc("a2", "2026-01-04T00:00:00Z")]
        let owner = ["a1": a, "a2": a, "b1": b]
        let groups = docGroups(docs, cardOf: { owner[$0.path] }, sort: DocsSort())
        #expect(groups.map { $0.card?.id } == ["T-1", "T-2", nil])
        #expect(groups[0].items.map(\.path) == ["a2", "a1"], "newest first inside a group")
        let oldest = docGroups(docs, cardOf: { owner[$0.path] }, sort: DocsSort(newestFirst: false))
        #expect(oldest.map { $0.card?.id } == ["T-1", "T-2", nil], "a1 is the oldest of all, so its card leads")
        #expect(oldest.last?.card == nil, "no task stays last")
    }

    @Test func byDateIsOneGroupAndUndatedSortsOldest() {
        let docs = [doc("x", nil), doc("y", "2026-02-01T00:00:00Z"), doc("z", "2026-01-01T00:00:00Z"), doc("w", nil)]
        let groups = docGroups(docs, cardOf: { _ in nil }, sort: DocsSort(by: .date))
        #expect(groups.count == 1)
        #expect(groups[0].items.map(\.path) == ["y", "z", "x", "w"], "equal dates keep the server's order")
    }

    @Test func theOrderIsRememberedUnderThePagesKey() {
        let defaults = UserDefaults(suiteName: "board-docs-\(UUID().uuidString)")!
        #expect(DocsSort.read(defaults) == DocsSort())
        DocsSort(by: .date, newestFirst: false).write(defaults)
        #expect(defaults.string(forKey: "fleetdeck-docs-sort") == "date:old")
        #expect(DocsSort.read(defaults) == DocsSort(by: .date, newestFirst: false))
    }

    @Test func theFilterMatchesTitlesInAnyCase() {
        let docs = [doc("Plans/Report", nil), doc("notes", nil)]
        #expect(filterDocs(docs, " report ").map(\.path) == ["Plans/Report"])
        #expect(filterDocs(docs, "").count == 2)
    }

    @Test func aDateIsItsDayAndMonth() {
        let utc = TimeZone(identifier: "UTC")!
        #expect(shortDate("2026-11-05T10:00:00Z", timeZone: utc) == "05.11")
        #expect(shortDate("2026-11-05T10:00:00.123Z", timeZone: utc) == "05.11")
        #expect(shortDate("nonsense") == "")
        #expect(shortDate(nil) == "")
    }

    @Test func aPickedFolderIsItsPathUnderHome() throws {
        #expect(try repoFromFolder("/Users/me/src/fleetdeck/", home: "/Users/me") == "src/fleetdeck")
        #expect(try repoFromFolder("/Users/me/src/../work/x", home: "/Users/me") == "work/x")
    }

    @Test func homeItselfAndFoldersOutsideItAreRefused() {
        #expect(throws: RepoPickRefusal.self) { try repoFromFolder("/Users/me", home: "/Users/me") }
        #expect(throws: RepoPickRefusal.self) { try repoFromFolder("/Users/meow/src", home: "/Users/me") }
        #expect(throws: RepoPickRefusal.self) { try repoFromFolder("/tmp", home: "/Users/me") }
        #expect(throws: RepoPickRefusal.self) { try repoFromFolder("/Users/me/$HOME", home: "/Users/me") }
    }
}

@Suite struct BoardReportsTests {
    @Test func theLastColumnAtTheEndOfTheScrollIsWhereTheRoomEnds() {
        let r = StandBoardScroll(documentWidth: 1200, clientWidth: 700, height: 600, barHeight: 0, boardLeft: 400,
                                 boardRight: 1100, sessionsLeft: 1100, lastColumnRight: 1184, columnBarWidth: 0, columnsTaller: true)
        #expect(r.lastColumnRightAtEnd == 1084)
        #expect(r.lastColumnClear == true)
        #expect(r.boardClearOfSessions == true)
        #expect(r.overflowY == "hidden")
        let unknown = StandBoardScroll(documentWidth: 600, clientWidth: 700, height: 600, barHeight: 0, boardLeft: 400,
                                       boardRight: 1100, sessionsLeft: nil, lastColumnRight: nil, columnBarWidth: 0, columnsTaller: false)
        let json = standObject(unknown) as? [String: Any]
        #expect(json?["lastColumnClear"] is NSNull, "an answer not known is null, as the page wrote it")
    }

    @Test func theColumnProbeUnfoldsScrollsOnceAndReportsAfterTwoSnapshots() {
        var p = ColumnScrollProbe()
        #expect(p.drawn(folded: true, taller: false) == .unfold)
        #expect(p.drawn(folded: false, taller: false) == .none)
        var said = p.snapshot()
        #expect(!said, "nothing is asked yet")
        #expect(p.drawn(folded: false, taller: true) == .scroll)
        #expect(p.drawn(folded: false, taller: true) == .none, "scrolled once")
        said = p.snapshot()
        #expect(!said)
        said = p.snapshot()
        #expect(said)
        said = p.snapshot()
        #expect(!said, "reported once")
        let json = standObject(StandColumnScroll(renders: p.renders, scrollTop: 120.2)) as? [String: Any]
        #expect(json?["report"] as? String == "columnScroll")
        #expect(json?["asked"] as? Int == 120)
        #expect(json?["scrollTop"] as? Int == 120)
    }

    @Test func theBandIsTheBoardsTopInset() {
        let band = StandTopBand(width: 1512, max: 52, top: 52)
        #expect(band.height == 52)
        #expect(StandTopBand(width: 10, max: 52, top: 80).height == 52)
    }

    @Test func contrastIsWeighedOverTheWorstGround() {
        let black = StandRGBA(0, 0, 0), white = StandRGBA(255, 255, 255)
        #expect(abs(contrastRatio(black, white) - 21) < 0.01)
        // Dark text on a see-through white capsule over a dark and a light ground.
        let c = worstContrast(text: StandRGBA(hex: 0x15161a), own: StandRGBA(255, 255, 255, 0.66), under: [],
                              opacity: 1, grounds: [StandRGBA(hex: 0xececf1), StandRGBA(hex: 0x111216)])
        #expect(c < worstContrast(text: StandRGBA(hex: 0x15161a), own: white, under: [], opacity: 1, grounds: [white]))
        let control = StandControl(name: "newCardTitle", height: 30, radius: 15, fillAlpha: 0.66, contrast: c)
        let json = standObject(control) as? [String: Any]
        #expect(json?["floating"] as? Bool == false)
        #expect(json?["placeholderContrast"] is NSNull)
    }
}
