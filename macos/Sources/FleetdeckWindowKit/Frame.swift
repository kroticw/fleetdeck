import AppKit
import FleetdeckCore
import FleetdeckGoExports

// The glass frame over the window's wall, behind the C interface of
// cmd/fleetdeck-window/frame_darwin.h. Go calls every entry point on the main
// thread.
//
// A panel is two views: the material (glass, vibrancy or nothing) and, over it
// with the same frame, the view the native panel goes into. Glass does not
// pass clicks into a content view it is given, so the panel is not its
// content.
//
// There is no NSGlassEffectContainerView. A container covering the window sits
// over the whole board, and a view over the board takes its clicks: hit-testing
// stops at the deepest view under the pointer, whether or not it handles the
// click. The panels and the capsule row sit directly above the board instead,
// and the frame's own views pass a click on to the board where they have no
// subview under it.

private let cornerRadius: CGFloat = 18

private func nsRect(_ r: fd_rect) -> NSRect { NSRect(x: r.x, y: r.y, width: r.w, height: r.h) }
private func fdRect(_ r: NSRect) -> fd_rect { fd_rect(x: r.origin.x, y: r.origin.y, w: r.width, h: r.height) }

private func isGlass(_ view: NSView) -> Bool {
    // Asked of the object rather than read off its class name: AppKit swaps an
    // observed view's class for an NSKVONotifying_ subclass.
    guard let glass = NSClassFromString("NSGlassEffectView") else { return false }
    return view.isKind(of: glass)
}

/// Flipped, so rectangles go from the top left as the page's do; and passing a
/// click through where no subview of its own is under the pointer.
@objc(FleetdeckFrameView)
final class FrameView: NSView {
    override var isFlipped: Bool { true }

    override func hitTest(_ point: NSPoint) -> NSView? {
        let hit = super.hitTest(point)
        return hit === self ? nil : hit
    }

    static func stretching(_ rect: NSRect) -> FrameView {
        let view = FrameView(frame: rect)
        view.autoresizingMask = [.width, .height]
        return view
    }
}

// --- the wall -------------------------------------------------------------------
//
// The window's ground, under everything: what the frame's glass samples, and
// what the start screen, the wizard and the native board lie on. It is the
// wall the board's page drew under the frame when the window still had a web
// view (web/app.css, --wall): a soft wash of colour at three corners on
// glass, flat (--bg) in an opaque frame, in the light or dark the app is
// drawn in.
//
// shortcut: tinted with the default accent, not the panel's ui.accent; hand
// the bar model's accent in if the tint is missed.

@objc(FleetdeckWall)
final class WallView: NSView {
    override var isFlipped: Bool { true }

    /// Flat, with no glass to show a tint through.
    var flat = false {
        didSet { if flat != oldValue { needsDisplay = true } }
    }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        needsDisplay = true
    }

    private struct Wash {
        let x, y, rx, ry: CGFloat
        let color: NSColor
    }

    private static func rgb(_ hex: UInt32, _ alpha: CGFloat) -> NSColor {
        NSColor(srgbRed: CGFloat((hex >> 16) & 0xff) / 255, green: CGFloat((hex >> 8) & 0xff) / 255,
                blue: CGFloat(hex & 0xff) / 255, alpha: alpha)
    }

    override func draw(_ dirtyRect: NSRect) {
        let dark = effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        if flat {
            Self.rgb(dark ? 0x0b0c10 : 0xececf1, 1).setFill()
            bounds.fill()
            return
        }
        Self.rgb(dark ? 0x0a0b10 : 0xe7e8ee, 1).setFill()
        bounds.fill()
        let washes = dark
            ? [Wash(x: 0.10, y: 0.15, rx: 0.55, ry: 0.55, color: Self.rgb(0x8b93ff, 0.42)),
               Wash(x: 0.90, y: 0.08, rx: 0.45, ry: 0.45, color: Self.rgb(0xa855f7, 0.28)),
               Wash(x: 0.72, y: 1.00, rx: 0.55, ry: 0.50, color: Self.rgb(0x38bdf8, 0.22))]
            : [Wash(x: 0.10, y: 0.15, rx: 0.55, ry: 0.55, color: Self.rgb(0x4f56d9, 0.32)),
               Wash(x: 0.90, y: 0.08, rx: 0.45, ry: 0.45, color: Self.rgb(0xfb92a0, 0.30)),
               Wash(x: 0.72, y: 1.00, rx: 0.55, ry: 0.50, color: Self.rgb(0x6ee7b7, 0.30))]
        guard let context = NSGraphicsContext.current else { return }
        for wash in washes {
            // radial-gradient(rx ry at x y, color, transparent 70%): an ellipse,
            // drawn as a circle of radius 1 scaled to it.
            guard let gradient = NSGradient(colors: [wash.color, wash.color.withAlphaComponent(0)],
                                            atLocations: [0, 0.7], colorSpace: .sRGB) else { continue }
            context.saveGraphicsState()
            let transform = NSAffineTransform()
            transform.translateX(by: bounds.width * wash.x, yBy: bounds.height * wash.y)
            transform.scaleX(by: max(bounds.width * wash.rx, 1), yBy: max(bounds.height * wash.ry, 1))
            transform.concat()
            gradient.draw(fromCenter: .zero, radius: 0, toCenter: .zero, radius: 1, options: [])
            context.restoreGraphicsState()
        }
    }
}

// --- the width strip ----------------------------------------------------------
//
// A panel's width is dragged at its inner edge, by the window: the native panel
// fills it, and the geometry is the native layer's. The strip sits over the
// glass and the panel, and reports a press, a drag and a release in the
// window's coordinates.

private let stripWidth: CGFloat = 8

@objc(FleetdeckResizeStrip)
final class ResizeStrip: NSView {
    private func report(_ phase: Int32, _ event: NSEvent) {
        (identifier?.rawValue ?? "").withCString {
            fleetdeckResize(UnsafeMutablePointer(mutating: $0), phase, event.locationInWindow.x)
        }
    }

    override func mouseDown(with event: NSEvent) { report(0, event) }
    override func mouseDragged(with event: NSEvent) { report(1, event) }
    override func mouseUp(with event: NSEvent) { report(2, event) }
    override func resetCursorRects() { addCursorRect(bounds, cursor: .resizeLeftRight) }
    // A press on the edge of an inactive window drags at once, as a window's own edge does.
    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
}

// --- the drag band ------------------------------------------------------------
//
// The window's content runs under the transparent title bar, so the title bar
// never sees a press and the window has nothing to be dragged by. The band is a
// view across the window's top, over the board and under the panels, the
// capsules and the width strips, as tall as the native board says nothing is
// there -- or the title bar's height while a screen of the window's own is up
// -- so it never takes a click meant for what is under it. A press drags the
// window as its title bar would; a double click does what the system's
// "Double-click a window's title bar to" says.

nonisolated(unsafe) private var doubleClickOverride: String?

/// AppleActionOnDoubleClick: "Maximize" (shown as Zoom), "Fill" (macOS 15 and
/// later), "Minimize" or "None"; unset, the older AppleMiniaturizeOnDoubleClick,
/// and unset too, zoom.
private func doubleClickAction() -> String {
    if let doubleClickOverride { return doubleClickOverride }
    let defaults = UserDefaults.standard
    if let action = defaults.string(forKey: "AppleActionOnDoubleClick") { return action }
    return defaults.bool(forKey: "AppleMiniaturizeOnDoubleClick") ? "Minimize" : "Maximize"
}

private let zoomFill = NSSelectorFromString("_zoomFill:")

@objc(FleetdeckWindowDrag)
final class DragBand: NSView {
    override func mouseDown(with event: NSEvent) {
        guard let window else { return }
        // Entering or leaving full screen, before the controller hears of it and
        // takes the band away: nothing to move, and a zoom would fight the system's.
        if window.styleMask.contains(.fullScreen) { return }
        if event.clickCount != 2 {
            window.performDrag(with: event)
            return
        }
        switch doubleClickAction() {
        case "None": return
        case "Minimize": window.miniaturize(self)
        // What the Window menu's Fill sends; there is no public name for it.
        case "Fill" where window.responds(to: zoomFill): window.perform(zoomFill, with: self)
        default: window.zoom(self)
        }
    }

    // A press on the top of an inactive window drags it at once, as its title bar would.
    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
}

// --- the session sheet's scrim ---------------------------------------------------
//
// The board dimmed under an open session sheet, as the page's #sheet-scrim
// did (web/app.css --sheet-scrim). It takes every click that would have gone
// to the board, and none of the drag band's, the panels' or the capsules':
// they are all above it.

@objc(FleetdeckSheetScrim)
final class SheetScrim: NSView {
    override var wantsUpdateLayer: Bool { true }

    override func updateLayer() {
        let dark = effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        layer?.backgroundColor = dark ? NSColor(srgbRed: 5 / 255, green: 6 / 255, blue: 8 / 255, alpha: 0.42).cgColor
            : NSColor(srgbRed: 20 / 255, green: 22 / 255, blue: 28 / 255, alpha: 0.16).cgColor
    }

    /// What a press on it does: nothing under the session sheet, as on the
    /// page's scrim; the card sheet and the reader close (NativeCardSheet.swift).
    var onPress: (() -> Void)?

    override func mouseDown(with event: NSEvent) { onPress?() }
}

// --- the frame -----------------------------------------------------------------

@MainActor
final class Frame {
    let window: NSWindow
    let root: FrameView
    /// The window's wall (WallView): under everything else.
    let board: NSView?
    /// The native board's layer (NativeBoard.swift): over the wall and under
    /// the scrim, placed on the board's room between the panels.
    let boardLayer: FrameView
    let band: DragBand
    var wrappers: [NSView?] = [nil, nil]
    let contents: [FrameView]
    var rects: [NSRect] = [.zero, .zero]
    let capsules: FrameView
    let strips: [ResizeStrip]
    /// The session sheet's view and the scrim under it, hidden until a sheet opens.
    let scrim: SheetScrim
    let sheet: NSView
    var mode = ""
    /// The window's own screen over the wall, and the notice strip over
    /// everything (PanelState.swift); nil while none is up.
    var stateScreen: PanelStateHost?
    /// The start screen on the wall, under a state screen (StartScreen.swift);
    /// nil while it is not up.
    var startScreen: StartScreenHost?
    /// The wizard on the wall, under a state screen (Wizard.swift); nil while
    /// it is not up.
    var wizardScreen: WizardHost?
    var noticeHolder: NoticeHolder?
    /// The band the page last said (setDragBand); a state screen keeps at least
    /// the title bar's (applyBand).
    var pageBand: Double = 0

    init(window: NSWindow) {
        self.window = window
        board = window.contentView

        // Turning the full-size content view on keeps the content rect and makes
        // the window's frame that rect: the window loses the title bar's height at
        // its top edge (28 pt lower on the macos-15 runner of PR #166). So the frame
        // the window had is put back.
        let whole = window.frame
        window.styleMask.insert(.fullSizeContentView)
        window.titlebarAppearsTransparent = true
        window.titleVisibility = .hidden
        // An empty toolbar, there only for where it puts the window's buttons: a
        // unified one centres them on the bar's line. With no items and the title
        // bar transparent it draws nothing.
        window.toolbar = NSToolbar(identifier: "fleetdeck")
        window.toolbarStyle = .unified
        window.setFrame(whole, display: false)
        let bounds = NSRect(origin: .zero, size: whole.size)
        root = FrameView.stretching(bounds)
        window.contentView = root
        root.frame = bounds
        if let board {
            board.frame = root.bounds
            board.autoresizingMask = [.width, .height]
            root.addSubview(board)
        }
        // Over the wall and under the scrim: the native board, which the scrim
        // dims around a sheet.
        boardLayer = FrameView(frame: .zero)
        boardLayer.autoresizingMask = []
        root.addSubview(boardLayer)
        // Over the board and under everything else: the scrim dims the board
        // around the sheet, never the band the window is dragged by, the
        // panels or the capsules, which all go in above them.
        scrim = SheetScrim(frame: bounds)
        scrim.autoresizingMask = [.width, .height]
        scrim.wantsLayer = true
        scrim.isHidden = true
        root.addSubview(scrim)
        sheet = NSView(frame: .zero)
        sheet.wantsLayer = true
        sheet.layer?.cornerRadius = cornerRadius
        sheet.layer?.masksToBounds = true
        sheet.isHidden = true
        root.addSubview(sheet)
        // Right over the board: the panels go in above it (setMode), the capsules
        // and the strips after it. Width follows the window; the height is the
        // native board's (setDragBand), none until it says.
        band = DragBand(frame: NSRect(x: 0, y: 0, width: whole.width, height: 0))
        band.autoresizingMask = [.width, .maxYMargin]
        band.isHidden = true
        root.addSubview(band)

        // Placed by layout, never stretched with the root; rounded like the glass
        // under it, so nothing of a surface shows past its corners.
        contents = (0..<2).map { _ in
            let content = FrameView(frame: .zero)
            content.autoresizingMask = []
            content.wantsLayer = true
            content.layer?.cornerRadius = cornerRadius
            content.layer?.masksToBounds = true
            return content
        }
        capsules = FrameView(frame: .zero)
        root.addSubview(capsules)
        // Above everything else in the frame, over the panels' edges.
        strips = ["orchestrator", "sessions"].map { side in
            let strip = ResizeStrip(frame: .zero)
            strip.identifier = NSUserInterfaceItemIdentifier(side)
            strip.isHidden = true
            return strip
        }
        strips.forEach(root.addSubview)
    }

    private func wrapper(for mode: String, _ rect: NSRect) -> NSView {
        if mode == "glass", NSClassFromString("NSGlassEffectView") != nil {
            let glass = NSGlassEffectView(frame: rect)
            glass.style = .regular  // Clear makes the text under it unreadable
            glass.cornerRadius = cornerRadius
            return glass
        }
        let view: NSView
        if mode == "opaque" {
            view = NSView(frame: rect)
        } else {
            let effect = NSVisualEffectView(frame: rect)
            effect.blendingMode = .withinWindow  // blurs the board
            effect.material = .sidebar
            effect.state = .active
            view = effect
        }
        view.wantsLayer = true
        view.layer?.cornerRadius = cornerRadius
        view.layer?.masksToBounds = true
        return view
    }

    func setMode(_ mode: String) {
        self.mode = mode
        (board as? WallView)?.flat = mode == "opaque"
        for side in 0..<2 {
            let content = contents[side]
            if let old = wrappers[side] {
                content.removeFromSuperview()
                old.removeFromSuperview()
            }
            let wrapper = wrapper(for: mode, rects[side])
            wrappers[side] = wrapper
            // Above the board and below the capsule row.
            root.addSubview(wrapper, positioned: .below, relativeTo: capsules)
            // The view a surface goes into sits over its panel, not inside it: glass
            // keeps the clicks on its own content view.
            content.frame = rects[side]
            root.addSubview(content, positioned: .above, relativeTo: wrapper)
        }
    }

    func layout(_ orchestrator: NSRect, _ sessions: NSRect, _ capsuleRow: NSRect, _ sheetRect: NSRect, _ boardArea: NSRect,
                resizable: [Bool]) {
        // Panels dragged to a fractional width put everything after them at
        // fractional points, where a view draws its text blurred: each lies on
        // whole points instead.
        let orchestrator = NSIntegralRectWithOptions(orchestrator, .alignAllEdgesNearest)
        let sessions = NSIntegralRectWithOptions(sessions, .alignAllEdgesNearest)
        let capsuleRow = NSIntegralRectWithOptions(capsuleRow, .alignAllEdgesNearest)
        rects = [orchestrator, sessions]
        sheet.frame = NSIntegralRectWithOptions(sheetRect, .alignAllEdgesNearest)
        boardLayer.frame = NSIntegralRectWithOptions(boardArea, .alignAllEdgesNearest)
        for side in 0..<2 {
            guard let wrapper = wrappers[side] else { continue }
            wrapper.frame = rects[side]
            contents[side].frame = rects[side]
        }
        capsules.frame = capsuleRow
        // The orchestrator's inner edge is its right one, the sessions panel's its left.
        let edges = [orchestrator.maxX, sessions.minX]
        for side in 0..<2 {
            let r = rects[side]
            strips[side].frame = NSRect(x: edges[side] - stripWidth / 2, y: r.minY, width: stripWidth, height: r.height)
            strips[side].isHidden = !(resizable[side] && r.width > 0)
            strips[side].window?.invalidateCursorRects(for: strips[side])
        }
    }

    func showSheet(_ shown: Bool) {
        scrim.isHidden = !shown
        sheet.isHidden = !shown
    }

    func setDragBand(_ height: Double) {
        pageBand = height
        applyBand()
    }
}

private func frame(_ pointer: UnsafeMutableRawPointer) -> Frame {
    Unmanaged<Frame>.fromOpaque(pointer).takeUnretainedValue()
}

private func objectAt<T: AnyObject>(_ pointer: UnsafeMutableRawPointer, as _: T.Type) -> T {
    Unmanaged<T>.fromOpaque(pointer).takeUnretainedValue()
}

/// A view the main actor hands Go, unretained, as a C pointer.
private func mainPointer(_ body: @MainActor () -> AnyObject?) -> UnsafeMutableRawPointer? {
    let bits = MainActor.assumeIsolated { body().map { UInt(bitPattern: Unmanaged.passUnretained($0).toOpaque()) } ?? 0 }
    return UnsafeMutableRawPointer(bitPattern: bits)
}

@_cdecl("fd_frame_install")
public func frameInstall(_ window: UnsafeMutableRawPointer) -> UnsafeMutableRawPointer {
    nonisolated(unsafe) let window = window
    let made = MainActor.assumeIsolated { Frame(window: objectAt(window, as: NSWindow.self)) }
    // Kept for the life of the window, as the C version's never-freed one was.
    return Unmanaged.passRetained(made).toOpaque()
}

@_cdecl("fd_frame_set_mode")
public func frameSetMode(_ pointer: UnsafeMutableRawPointer, _ mode: UnsafePointer<CChar>) {
    let mode = String(cString: mode)
    nonisolated(unsafe) let pointer = pointer
    MainActor.assumeIsolated { frame(pointer).setMode(mode) }
}

@_cdecl("fd_frame_layout")
public func frameLayout(_ pointer: UnsafeMutableRawPointer, _ orchestrator: fd_rect, _ sessions: fd_rect,
                        _ capsules: fd_rect, _ sheet: fd_rect, _ board: fd_rect, _ orchestratorResizable: Int32,
                        _ sessionsResizable: Int32) {
    nonisolated(unsafe) let pointer = pointer
    // A native panel resized here lays itself out, and what SwiftUI
    // autoreleases would hold it until a run loop turn the caller may not take.
    autoreleasepool {
        MainActor.assumeIsolated {
            frame(pointer).layout(nsRect(orchestrator), nsRect(sessions), nsRect(capsules), nsRect(sheet), nsRect(board),
                                  resizable: [orchestratorResizable != 0, sessionsResizable != 0])
        }
    }
}

@_cdecl("fd_frame_sheet")
public func frameSheet(_ pointer: UnsafeMutableRawPointer) -> UnsafeMutableRawPointer? {
    nonisolated(unsafe) let pointer = pointer
    return mainPointer { frame(pointer).sheet }
}

@_cdecl("fd_frame_show_sheet")
public func frameShowSheet(_ pointer: UnsafeMutableRawPointer, _ shown: Int32) {
    nonisolated(unsafe) let pointer = pointer
    MainActor.assumeIsolated { frame(pointer).showSheet(shown != 0) }
}

@_cdecl("fd_test_scrim")
public func testScrim(_ pointer: UnsafeMutableRawPointer) -> UnsafeMutableRawPointer? {
    nonisolated(unsafe) let pointer = pointer
    return mainPointer { frame(pointer).scrim }
}

@_cdecl("fd_frame_panel_content")
public func framePanelContent(_ pointer: UnsafeMutableRawPointer, _ side: Int32) -> UnsafeMutableRawPointer? {
    nonisolated(unsafe) let pointer = pointer
    return mainPointer { frame(pointer).contents[Int(side)] }
}

@_cdecl("fd_frame_capsules")
public func frameCapsules(_ pointer: UnsafeMutableRawPointer) -> UnsafeMutableRawPointer? {
    nonisolated(unsafe) let pointer = pointer
    return mainPointer { frame(pointer).capsules }
}

@_cdecl("fd_frame_board")
public func frameBoard(_ pointer: UnsafeMutableRawPointer) -> UnsafeMutableRawPointer? {
    nonisolated(unsafe) let pointer = pointer
    return mainPointer { frame(pointer).board }
}

@_cdecl("fd_frame_board_layer")
public func frameBoardLayer(_ pointer: UnsafeMutableRawPointer) -> UnsafeMutableRawPointer? {
    nonisolated(unsafe) let pointer = pointer
    return mainPointer { frame(pointer).boardLayer }
}

@_cdecl("fd_frame_set_drag_band")
public func frameSetDragBand(_ pointer: UnsafeMutableRawPointer, _ height: Double) {
    nonisolated(unsafe) let pointer = pointer
    MainActor.assumeIsolated { frame(pointer).setDragBand(height) }
}

/// A shown standard window button's frame in the window's base coordinates,
/// from its bottom left; nil when the window has no such button or it is hidden.
@MainActor
private func buttonInWindow(_ window: NSWindow, _ kind: NSWindow.ButtonType) -> NSRect? {
    guard let button = window.standardWindowButton(kind), !button.isHidden else { return nil }
    return button.convert(button.bounds, to: nil)
}

@_cdecl("fd_frame_titlebar_inset")
public func frameTitlebarInset(_ pointer: UnsafeMutableRawPointer) -> Double {
    nonisolated(unsafe) let pointer = pointer
    return MainActor.assumeIsolated { buttonInWindow(frame(pointer).window, .zoomButton).map { $0.maxX } ?? 0 }
}

@_cdecl("fd_frame_titlebar_center")
public func frameTitlebarCenter(_ pointer: UnsafeMutableRawPointer) -> Double {
    nonisolated(unsafe) let pointer = pointer
    return MainActor.assumeIsolated {
        let window = frame(pointer).window
        // The three buttons share their line.
        guard let close = buttonInWindow(window, .closeButton) else { return 0 }
        return window.frame.height - close.midY
    }
}

@_cdecl("fd_glass_available")
public func glassAvailable() -> Int32 { NSClassFromString("NSGlassEffectView") != nil ? 1 : 0 }

@_cdecl("fd_reduce_transparency")
public func reduceTransparency() -> Int32 {
    MainActor.assumeIsolated { NSWorkspace.shared.accessibilityDisplayShouldReduceTransparency ? 1 : 0 }
}

@_cdecl("fd_increase_contrast")
public func increaseContrast() -> Int32 {
    MainActor.assumeIsolated { NSWorkspace.shared.accessibilityDisplayShouldIncreaseContrast ? 1 : 0 }
}

// --- for the tests -----------------------------------------------------------------

@MainActor
private func testWindow(_ width: Double, _ height: Double, _ type: NSWindow.Type = NSWindow.self) -> NSWindow {
    let rect = NSRect(x: 0, y: 0, width: width, height: height)
    let window = type.init(contentRect: rect, styleMask: [.titled, .closable, .miniaturizable, .resizable],
                           backing: .buffered, defer: false)
    window.isReleasedWhenClosed = false
    // The wall, as the app's own window has.
    window.contentView = WallView(frame: rect)
    return window
}

@_cdecl("fd_test_window")
public func testWindowMake(_ width: Double, _ height: Double) -> UnsafeMutableRawPointer {
    let window = MainActor.assumeIsolated { testWindow(width, height) }
    return Unmanaged.passRetained(window).toOpaque()
}

/// The layout pass AppKit runs on a window before its next frame on screen.
@_cdecl("fd_test_layout_window")
public func testLayoutWindow(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    MainActor.assumeIsolated { objectAt(pointer, as: NSWindow.self).contentView?.layoutSubtreeIfNeeded() }
}

@_cdecl("fd_test_window_button")
public func testWindowButton(_ pointer: UnsafeMutableRawPointer, _ kind: Int32) -> fd_rect {
    nonisolated(unsafe) let pointer = pointer
    return MainActor.assumeIsolated {
        let window = objectAt(pointer, as: NSWindow.self)
        guard let type = NSWindow.ButtonType(rawValue: UInt(kind)), let button = window.standardWindowButton(type) else {
            return fd_rect(x: 0, y: 0, w: 0, h: 0)
        }
        window.contentView?.layoutSubtreeIfNeeded()
        let r = button.convert(button.bounds, to: nil)
        return fd_rect(x: r.minX, y: window.frame.height - r.minY - r.height, w: r.width, h: r.height)
    }
}

@_cdecl("fd_test_toolbar_items")
public func testToolbarItems(_ pointer: UnsafeMutableRawPointer) -> Int {
    nonisolated(unsafe) let pointer = pointer
    return MainActor.assumeIsolated { objectAt(pointer, as: NSWindow.self).toolbar.map { $0.items.count } ?? -1 }
}

@_cdecl("fd_test_toolbar_style")
public func testToolbarStyle(_ pointer: UnsafeMutableRawPointer) -> Int {
    nonisolated(unsafe) let pointer = pointer
    return MainActor.assumeIsolated { objectAt(pointer, as: NSWindow.self).toolbarStyle.rawValue }
}

@_cdecl("fd_test_titlebar_transparent")
public func testTitlebarTransparent(_ pointer: UnsafeMutableRawPointer) -> Int32 {
    nonisolated(unsafe) let pointer = pointer
    return MainActor.assumeIsolated { objectAt(pointer, as: NSWindow.self).titlebarAppearsTransparent ? 1 : 0 }
}

/// How much of the window's top its title bar and toolbar keep from the content.
@_cdecl("fd_test_content_layout_top")
public func testContentLayoutTop(_ pointer: UnsafeMutableRawPointer) -> Double {
    nonisolated(unsafe) let pointer = pointer
    return MainActor.assumeIsolated {
        let window = objectAt(pointer, as: NSWindow.self)
        return window.frame.height - window.contentLayoutRect.maxY
    }
}

private func setKind(_ overlay: inout fd_overlay, _ name: String) {
    withUnsafeMutableBytes(of: &overlay.kind) { bytes in
        bytes.initializeMemory(as: UInt8.self, repeating: 0)
        let utf8 = Array(name.utf8.prefix(bytes.count - 1))
        bytes.copyBytes(from: utf8)
    }
}

/// What may lie over the window's content at its top: its title bar's container,
/// and every other shown window of the app over it -- in full screen AppKit can
/// move the title bar and the toolbar into a window of their own.
@_cdecl("fd_test_overlays")
public func testOverlays(_ pointer: UnsafeMutableRawPointer, _ out: UnsafeMutablePointer<fd_overlay>, _ n: Int32) -> Int32 {
    nonisolated(unsafe) let pointer = pointer, out = out
    return MainActor.assumeIsolated {
        let window = objectAt(pointer, as: NSWindow.self)
        var count = 0
        let ours = window.frame
        if count < n, let container = window.standardWindowButton(.closeButton)?.superview?.superview {
            let r = container.convert(container.bounds, to: nil)
            var o = fd_overlay()
            setKind(&o, NSStringFromClass(object_getClass(container)!))
            o.r = fd_rect(x: r.minX, y: ours.height - r.minY - r.height, w: r.width, h: r.height)
            o.visible = window.isVisible && !container.isHidden ? 1 : 0
            o.alpha = container.alphaValue
            out[count] = o
            count += 1
        }
        for other in NSApplication.shared.windows where count < n {
            guard other !== window, other.isVisible, other.frame.intersects(ours) else { continue }
            let f = other.frame
            var o = fd_overlay()
            setKind(&o, NSStringFromClass(object_getClass(other)!))
            o.r = fd_rect(x: f.minX - ours.minX, y: ours.maxY - f.maxY, w: f.width, h: f.height)
            o.visible = 1
            o.alpha = other.alphaValue
            out[count] = o
            count += 1
        }
        return Int32(count)
    }
}

/// Whether a click at (x, y) from the window's top left lands on view or inside
/// it, hit-tested the way the window routes a mouse down: from the view that
/// holds the content view and the title bar.
@_cdecl("fd_test_window_hit_within")
public func testWindowHitWithin(_ pointer: UnsafeMutableRawPointer, _ x: Double, _ y: Double,
                                _ view: UnsafeMutableRawPointer) -> Int32 {
    nonisolated(unsafe) let pointer = pointer, view = view
    return MainActor.assumeIsolated {
        let window = objectAt(pointer, as: NSWindow.self)
        guard let theme = window.contentView?.superview else { return 0 }
        window.contentView?.layoutSubtreeIfNeeded()
        let hit = theme.hitTest(NSPoint(x: x, y: window.frame.height - y))
        return hit?.isDescendant(of: objectAt(view, as: NSView.self)) == true ? 1 : 0
    }
}

// A window that counts what the band asks of it instead of doing it: a real drag
// or zoom would run AppKit's loop or animate a window never on screen.
nonisolated(unsafe) private var windowCalls = [Int32](repeating: 0, count: 4)  // drag, zoom, fill, minimize
nonisolated(unsafe) private var windowInFullScreen = false

@objc(FleetdeckCountingWindow)
final class CountingWindow: NSWindow {
    override func performDrag(with event: NSEvent) { windowCalls[0] += 1 }
    override func zoom(_ sender: Any?) { windowCalls[1] += 1 }
    override func miniaturize(_ sender: Any?) { windowCalls[3] += 1 }
    @objc func countFill(_ sender: Any?) { windowCalls[2] += 1 }

    override var styleMask: NSWindow.StyleMask {
        get { windowInFullScreen ? super.styleMask.union(.fullScreen) : super.styleMask }
        set { super.styleMask = newValue }
    }

    // Only where the system has Fill: elsewhere Fill is a zoom.
    static let addFill: Void = {
        guard class_getInstanceMethod(NSWindow.self, zoomFill) != nil,
              let method = class_getInstanceMethod(CountingWindow.self, #selector(countFill(_:))) else { return }
        class_addMethod(CountingWindow.self, zoomFill, method_getImplementation(method), method_getTypeEncoding(method))
    }()
}

@_cdecl("fd_test_counting_window")
public func testCountingWindow(_ width: Double, _ height: Double) -> UnsafeMutableRawPointer {
    let window = MainActor.assumeIsolated {
        _ = CountingWindow.addFill
        return testWindow(width, height, CountingWindow.self)
    }
    return Unmanaged.passRetained(window).toOpaque()
}

@_cdecl("fd_test_window_calls")
public func testWindowCalls(_ kind: Int32) -> Int32 { windowCalls[Int(kind)] }

@_cdecl("fd_test_reset_window_calls")
public func testResetWindowCalls() { windowCalls = [0, 0, 0, 0] }

@_cdecl("fd_test_set_full_screen")
public func testSetFullScreen(_ on: Int32) { windowInFullScreen = on != 0 }

/// NULL reads the system's setting again.
@_cdecl("fd_test_set_double_click_action")
public func testSetDoubleClickAction(_ action: UnsafePointer<CChar>?) {
    doubleClickOverride = action.map { String(cString: $0) }
}

@_cdecl("fd_test_has_fill")
public func testHasFill() -> Int32 { class_getInstanceMethod(NSWindow.self, zoomFill) != nil ? 1 : 0 }

@_cdecl("fd_test_band")
public func testBand(_ pointer: UnsafeMutableRawPointer) -> UnsafeMutableRawPointer? {
    nonisolated(unsafe) let pointer = pointer
    return mainPointer { frame(pointer).band }
}

/// A press with clickCount clicks at the middle of the band, sent as AppKit sends
/// one: to the view a hit test at that point finds.
@_cdecl("fd_test_press_band")
public func testPressBand(_ pointer: UnsafeMutableRawPointer, _ clickCount: Int) {
    nonisolated(unsafe) let pointer = pointer
    MainActor.assumeIsolated {
        let f = frame(pointer)
        let b = f.band.frame
        let inRoot = NSPoint(x: b.width / 2, y: b.height / 2)
        let inWindow = f.root.convert(inRoot, to: nil)
        guard let event = NSEvent.mouseEvent(with: .leftMouseDown, location: inWindow, modifierFlags: [], timestamp: 0,
                                             windowNumber: f.root.window?.windowNumber ?? 0, context: nil,
                                             eventNumber: 0, clickCount: clickCount, pressure: 1) else { return }
        let p = f.root.superview.map { f.root.convert(inRoot, to: $0) } ?? inRoot
        f.root.hitTest(p)?.mouseDown(with: event)
    }
}

/// A plain view put into parent at r, standing in for what a surface or a capsule puts there.
@_cdecl("fd_test_add_subview")
public func testAddSubview(_ parent: UnsafeMutableRawPointer, _ r: fd_rect) -> UnsafeMutableRawPointer {
    nonisolated(unsafe) let parent = parent
    return mainPointer {
        let view = NSView(frame: nsRect(r))
        objectAt(parent, as: NSView.self).addSubview(view)
        return view
    }!
}

@_cdecl("fd_test_window_frame")
public func testWindowFrame(_ pointer: UnsafeMutableRawPointer) -> fd_rect {
    nonisolated(unsafe) let pointer = pointer
    return MainActor.assumeIsolated { fdRect(objectAt(pointer, as: NSWindow.self).frame) }
}

@_cdecl("fd_test_panel")
public func testPanel(_ pointer: UnsafeMutableRawPointer, _ side: Int32) -> UnsafeMutableRawPointer? {
    nonisolated(unsafe) let pointer = pointer
    return mainPointer { frame(pointer).wrappers[Int(side)] }
}

@_cdecl("fd_test_root")
public func testRoot(_ pointer: UnsafeMutableRawPointer) -> UnsafeMutableRawPointer? {
    nonisolated(unsafe) let pointer = pointer
    return mainPointer { frame(pointer).root }
}

private let className = ReturnedString()

/// -class, which answers the class the view was made as, not AppKit's KVO subclass.
@_cdecl("fd_test_class_name")
public func testClassName(_ view: UnsafeMutableRawPointer?) -> UnsafePointer<CChar> {
    guard let view else { return className.hand("") }
    nonisolated(unsafe) let pointer = view
    let name = MainActor.assumeIsolated { NSStringFromClass(type(of: objectAt(pointer, as: NSObject.self))) }
    return className.hand(name)
}

@_cdecl("fd_test_glass_style")
public func testGlassStyle(_ view: UnsafeMutableRawPointer) -> Int {
    nonisolated(unsafe) let view = view
    return MainActor.assumeIsolated { (objectAt(view, as: NSView.self) as? NSGlassEffectView)?.style.rawValue ?? 0 }
}

@_cdecl("fd_test_corner_radius")
public func testCornerRadius(_ view: UnsafeMutableRawPointer) -> Double {
    nonisolated(unsafe) let view = view
    return MainActor.assumeIsolated {
        let v = objectAt(view, as: NSView.self)
        if isGlass(v), let glass = v as? NSGlassEffectView { return Double(glass.cornerRadius) }
        return Double(v.layer?.cornerRadius ?? 0)
    }
}

@_cdecl("fd_test_blending_mode")
public func testBlendingMode(_ view: UnsafeMutableRawPointer) -> Int {
    nonisolated(unsafe) let view = view
    return MainActor.assumeIsolated { (objectAt(view, as: NSView.self) as? NSVisualEffectView)?.blendingMode.rawValue ?? 0 }
}

@_cdecl("fd_test_material")
public func testMaterial(_ view: UnsafeMutableRawPointer) -> Int {
    nonisolated(unsafe) let view = view
    return MainActor.assumeIsolated { (objectAt(view, as: NSView.self) as? NSVisualEffectView)?.material.rawValue ?? 0 }
}

@_cdecl("fd_test_subview_index")
public func testSubviewIndex(_ parent: UnsafeMutableRawPointer, _ child: UnsafeMutableRawPointer) -> Int32 {
    nonisolated(unsafe) let parent = parent, child = child
    return MainActor.assumeIsolated {
        let target = objectAt(child, as: NSView.self)
        return Int32(objectAt(parent, as: NSView.self).subviews.firstIndex { $0 === target } ?? -1)
    }
}

@_cdecl("fd_test_frame_of")
public func testFrameOf(_ view: UnsafeMutableRawPointer) -> fd_rect {
    nonisolated(unsafe) let view = view
    return MainActor.assumeIsolated { fdRect(objectAt(view, as: NSView.self).frame) }
}

@_cdecl("fd_test_strip")
public func testStrip(_ pointer: UnsafeMutableRawPointer, _ side: Int32) -> UnsafeMutableRawPointer? {
    nonisolated(unsafe) let pointer = pointer
    return mainPointer { frame(pointer).strips[Int(side)] }
}

@_cdecl("fd_test_is_hidden")
public func testIsHidden(_ view: UnsafeMutableRawPointer) -> Int32 {
    nonisolated(unsafe) let view = view
    return MainActor.assumeIsolated { objectAt(view, as: NSView.self).isHidden ? 1 : 0 }
}

/// A press, a drag or a release at x in the window, sent to view as AppKit sends
/// one: through the view's own mouse methods.
@_cdecl("fd_test_mouse")
public func testMouse(_ view: UnsafeMutableRawPointer, _ phase: Int32, _ x: Double) {
    nonisolated(unsafe) let view = view
    MainActor.assumeIsolated {
        let v = objectAt(view, as: NSView.self)
        let types: [NSEvent.EventType] = [.leftMouseDown, .leftMouseDragged, .leftMouseUp]
        guard let event = NSEvent.mouseEvent(with: types[Int(phase)], location: NSPoint(x: x, y: 100), modifierFlags: [],
                                             timestamp: 0, windowNumber: v.window?.windowNumber ?? 0, context: nil,
                                             eventNumber: 0, clickCount: 1, pressure: 1) else { return }
        switch phase {
        case 0: v.mouseDown(with: event)
        case 1: v.mouseDragged(with: event)
        default: v.mouseUp(with: event)
        }
    }
}

@MainActor
private func hit(_ f: Frame, _ x: Double, _ y: Double) -> NSView? {
    var p = NSPoint(x: x, y: y)
    if let superview = f.root.superview { p = f.root.convert(p, to: superview) }
    return f.root.hitTest(p)
}

/// Whether a click at (x, y), in the frame's coordinates from the top left, lands on view or inside it.
@_cdecl("fd_test_hit_within")
public func testHitWithin(_ pointer: UnsafeMutableRawPointer, _ x: Double, _ y: Double,
                          _ view: UnsafeMutableRawPointer) -> Int32 {
    nonisolated(unsafe) let pointer = pointer, view = view
    return MainActor.assumeIsolated {
        hit(frame(pointer), x, y)?.isDescendant(of: objectAt(view, as: NSView.self)) == true ? 1 : 0
    }
}

private let hitChain = ReturnedString()

/// What a click at (x, y) lands on, and the views above it up to the root, as
/// class names: "FleetdeckWall".
@_cdecl("fd_test_hit_chain")
public func testHitChain(_ pointer: UnsafeMutableRawPointer, _ x: Double, _ y: Double) -> UnsafePointer<CChar> {
    nonisolated(unsafe) let pointer = pointer
    let chain = MainActor.assumeIsolated { () -> String in
        let f = frame(pointer)
        guard var v = hit(f, x, y) else { return "nothing" }
        var names: [String] = []
        while v !== f.root {
            names.append(NSStringFromClass(type(of: v)))
            guard let up = v.superview else { break }
            v = up
        }
        return names.joined(separator: " < ")
    }
    return hitChain.hand(chain)
}

@_cdecl("fd_test_passes_through")
public func testPassesThrough(_ view: UnsafeMutableRawPointer) -> Int32 {
    nonisolated(unsafe) let view = view
    return MainActor.assumeIsolated {
        let v = objectAt(view, as: NSView.self)
        return v.hitTest(NSPoint(x: v.frame.midX, y: v.frame.midY)) == nil ? 1 : 0
    }
}
