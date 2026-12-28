import Foundation
import Testing
@testable import FleetdeckCore

// web/tests/markdown.test.js, case by case. The JS asserts on the HTML its
// renderer writes; here the tree is asserted directly where the JS pins one
// construct, and through html(), which writes the tree out the way
// markdown.js writes it, where the JS counts tags or looks for substrings.

// --- the tree written as markdown.js writes it ---------------------------------------

func escapeHTML(_ text: String) -> String {
    text.replacingOccurrences(of: "&", with: "&amp;").replacingOccurrences(of: "<", with: "&lt;")
        .replacingOccurrences(of: ">", with: "&gt;").replacingOccurrences(of: "\"", with: "&quot;")
}

func html(_ runs: [MarkdownInline]) -> String {
    runs.map { run -> String in
        switch run {
        case .text(let text): escapeHTML(text)
        case .code(let code): "<code>\(escapeHTML(code))</code>"
        case .italic(let inner): "<em>\(html(inner))</em>"
        case .strike(let inner): "<del>\(html(inner))</del>"
        case .children(let blocks): html(blocks)
        case .bold(let inner): "<strong>\(html(inner))</strong>"
        case .cardLink(let target, let label):
            "<button type=\"button\" class=\"wikilink\" data-link=\"\(escapeHTML(target))\">\(html(label))</button>"
        case .docLink(let target, let label):
            "<button type=\"button\" class=\"wikilink wikilink-doc\" data-doc=\"\(escapeHTML(target))\">\(html(label))</button>"
        case .missingLink(let label, let title):
            "<span class=\"wikilink wikilink-missing\"\(title.map { " title=\"\(escapeHTML($0))\"" } ?? "")>\(html(label))</span>"
        case .image(let url, let alt):
            "<img class=\"md-img\" src=\"\(escapeHTML(url))\" alt=\"\(escapeHTML(alt))\" loading=\"lazy\">"
        case .file(let url, let label):
            "<a class=\"md-file\" href=\"\(escapeHTML(url))\" target=\"_blank\" rel=\"noopener\">\(escapeHTML(label))</a>"
        }
    }.joined()
}

func html(_ blocks: [MarkdownBlock]) -> String {
    blocks.map { block -> String in
        switch block {
        case .heading(let level, let runs): "<h\(level)>\(html(runs))</h\(level)>"
        case .quote(let body): "<blockquote>\(html(body))</blockquote>"
        case .paragraph(let runs): "<p>\(html(runs))</p>"
        case .code(let code): "<pre><code>\(escapeHTML(code))</code></pre>"
        case .list(let ordered, let start, let items):
            ([ordered ? (start.map { "<ol start=\"\($0)\">" } ?? "<ol>") : "<ul>"]
                + items.map { "<li>\(html($0))</li>" } + [ordered ? "</ol>" : "</ul>"]).joined(separator: "\n")
        case .table(let header, let alignments, let rows):
            {
                func cell(_ tag: String, _ runs: [MarkdownInline], _ i: Int) -> String {
                    let align = i < alignments.count ? alignments[i] : .none
                    let name = [MarkdownAlignment.left: "md-left", .center: "md-center", .right: "md-right"][align]
                    return "<\(tag)\(name.map { " class=\"\($0)\"" } ?? "")>\(html(runs))</\(tag)>"
                }
                let head = "<tr>" + header.enumerated().map { cell("th", $1, $0) }.joined() + "</tr>"
                let body = rows.map { "<tr>" + $0.enumerated().map { cell("td", $1, $0) }.joined() + "</tr>" }.joined()
                return "<div class=\"md-table\"><table><thead>\(head)</thead><tbody>\(body)</tbody></table></div>"
            }()
        }
    }.joined(separator: "\n")
}

func render(_ text: String?, _ cards: Set<String> = [], docs: @escaping (String) -> Bool = { _ in false },
            missingTitle: String? = nil, attachment: ((String) -> String?)? = nil) -> String {
    html(Markdown.parse(text, cards: cards, docs: docs, missingTitle: missingTitle, attachment: attachment))
}

func count(_ text: String, _ part: String) -> Int { text.components(separatedBy: part).count - 1 }

func matches(_ text: String, _ pattern: String) -> Bool { text.contains(try! Regex(pattern)) }

/// The panel's own fixture (internal/state/fixture_test.go writes it from the Go structs).
func fixtureSnapshot() throws -> Snapshot {
    let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
        .deletingLastPathComponent().deletingLastPathComponent()
    return try Snapshot.decode(Data(contentsOf: root.appending(path: "internal/state/testdata/snapshot.json")))
}

let fixtureCardNames: Set<String> = {
    Set(((try? fixtureSnapshot())?.cards ?? []).map(\.noteName))
}()

// --- the cases ------------------------------------------------------------------------

@Suite struct MarkdownTests {
    @Test func codeTokensKeepUnicodeOffsetsAndIgnoreQuotedKeywords() {
        let code = "func main() { print(\"ёж // return\") } // 42"
        let tokens = CodeHighlight.tokens(code)
        #expect(tokens.map { (code as NSString).substring(with: $0.range) } == ["func", "\"ёж // return\"", "// 42"])
    }

    @Test func unclosedMarkersStayLiteralAndDoNotConsumeLaterWords() {
        let prefix = String(repeating: "*abc", count: 3000)
        #expect(render(prefix + " *next*") == "<p>" + prefix + " <em>next</em></p>")
        #expect(render("**bold and *italic***") == "<p><strong>bold and <em>italic</em></strong></p>")
    }

    @Test func sharedFormattingKeepsCodeAndIdentifiersLiteral() {
        let output = render("*курсив* _тоже_ ~~было~~ foo_bar_baz `*сырой*`")
        #expect(output == "<p><em>курсив</em> <em>тоже</em> <del>было</del> foo_bar_baz <code>*сырой*</code></p>")
        #expect(render("> **Цитата**\n>\n> Текст").contains("<blockquote><p><strong>Цитата</strong></p>\n<p>Текст</p></blockquote>"))
        #expect(render("1. one\n   - inner\n2. two").contains("<li>one<ul>\n<li>inner</li>\n</ul></li>"))
    }

    @Test func aCardBodyCannotInjectAnElement() {
        let body = "An agent wrote <img src=x onerror=alert(1)> and <script>alert(1)</script>."
        #expect(Markdown.parse(body) == [.paragraph([.text(body)])])
        let out = render(body)
        #expect(!out.contains("<img"))
        #expect(!out.contains("<script"))
        #expect(out.contains("&lt;img src=x onerror=alert(1)&gt;"))
        #expect(out.contains("&lt;script&gt;alert(1)&lt;/script&gt;"))
    }

    @Test func theFixtureCardBodyWhichCarriesBothRendersAsText() throws {
        let card = try #require(try fixtureSnapshot().cards.first { $0.path == "/board/fleet-ui.md" })
        #expect(card.body.contains("<img src=x onerror=alert(1)>"))
        #expect(card.body.contains("<script>alert(1)</script>"))
        let out = render(card.body, fixtureCardNames)
        #expect(!out.contains("<img"))
        #expect(!out.contains("<script"))
    }

    @Test func aFencedCodeBlockIsEscapedNotExecutedAndNotReparsed() {
        #expect(Markdown.parse("```sh\n<b>**not bold**</b>\n```") == [.code("<b>**not bold**</b>")])
    }

    @Test(arguments: [
        "````markdown\n```\n[[fleet-ui]]\n```\n````",
        "~~~\n```\n[[fleet-ui]]\n~~~",
        "```\n```go\n[[fleet-ui]]\n```",
    ])
    func aFenceIsClosedOnlyByAFenceOfItsOwnKind(body: String) {
        let blocks = Markdown.parse(body, cards: fixtureCardNames)
        #expect(blocks.count == 1)
        guard case .code(let code) = blocks.first else { Issue.record("not code: \(blocks)"); return }
        #expect(code.contains("[[fleet-ui]]"))
    }

    @Test func aLinkThatOpensNothingSaysWhyWhenAReasonIsGiven() {
        #expect(Markdown.parse("[[nowhere]]", missingTitle: "opens \"nothing\"")
            == [.paragraph([.missingLink(label: [.text("nowhere")], title: "opens \"nothing\"")])])
        #expect(render("[[nowhere]]", missingTitle: "opens \"nothing\"")
            .contains("<span class=\"wikilink wikilink-missing\" title=\"opens &quot;nothing&quot;\">nowhere</span>"))
    }

    @Test func anUnterminatedFenceIsClosedRatherThanLeftOpen() {
        #expect(Markdown.parse("```\nstill open") == [.code("still open")])
    }

    @Test func aWikiLinkNameIsCarriedWhole() {
        // The JS case is about the attribute the name lands in; here the name
        // is a value, and it has to arrive whole for the click to resolve it.
        #expect(Markdown.parse("see [[weird\"name]]", cards: ["weird\"name", "weird"])
            == [.paragraph([.text("see "), .cardLink(target: "weird\"name", label: [.text("weird\"name")])])])
    }

    @Test func aKnownWikiLinkIsALinkAnUnknownOneIsNotClickable() {
        #expect(Markdown.parse("[[fleet-ui]] and [[nowhere]]", cards: fixtureCardNames) == [.paragraph([
            .cardLink(target: "fleet-ui", label: [.text("fleet-ui")]), .text(" and "),
            .missingLink(label: [.text("nowhere")], title: nil),
        ])])
    }

    @Test func anAliasAndAHeadingResolveToTheNoteTheServerExtracted() {
        #expect(Markdown.parse("[[fleet-ui|the panel]] and [[fleet-ui#log]]", cards: fixtureCardNames) == [.paragraph([
            .cardLink(target: "fleet-ui", label: [.text("the panel")]), .text(" and "),
            .cardLink(target: "fleet-ui", label: [.text("fleet-ui#log")]),
        ])])
    }

    @Test func aLinkIsAControlABrokenOneIsNot() {
        // The JS asserts a <button> and a <span>; the tree's two cases are those.
        let out = render("[[fleet-ui]] and [[nowhere]]", fixtureCardNames)
        #expect(!matches(out, #"<a[\s>]"#))
        #expect(out.contains("<button type=\"button\" class=\"wikilink\""))
        #expect(out.contains("<span class=\"wikilink wikilink-missing\">"))
    }

    @Test func aCodeSpanWinsOverTheConstructsInsideIt() {
        #expect(Markdown.parse("a `[[fleet-ui]]` and `**not bold**`", cards: fixtureCardNames)
            == [.paragraph([.text("a "), .code("[[fleet-ui]]"), .text(" and "), .code("**not bold**")])])
    }

    @Test func aBacktickInsideALinkAliasCannotProduceCrossedMarkup() {
        // The span runs from the alias's backtick to the next one, and the
        // first link is no longer a link: the same reading markdown.js makes.
        #expect(Markdown.parse("[[fleet-ui|a`b]] and `c` and [[fleet-ui]]", cards: fixtureCardNames) == [.paragraph([
            .text("[[fleet-ui|a"), .code("b]] and "), .text("c` and "),
            .cardLink(target: "fleet-ui", label: [.text("fleet-ui")]),
        ])])
    }

    @Test func aFencedBlockDoesNotOpenOrCloseWithABlankLine() {
        #expect(Markdown.parse("```\nx\n```") == [.code("x")])
        #expect(Markdown.parse("```sh\na\nb\n```") == [.code("a\nb")])
    }

    @Test func headingsListsBoldAndInlineCodeRender() {
        #expect(Markdown.parse("## Log\n\n- **done** and `code`\n- second") == [
            .heading(level: 3, [.text("Log")]),
            .list(ordered: false, start: nil, items: [
                [.bold([.text("done")]), .text(" and "), .code("code")],
                [.text("second")],
            ]),
        ])
    }

    @Test func nothingAtAllRendersAsNothing() {
        #expect(Markdown.parse("") == [])
        #expect(Markdown.parse(nil) == [])
    }

    // --- tables ---

    static let table = ["| Сессия | Чем занята |", "| --- | --- |", "| 06a1f607 | оркестрация |", "| 80b7dc38 | панель карточки |"]
        .joined(separator: "\n")

    @Test func aTableBecomesATableNotARowOfVerticalBars() {
        #expect(Markdown.parse(Self.table) == [.table(
            header: [[.text("Сессия")], [.text("Чем занята")]],
            alignments: [.none, .none],
            rows: [[[.text("06a1f607")], [.text("оркестрация")]], [[.text("80b7dc38")], [.text("панель карточки")]]]
        )])
    }

    @Test func aTablesCellsAreRenderedSoBoldAndCodeInsideOneWork() {
        guard case .table(_, _, let rows) = Markdown.parse("| a | b |\n| --- | --- |\n| **bold** | `code` |").first
        else { Issue.record("no table"); return }
        #expect(rows == [[[.bold([.text("bold")])], [.code("code")]]])
    }

    @Test func alignmentComesFromTheColonsInTheSeparator() {
        guard case .table(_, let alignments, _) = Markdown.parse("| l | c | r |\n| :--- | :---: | ---: |\n| 1 | 2 | 3 |").first
        else { Issue.record("no table"); return }
        #expect(alignments == [.left, .center, .right])
    }

    @Test func aTableIsABlockOfItsOwn() {
        // The JS case is the scrolling wrapper, which is the view's to give;
        // what the tree owes it is a table block it can put in one.
        let blocks = Markdown.parse(Self.table)
        #expect(blocks.count == 1)
        if case .table = blocks[0] {} else { Issue.record("not a table: \(blocks)") }
    }

    func hasTable(_ text: String) -> Bool {
        Markdown.parse(text).contains { if case .table = $0 { true } else { false } }
    }

    @Test func aSingleLineWithABarIsAParagraphNotATable() {
        #expect(Markdown.parse("this | that") == [.paragraph([.text("this | that")])])
        #expect(!hasTable("this | that\n| --- | --- |"))
    }

    @Test func aHeaderWithNoSeparatorUnderItIsNotATable() {
        #expect(!hasTable("| a | b |\nplain text follows"))
    }

    @Test func aSeparatorWithNoHeaderAboveItIsNotATable() {
        #expect(!hasTable("| --- | --- |\n| 1 | 2 |"))
    }

    @Test func barsInsideAFencedCodeBlockStayInsideTheCodeBlock() {
        #expect(Markdown.parse("```\n| a | b |\n| --- | --- |\n```") == [.code("| a | b |\n| --- | --- |")])
    }

    @Test func aBarInsideAnInlineCodeSpanDoesNotStartATable() {
        #expect(!hasTable("use `a | b` in a pipe\n| --- | --- |"))
    }

    @Test func proseAboutATableIsProse() {
        let line = "The column reads | Сессия | Чем занята | and that is the bug."
        #expect(Markdown.parse(line) == [.paragraph([.text(line)])])
        #expect(!hasTable(line + "\n| --- | --- |"))
    }

    @Test func aTableEndsWhereItsRowsEndAndWhatFollowsIsNotSwallowed() {
        let blocks = Markdown.parse(Self.table + "\n\nA sentence after the table.")
        #expect(blocks.count == 2)
        if case .table = blocks.first {} else { Issue.record("no table first: \(blocks)") }
        #expect(blocks.last == .paragraph([.text("A sentence after the table.")]))
    }

    @Test func aRowWithFewerCellsThanTheHeaderIsStillARow() {
        guard case .table(_, _, let rows) = Markdown.parse("| a | b |\n| --- | --- |\n| only one |").first
        else { Issue.record("no table"); return }
        #expect(rows == [[[.text("only one")]]])
    }

    @Test func aCellCannotBringItsOwnMarkup() {
        guard case .table(_, _, let rows) = Markdown.parse("| a |\n| --- |\n| <img src=x onerror=alert(1)> |").first
        else { Issue.record("no table"); return }
        #expect(rows == [[[.text("<img src=x onerror=alert(1)>")]]])
    }

    @Test func aSeparatorHasToContainADash() {
        #expect(!hasTable("| a | b |\n| : | : |\n| 1 | 2 |"))
    }

    @Test func aSeparatorNarrowerThanItsHeaderDoesNotMakeATable() {
        #expect(!hasTable("| a | b |\n| --- |\n| 1 | 2 |"))
    }

    @Test func aTableIsRenderedOnceAndItsRowsAreNotReadASecondTime() {
        let out = render(Self.table)
        #expect(count(out, "<table") == 1)
        #expect(count(out, "оркестрация") == 1)
        #expect(!out.contains("<p>| ---"))
    }

    @Test func anEmptyCellIsACellNotAGapThatShiftsTheRow() {
        guard case .table(_, _, let rows) = Markdown.parse("| a | b | c |\n| --- | --- | --- |\n| 1 |  | 3 |").first
        else { Issue.record("no table"); return }
        #expect(rows == [[[.text("1")], [], [.text("3")]]])
    }

    // --- paragraphs ---

    @Test func aParagraphWrappedAcrossSourceLinesIsOneParagraph() {
        #expect(Markdown.parse("Про Xray отдельно: у XTLS все релизы\nпомечены как prerelease, поэтому\nrelease/latest отдаёт старый.")
            == [.paragraph([.text("Про Xray отдельно: у XTLS все релизы помечены как prerelease, поэтому release/latest отдаёт старый.")])])
    }

    @Test func aBlankLineStillStartsANewParagraph() {
        #expect(Markdown.parse("первый абзац\nего продолжение\n\nвторой абзац")
            == [.paragraph([.text("первый абзац его продолжение")]), .paragraph([.text("второй абзац")])])
    }

    @Test func severalBlankLinesAreOneBreakNotSeveralEmptyParagraphs() {
        #expect(Markdown.parse("один\n\n\n\nдва") == [.paragraph([.text("один")]), .paragraph([.text("два")])])
    }

    @Test func aParagraphEndsWhereAnotherConstructBegins() {
        #expect(Markdown.parse("текст абзаца\n# Заголовок\nещё текст") == [
            .paragraph([.text("текст абзаца")]), .heading(level: 2, [.text("Заголовок")]), .paragraph([.text("ещё текст")]),
        ])
    }

    @Test func linesInsideAFencedBlockKeepTheirOwnNewlines() {
        #expect(Markdown.parse("```\nстрока один\nстрока два\n```") == [.code("строка один\nстрока два")])
    }

    // --- ordered lists ---

    @Test func aNumberedListBecomesAList() {
        #expect(Markdown.parse("1. Сессии ждут ответа\n2. Теряется контроль")
            == [.list(ordered: true, start: nil, items: [[.text("Сессии ждут ответа")], [.text("Теряется контроль")]])])
    }

    @Test func aNumberedListMayStartAtANumberOtherThanOne() {
        #expect(Markdown.parse("0. Заготовка в цель не входит\n1. Остальное входит")
            == [.list(ordered: true, start: 0, items: [[.text("Заготовка в цель не входит")], [.text("Остальное входит")]])])
    }

    @Test func anOrderedListEndsWhereItsItemsEnd() {
        #expect(Markdown.parse("1. первый\n2. второй\n\nОбычный текст.") == [
            .list(ordered: true, start: nil, items: [[.text("первый")], [.text("второй")]]),
            .paragraph([.text("Обычный текст.")]),
        ])
    }

    @Test func aBulletedListAndANumberedListAreDifferentLists() {
        #expect(Markdown.parse("- маркер\n1. номер") == [
            .list(ordered: false, start: nil, items: [[.text("маркер")]]),
            .list(ordered: true, start: nil, items: [[.text("номер")]]),
        ])
    }

    @Test func aBulletedListStillWorks() {
        #expect(Markdown.parse("- один\n- два") == [.list(ordered: false, start: nil, items: [[.text("один")], [.text("два")]])])
    }

    @Test func aDateAtTheStartOfALineIsNotAListItem() {
        let line = "07.09 в 12:42 Дарья перевела тикет из Closed"
        #expect(Markdown.parse(line) == [.paragraph([.text(line)])])
    }

    @Test func aVersionNumberAtTheStartOfALineIsNotAListItem() {
        let line = "3.4.3 — версия, до которой обновляем"
        #expect(Markdown.parse(line) == [.paragraph([.text(line)])])
    }

    @Test func aNumberWithADotButNoSpaceIsNotAListItem() {
        #expect(Markdown.parse("1.Слитно написанное не список") == [.paragraph([.text("1.Слитно написанное не список")])])
    }

    @Test func aBulletedListAfterANumberedOneClosesIt() {
        #expect(Markdown.parse("1. номер\n- маркер") == [
            .list(ordered: true, start: nil, items: [[.text("номер")]]),
            .list(ordered: false, start: nil, items: [[.text("маркер")]]),
        ])
    }

    @Test func aListAfterAParagraphIsANewList() {
        #expect(Markdown.parse("- один\n\nтекст\n\n- два") == [
            .list(ordered: false, start: nil, items: [[.text("один")]]),
            .paragraph([.text("текст")]),
            .list(ordered: false, start: nil, items: [[.text("два")]]),
        ])
    }

    @Test func aParagraphBeforeATableStaysBeforeIt() {
        let blocks = Markdown.parse("Вводная строка\n| a | b |\n| --- | --- |\n| 1 | 2 |")
        #expect(blocks.first == .paragraph([.text("Вводная строка")]))
        #expect(blocks.count == 2)
        if case .table = blocks.last {} else { Issue.record("no table after: \(blocks)") }
    }

    @Test func aParagraphBeforeAFencedBlockStaysBeforeIt() {
        #expect(Markdown.parse("Вводная строка\n```\nкод\n```") == [.paragraph([.text("Вводная строка")]), .code("код")])
    }

    @Test func paragraphsAreSeparatedInTheOutputNotRunTogether() {
        // The JS asserts the blank line between them in its string; two blocks
        // are the tree's separation.
        #expect(Markdown.parse("абзац один\n\nабзац два") == [.paragraph([.text("абзац один")]), .paragraph([.text("абзац два")])])
    }

    // --- an item has two ends too ---

    @Test func anIndentedContinuationBelongsToTheItemAboveIt() {
        #expect(Markdown.parse("1. Обновить панель 3.3.2 → 3.4.3.\n   Перед этим — бэкап.")
            == [.list(ordered: true, start: nil, items: [[.text("Обновить панель 3.3.2 → 3.4.3. Перед этим — бэкап.")]])])
    }

    @Test func aWrappedListKeepsAllItsItemsInOneList() {
        let blocks = Markdown.parse("1. **Сначала панель, потом ноды.** Панель сейчас старее нод\n   (3.4.0) — это перекос.\n2. **Ноды по одной.** Порядок: Латвия → Москва →\n   Стокгольм.")
        #expect(blocks == [.list(ordered: true, start: nil, items: [
            [.bold([.text("Сначала панель, потом ноды.")]), .text(" Панель сейчас старее нод (3.4.0) — это перекос.")],
            [.bold([.text("Ноды по одной.")]), .text(" Порядок: Латвия → Москва → Стокгольм.")],
        ])])
    }

    @Test func bulletedItemsContinueTheSameWay() {
        #expect(Markdown.parse("- Нашёл ломающее изменение — остановись и спроси, не\n  импровизируй.")
            == [.list(ordered: false, start: nil, items: [[.text("Нашёл ломающее изменение — остановись и спроси, не импровизируй.")]])])
    }

    @Test func anUnindentedLineAfterAnItemStillEndsTheList() {
        #expect(Markdown.parse("- пункт\nОбычный текст после списка.") == [
            .list(ordered: false, start: nil, items: [[.text("пункт")]]),
            .paragraph([.text("Обычный текст после списка.")]),
        ])
    }

    @Test func markupSplitAcrossAWrappedItemStillRenders() {
        #expect(Markdown.parse("- **Это прод с живыми\n  пользователями.** Дальше текст.")
            == [.list(ordered: false, start: nil, items: [[.bold([.text("Это прод с живыми пользователями.")]), .text(" Дальше текст.")]])])
    }

    @Test func anIndentedBulletIsNotSwallowedIntoTheItemAboveIt() {
        let out = render("- parent\n  - child\n  - child2\n- next")
        #expect(!out.contains("parent - child"))
        #expect(out.contains("child"))
    }

    @Test func anIndentedNumberedItemIsNotSwallowedEither() {
        let out = render("1. one\n   1. sub\n2. two")
        #expect(!out.contains("one 1. sub"))
        #expect(out.contains("sub"))
    }

    @Test func aPlainIndentedLineIsStillAContinuation() {
        #expect(Markdown.parse("- Нашёл ломающее изменение — остановись и спроси, не\n  импровизируй.")
            == [.list(ordered: false, start: nil, items: [[.text("Нашёл ломающее изменение — остановись и спроси, не импровизируй.")]])])
    }

    @Test func aHugeNumberIsNotTurnedIntoAStart() {
        #expect(Markdown.parse("99999999999999999999999. item") == [.list(ordered: true, start: nil, items: [[.text("item")]])])
        // The edges of an exact integer: 2^53 - 1 is one, 2^53 is not.
        #expect(Markdown.parse("9007199254740991. a") == [.list(ordered: true, start: 9_007_199_254_740_991, items: [[.text("a")]])])
        #expect(Markdown.parse("9007199254740992. a") == [.list(ordered: true, start: nil, items: [[.text("a")]])])
        #expect(Markdown.parse("007. a") == [.list(ordered: true, start: 7, items: [[.text("a")]])])
    }

    @Test func aThematicBreakDoesNotGlueItselfToTheLineBelow() {
        #expect(Markdown.parse("абзац\n---\ntext") == [.paragraph([.text("абзац")]), .paragraph([.text("---")]), .paragraph([.text("text")])])
    }

    // --- attachments ---

    static let attachment: @Sendable (String) -> String? = { src in
        src.hasPrefix("../attachments/") ? "/api/attachments?path=\(encodeURIComponent(String(src.dropFirst(15))))" : nil
    }

    @Test func anAttachedPictureIsShownAndAnAttachedFileIsALink() {
        #expect(Markdown.parse("- ![shot.png](../attachments/T-001/shot.png)\n- [отчёт.pdf](../attachments/T-001/отчёт.pdf)",
                               attachment: Self.attachment) == [.list(ordered: false, start: nil, items: [
            [.image(url: "/api/attachments?path=T-001%2Fshot.png", alt: "shot.png")],
            [.file(url: "/api/attachments?path=T-001%2F%D0%BE%D1%82%D1%87%D1%91%D1%82.pdf", label: "отчёт.pdf")],
        ])])
    }

    @Test func aLinkTheResolverDoesNotKnowOrARenderWithoutOneStaysText() {
        let body = "![x](https://example.com/x.png) and [y](../attachments/T-1/y.pdf)"
        #expect(Markdown.parse(body, attachment: Self.attachment) == [.paragraph([
            .text("![x](https://example.com/x.png) and "), .file(url: "/api/attachments?path=T-1%2Fy.pdf", label: "y"),
        ])])
        #expect(Markdown.parse(body) == [.paragraph([.text(body)])])
    }

    @Test func anAttachmentsTextCannotBreakOutOfItsAttribute() {
        let out = render("![a\" onerror=\"x [[T-001]]](../attachments/T-001/a.png)", fixtureCardNames, attachment: Self.attachment)
        #expect(!out.contains("\" onerror=\""))
        #expect(!matches(out, #"alt="[^"]*<button"#))
    }

    // --- beyond the JS cases: how the lifted constructs nest ---

    @Test func boldSpansALinkAndALinkLabelMayBeBold() {
        #expect(Markdown.parse("**see [[fleet-ui]] now** and [[fleet-ui|**x**]]", cards: fixtureCardNames) == [.paragraph([
            .bold([.text("see "), .cardLink(target: "fleet-ui", label: [.text("fleet-ui")]), .text(" now")]),
            .text(" and "),
            .cardLink(target: "fleet-ui", label: [.bold([.text("x")])]),
        ])])
    }

    @Test func crlfLinesReadAsLines() {
        #expect(Markdown.parse("# A\r\n- b\r\n- c\r\n") == [
            .heading(level: 2, [.text("A")]), .list(ordered: false, start: nil, items: [[.text("b")], [.text("c")]]),
        ])
    }
}
