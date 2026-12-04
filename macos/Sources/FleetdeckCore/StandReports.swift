import CoreGraphics
import Foundation

// What the native sessions panel says of itself in the window's log on a CI
// stand, and nowhere else: the reports the sessions page made in
// web/js/standreport.js (listScrollReport, groundsReport) and
// web/js/standoverflow.js (overflowReport), in the same JSON, measured off the
// panel's AppKit views instead of the page's boxes. scripts/ci-window-stand.sh
// and scripts/standcheck read them. Only the shapes are here; the measuring is
// FleetdeckWindowKit's (StandProbe.swift).

/// Layout rounds to fractions of a point: a box that much past an edge, or that
/// much wider than its room, is not cut off.
let standSlack: CGFloat = 1

private func tenth(_ v: CGFloat) -> Double { (Double(v) * 10).rounded() / 10 }

/// The list's vertical scrolling. scrollbarWidth is what the bar takes from the
/// list's width: the classic bar AppKit gives a mouse takes 15 pt or more, an
/// overlay scroller none. No report field: the window logs it as "scrolling".
public struct StandScrolling: Codable, Equatable, Sendable {
    public var surface = "sessions"
    public var scrollHeight: Int
    public var clientHeight: Int
    public var scrollbarWidth: Int
    /// "overlay" or "legacy": the style AppKit draws the bar in.
    public var scrollerStyle: String

    public init(documentHeight: CGFloat, clipHeight: CGFloat, scrollViewWidth: CGFloat, clipWidth: CGFloat, overlay: Bool) {
        scrollHeight = Int(documentHeight.rounded())
        clientHeight = Int(clipHeight.rounded())
        scrollbarWidth = max(0, Int((scrollViewWidth - clipWidth).rounded()))
        scrollerStyle = overlay ? "overlay" : "legacy"
    }
}

/// One view the list lies in, as the page's groundsReport named a box: its
/// ground, image, corners and shadow in the CSS words the stand compares.
public struct StandGround: Codable, Equatable, Sendable {
    public var selector: String
    public var background: String
    public var image: String
    public var radius: String
    public var shadow: String

    /// color is the ground in sRGB, nil for none; gradient, a layer that draws
    /// one (the only native kin of a background image).
    public init(selector: String, color: (red: CGFloat, green: CGFloat, blue: CGFloat, alpha: CGFloat)?,
                gradient: Bool, cornerRadius: CGFloat, shadowOpacity: Float, shadowRadius: CGFloat) {
        self.selector = selector
        background = color.map { cssColor(red: $0.red, green: $0.green, blue: $0.blue, alpha: $0.alpha) } ?? clearColor
        image = gradient ? "gradient" : "none"
        radius = cssLength(cornerRadius)
        shadow = shadowOpacity > 0 ? "opacity \(tenth(CGFloat(shadowOpacity))) blur \(cssLength(shadowRadius))" : "none"
    }
}

private let clearColor = "rgba(0, 0, 0, 0)"

/// cssColor writes a colour as getComputedStyle does; any fully clear one as
/// the stand's word for no ground.
public func cssColor(red: CGFloat, green: CGFloat, blue: CGFloat, alpha: CGFloat) -> String {
    if alpha <= 0 { return clearColor }
    let c = { (v: CGFloat) in Int((min(max(v, 0), 1) * 255).rounded()) }
    if alpha >= 1 { return "rgb(\(c(red)), \(c(green)), \(c(blue)))" }
    return "rgba(\(c(red)), \(c(green)), \(c(blue)), \((Double(alpha) * 1000).rounded() / 1000))"
}

/// cssLength writes a length as getComputedStyle does: "0px", "12px", "6.5px".
public func cssLength(_ v: CGFloat) -> String {
    let t = tenth(v)
    return t == t.rounded() ? "\(Int(t))px" : "\(t)px"
}

public struct StandGrounds: Codable, Equatable, Sendable {
    public var surface = "sessions"
    public var report = "grounds"
    /// The material the window said the panel lies on: glass, vibrancy or opaque.
    public var glass: String
    public var elements: [StandGround]

    public init(glass: String, elements: [StandGround]) {
        self.glass = glass
        self.elements = elements
    }
}

/// A drawn view of the panel, in points from the panel's top left. A scroll
/// view's content is its document, its room the clip's width; any other view
/// is as wide as its room.
public struct StandBox: Equatable, Sendable {
    public var element: String
    public var left, top, right, bottom: CGFloat
    public var contentWidth: CGFloat
    public var roomWidth: CGFloat

    public init(element: String, left: CGFloat, top: CGFloat, right: CGFloat, bottom: CGFloat,
                contentWidth: CGFloat? = nil, roomWidth: CGFloat? = nil) {
        self.element = element
        self.left = left
        self.top = top
        self.right = right
        self.bottom = bottom
        self.contentWidth = contentWidth ?? right - left
        self.roomWidth = roomWidth ?? right - left
    }
}

public struct StandOverflowing: Codable, Equatable, Sendable {
    public var element: String
    public var scrollWidth: Double
    public var clientWidth: Double
    public var left: Double
    public var right: Double
}

public struct StandUnfold: Codable, Equatable, Sendable {
    public var left, top, right, bottom: Double
    public var reachable: Bool

    public init(left: CGFloat, top: CGFloat, right: CGFloat, bottom: CGFloat, reachable: Bool) {
        self.left = tenth(left)
        self.top = tenth(top)
        self.right = tenth(right)
        self.bottom = tenth(bottom)
        self.reachable = reachable
    }
}

/// The panel's fit, as standoverflow.js's overflowReport: how wide the panel is
/// and how far right its views reach (a native panel never scrolls sideways,
/// so scrollWidth is where its widest view ends), every view wider than its
/// room or past an edge, and, folded, what the strip shows and its unfold
/// control (nil with none drawn). No fullscreen field: the window does not tell
/// the sessions panel of full screen, and standcheck reads none from it.
public struct StandOverflow: Codable, Equatable, Sendable {
    public var surface = "sessions"
    public var report = "overflow"
    public var folded: Bool
    public var width: Double
    public var scrollWidth: Double
    public var overflowing: [StandOverflowing]
    public var shown: [String]?
    public var unfold: StandUnfold?

    public init(width: CGFloat, folded: Bool, boxes: [StandBox], unfold: StandUnfold?) {
        self.folded = folded
        self.width = tenth(width)
        scrollWidth = tenth(max(width, boxes.map(\.right).max() ?? 0))
        overflowing = boxes.filter { b in
            b.contentWidth > b.roomWidth + standSlack || b.left < -standSlack || b.right > width + standSlack
        }.map {
            StandOverflowing(element: $0.element, scrollWidth: tenth($0.contentWidth), clientWidth: tenth($0.roomWidth),
                             left: tenth($0.left), right: tenth($0.right))
        }
        guard folded else { return }
        shown = boxes.filter { $0.right > $0.left && $0.bottom > $0.top && $0.right > 0 && $0.left < width }.map(\.element)
        self.unfold = unfold
    }

    // Folded, unfold is written as null when there is none, as the page wrote it.
    public func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(surface, forKey: .surface)
        try c.encode(report, forKey: .report)
        try c.encode(folded, forKey: .folded)
        try c.encode(width, forKey: .width)
        try c.encode(scrollWidth, forKey: .scrollWidth)
        try c.encode(overflowing, forKey: .overflowing)
        guard folded else { return }
        try c.encode(shown, forKey: .shown)
        try c.encode(unfold, forKey: .unfold)
    }
}
