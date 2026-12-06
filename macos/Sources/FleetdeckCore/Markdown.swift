import Foundation

// A port of web/js/markdown.js: the same deliberately small grammar, read into
// a block tree a view draws instead of an HTML string. Headings (one level
// down), paragraphs joined across wrapped lines, flat bulleted and numbered
// lists, fenced and inline code, **bold**, tables with alignment, Obsidian wiki
// links, and a card's attachments. No raw HTML, no external links, no italic,
// no quotes, no nesting: text that is none of these stays text.
//
// The JS escapes its whole input first; here nothing is markup to begin with,
// since every string in the tree is drawn as text. The rules read the same text
// the JS rules read, with the same patterns.

public enum MarkdownAlignment: Sendable, Equatable {
    case none, left, center, right
}

public indirect enum MarkdownInline: Sendable, Equatable {
    case text(String)
    case code(String)
    case bold([MarkdownInline])
    /// A wiki link to a card; target is the note name the click resolves.
    case cardLink(target: String, label: [MarkdownInline])
    /// A wiki link to a document (checked after the cards: a shared name is the card's).
    case docLink(target: String, label: [MarkdownInline])
    /// A wiki link that opens nothing, with the reason when the caller gave one.
    case missingLink(label: [MarkdownInline], title: String?)
    /// A card's attached picture, and any other attached file.
    case image(url: String, alt: String)
    case file(url: String, label: String)
}

public enum MarkdownBlock: Sendable, Equatable {
    /// Level 2 to 5: a body's "#" is one level under the sheet's own title.
    case heading(level: Int, [MarkdownInline])
    case paragraph([MarkdownInline])
    /// start is set only where it says something: never for 1, never for a
    /// bulleted list, never for a number too large to be exact.
    case list(ordered: Bool, start: Int?, items: [[MarkdownInline]])
    case code(String)
    case table(header: [[MarkdownInline]], alignments: [MarkdownAlignment], rows: [[[MarkdownInline]]])
}

public enum Markdown {
    /// The tree of a card or document body. cards holds the note names a link
    /// may open as a card; docs answers whether a name is a document; a link
    /// that is neither carries missingTitle, when given. attachment answers the
    /// URL a link's target is served at, or nil for one that is no attachment.
    public static func parse(_ text: String?, cards: Set<String> = [], docs: @escaping (String) -> Bool = { _ in false },
                             missingTitle: String? = nil, attachment: ((String) -> String?)? = nil) -> [MarkdownBlock] {
        let known = Known(cards: cards, docs: docs, missingTitle: (missingTitle ?? "").isEmpty ? nil : missingTitle,
                          attachment: attachment)
        var parser = Parser(text: text ?? "", known: known)
        return parser.run()
    }
}

// --- patterns, as markdown.js has them ---------------------------------------------

private func rx(_ pattern: String) -> NSRegularExpression { try! NSRegularExpression(pattern: pattern) }

// \d in ICU is any Unicode digit and in JS only ASCII: [0-9] where the JS says \d.
private let fenceOpen = rx(#"^(`{3,}|~{3,})"#)
private let fenceClose = rx(#"^(`{3,}|~{3,})\s*\z"#)
private let bullet = rx(#"^[-*]\s+"#)
private let ordered = rx(#"^([0-9]+)\.\s+"#)
private let thematicBreak = rx(#"^\s*([-*_])\1{2,}\s*\z"#)
private let heading = rx(#"^(#{1,4})\s+(.*)\z"#)
private let tableRow = rx(#"^\s*\|(.*)\|\s*\z"#)
private let tableSeparator = rx(#"^\s*\|[\s:|-]*-[\s:|-]*\|\s*\z"#)
private let continuation = rx(#"^\s+\S"#)
private let wikiLink = rx(#"\[\[([^\[\]\r\n]+?)\]\]"#)
private let codeSpan = rx(#"`([^`]+)`"#)
private let bold = rx(#"\*\*([^*]+)\*\*"#)
private let attachmentLink = rx(#"(!?)\[([^\]\n]*)\]\(([^)\s]+)\)"#)

private extension NSRegularExpression {
    /// The groups of the first match (nil for one that took no part), or nil.
    func groups(_ text: String) -> [String?]? {
        let ns = text as NSString
        guard let m = firstMatch(in: text, range: NSRange(location: 0, length: ns.length)) else { return nil }
        return (0..<m.numberOfRanges).map { m.range(at: $0).location == NSNotFound ? nil : ns.substring(with: m.range(at: $0)) }
    }

    func test(_ text: String) -> Bool { groups(text) != nil }

    /// Every match replaced by what the closure makes of its groups.
    func replace(_ text: String, _ make: ([String]) -> String) -> String {
        let ns = text as NSString
        var out = ""
        var last = 0
        for m in matches(in: text, range: NSRange(location: 0, length: ns.length)) {
            out += ns.substring(with: NSRange(location: last, length: m.range.location - last))
            let groups = (0..<m.numberOfRanges).map { m.range(at: $0).location == NSNotFound ? "" : ns.substring(with: m.range(at: $0)) }
            out += make(groups)
            last = m.range.location + m.range.length
        }
        return out + ns.substring(from: last)
    }
}

private struct Known {
    let cards: Set<String>
    let docs: (String) -> Bool
    let missingTitle: String?
    let attachment: ((String) -> String?)?
}

private func trimmed(_ s: String) -> String { s.trimmingCharacters(in: .whitespacesAndNewlines) }

/// A wiki link's inner text as note name and what the reader sees: up to the
/// first "#" or "|" is the name, after a "|" the alias (linkParts).
func linkParts(_ inner: String) -> (target: String, label: String) {
    let target = WikiLinks.target(inner)
    let label = inner.firstIndex(of: "|").map { trimmed(String(inner[inner.index(after: $0)...])) } ?? trimmed(inner)
    return (target, label.isEmpty ? target : label)
}

// --- inline --------------------------------------------------------------------------

// Constructs already read are lifted out of the text as private-use markers,
// the way markdown.js lifts them out as <n>: code spans first, then
// attachments, then links, so nothing is read twice and no construct opens
// inside another's text. A marker is open + index + end; bold is begin..finish.
private let codeMark: Unicode.Scalar = "\u{E000}"
private let markEnd: Unicode.Scalar = "\u{E001}"
private let fileMark: Unicode.Scalar = "\u{E002}"
private let linkMark: Unicode.Scalar = "\u{E003}"
private let boldBegin: Unicode.Scalar = "\u{E004}"
private let boldFinish: Unicode.Scalar = "\u{E005}"
private let marks: Set<Unicode.Scalar> = [codeMark, markEnd, fileMark, linkMark, boldBegin, boldFinish]

private enum LinkKind { case card, doc, missing }

private struct Inline {
    let known: Known
    var spans: [String] = []
    var files: [MarkdownInline] = []
    var links: [(kind: LinkKind, target: String, label: String)] = []

    init(known: Known) { self.known = known }

    /// A lifted string with its code spans written back as the source had them:
    /// for an attachment's text and a link's target, which are not read again.
    func restored(_ text: String) -> String {
        var out = String.UnicodeScalarView()
        var scalars = text.unicodeScalars.makeIterator()
        while let c = scalars.next() {
            guard c == codeMark else { out.append(c); continue }
            var digits = ""
            while let d = scalars.next(), d != markEnd { digits.unicodeScalars.append(d) }
            out.append(contentsOf: "`\(spans[Int(digits)!])`".unicodeScalars)
        }
        return String(out)
    }

    mutating func run(_ text: String) -> [MarkdownInline] {
        var lifted = codeSpan.replace(text) { g in
            spans.append(g[1])
            return "\(codeMark)\(spans.count - 1)\(markEnd)"
        }
        if let attachment = known.attachment {
            lifted = attachmentLink.replace(lifted) { g in
                guard let url = attachment(restored(g[3])) else { return g[0] }
                let label = restored(g[2])
                files.append(g[1] == "!" ? .image(url: url, alt: label) : .file(url: url, label: label))
                return "\(fileMark)\(files.count - 1)\(markEnd)"
            }
        }
        lifted = wikiLink.replace(lifted) { g in
            let (target, label) = linkParts(g[1])
            // Looked up as lifted, as the JS looks up "<0>": a name with a code
            // span in it is no card's and no document's.
            let kind: LinkKind = target.isEmpty ? .missing : known.cards.contains(target) ? .card : known.docs(target) ? .doc : .missing
            links.append((kind, restored(target), kind == .missing && label.isEmpty ? g[0] : label))
            return "\(linkMark)\(links.count - 1)\(markEnd)"
        }
        return tree(emboldened(lifted))
    }

    private func emboldened(_ text: String) -> String {
        bold.replace(text) { g in "\(boldBegin)\(g[1])\(boldFinish)" }
    }

    /// The marked text as runs: markers become their constructs, the rest text.
    private func tree(_ text: String) -> [MarkdownInline] {
        var out: [MarkdownInline] = []
        var run = String.UnicodeScalarView()
        func flush() {
            if !run.isEmpty { out.append(.text(String(run))) }
            run = String.UnicodeScalarView()
        }
        let scalars = Array(text.unicodeScalars)
        var i = 0
        func number() -> Int {
            var digits = ""
            while scalars[i] != markEnd { digits.unicodeScalars.append(scalars[i]); i += 1 }
            i += 1
            return Int(digits)!
        }
        while i < scalars.count {
            let c = scalars[i]
            i += 1
            switch c {
            case codeMark:
                flush()
                out.append(.code(spans[number()]))
            case fileMark:
                flush()
                out.append(files[number()])
            case linkMark:
                flush()
                let link = links[number()]
                let label = tree(emboldened(link.label))
                switch link.kind {
                case .card: out.append(.cardLink(target: link.target, label: label))
                case .doc: out.append(.docLink(target: link.target, label: label))
                case .missing: out.append(.missingLink(label: label, title: known.missingTitle))
                }
            case boldBegin:
                flush()
                var inner = String.UnicodeScalarView()
                while scalars[i] != boldFinish { inner.append(scalars[i]); i += 1 }
                i += 1
                out.append(.bold(tree(String(inner))))
            default:
                run.append(c)
            }
        }
        flush()
        return out
    }
}

// --- blocks --------------------------------------------------------------------------

private struct Parser {
    let lines: [String]
    let known: Known
    var out: [MarkdownBlock] = []
    /// The marker of the open fence and its lines, or nil outside one.
    var fence: String?
    var code: [String] = []
    /// The open list, if any, and the lines of the item being gathered.
    var list: (ordered: Bool, start: Int?, items: [[MarkdownInline]])?
    var item: [String]?
    var para: [String] = []

    init(text: String, known: Known) {
        // shortcut: the marker characters are dropped from the input; they are
        // private-use and draw nothing, so no text a person can see is lost.
        let clean = String(String.UnicodeScalarView(text.unicodeScalars.filter { !marks.contains($0) }))
        // Split on "\n" by scalar: as Characters, "\r\n" is one and not "\n".
        lines = clean.unicodeScalars.split(separator: "\n", omittingEmptySubsequences: false).map { line in
            var view = String.UnicodeScalarView(line)
            if view.last == "\r" { view.removeLast() }
            return String(view)
        }
        self.known = known
    }

    func inline(_ text: String) -> [MarkdownInline] {
        var reader = Inline(known: known)
        return reader.run(text)
    }

    mutating func flushItem() {
        guard let lines = item else { return }
        let runs = inline(lines.joined(separator: " "))
        list?.items.append(runs)
        item = nil
    }

    mutating func closeList() {
        flushItem()
        if let open = list { out.append(.list(ordered: open.ordered, start: open.start, items: open.items)) }
        list = nil
    }

    mutating func flushPara() {
        guard !para.isEmpty else { return }
        out.append(.paragraph(inline(para.joined(separator: " "))))
        para = []
    }

    mutating func closeBlocks() {
        flushPara()
        closeList()
    }

    func cells(_ line: String) -> [String]? {
        guard let g = tableRow.groups(line), let inner = g[1] else { return nil }
        return inner.components(separatedBy: "|").map(trimmed)
    }

    func alignments(_ line: String) -> [MarkdownAlignment] {
        (cells(line) ?? []).map { cell in
            switch (cell.hasPrefix(":"), cell.hasSuffix(":")) {
            case (true, true): .center
            case (false, true): .right
            case (true, false): .left
            default: .none
            }
        }
    }

    /// The list's start as the JS writes it: only an exact integer, and not 1.
    static func start(_ digits: String) -> Int? {
        let significant = digits.drop { $0 == "0" }
        if significant.isEmpty { return 0 }
        guard significant.count <= 16, let value = Int(significant), value <= 9_007_199_254_740_991, value != 1 else { return nil }
        return value
    }

    mutating func run() -> [MarkdownBlock] {
        var i = 0
        while i < lines.count {
            defer { i += 1 }
            let line = lines[i]
            if let open = fence, let close = fenceClose.groups(line)?[1] ?? nil,
               close.first == open.first, close.count >= open.count {
                out.append(.code(code.joined(separator: "\n")))
                fence = nil
                continue
            }
            if fence == nil, let open = fenceOpen.groups(line)?[1] ?? nil {
                closeBlocks()
                fence = open
                code = []
                continue
            }
            if fence != nil {
                code.append(line)
                continue
            }
            // An indented line in an open list continues its item, unless it is
            // an item itself: nested lists stay where they were, not glued in.
            if item != nil, continuation.test(line) {
                let text = trimmed(line)
                if !bullet.test(text), !ordered.test(text) {
                    item?.append(text)
                    continue
                }
            }
            if bullet.test(line) {
                flushPara()
                if list?.ordered == false {
                    flushItem()
                } else {
                    closeList()
                    list = (false, nil, [])
                }
                item = [bullet.replace(line) { _ in "" }]
                continue
            }
            if let digits = ordered.groups(line)?[1] ?? nil {
                flushPara()
                if list?.ordered == true {
                    flushItem()
                } else {
                    closeList()
                    list = (true, Parser.start(digits), [])
                }
                item = [ordered.replace(line) { _ in "" }]
                continue
            }
            // A table is its first two lines: a header and a separator as wide.
            let next = i + 1 < lines.count ? lines[i + 1] : ""
            if let header = cells(line), tableSeparator.test(next), (cells(next) ?? []).count == header.count {
                closeBlocks()
                let aligns = alignments(next)
                var rows: [[[MarkdownInline]]] = []
                var j = i + 2
                while j < lines.count, let row = cells(lines[j]) {
                    rows.append(row.map(inline))
                    j += 1
                }
                out.append(.table(header: header.map(inline), alignments: aligns, rows: rows))
                i = j - 1
                continue
            }
            if let g = heading.groups(line) {
                closeBlocks()
                out.append(.heading(level: g[1]!.count + 1, inline(g[2] ?? "")))
                continue
            }
            if thematicBreak.test(line) {
                // Not a rule, which this renderer does not have, but no part of
                // the paragraphs around it either.
                closeBlocks()
                out.append(.paragraph(inline(trimmed(line))))
                continue
            }
            if trimmed(line).isEmpty {
                closeBlocks()
                continue
            }
            closeList()
            para.append(line)
        }
        closeBlocks()
        // An unterminated fence closes at the end.
        if fence != nil { out.append(.code(code.joined(separator: "\n"))) }
        return out
    }
}
