import Foundation
import Testing
@testable import FleetdeckCore

// web/tests/doclinks.test.js, case by case.

private let report = Doc(path: "/board/docs/reports/2026-09-12-report.md", title: "reports/2026-09-12-report.md", root: "/board/docs")
private let other = Doc(path: "/board/docs/reports/2026-09-13-other.md", title: "reports/2026-09-13-other.md", root: "/board/docs")
private let oldOther = Doc(path: "/board/docs/old/2026-09-13-other.md", title: "old/2026-09-13-other.md", root: "/board/docs")
private let docs = [report, other, oldOther]

private let cardA = Card(path: "/board/cards/T-001-a.md", id: "T-001", title: "A",
                         links: ["2026-09-12-report", "T-002-b", "reports/2026-09-13-other", "2026-09-12-report", "nowhere"])
private let cardB = Card(path: "/board/cards/T-002-b.md", id: "T-002", title: "B", links: ["docs/reports/2026-09-12-report"])
private let cardC = Card(path: "/board/cards/T-003-c.md", id: "T-003", title: "C")
private let cards = [cardA, cardB, cardC]

@Suite struct DocLinksTests {
    @Test func aDocumentIsFoundByItsNameByALongerTailOfItsPathAndThroughItsRoot() {
        #expect(docForLink(docs, "2026-09-12-report") == report)
        #expect(docForLink(docs, "reports/2026-09-12-report") == report)
        #expect(docForLink(docs, "docs/reports/2026-09-12-report") == report)
    }

    @Test func aNameThatIsNotADocumentsIsNotOne() {
        #expect(docForLink(docs, "nowhere") == nil)
        #expect(docForLink(docs, "12-report") == nil)
        #expect(docForLink(docs, "") == nil)
        #expect(docForLink(nil, "2026-09-12-report") == nil)
    }

    @Test func aNameTwoDocumentsShareOpensNeitherOfThem() {
        #expect(docForLink(docs, "2026-09-13-other") == nil)
        #expect(docForLink(docs, "old/2026-09-13-other") == oldOther)
    }

    @Test func aCardsDocumentsComeInLinkOrderEachOnceWithoutItsCardLinks() {
        #expect(documentsOf(cardA, cards: cards, docs: docs) == [report, other])
    }

    @Test func aLinkNamingACardStaysTheCardsEvenWhenADocumentHasTheSameName() {
        let clash = Doc(path: "/board/docs/T-002-b.md", title: "T-002-b.md", root: "/board/docs")
        #expect(documentsOf(cardA, cards: cards, docs: docs + [clash]) == [report, other])
    }

    @Test func aCardWithoutLinksOrWithoutADocumentationListHasNoDocuments() {
        #expect(documentsOf(cardC, cards: cards, docs: docs) == [])
        #expect(documentsOf(cardA, cards: cards, docs: nil) == [])
    }

    @Test func aLinkThatOpensNothingIsNamedOnceAndACardLinkIsNeverOne() {
        var card = cardA
        card.links = ["T-002-b", "nowhere", "2026-09-13-other", "2026-09-12-report", "nowhere"]
        #expect(brokenLinksOf(card, cards: cards, docs: docs) == ["nowhere", "2026-09-13-other"])
    }

    @Test func withoutADocumentationListNoLinkIsCalledBroken() {
        #expect(brokenLinksOf(cardA, cards: cards, docs: nil) == [])
        #expect(brokenLinksOf(cardC, cards: cards, docs: docs) == [])
    }

    @Test func aDocumentListsEveryCardThatLinksItHoweverTheLinkIsWritten() {
        #expect(cardsLinkingTo(report, cards: cards, docs: docs) == [cardA, cardB])
        #expect(cardsLinkingTo(oldOther, cards: cards, docs: docs) == [])
    }

    @Test func aLinkToADocumentRendersAsAControlCarryingItsName() {
        #expect(Markdown.parse("See [[2026-09-12-report|the report]].", docs: { $0 == "2026-09-12-report" }) == [.paragraph([
            .text("See "), .docLink(target: "2026-09-12-report", label: [.text("the report")]), .text("."),
        ])])
    }

    @Test func aCardLinkWinsOverADocumentLinkOfTheSameName() {
        #expect(Markdown.parse("[[same]]", cards: ["same"], docs: { $0 == "same" })
            == [.paragraph([.cardLink(target: "same", label: [.text("same")])])])
    }

    @Test func aNameThatIsNeitherACardNorADocumentStaysALinkThatDoesNotWork() {
        #expect(Markdown.parse("[[nowhere]]", docs: { $0 == "2026-09-12-report" })
            == [.paragraph([.missingLink(label: [.text("nowhere")], title: nil)])])
    }

    @Test func anyPredicateDecidesWhichNamesAreDocuments() {
        #expect(Markdown.parse("[[a]] [[b]]", docs: { $0 == "b" }) == [.paragraph([
            .missingLink(label: [.text("a")], title: nil), .text(" "), .docLink(target: "b", label: [.text("b")]),
        ])])
    }

    @Test func aDocumentNameIsCarriedWhole() {
        #expect(Markdown.parse("[[x\" onclick=\"alert(1)]]", docs: { _ in true })
            == [.paragraph([.docLink(target: "x\" onclick=\"alert(1)", label: [.text("x\" onclick=\"alert(1)")])])])
        #expect(!render("[[x\" onclick=\"alert(1)]]", docs: { _ in true }).contains("\" onclick=\""))
    }

    // --- beyond the JS file: cardsByDocument, documentBody ---

    @Test func cardsByDocumentIsTheFirstCardLinkingEachDocument() {
        let index = cardsByDocument(cards: cards, docs: docs)
        #expect(index[report.path] == cardA)
        #expect(index[other.path] == cardA)
        #expect(index[oldOther.path] == nil)
        #expect(cardsByDocument(cards: cards, docs: nil).isEmpty)
    }

    @Test func documentBodyCutsAClosedFrontmatterOnly() {
        #expect(documentBody("---\nsession: ab12\n---\n# Report\n") == "# Report\n")
        #expect(documentBody("---\r\nsession: ab12\r\n---\r\nbody") == "body")
        #expect(documentBody("---\nsession: ab12\n---") == "")
        #expect(documentBody("---\nnever closed\n# Report") == "---\nnever closed\n# Report")
        #expect(documentBody("# Report\n---\nx\n---\n") == "# Report\n---\nx\n---\n")
        #expect(documentBody(nil) == "")
    }

    @Test func aDocumentsTitleDropsItsExtension() {
        #expect(report.displayTitle == "reports/2026-09-12-report")
        #expect(Doc(path: "/x/A.MD", title: "A.MD", root: "/x").displayTitle == "A")
    }
}
