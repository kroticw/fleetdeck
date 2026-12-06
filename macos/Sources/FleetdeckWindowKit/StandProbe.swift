import AppKit
import FleetdeckCore
import SwiftUI

// The native sessions panel's word on itself on a CI stand (StandReports.swift
// in FleetdeckCore has the shapes): measured off the AppKit views SwiftUI puts
// under the panel's hosting view. SwiftUI draws text and shapes itself, so the
// views here are the containers, the scroll views and the AppKit-backed
// buttons; that is what the page's reports gated too.

/// The panel's ground: clear on glass, the window's background when opaque,
/// painted here rather than by SwiftUI so the stand can name it as the page's
/// body.
final class PanelGround: NSView {
    var paintsGround = false {
        didSet { needsDisplay = true }
    }

    override init(frame: NSRect) {
        super.init(frame: frame)
        wantsLayer = true
    }

    required init?(coder: NSCoder) { nil }

    override var wantsUpdateLayer: Bool { true }

    // AppKit calls this in the view's appearance, and again when it changes.
    override func updateLayer() {
        layer?.backgroundColor = paintsGround ? NSColor.windowBackgroundColor.cgColor : nil
    }
}

/// Overlay scrollers whatever the pointing device: with a mouse attached AppKit
/// gives a scroll view the classic 15 pt bar beside the list, where the islands
/// ask for a thin one (web/app.css gave the page's list 6 px). Put behind a
/// ScrollView's content, it sets the scroll view that encloses it.
struct OverlayScrollers: NSViewRepresentable {
    func makeNSView(context: Context) -> OverlayScrollersView { OverlayScrollersView() }
    func updateNSView(_ view: OverlayScrollersView, context: Context) {}
}

final class OverlayScrollersView: NSView {
    private var style: NSKeyValueObservation?

    // Behind the whole list: never what a click lands on.
    override func hitTest(_ point: NSPoint) -> NSView? { nil }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        style = nil
        guard window != nil, let scrollView = enclosingScrollView else { return }
        // Whoever gives the scroll view another style -- the system, for a
        // mouse plugged in, or SwiftUI's scroll view taking the system's again
        // after this asked for overlay, as on CI's runners -- it is put back.
        style = scrollView.observe(\.scrollerStyle, options: [.initial, .new]) { scrollView, _ in
            MainActor.assumeIsolated {
                if scrollView.scrollerStyle != .overlay { scrollView.scrollerStyle = .overlay }
            }
        }
    }
}

/// A view's name as the stand prints it: its class, without generic arguments.
private func name(_ view: NSView) -> String {
    let full = String(describing: type(of: view))
    return full.firstIndex(of: "<").map { String(full[..<$0]) } ?? full
}

@MainActor
private func descendants(_ view: NSView) -> [NSView] {
    view.subviews.flatMap { [$0] + descendants($0) }
}

private func srgb(_ color: CGColor?) -> (red: CGFloat, green: CGFloat, blue: CGFloat, alpha: CGFloat)? {
    guard let color, let c = NSColor(cgColor: color)?.usingColorSpace(.sRGB) else { return nil }
    return (c.redComponent, c.greenComponent, c.blueComponent, c.alphaComponent)
}

private func standGround(_ selector: String, _ layer: CALayer?, color: CGColor?) -> StandGround {
    StandGround(selector: selector, color: srgb(color), gradient: layer is CAGradientLayer,
                cornerRadius: layer?.cornerRadius ?? 0, shadowOpacity: layer?.shadowColor == nil ? 0 : layer?.shadowOpacity ?? 0,
                shadowRadius: layer?.shadowRadius ?? 0)
}

/// The ground a view paints: a scroll view's or clip view's background when it
/// draws one, else its layer's.
@MainActor
private func standGround(of view: NSView) -> StandGround {
    var color = view.layer?.backgroundColor
    let drawn = (view as? NSScrollView).flatMap { $0.drawsBackground ? $0.backgroundColor : nil }
        ?? (view as? NSClipView).flatMap { $0.drawsBackground ? $0.backgroundColor : nil }
    if let drawn {
        view.effectiveAppearance.performAsCurrentDrawingAppearance { color = drawn.cgColor }
    }
    return standGround(name(view), view.layer, color: color)
}

@MainActor
struct StandProbe {
    let ground: PanelGround
    let host: NSView
    let glass: String
    let folded: Bool

    /// The panel's reports as it is laid out now: its list's scrolling (none
    /// without a scroll view), its grounds and its fit.
    func reports() -> [any Encodable] {
        ground.layoutSubtreeIfNeeded()
        ground.displayIfNeeded()
        let views = descendants(host)
        var out: [any Encodable] = []
        if let scroll = views.lazy.compactMap({ $0 as? NSScrollView }).first(where: { !$0.isHiddenOrHasHiddenAncestor }) {
            out.append(StandScrolling(documentHeight: scroll.documentView?.frame.height ?? 0,
                                      clipHeight: scroll.contentView.bounds.height,
                                      scrollViewWidth: scroll.bounds.width, clipWidth: scroll.contentView.frame.width,
                                      overlay: scroll.scrollerStyle == .overlay))
        }
        out.append(grounds(views))
        out.append(overflow(views))
        return out
    }

    /// The panel's fit alone, laid out now, under surface's name.
    func fit(surface: String) -> StandOverflow {
        ground.layoutSubtreeIfNeeded()
        var report = overflow(descendants(host))
        report.surface = surface
        return report
    }

    /// Every view the list lies in that is drawn, the ground first as the
    /// page's body; and any layer SwiftUI paints across the whole panel, as a
    /// ground of its own. A hidden view paints nothing: AppKit keeps the scroll
    /// edge effect's views (masks painted black and white among them) hidden
    /// until content is scrolled under the top. The scroller is the scrolling
    /// report's, as the page's bar was.
    private func grounds(_ all: [NSView]) -> StandGrounds {
        let views = all.filter { v in
            !v.isHiddenOrHasHiddenAncestor && v.alphaValue > 0 && !v.frame.isEmpty
                && !sequence(first: v, next: \.superview).contains { $0 is NSScroller }
        }
        var elements = [standGround("body", ground.layer, color: ground.layer?.backgroundColor)]
        let backing = Set(all.compactMap(\.layer).map(ObjectIdentifier.init))
        for layer in host.layer?.sublayers ?? [] where !backing.contains(ObjectIdentifier(layer)) {
            if layer.frame.insetBy(dx: -standSlackPoints, dy: -standSlackPoints).contains(host.layer?.bounds ?? .zero) {
                elements.append(standGround("\(name(host))>CALayer", layer, color: layer.backgroundColor))
            }
        }
        elements += ([host] + views).map { standGround(of: $0) }
        return StandGrounds(glass: glass, elements: elements)
    }

    /// rect, in view, from the panel's top left.
    private func box(_ rect: NSRect, in view: NSView) -> NSRect {
        var r = view.convert(rect, to: host)
        if !host.isFlipped { r.origin.y = host.bounds.height - r.maxY }
        return r
    }

    private func overflow(_ views: [NSView]) -> StandOverflow {
        let shown = views.filter { !$0.isHiddenOrHasHiddenAncestor && !$0.frame.isEmpty }
        let boxes = shown.map { v -> StandBox in
            let r = box(v.bounds, in: v)
            let scroll = v as? NSScrollView
            return StandBox(element: name(v), left: r.minX, top: r.minY, right: r.maxX, bottom: r.maxY,
                            contentWidth: scroll.map { $0.documentView?.frame.width ?? 0 },
                            roomWidth: scroll.map { $0.contentView.bounds.width })
        }
        return StandOverflow(width: host.bounds.width, folded: folded, boxes: boxes, unfold: folded ? unfold(shown) : nil)
    }

    /// The folded strip's unfold control, and whether a press at its middle,
    /// as the window hit-tests it, reaches it and not whatever lies over it.
    /// shortcut: the control is the strip's topmost AppKit-backed button (the
    /// marks are plain buttons, which SwiftUI draws itself); mark it explicitly
    /// if the strip gains another bordered or borderless button above it.
    private func unfold(_ views: [NSView]) -> StandUnfold? {
        let buttons = views.filter { name($0).hasSuffix("Button") }.map { ($0, box($0.bounds, in: $0)) }
        guard let (button, r) = buttons.min(by: { $0.1.minY < $1.1.minY }) else { return nil }
        var top: NSView = host
        while let up = top.superview { top = up }
        let middle = button.convert(NSPoint(x: button.bounds.midX, y: button.bounds.midY), to: nil)
        let hit = top.hitTest(middle)
        return StandUnfold(left: r.minX, top: r.minY, right: r.maxX, bottom: r.maxY,
                           reachable: hit.map { $0 === button || $0.isDescendant(of: button) } ?? false)
    }
}

private let standSlackPoints: CGFloat = 1

/// json is a report as its JSON text, keys in a fixed order so a report that
/// did not change reads the same.
func standJSON(_ report: any Encodable) -> String? {
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
    return (try? encoder.encode(report)).flatMap { String(data: $0, encoding: .utf8) }
}
