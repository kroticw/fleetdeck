import Foundation

// What the native card sheet decides about its layout and its links, kept
// apart from AppKit so the tests reach it: where the author's session docks
// and how big it is (web/js/carddock.js), which tabs fit (cardtabs.js), what a
// link in a body opens (card.js onLinkClick, reader.js onClick), the find bar's
// matches (findbar.js matchOffsets), a table's tab stops, and a stand's
// carddoc-* opening (web/js/main.js).

// --- the dock -----------------------------------------------------------------------

public enum DockPlace: String, Sendable, Equatable {
    case bottom, right
}

public enum CardDock {
    /// DOCK_RIGHT_MIN: the narrowest stage, in points, the session is kept beside the document in.
    public static let rightMin: Double = 640
    /// DOCK_KEYS, the page's localStorage keys, as UserDefaults keys.
    public static let placeKey = "fleetdeck-card-session-dock"
    public static let heightKey = "fleetdeck-card-session-height-pct"
    public static let widthKey = "fleetdeck-card-session-width-pct"
    /// How wide the session folded beside the document is (web/app.css).
    public static let railWidth: Double = 52

    /// The share of the stage the session takes, in percent: least, most, default (RANGE).
    static func range(_ place: DockPlace) -> (least: Double, most: Double, fallback: Double) {
        place == .right ? (30, 60, 45) : (25, 80, 55)
    }

    /// Beside only when chosen and the stage has room for it (effectiveDock).
    public static func effective(_ chosen: DockPlace, width: Double) -> DockPlace {
        chosen == .right && width >= rightMin ? .right : .bottom
    }

    /// A share held to its place's range; nothing readable is the place's default (clampDockSize).
    public static func clamp(_ place: DockPlace, _ pct: Double?) -> Double {
        let r = range(place)
        guard let pct, pct.isFinite else { return r.fallback }
        return min(r.most, max(r.least, pct))
    }

    /// The share the grip at point gives, the stage's frame and the point in
    /// one space whose y grows downwards: from the stage's right edge, or its
    /// bottom, rounded and held to the range.
    public static func size(at point: CGPoint, in stage: CGRect, place: DockPlace) -> Double {
        let pct = place == .right ? (stage.maxX - point.x) / max(stage.width, 1) * 100
            : (stage.maxY - point.y) / max(stage.height, 1) * 100
        return clamp(place, Double(pct)).rounded()
    }

    public struct Prefs: Equatable, Sendable {
        public var place: DockPlace
        public var height: Double
        public var width: Double
    }

    /// The remembered choice and sizes, the defaults where nothing is (readDockPrefs).
    public static func read(_ defaults: UserDefaults) -> Prefs {
        let number = { (key: String) in defaults.string(forKey: key).flatMap(Double.init) }
        return Prefs(place: defaults.string(forKey: placeKey) == "right" ? .right : .bottom,
                     height: clamp(.bottom, number(heightKey)), width: clamp(.right, number(widthKey)))
    }

    /// Writes one of them down, as the page wrote it: a string.
    public static func write(_ key: String, _ value: String, _ defaults: UserDefaults) {
        defaults.set(value, forKey: key)
    }

    /// The states in which the author has a terminal to show: a live session
    /// that is not the orchestrator (WITH_TERMINAL).
    public static func hasTerminal(_ state: AuthorState) -> Bool {
        state == .waiting || state == .working || state == .stalled
    }
}

/// A stand's card sheet (FLEETDECK_STAND_OPEN=carddoc-bottom|right|rail|flip):
/// the place forced and not remembered, the session open or folded, and for
/// flip the press on "below" once the terminal has attached.
public struct StandCardDoc: Equatable, Sendable {
    public var chosen: DockPlace
    public var expand: Bool
    public var flip: Bool

    /// From the stand's comma-separated openings; nil when none is carddoc-*.
    public static func of(_ open: String) -> StandCardDoc? {
        for name in open.split(separator: ",") {
            switch name {
            case "carddoc-bottom": return StandCardDoc(chosen: .bottom, expand: true, flip: false)
            case "carddoc-right": return StandCardDoc(chosen: .right, expand: true, flip: false)
            case "carddoc-rail": return StandCardDoc(chosen: .right, expand: false, flip: false)
            case "carddoc-flip": return StandCardDoc(chosen: .right, expand: true, flip: true)
            default: continue
            }
        }
        return nil
    }
}

// --- tabs ----------------------------------------------------------------------------

extension CardTab {
    /// How many tabs end past the row's visible width, each tab given by where
    /// it ends (remeasure): the "+N" button counts them.
    public static func hidden(ends: [Double], row: Double) -> Int {
        ends.filter { $0 > row }.count
    }

    /// The tab an arrow key moves to from the open one, nil past either end.
    public static func step(from active: String, by step: Int, in tabs: [CardTab]) -> String? {
        guard step != 0, let index = tabs.firstIndex(where: { $0.key == active }) else { return nil }
        let next = index + step
        return tabs.indices.contains(next) ? tabs[next].key : nil
    }
}

// --- links ---------------------------------------------------------------------------

/// What a wiki link in a body opens.
public enum SheetLink: Equatable, Sendable {
    /// Another card, by path: the sheet moves to it.
    case card(String)
    /// One of this card's documents, by path: its tab.
    case tab(String)
    /// Any other document, by path: the reader.
    case reader(String)
}

extension CardSheet {
    /// The card a link's note name names, by path (cardPathForLink).
    public static func cardPath(forLink name: String, in cards: [Card]) -> String? {
        cards.first { $0.noteName == name }?.path
    }

    /// What a card link opens: the card, or nothing when no card is called that.
    public static func follow(card name: String, cards: [Card]) -> SheetLink? {
        cardPath(forLink: name, in: cards).map(SheetLink.card)
    }

    /// What a document link opens from card (nil in the reader): its tab when
    /// it is one of the card's documents, the reader otherwise; nothing when
    /// no single document has the name.
    public static func follow(doc name: String, card: Card?, cards: [Card], docs: [Doc]?) -> SheetLink? {
        guard let doc = docForLink(docs, name) else { return nil }
        let own = card.map { documentsOf($0, cards: cards, docs: docs).contains { $0.path == doc.path } } ?? false
        return own ? .tab(doc.path) : .reader(doc.path)
    }
}

// --- find ----------------------------------------------------------------------------

public enum FindMatches {
    /// Every match of query in text, case-insensitive, never overlapping, as
    /// UTF-16 ranges (matchOffsets).
    public static func ranges(in text: String, _ query: String) -> [NSRange] {
        guard !query.isEmpty else { return [] }
        let ns = text as NSString
        var out: [NSRange] = []
        var from = 0
        while from < ns.length {
            let found = ns.range(of: query, options: [.caseInsensitive], range: NSRange(location: from, length: ns.length - from))
            if found.location == NSNotFound || found.length == 0 { break }
            out.append(found)
            from = found.location + found.length
        }
        return out
    }

    /// "2 of 5", "0" with nothing found, "" with nothing asked (findbar.js say).
    public static func count(total: Int, current: Int, query: String, _ strings: Strings) -> String {
        if total == 0 { return query.isEmpty ? "" : "0" }
        return strings["find_count"].replacingOccurrences(of: "{n}", with: String(current + 1))
            .replacingOccurrences(of: "{total}", with: String(total))
    }
}

// --- tables --------------------------------------------------------------------------

public enum MarkdownTable {
    public struct Stop: Equatable, Sendable {
        public var location: Double
        public var alignment: MarkdownAlignment
    }

    /// A table drawn as rows of tab-separated cells: each row starts with a
    /// tab, and each column has one stop, at its start for left (and none),
    /// its middle for center, its end for right. Columns are as wide as their
    /// widest cell, gap apart, half a gap in from the left edge; width is the
    /// whole table's.
    public static func stops(widths: [Double], alignments: [MarkdownAlignment], gap: Double) -> (stops: [Stop], width: Double) {
        var stops: [Stop] = []
        var start = gap / 2
        for (i, w) in widths.enumerated() {
            let alignment = i < alignments.count ? alignments[i] : .none
            let location = switch alignment {
            case .center: start + w / 2
            case .right: start + w
            default: start
            }
            stops.append(Stop(location: location, alignment: alignment))
            start += w + gap
        }
        return (stops, start - gap / 2)
    }
}
