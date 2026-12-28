import AppKit
import FleetdeckCore
import SwiftUI

// A card's or a document's body drawn natively from the block tree
// Markdown.parse makes (FleetdeckCore/Markdown.swift), in place of the HTML
// web/js/markdown.js wrote, in the page's reading type (.card-body,
// .card-doc-body, .md-table, .md-img): one selectable text view, its code
// blocks on a ground and its tables in a grid whose cells wrap (TextKit 1
// text blocks), wiki links that open what they name in the accent, a card's
// attached pictures and files that open the attachment, and the find bar's
// matches drawn over it.

/// Where a wiki link in a body goes: a URL of a scheme of the sheet's own,
/// which the body hands back on a click.
enum BodyLink: Equatable {
    case card(String)
    case doc(String)

    private static let cardScheme = "fleetdeck-card"
    private static let docScheme = "fleetdeck-doc"

    var url: URL {
        let (scheme, name) = switch self {
        case .card(let name): (BodyLink.cardScheme, name)
        case .doc(let name): (BodyLink.docScheme, name)
        }
        var c = URLComponents()
        c.scheme = scheme
        c.path = name
        return c.url ?? URL(string: "\(scheme):")!
    }

    /// The link a URL is, nil for any other URL (an attachment's).
    init?(_ url: URL) {
        let name = URLComponents(url: url, resolvingAgainstBaseURL: false)?.path ?? ""
        switch url.scheme {
        case BodyLink.cardScheme: self = .card(name)
        case BodyLink.docScheme: self = .doc(name)
        default: return nil
        }
    }
}

/// The reading type of a body: its size and line, its paragraphs' gap, and
/// each heading level's size, weight and the room around it.
struct MarkdownStyle: Equatable {
    struct Heading: Equatable {
        var size: CGFloat
        var weight: NSFont.Weight
        var before: CGFloat
        var after: CGFloat
    }

    var size: CGFloat
    /// TextKit's multiple of the font's own line, which is about 1.2 of its size.
    var line: CGFloat
    var gap: CGFloat
    var headings: [Int: Heading]

    /// .card-body: the page's 16 px text with the browser's headings, a body's
    /// "#" being an h2.
    static let card = MarkdownStyle(size: 15, line: 1.22, gap: 12, headings: [
        2: Heading(size: 23, weight: .bold, before: 14, after: 10),
        3: Heading(size: 18, weight: .bold, before: 14, after: 8),
        4: Heading(size: 15, weight: .bold, before: 12, after: 6),
        5: Heading(size: 13, weight: .bold, before: 10, after: 6),
    ])

    /// .card-doc-body, .reader-body: 14 px on a 1.65 line, firm quiet heads.
    static let doc = MarkdownStyle(size: 14, line: 1.38, gap: 12, headings: [
        2: Heading(size: 15, weight: .semibold, before: 18, after: 8),
        3: Heading(size: 15, weight: .semibold, before: 18, after: 8),
        4: Heading(size: 14, weight: .semibold, before: 14, after: 6),
        5: Heading(size: 12.5, weight: .semibold, before: 12, after: 6),
    ])
}

@MainActor
enum MarkdownRenderer {
    /// The widest and tallest a picture is drawn (.md-img's max-height 24rem):
    /// larger ones are scaled down to fit.
    static let imageWidth: CGFloat = 560
    static let imageHeight: CGFloat = 384
    /// A list's indent (ul's 40 px) and the marker's right edge before it.
    private static let indent: CGFloat = 36
    private static let markerEnd: CGFloat = 26

    /// The body as one text, pictures drawn from images by their URL (one
    /// not loaded yet is its alt text until it is).
    static func render(_ blocks: [MarkdownBlock], images: [String: NSImage], style: MarkdownStyle, depth: Int = 0) -> NSAttributedString {
        let out = NSMutableAttributedString()
        let font = NSFont.systemFont(ofSize: style.size)
        for block in blocks {
            switch block {
            case .heading(let level, let items):
                let h = style.headings[level] ?? MarkdownStyle.Heading(size: style.size, weight: .bold, before: 10, after: 6)
                let para = paragraphStyle(style)
                para.paragraphSpacingBefore = out.length == 0 ? 0 : h.before
                para.paragraphSpacing = h.after
                para.lineHeightMultiple = 1.1
                out.append(line(items, font: .systemFont(ofSize: h.size, weight: h.weight), images: images, style: para))
            case .paragraph(let items):
                let para = paragraphStyle(style)
                para.paragraphSpacing = style.gap
                out.append(line(items, font: font, images: images, style: para))
            case .quote(let body):
                let quote = NSMutableAttributedString(attributedString: render(body, images: images, style: style, depth: depth))
                let rule = NSTextBlock()
                // An auto-sized block loses its left edge on the last line.
                rule.setValue(100, type: .percentageValueType, for: .width)
                rule.setWidth(3, type: .absoluteValueType, for: .border, edge: .minX)
                rule.setBorderColor(Design.Ink.textFaint, for: .minX)
                rule.setWidth(12, type: .absoluteValueType, for: .padding, edge: .minX)
                quote.append(NSAttributedString(string: "\n", attributes: [.font: font]))
                quote.enumerateAttribute(.paragraphStyle, in: NSRange(location: 0, length: quote.length)) { value, range, _ in
                    let para = (value as? NSParagraphStyle)?.mutableCopy() as? NSMutableParagraphStyle ?? paragraphStyle(style)
                    para.textBlocks = [rule] + para.textBlocks
                    quote.addAttribute(.paragraphStyle, value: para, range: range)
                }
                out.append(quote)
            case .list(let ordered, let start, let items):
                let offset = CGFloat(depth) * 18
                for (i, item) in items.enumerated() {
                    let para = paragraphStyle(style)
                    para.tabStops = [NSTextTab(textAlignment: .right, location: offset + markerEnd), NSTextTab(textAlignment: .left, location: offset + indent)]
                    para.headIndent = offset + indent
                    para.paragraphSpacing = i == items.count - 1 ? style.gap : 2
                    let marker = ordered ? "\((start ?? 1) + i)." : "•"
                    let row = NSMutableAttributedString(string: "\t\(marker)\t", attributes: [
                        .font: font, .foregroundColor: ordered ? Design.Ink.textMuted : Design.Ink.textFaint,
                    ])
                    row.append(inline(item, font: font, images: images))
                    row.append(NSAttributedString(string: "\n", attributes: [.font: font]))
                    row.addAttribute(.paragraphStyle, value: para, range: NSRange(location: 0, length: row.length))
                    out.append(row)
                    for case .children(let blocks) in item {
                        out.append(render(blocks, images: images, style: style, depth: depth + 1))
                        out.append(NSAttributedString(string: "\n", attributes: [.font: font]))
                    }
                }
            case .code(let text):
                // pre: the page's surface-hover ground, 8 px inside it, the width of the text.
                let ground = NSTextBlock()
                ground.backgroundColor = Design.Ink.surfaceHover
                ground.setValue(100, type: .percentageValueType, for: .width)
                ground.setWidth(Design.gap, type: .absoluteValueType, for: .padding)
                let para = NSMutableParagraphStyle()
                para.textBlocks = [ground]
                para.lineHeightMultiple = 1.15
                let source = NSMutableAttributedString(string: text + "\n", attributes: [
                    .font: Design.monoFont(round(style.size * 0.87)), .foregroundColor: Design.Ink.text, .paragraphStyle: para,
                ])
                for token in CodeHighlight.tokens(text) {
                    let ink: NSColor = switch token.kind {
                    case .comment: Design.Ink.textMuted
                    case .string: .systemTeal
                    case .number: .systemOrange
                    case .keyword: .systemPurple
                    }
                    source.addAttribute(.foregroundColor, value: ink, range: token.range)
                }
                out.append(source)
                out.append(spacer(style.gap))
            case .table(let header, let alignments, let rows):
                out.append(table(header: header, alignments: alignments, rows: rows, images: images, style: style))
                out.append(spacer(style.gap))
            }
        }
        // The last block's own newline would leave an empty line under the body.
        if out.string.hasSuffix("\n") { out.deleteCharacters(in: NSRange(location: out.length - 1, length: 1)) }
        return out
    }

    /// An empty line height high: the room under a code block or a table,
    /// whose own margins TextKit does not keep.
    private static func spacer(_ height: CGFloat) -> NSAttributedString {
        let para = NSMutableParagraphStyle()
        para.minimumLineHeight = height
        para.maximumLineHeight = height
        return NSAttributedString(string: "\n", attributes: [.font: NSFont.systemFont(ofSize: 1), .paragraphStyle: para])
    }

    private static func paragraphStyle(_ style: MarkdownStyle) -> NSMutableParagraphStyle {
        let para = NSMutableParagraphStyle()
        para.lineHeightMultiple = style.line
        return para
    }

    private static func line(_ items: [MarkdownInline], font: NSFont, images: [String: NSImage],
                             style: NSParagraphStyle) -> NSAttributedString {
        let line = inline(items, font: font, images: images)
        line.append(NSAttributedString(string: "\n", attributes: [.font: font]))
        line.addAttribute(.paragraphStyle, value: style, range: NSRange(location: 0, length: line.length))
        return line
    }

    static func inline(_ items: [MarkdownInline], font: NSFont, images: [String: NSImage]) -> NSMutableAttributedString {
        let out = NSMutableAttributedString()
        let plain: [NSAttributedString.Key: Any] = [.font: font, .foregroundColor: Design.Ink.text]
        func linked(_ label: [MarkdownInline], _ extra: [NSAttributedString.Key: Any]) {
            let part = inline(label, font: font, images: images)
            part.addAttributes(extra, range: NSRange(location: 0, length: part.length))
            out.append(part)
        }
        for item in items {
            switch item {
            case .text(let text):
                out.append(NSAttributedString(string: text, attributes: plain))
            case .code(let text):
                out.append(NSAttributedString(string: text, attributes: [
                    .font: Design.monoFont(round(font.pointSize * 0.87)),
                    .foregroundColor: Design.Ink.text, .backgroundColor: Design.Ink.codeBg,
                ]))
            case .children:
                break // Rendered separately from the parent's paragraph.
            case .italic(let inner):
                linked(inner, [.obliqueness: 0.2])
            case .strike(let inner):
                linked(inner, [.strikethroughStyle: NSUnderlineStyle.single.rawValue])
            case .bold(let inner):
                out.append(inline(inner, font: NSFontManager.shared.convert(font, toHaveTrait: .boldFontMask), images: images))
            case .cardLink(let target, let label):
                linked(label, [.link: BodyLink.card(target).url])
            case .docLink(let target, let label):
                linked(label, [.link: BodyLink.doc(target).url])
            case .missingLink(let label, let title):
                // .wikilink-missing: not a link, nothing to open, and the pointer says why.
                var extra: [NSAttributedString.Key: Any] = [
                    .foregroundColor: Design.Ink.textFaint, .underlineColor: Design.Ink.textFaint,
                    .underlineStyle: NSUnderlineStyle.single.union(.patternDot).rawValue,
                ]
                if let title { extra[.toolTip] = title }
                linked(label, extra)
            case .image(let url, let alt):
                guard let image = images[url] else {
                    out.append(NSAttributedString(string: alt.isEmpty ? "🖼" : "🖼 \(alt)", attributes: [
                        .font: font, .foregroundColor: Design.Ink.textMuted,
                    ]))
                    continue
                }
                let attachment = NSTextAttachment()
                attachment.image = image
                let scale = min(1, imageWidth / max(image.size.width, 1), imageHeight / max(image.size.height, 1))
                attachment.bounds = CGRect(x: 0, y: 0, width: image.size.width * scale, height: image.size.height * scale)
                let picture = NSMutableAttributedString(attachment: attachment)
                let range = NSRange(location: 0, length: picture.length)
                // A press on the picture opens the attachment, as the page's full-size view did.
                if let target = URL(string: url) { picture.addAttribute(.link, value: target, range: range) }
                if !alt.isEmpty { picture.addAttribute(.toolTip, value: alt, range: range) }
                out.append(picture)
            case .file(let url, let label):
                var extra = plain
                if let target = URL(string: url) { extra[.link] = target }
                out.append(NSAttributedString(string: label, attributes: extra))
            }
        }
        return out
    }

    /// .md-table: a grid of ruled cells 2 by 8 px inside, the header row
    /// bold on its own ground; each cell a text block, so a long cell wraps
    /// in its column rather than pushing the table past the body.
    private static func table(header: [[MarkdownInline]], alignments: [MarkdownAlignment], rows: [[[MarkdownInline]]],
                              images: [String: NSImage], style: MarkdownStyle) -> NSAttributedString {
        let font = NSFont.systemFont(ofSize: style.size - 1)
        let bold = NSFont.systemFont(ofSize: style.size - 1, weight: .semibold)
        let lines = [header] + rows
        let columns = lines.map(\.count).max() ?? 0
        let texts = lines.enumerated().map { r, line in
            (0..<columns).map { c in c < line.count ? inline(line[c], font: r == 0 ? bold : font, images: images) : NSMutableAttributedString() }
        }
        // Each column as wide as its widest cell, a long one held to a share it
        // wraps in; the table as wide as its columns, never wider than the body.
        let pad: CGFloat = 24
        let natural = (0..<columns).map { c in min(320, texts.map { ceil($0[c].size().width) }.max() ?? 0) + pad }
        let total = max(natural.reduce(0, +), 1)
        let grid = NSTextTable()
        grid.numberOfColumns = columns
        grid.collapsesBorders = true
        grid.hidesEmptyCells = false
        grid.setValue(total, type: .absoluteValueType, for: .width)
        grid.setValue(100, type: .percentageValueType, for: .maximumWidth)
        let out = NSMutableAttributedString()
        for r in lines.indices {
            for c in 0..<columns {
                let cell = NSTextTableBlock(table: grid, startingRow: r, rowSpan: 1, startingColumn: c, columnSpan: 1)
                cell.setValue(natural[c] / total * 100, type: .percentageValueType, for: .width)
                cell.setBorderColor(Design.Ink.borderStrong)
                cell.setWidth(1, type: .absoluteValueType, for: .border)
                cell.setWidth(8, type: .absoluteValueType, for: .padding, edge: .minX)
                cell.setWidth(8, type: .absoluteValueType, for: .padding, edge: .maxX)
                cell.setWidth(3, type: .absoluteValueType, for: .padding, edge: .minY)
                cell.setWidth(3, type: .absoluteValueType, for: .padding, edge: .maxY)
                if r == 0 { cell.backgroundColor = Design.Ink.surfaceHover }
                let para = NSMutableParagraphStyle()
                para.textBlocks = [cell]
                para.lineHeightMultiple = 1.1
                para.alignment = switch c < alignments.count ? alignments[c] : .none {
                case .center: .center
                case .right: .right
                default: .natural
                }
                let text = texts[r][c]
                text.append(NSAttributedString(string: "\n", attributes: [.font: font]))
                text.addAttribute(.paragraphStyle, value: para, range: NSRange(location: 0, length: text.length))
                out.append(text)
            }
        }
        return out
    }
}

// --- the view ---------------------------------------------------------------------------------

/// A text view of the body: read-only, selectable, laid out by TextKit 1 so
/// its tables and code grounds draw, and the find bar can draw its matches as
/// temporary attributes.
final class BodyTextView: NSTextView {
    convenience init() {
        self.init(usingTextLayoutManager: false)
        isEditable = false
        isSelectable = true
        drawsBackground = false
        textContainerInset = .zero
        textContainer?.lineFragmentPadding = 0
        textContainer?.widthTracksTextView = true
        isVerticallyResizable = false
        isHorizontallyResizable = false
    }

    /// The height of the text laid out width wide.
    func height(for width: CGFloat) -> CGFloat {
        guard let container = textContainer, let manager = layoutManager else { return 0 }
        container.containerSize = NSSize(width: width, height: .greatestFiniteMagnitude)
        manager.ensureLayout(for: container)
        return ceil(manager.usedRect(for: container).height)
    }
}

@MainActor
final class MarkdownBodyView: NSView, NSTextViewDelegate {
    override var isFlipped: Bool { true }

    var onLink: ((URL) -> Void)?
    /// The widest the text runs (the reader's 80ch), nil for all the room there is.
    var maxWidth: CGFloat?
    let text = BodyTextView()
    private var shown = NSAttributedString()
    private var matches: [NSRange] = []
    private var searched = ""

    override init(frame: NSRect) {
        super.init(frame: frame)
        text.delegate = self
        addSubview(text)
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }

    /// Links in the accent, underlined, as the page's .wikilink.
    func setAccent(_ accent: NSColor) {
        text.linkTextAttributes = [.foregroundColor: accent, .underlineStyle: NSUnderlineStyle.single.rawValue,
                                   .cursor: NSCursor.pointingHand]
    }

    /// Draws body, unless it is what is drawn already: a body drawn again
    /// loses the operator's selection and place.
    func show(_ body: NSAttributedString) {
        guard !body.isEqual(to: shown) else { return }
        shown = body
        text.textStorage?.setAttributedString(body)
        matches = []
        needsLayout = true
        if !searched.isEmpty { _ = search(searched) }
    }

    /// Everything drawn, as text: what a stand reports of a document's body.
    var plainText: String { text.string }

    private func room(_ width: CGFloat) -> CGFloat { min(width, maxWidth ?? width) }

    func height(for width: CGFloat) -> CGFloat { text.height(for: room(width)) }

    override func layout() {
        super.layout()
        let width = room(bounds.width)
        text.frame = NSRect(x: 0, y: 0, width: width, height: text.height(for: width))
    }

    func textView(_ textView: NSTextView, clickedOnLink link: Any, at charIndex: Int) -> Bool {
        guard let url = link as? URL ?? (link as? String).flatMap(URL.init(string:)) else { return false }
        onLink?(url)
        return true
    }

    /// A picture pressed: the attachment it shows opens.
    func textView(_ textView: NSTextView, clickedOn cell: any NSTextAttachmentCellProtocol, in cellFrame: NSRect, at charIndex: Int) {
        guard let url = textView.textStorage?.attribute(.link, at: charIndex, effectiveRange: nil) as? URL else { return }
        onLink?(url)
    }

    // --- find ---------------------------------------------------------------------------------

    /// Marks every match of query and answers how many there are.
    func search(_ query: String) -> Int {
        clearFind()
        searched = query
        matches = FindMatches.ranges(in: text.string, query)
        for range in matches {
            text.layoutManager?.addTemporaryAttribute(.backgroundColor, value: NSColor.findHighlightColor.withAlphaComponent(0.45),
                                                      forCharacterRange: range)
        }
        return matches.count
    }

    /// The index-th match is the current one, and in view.
    func reveal(_ index: Int) {
        for (i, range) in matches.enumerated() {
            let colour = i == index ? NSColor.findHighlightColor : NSColor.findHighlightColor.withAlphaComponent(0.45)
            text.layoutManager?.addTemporaryAttribute(.backgroundColor, value: colour, forCharacterRange: range)
        }
        guard matches.indices.contains(index) else { return }
        text.scrollRangeToVisible(matches[index])
    }

    func clearFind() {
        searched = ""
        text.layoutManager?.removeTemporaryAttribute(.backgroundColor, forCharacterRange: NSRange(location: 0, length: (text.string as NSString).length))
        matches = []
    }
}

/// A body that does not scroll by itself: the card's, in the card tab's
/// scrolling pane, as tall as its text at the width it is given.
struct MarkdownFlow: NSViewRepresentable {
    let text: NSAttributedString
    let onLink: (URL) -> Void

    func makeNSView(context: Context) -> MarkdownBodyView { MarkdownBodyView() }

    func updateNSView(_ view: MarkdownBodyView, context: Context) {
        view.onLink = onLink
        view.setAccent(context.environment.accent.ns)
        view.show(text)
    }

    func sizeThatFits(_ proposal: ProposedViewSize, nsView: MarkdownBodyView, context: Context) -> CGSize? {
        let width = proposal.width ?? 480
        return CGSize(width: width, height: nsView.height(for: width))
    }
}

/// What the find bar asks of a body: the query, which match is current, and
/// whether the bar is open at all.
struct FindRequest: Equatable {
    var open = false
    var query = ""
    var current = 0
}

/// A body that scrolls: a document's, under its head, with the find bar's
/// matches drawn over it. found hears how many matches there are.
struct MarkdownScroll: NSViewRepresentable {
    let text: NSAttributedString
    let find: FindRequest
    var maxWidth: CGFloat?
    let onLink: (URL) -> Void
    let found: (Int) -> Void

    final class Coordinator {
        var asked = FindRequest()
        var text = NSAttributedString()
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeNSView(context: Context) -> BodyScrollView { BodyScrollView() }

    func updateNSView(_ view: BodyScrollView, context: Context) {
        view.body.onLink = onLink
        view.body.maxWidth = maxWidth
        view.body.setAccent(context.environment.accent.ns)
        view.body.show(text)
        view.fit()
        let was = context.coordinator
        let query = find.open ? find.query : ""
        if query != (was.asked.open ? was.asked.query : "") || !text.isEqual(to: was.text) {
            let total = query.isEmpty ? 0 : view.body.search(query)
            if query.isEmpty { view.body.clearFind() }
            let found = self.found
            DispatchQueue.main.async { found(total) }
            view.body.reveal(find.current)
        } else if find.current != was.asked.current {
            view.body.reveal(find.current)
        }
        was.asked = find
        was.text = text
    }
}

final class BodyScrollView: NSScrollView {
    let body = MarkdownBodyView()

    override init(frame: NSRect) {
        super.init(frame: frame)
        hasVerticalScroller = true
        autohidesScrollers = true
        drawsBackground = false
        documentView = body
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }

    override func tile() {
        super.tile()
        fit()
    }

    /// The body as wide as the scroll view, and as tall as its text.
    func fit() {
        let width = contentSize.width
        let height = body.height(for: width)
        if body.frame.size != NSSize(width: width, height: height) { body.frame = NSRect(x: 0, y: 0, width: width, height: height) }
    }
}
