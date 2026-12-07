import CoreGraphics
import Foundation

// What the native board says of itself in the window's log on a CI stand: the
// reports the board page made (web/js/standreport.js boardScrollReport,
// probeColumnScroll, topBandReport; web/js/standcontrols.js controlsReport),
// in the same JSON, measured off the native views instead of the page's
// boxes. scripts/ci-window-stand.sh and scripts/standcheck read them. Only the
// shapes and the arithmetic are here; the measuring is FleetdeckWindowKit's
// (NativeBoard.swift).

private func tenth(_ v: CGFloat) -> Double { (Double(v) * 10).rounded() / 10 }
private func hundredth(_ v: Double) -> Double { (v * 100).rounded() / 100 }

// --- the board's scrolling ------------------------------------------------------------

/// boardScrollReport's fields. Edges are in points from the window's left;
/// sessionsLeft is where the sessions panel starts, nil when not known, and
/// every verdict that needs it nil with it, as the page left them.
public struct StandBoardScroll: Encodable, Equatable, Sendable {
    public var scrollWidth: Int
    public var clientWidth: Int
    public var scrollbarHeight: Int
    public var overflowX = "auto"
    public var boardLeft: Double
    public var boardRight: Double
    public var sessionsLeft: Double?
    public var lastColumnRightAtEnd: Double?
    public var lastColumnClear: Bool?
    public var boardClearOfSessions: Bool?
    public var scrollHeight: Int
    public var clientHeight: Int
    /// The board's own box never scrolls down: its columns do.
    public var overflowY = "hidden"
    public var scrollbarWidth: Int
    public var columnScrollbarWidth: Int
    public var contentTallerThanRoom: Bool

    /// documentWidth is the board's content with its padding, clientWidth its
    /// room; lastColumnRight where the last column ends in the content, nil
    /// with no columns. columnsTaller: some column's cards are taller than it.
    public init(documentWidth: CGFloat, clientWidth: CGFloat, height: CGFloat, barHeight: CGFloat,
                boardLeft: CGFloat, boardRight: CGFloat, sessionsLeft: CGFloat?, lastColumnRight: CGFloat?,
                columnBarWidth: CGFloat, columnsTaller: Bool) {
        scrollWidth = Int(documentWidth.rounded())
        self.clientWidth = Int(clientWidth.rounded())
        scrollbarHeight = max(0, Int(barHeight.rounded()))
        self.boardLeft = tenth(boardLeft)
        self.boardRight = tenth(boardRight)
        self.sessionsLeft = sessionsLeft.map(tenth)
        // Scrolling moves every column by the same distance, so where the last
        // one ends at the end of the scroll is where it ends with all of it scrolled.
        let end = max(0, documentWidth - clientWidth)
        lastColumnRightAtEnd = lastColumnRight.map { tenth(boardLeft + $0 - end) }
        let clear = { (edge: Double?) -> Bool? in
            guard let edge, let s = sessionsLeft else { return nil }
            return edge <= Double(s) + Double(standSlack)
        }
        lastColumnClear = clear(lastColumnRightAtEnd)
        boardClearOfSessions = clear(self.boardRight)
        scrollHeight = Int(height.rounded())
        clientHeight = Int(height.rounded())
        scrollbarWidth = 0
        columnScrollbarWidth = max(0, Int(columnBarWidth.rounded()))
        contentTallerThanRoom = columnsTaller
    }

    enum CodingKeys: String, CodingKey {
        case scrollWidth, clientWidth, scrollbarHeight, overflowX, boardLeft, boardRight, sessionsLeft
        case lastColumnRightAtEnd, lastColumnClear, boardClearOfSessions, scrollHeight, clientHeight, overflowY
        case scrollbarWidth, columnScrollbarWidth, contentTallerThanRoom
    }

    // An answer not known is written as null, as the page wrote it.
    public func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(scrollWidth, forKey: .scrollWidth)
        try c.encode(clientWidth, forKey: .clientWidth)
        try c.encode(scrollbarHeight, forKey: .scrollbarHeight)
        try c.encode(overflowX, forKey: .overflowX)
        try c.encode(boardLeft, forKey: .boardLeft)
        try c.encode(boardRight, forKey: .boardRight)
        try c.encode(sessionsLeft, forKey: .sessionsLeft)
        try c.encode(lastColumnRightAtEnd, forKey: .lastColumnRightAtEnd)
        try c.encode(lastColumnClear, forKey: .lastColumnClear)
        try c.encode(boardClearOfSessions, forKey: .boardClearOfSessions)
        try c.encode(scrollHeight, forKey: .scrollHeight)
        try c.encode(clientHeight, forKey: .clientHeight)
        try c.encode(overflowY, forKey: .overflowY)
        try c.encode(scrollbarWidth, forKey: .scrollbarWidth)
        try c.encode(columnScrollbarWidth, forKey: .columnScrollbarWidth)
        try c.encode(contentTallerThanRoom, forKey: .contentTallerThanRoom)
    }
}

// --- a scrolled column across snapshots ------------------------------------------------

/// probeColumnScroll: the done column, unfolded first, is scrolled once it is
/// taller than its room, and where it is is reported after two more snapshots.
public struct ColumnScrollProbe: Sendable {
    public static let stage = "done"
    public static let top: CGFloat = 120
    public static let rendersNeeded = 2

    public enum Step: Equatable, Sendable { case none, unfold, scroll }

    public private(set) var asked = false
    public private(set) var renders = 0
    public private(set) var heard = false

    public init() {}

    /// What to do with the column once the board has drawn it.
    public mutating func drawn(folded: Bool, taller: Bool) -> Step {
        guard !heard else { return .none }
        if folded { return .unfold }
        guard !asked, taller else { return .none }
        asked = true
        return .scroll
    }

    /// A snapshot came after the scroll: true when it is time to report.
    public mutating func snapshot() -> Bool {
        guard asked, !heard else { return false }
        renders += 1
        guard renders >= Self.rendersNeeded else { return false }
        heard = true
        return true
    }
}

public struct StandColumnScroll: Encodable, Equatable, Sendable {
    public var report = "columnScroll"
    public var stage = ColumnScrollProbe.stage
    public var asked = Int(ColumnScrollProbe.top)
    public var renders: Int
    public var scrollTop: Int?

    public init(renders: Int, scrollTop: CGFloat?) {
        self.renders = renders
        self.scrollTop = scrollTop.map { Int($0.rounded()) }
    }

    enum CodingKeys: String, CodingKey { case report, stage, asked, renders, scrollTop }

    public func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(report, forKey: .report)
        try c.encode(stage, forKey: .stage)
        try c.encode(asked, forKey: .asked)
        try c.encode(renders, forKey: .renders)
        try c.encode(scrollTop, forKey: .scrollTop)
    }
}

// --- the band the window is dragged by -------------------------------------------------

/// The board's top as topBandReport said it. The native board lies under its
/// top inset, so nothing of it stands in the band: the band is the whole inset,
/// and no row names what stands there. The sheets are the window's own and
/// open under the board's head.
public struct StandTopBand: Encodable, Equatable, Sendable {
    public struct Row: Encodable, Equatable, Sendable {
        public var y: Double
        public var x: Double
        public var tag: String
        public var id = ""
        public var `class` = ""
    }

    public var report = "topband"
    public var width: Double
    public var max: Double
    public var height: Double
    public var sheetOpen: [String] = []
    public var rows: [Row] = []

    /// top is where the native board begins below the window's top.
    public init(width: CGFloat, max: CGFloat, top: CGFloat) {
        self.width = tenth(width)
        self.max = tenth(max)
        height = tenth(Swift.min(max, Swift.max(0, top)))
    }
}

// --- the controls' material ------------------------------------------------------------

/// A colour as the stand weighs it: channels 0...255, alpha 0...1.
public struct StandRGBA: Equatable, Sendable {
    public var r, g, b, a: Double

    public init(_ r: Double, _ g: Double, _ b: Double, _ a: Double = 1) {
        self.r = r
        self.g = g
        self.b = b
        self.a = a
    }

    /// 0xRRGGBB at alpha.
    public init(hex: UInt32, alpha: Double = 1) {
        self.init(Double(hex >> 16 & 0xff), Double(hex >> 8 & 0xff), Double(hex & 0xff), alpha)
    }

    /// self laid over an opaque bottom.
    func over(_ bottom: StandRGBA) -> StandRGBA {
        let mix = { (t: Double, b: Double) in t * self.a + b * (1 - self.a) }
        return StandRGBA(mix(r, bottom.r), mix(g, bottom.g), mix(b, bottom.b), 1)
    }

    var luminance: Double {
        let channel = { (v: Double) -> Double in
            let c = v / 255
            return c <= 0.03928 ? c / 12.92 : pow((c + 0.055) / 1.055, 2.4)
        }
        return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b)
    }
}

/// WCAG's ratio between two opaque colours, 1 to 21.
public func contrastRatio(_ a: StandRGBA, _ b: StandRGBA) -> Double {
    let light = max(a.luminance, b.luminance), dark = min(a.luminance, b.luminance)
    return (light + 0.05) / (dark + 0.05)
}

/// The worst contrast text has on a control (worstContrast): its own fill,
/// the fills under it (top first) laid over the lightest and the darkest
/// ground, all seen at the control's opacity.
public func worstContrast(text: StandRGBA, own: StandRGBA?, under: [StandRGBA], opacity: Double,
                          grounds: [StandRGBA]) -> Double {
    let sorted = grounds.filter { $0.a >= 1 }.sorted { $0.luminance < $1.luminance }
    let bases = sorted.isEmpty ? [StandRGBA(255, 255, 255)] : [sorted.first!, sorted.last!]
    var worst = Double.infinity
    for base in bases {
        let ground = under.reversed().reduce(base) { below, fill in fill.over(below) }
        let face = own.map { $0.over(ground) } ?? ground
        let ink = text.a >= 1 ? text : text.over(face)
        let seen = { (c: StandRGBA) in StandRGBA(c.r, c.g, c.b, opacity).over(ground) }
        worst = min(worst, contrastRatio(seen(ink), seen(face)))
    }
    return hundredth(worst)
}

/// One control as controlsReport said it.
public struct StandControl: Encodable, Equatable, Sendable {
    public var name: String
    public var height: Double
    public var radius: Double
    public var opacity: Double
    public var fillAlpha: Double
    /// The CSS words for a blur under it, "none" for none.
    public var backdrop: String
    public var floating: Bool
    public var contrast: Double
    public var placeholderContrast: Double?
    public var placeholderMeasured: Bool?
    public var disabled: Bool

    public init(name: String, height: CGFloat, radius: CGFloat, opacity: Double = 1, fillAlpha: Double,
                backdrop: String = "none", contrast: Double, placeholderContrast: Double? = nil, disabled: Bool = false) {
        self.name = name
        self.height = tenth(height)
        self.radius = tenth(radius)
        self.opacity = hundredth(opacity)
        self.fillAlpha = hundredth(fillAlpha * opacity)
        self.backdrop = backdrop
        floating = backdrop != "none"
        self.contrast = contrast
        self.placeholderContrast = placeholderContrast
        placeholderMeasured = placeholderContrast == nil ? nil : true
        self.disabled = disabled
    }

    enum CodingKeys: String, CodingKey {
        case name, height, radius, opacity, fillAlpha, backdrop, floating, contrast, placeholderContrast
        case placeholderMeasured, disabled
    }

    public func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(name, forKey: .name)
        try c.encode(height, forKey: .height)
        try c.encode(radius, forKey: .radius)
        try c.encode(opacity, forKey: .opacity)
        try c.encode(fillAlpha, forKey: .fillAlpha)
        try c.encode(backdrop, forKey: .backdrop)
        try c.encode(floating, forKey: .floating)
        try c.encode(contrast, forKey: .contrast)
        try c.encode(placeholderContrast, forKey: .placeholderContrast)
        try c.encode(placeholderMeasured, forKey: .placeholderMeasured)
        try c.encode(disabled, forKey: .disabled)
    }
}

public struct StandControls: Encodable, Equatable, Sendable {
    public var surface = "board"
    public var report = "controls"
    public var glass: String
    public var controls: [StandControl]

    public init(glass: String, controls: [StandControl]) {
        self.glass = glass
        self.controls = controls
    }
}

/// The JSON a stand report is sent as, keys sorted.
public func standObject(_ value: some Encodable) -> Any? {
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
    guard let data = try? encoder.encode(value) else { return nil }
    return try? JSONSerialization.jsonObject(with: data, options: [.fragmentsAllowed])
}
