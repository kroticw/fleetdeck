import AppKit
import FleetdeckCore
import SwiftUI

// A card's or a document's body drawn natively from the block tree
// Markdown.parse makes (FleetdeckCore/Markdown.swift), in place of the HTML
// web/js/markdown.js wrote: selectable text views, a table in a box of its own
// that scrolls sideways, wiki links that open what they name, a card's
// attached pictures and files, and the find bar's matches drawn over it.
//
// Prose between two tables is one text view, so a selection runs across its
// paragraphs; a table is a text view of its own, its columns tab stops
// (MarkdownTable), wide as its widest cells and never wrapped.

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

/// One piece of a body: prose, or a table as wide as width.
enum BodySegment: Equatable {
    case prose(NSAttributedString)
    case table(NSAttributedString, width: CGFloat)

    var text: NSAttributedString {
        switch self {
        case .prose(let s), .table(let s, _): s
        }
    }
}

@MainActor
enum MarkdownRenderer {
    static let size: CGFloat = 13
    /// The widest a picture is drawn: wider ones are scaled down to it.
    static let imageWidth: CGFloat = 560
    private static let tableGap: CGFloat = 20

    /// The body's pieces, pictures drawn from images by their URL (one not
    /// loaded yet is its alt text until it is).
    static func segments(_ blocks: [MarkdownBlock], images: [String: NSImage]) -> [BodySegment] {
        var out: [BodySegment] = []
        let prose = NSMutableAttributedString()
        func flush() {
            guard prose.length > 0 else { return }
            if prose.string.hasSuffix("\n") { prose.deleteCharacters(in: NSRange(location: prose.length - 1, length: 1)) }
            out.append(.prose(NSAttributedString(attributedString: prose)))
            prose.setAttributedString(NSAttributedString())
        }
        for block in blocks {
            switch block {
            case .heading(let level, let items):
                let sizes: [Int: CGFloat] = [2: 19, 3: 16, 4: 14]
                let font = NSFont.systemFont(ofSize: sizes[level] ?? size, weight: .semibold)
                prose.append(paragraph(items, font: font, images: images, before: 6, after: 4))
            case .paragraph(let items):
                prose.append(paragraph(items, font: .systemFont(ofSize: size), images: images, before: 0, after: 8))
            case .list(let ordered, let start, let items):
                for (i, item) in items.enumerated() {
                    let marker = ordered ? "\((start ?? 1) + i)." : "•"
                    let style = NSMutableParagraphStyle()
                    style.tabStops = [NSTextTab(textAlignment: .left, location: 24)]
                    style.headIndent = 24
                    style.paragraphSpacing = i == items.count - 1 ? 8 : 3
                    let line = NSMutableAttributedString(string: marker + "\t", attributes: [.font: NSFont.systemFont(ofSize: size), .foregroundColor: NSColor.secondaryLabelColor])
                    line.append(inline(item, font: .systemFont(ofSize: size), images: images))
                    line.append(NSAttributedString(string: "\n"))
                    line.addAttribute(.paragraphStyle, value: style, range: NSRange(location: 0, length: line.length))
                    prose.append(line)
                }
            case .code(let text):
                let style = NSMutableParagraphStyle()
                style.headIndent = 10
                style.firstLineHeadIndent = 10
                style.paragraphSpacing = 8
                prose.append(NSAttributedString(string: text + "\n", attributes: [
                    .font: NSFont.monospacedSystemFont(ofSize: size - 1, weight: .regular),
                    .foregroundColor: NSColor.labelColor,
                    .backgroundColor: NSColor.quaternarySystemFill,
                    .paragraphStyle: style,
                ]))
            case .table(let header, let alignments, let rows):
                flush()
                out.append(table(header: header, alignments: alignments, rows: rows, images: images))
            }
        }
        flush()
        return out
    }

    private static func paragraph(_ items: [MarkdownInline], font: NSFont, images: [String: NSImage],
                                  before: CGFloat, after: CGFloat) -> NSAttributedString {
        let line = inline(items, font: font, images: images)
        line.append(NSAttributedString(string: "\n", attributes: [.font: font]))
        let style = NSMutableParagraphStyle()
        style.paragraphSpacingBefore = before
        style.paragraphSpacing = after
        line.addAttribute(.paragraphStyle, value: style, range: NSRange(location: 0, length: line.length))
        return line
    }

    static func inline(_ items: [MarkdownInline], font: NSFont, images: [String: NSImage]) -> NSMutableAttributedString {
        let out = NSMutableAttributedString()
        let plain: [NSAttributedString.Key: Any] = [.font: font, .foregroundColor: NSColor.labelColor]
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
                    .font: NSFont.monospacedSystemFont(ofSize: font.pointSize - 1, weight: .regular),
                    .foregroundColor: NSColor.labelColor, .backgroundColor: NSColor.quaternarySystemFill,
                ]))
            case .bold(let inner):
                out.append(inline(inner, font: NSFontManager.shared.convert(font, toHaveTrait: .boldFontMask), images: images))
            case .cardLink(let target, let label):
                linked(label, [.link: BodyLink.card(target).url])
            case .docLink(let target, let label):
                linked(label, [.link: BodyLink.doc(target).url])
            case .missingLink(let label, let title):
                // Not a link: nothing to open, and the pointer says why.
                var extra: [NSAttributedString.Key: Any] = [
                    .foregroundColor: NSColor.secondaryLabelColor,
                    .underlineStyle: NSUnderlineStyle.single.union(.patternDot).rawValue,
                ]
                if let title { extra[.toolTip] = title }
                linked(label, extra)
            case .image(let url, let alt):
                guard let image = images[url] else {
                    out.append(NSAttributedString(string: alt.isEmpty ? "🖼" : "🖼 \(alt)", attributes: [
                        .font: font, .foregroundColor: NSColor.secondaryLabelColor,
                    ]))
                    continue
                }
                let attachment = NSTextAttachment()
                attachment.image = image
                let scale = min(1, imageWidth / max(image.size.width, 1))
                attachment.bounds = CGRect(x: 0, y: 0, width: image.size.width * scale, height: image.size.height * scale)
                let picture = NSMutableAttributedString(attachment: attachment)
                if !alt.isEmpty { picture.addAttribute(.toolTip, value: alt, range: NSRange(location: 0, length: picture.length)) }
                out.append(picture)
            case .file(let url, let label):
                var extra = plain
                if let target = URL(string: url) { extra[.link] = target }
                out.append(NSAttributedString(string: label, attributes: extra))
            }
        }
        return out
    }

    /// A table: a header row in bold and a row per line, each a tab before
    /// every cell, the columns' stops where their alignment puts them.
    private static func table(header: [[MarkdownInline]], alignments: [MarkdownAlignment], rows: [[[MarkdownInline]]],
                              images: [String: NSImage]) -> BodySegment {
        let font = NSFont.systemFont(ofSize: size)
        let bold = NSFont.systemFont(ofSize: size, weight: .semibold)
        let cells: [[NSAttributedString]] = [header.map { inline($0, font: bold, images: images) }]
            + rows.map { $0.map { inline($0, font: font, images: images) } }
        let columns = cells.map(\.count).max() ?? 0
        var widths = [Double](repeating: 0, count: columns)
        for row in cells {
            for (i, cell) in row.enumerated() { widths[i] = max(widths[i], Double(ceil(cell.size().width))) }
        }
        let laid = MarkdownTable.stops(widths: widths, alignments: alignments, gap: Double(tableGap))
        let style = NSMutableParagraphStyle()
        style.tabStops = laid.stops.map { stop in
            let alignment: NSTextAlignment = switch stop.alignment {
            case .center: .center
            case .right: .right
            default: .left
            }
            return NSTextTab(textAlignment: alignment, location: CGFloat(stop.location))
        }
        style.paragraphSpacing = 4
        style.lineBreakMode = .byClipping
        let out = NSMutableAttributedString()
        for (r, row) in cells.enumerated() {
            for cell in row {
                out.append(NSAttributedString(string: "\t", attributes: [.font: font]))
                out.append(cell)
            }
            if r < cells.count - 1 { out.append(NSAttributedString(string: "\n", attributes: [.font: font])) }
        }
        out.addAttribute(.paragraphStyle, value: style, range: NSRange(location: 0, length: out.length))
        return .table(out, width: CGFloat(laid.width))
    }
}

// --- the view ---------------------------------------------------------------------------------

/// A text view of the body: read-only, selectable, laid out by TextKit 1 so
/// the find bar can draw its matches as temporary attributes.
final class BodyTextView: NSTextView {
    convenience init(_ text: NSAttributedString) {
        self.init(usingTextLayoutManager: false)
        isEditable = false
        isSelectable = true
        drawsBackground = false
        textContainerInset = .zero
        textContainer?.lineFragmentPadding = 0
        isVerticallyResizable = false
        isHorizontallyResizable = false
        linkTextAttributes = [.foregroundColor: NSColor.linkColor, .cursor: NSCursor.pointingHand]
        textStorage?.setAttributedString(text)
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
    private var shown: [BodySegment] = []
    /// The top-level pieces, a text view or a table's scroll view, and every text view.
    private var pieces: [NSView] = []
    private(set) var texts: [BodyTextView] = []
    private var matches: [(view: BodyTextView, range: NSRange)] = []
    private var searched = ""
    private static let spacing: CGFloat = 10

    /// Draws segments, unless they are what is drawn already: a body drawn
    /// again loses the operator's selection and place.
    func show(_ segments: [BodySegment]) {
        guard segments != shown else { return }
        shown = segments
        pieces.forEach { $0.removeFromSuperview() }
        pieces = []
        texts = []
        matches = []
        for segment in segments {
            let text = BodyTextView(segment.text)
            text.delegate = self
            texts.append(text)
            switch segment {
            case .prose:
                text.textContainer?.widthTracksTextView = true
                pieces.append(text)
            case .table(_, let width):
                let box = NSScrollView()
                box.hasHorizontalScroller = true
                box.hasVerticalScroller = false
                box.autohidesScrollers = true
                box.drawsBackground = false
                box.verticalScrollElasticity = .none
                box.wantsLayer = true
                box.layer?.cornerRadius = 6
                box.layer?.borderWidth = 1
                box.layer?.borderColor = NSColor.separatorColor.cgColor
                text.textContainerInset = NSSize(width: 0, height: 6)
                text.textContainer?.widthTracksTextView = false
                let height = text.height(for: width) + 12
                text.frame = NSRect(x: 0, y: 0, width: width, height: height)
                box.documentView = text
                pieces.append(box)
            }
        }
        pieces.forEach(addSubview)
        needsLayout = true
        if !searched.isEmpty { _ = search(searched) }
    }

    /// Everything drawn, as text: what a stand reports of a document's body.
    var plainText: String { texts.map(\.string).joined(separator: "\n") }

    func height(for width: CGFloat) -> CGFloat { place(width: width, apply: false) }

    override func layout() {
        super.layout()
        _ = place(width: bounds.width, apply: true)
    }

    @discardableResult
    private func place(width: CGFloat, apply: Bool) -> CGFloat {
        var y: CGFloat = 0
        for piece in pieces {
            let height: CGFloat
            if let text = piece as? BodyTextView {
                height = text.height(for: width)
            } else if let box = piece as? NSScrollView, let text = box.documentView as? BodyTextView {
                let legacy = NSScroller.preferredScrollerStyle == .legacy && text.frame.width > width
                height = text.frame.height + (legacy ? NSScroller.scrollerWidth(for: .regular, scrollerStyle: .legacy) : 0) + 2
            } else {
                height = 0
            }
            if apply { piece.frame = NSRect(x: 0, y: y, width: width, height: height) }
            y += height + MarkdownBodyView.spacing
        }
        return max(0, y - MarkdownBodyView.spacing)
    }

    func textView(_ textView: NSTextView, clickedOnLink link: Any, at charIndex: Int) -> Bool {
        guard let url = link as? URL ?? (link as? String).flatMap(URL.init(string:)) else { return false }
        onLink?(url)
        return true
    }

    // --- find ---------------------------------------------------------------------------------

    /// Marks every match of query and answers how many there are.
    func search(_ query: String) -> Int {
        clearFind()
        searched = query
        for text in texts {
            for range in FindMatches.ranges(in: text.string, query) {
                text.layoutManager?.addTemporaryAttribute(.backgroundColor, value: NSColor.findHighlightColor.withAlphaComponent(0.45),
                                                          forCharacterRange: range)
                matches.append((text, range))
            }
        }
        return matches.count
    }

    /// The index-th match is the current one, and in view.
    func reveal(_ index: Int) {
        for (i, match) in matches.enumerated() {
            let colour = i == index ? NSColor.findHighlightColor : NSColor.findHighlightColor.withAlphaComponent(0.45)
            match.view.layoutManager?.addTemporaryAttribute(.backgroundColor, value: colour, forCharacterRange: match.range)
        }
        guard matches.indices.contains(index) else { return }
        let match = matches[index]
        // A table's own box first, then the body around it.
        match.view.scrollRangeToVisible(match.range)
        if let box = match.view.enclosingScrollView, box.superview === self { box.scrollToVisible(box.bounds) }
    }

    func clearFind() {
        searched = ""
        for text in texts {
            text.layoutManager?.removeTemporaryAttribute(.backgroundColor, forCharacterRange: NSRange(location: 0, length: (text.string as NSString).length))
        }
        matches = []
    }
}

/// A body that does not scroll by itself: the card's, in the card tab's
/// scrolling pane, as tall as its text at the width it is given.
struct MarkdownFlow: NSViewRepresentable {
    let segments: [BodySegment]
    let onLink: (URL) -> Void

    func makeNSView(context: Context) -> MarkdownBodyView { MarkdownBodyView() }

    func updateNSView(_ view: MarkdownBodyView, context: Context) {
        view.onLink = onLink
        view.show(segments)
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
    let segments: [BodySegment]
    let find: FindRequest
    let onLink: (URL) -> Void
    let found: (Int) -> Void
    var body: ((MarkdownBodyView) -> Void)?

    final class Coordinator {
        var asked = FindRequest()
        var segments: [BodySegment] = []
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeNSView(context: Context) -> BodyScrollView { BodyScrollView() }

    func updateNSView(_ view: BodyScrollView, context: Context) {
        view.body.onLink = onLink
        view.body.show(segments)
        view.fit()
        body?(view.body)
        let was = context.coordinator
        let query = find.open ? find.query : ""
        if query != (was.asked.open ? was.asked.query : "") || segments != was.segments {
            let total = query.isEmpty ? 0 : view.body.search(query)
            if query.isEmpty { view.body.clearFind() }
            let found = self.found
            DispatchQueue.main.async { found(total) }
            view.body.reveal(find.current)
        } else if find.current != was.asked.current {
            view.body.reveal(find.current)
        }
        was.asked = find
        was.segments = segments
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
