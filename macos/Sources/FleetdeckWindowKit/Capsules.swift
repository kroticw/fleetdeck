import AppKit
import FleetdeckGoExports

// The bar across the window's top: the brand, the fleet with its menu, the
// limits, the update, the counters and the theme, as system controls in glass,
// drawn from the board's model (capsulemodel.go), behind the C interface of
// cmd/fleetdeck-window/capsules_darwin.h. Go calls every entry point on the
// main thread.
//
// The row is one NSGlassEffectContainerView across the bar, so the glass of
// neighbouring capsules merges (spec 5.1). It passes a click on wherever no
// capsule is under the pointer: the gaps are the band the window is dragged by.
//
// A row too narrow for every part hides the counters, and never lets two parts
// overlap. The row's narrowest form is its minimum, which the window keeps room
// for.

// --- what the last draw made -----------------------------------------------------

private let tagFleet = 1, tagLimits = 2, tagUpdate = 3, tagTheme = 4, tagSettings = 5
// Menu items: a fleet's index, or one of these.
private let itemAll = -1, itemAdd = -2, itemSources = -3

private let maxLimits = 8, maxCounters = 4, maxFleets = 32

// The parts and their controls, for placing them as the row's width changes and
// for the tests to read. Every capsule is the row's subview, so a cleared row
// takes them all and they are forgotten here.
@MainActor private var rowDrawn: CapsuleRow?
@MainActor private var brandView: NSView?, fleetCapsule: NSView?, limitsCapsule: NSView?
@MainActor private var updateCapsule: NSView?, themeCapsule: NSView?
@MainActor private var counterViews: [NSView] = []
@MainActor private var brandIconDrawn: NSImageView?, brandNameDrawn: NSTextField?, brandVersionDrawn: NSTextField?
@MainActor private var fleetDotDrawn: NSTextField?, fleetNameDrawn: NSTextField?, fleetOpenerDrawn: NSButton?
@MainActor private var limitsLabelDrawn: NSTextField?, busyNameDrawn: NSTextField?, busyTextDrawn: NSTextField?
@MainActor private var limitsOpenerDrawn: NSButton?
@MainActor private var dotsDrawn: [NSTextField] = []
@MainActor private var updateTextDrawn: NSTextField?, updateButtonDrawn: NSButton?
@MainActor private var counterTextsDrawn: [NSTextField] = [], counterDotsDrawn: [NSTextField] = []
@MainActor private var themeDrawn: NSSegmentedControl?
// The fleet's menu, built at each press from what the last draw had; kept
// across a clear, as the C version's were.
@MainActor private var fleetNamesDrawn: [String] = [], fleetWaitingDrawn: [Int] = [], fleetCurrentDrawn: [Bool] = []
@MainActor private var fleetAllDrawn = "", fleetAddDrawn = ""
// capsulesDrawn: how many parts the row shows.
@MainActor private var capsulesDrawn = 0

private func press(_ action: String) {
    action.withCString { fleetdeckCapsulePressed(UnsafeMutablePointer(mutating: $0)) }
}

private func text(_ p: UnsafePointer<CChar>?) -> String { p.map { String(cString: $0) } ?? "" }

// --- the row: a container that lets clicks through its gaps ---------------------

@objc(FleetdeckCapsuleRow)
private final class CapsuleRow: NSGlassEffectContainerView {
    override func hitTest(_ point: NSPoint) -> NSView? {
        let hit = super.hitTest(point)
        if hit === self { return nil }
        if let content = contentView, hit === content { return nil }
        return hit
    }

    // A window resized lays the frame out again without drawing the capsules
    // again: the row follows its width here.
    //
    // The capsules are placed only here, and none follows the row by
    // autoresizing: the glass container sizes its content view later, in the
    // window's layout pass. In v0.10.1 the theme and the limits kept to the row's
    // right edge by autoresizing: laid out wider on entering full screen, they
    // were placed for the new width here, then moved by the difference again when
    // the content view caught up, and lay over the sessions panel.
    override func setFrameSize(_ newSize: NSSize) {
        super.setFrameSize(newSize)
        if self === rowDrawn { placeCapsules(newSize.width) }
    }
}

// --- presses -------------------------------------------------------------------

private let themeChoices = ["light", "system", "dark"]

// The limits capsule's menu as the last draw built it, or nil for a page that
// sent none; kept while the row is.
@MainActor private var limitsMenuDrawn: NSMenu?

// The limits press opens the capsule's system menu under it, over every panel:
// the page's popover lay in the board's web view, under the orchestrator panel
// (T-226). A page that sent no menu gets the press with where the capsule is,
// "limits:<left>,<bottom>", in points from the window content's top left.
@MainActor
private func pressLimits() {
    if let menu = limitsMenuDrawn, let capsule = limitsCapsule {
        showMenuUnder(menu, capsule)
        return
    }
    guard let capsule = limitsCapsule, let window = capsule.window else {
        press("limits")
        return
    }
    let r = capsule.convert(capsule.bounds, to: nil)
    let height = window.contentView?.bounds.height ?? 0
    press(String(format: "limits:%g,%g", r.origin.x, height - r.origin.y))
}

@MainActor
private func menuPicked(_ item: NSMenuItem) {
    let tag = item.tag
    if tag == itemAll {
        press("fleets")
    } else if tag == itemAdd {
        press("newFleet")
    } else if tag == itemSources {
        press("limitSources")
    } else if tag >= 0 && tag < fleetNamesDrawn.count {
        press("fleet:" + fleetNamesDrawn[tag])
    }
}

@objc(FleetdeckCapsuleTarget)
@MainActor
private final class CapsuleTarget: NSObject {
    static let shared = CapsuleTarget()

    @objc func pressed(_ sender: NSControl) {
        switch sender.tag {
        case tagFleet: showFleetMenu()
        case tagLimits: pressLimits()
        case tagUpdate: press("update")
        case tagSettings: press("settings")
        case tagTheme:
            let i = (sender as? NSSegmentedControl)?.selectedSegment ?? -1
            if i >= 0 && i < 3 { press("theme:" + themeChoices[i]) }
        default: break
        }
    }

    @objc func picked(_ item: NSMenuItem) { menuPicked(item) }
}

// --- the fleet's menu ------------------------------------------------------------

// The tests keep the menu instead of showing it: a shown menu runs its own loop
// until it is dismissed.
@MainActor private var captureMenus = false
@MainActor private var menuCaptured: NSMenu?, menuCapturedUnder: NSView?
@MainActor private var menuCapturedAt = NSPoint.zero

@MainActor
private func menuItem(_ title: String, _ tag: Int) -> NSMenuItem {
    let item = NSMenuItem(title: title, action: #selector(CapsuleTarget.picked(_:)), keyEquivalent: "")
    item.target = CapsuleTarget.shared
    item.tag = tag
    return item
}

// Every fleet, the one shown checked and the waiting ones with their count as
// the item's badge (macOS 14) or in its title before it; then All and Add.
@MainActor
private func fleetMenu() -> NSMenu {
    let menu = NSMenu(title: "")
    menu.autoenablesItems = false
    for i in fleetNamesDrawn.indices {
        let item = menuItem(fleetNamesDrawn[i], i)
        item.state = fleetCurrentDrawn[i] ? .on : .off
        if fleetWaitingDrawn[i] > 0 { item.badge = NSMenuItemBadge(count: fleetWaitingDrawn[i]) }
        menu.addItem(item)
    }
    menu.addItem(.separator())
    menu.addItem(menuItem(fleetAllDrawn, itemAll))
    menu.addItem(menuItem(fleetAddDrawn, itemAdd))
    return menu
}

// A menu opens under its capsule, its left edge on the capsule's: in 1.8.0 the
// page's menus opened at the right of their buttons.
@MainActor
private func showMenuUnder(_ menu: NSMenu, _ under: NSView) {
    let b = under.bounds
    let at = NSPoint(x: 0, y: under.isFlipped ? b.height + 6 : -6)
    if captureMenus {
        menuCaptured = menu
        menuCapturedUnder = under
        menuCapturedAt = under.convert(at, to: nil)
        return
    }
    menu.popUp(positioning: nil, at: at, in: under)
}

@MainActor
private func showFleetMenu() {
    guard let fleetCapsule else { return }
    showMenuUnder(fleetMenu(), fleetCapsule)
}

// --- capsules ------------------------------------------------------------------

private let capsuleHeight: CGFloat = 32, capsulePadding: CGFloat = 12, capsuleGap: CGFloat = 8
private let pillHeight: CGFloat = 24, pillPadding: CGFloat = 10
// The bar's right margin past the row (geometry.go panelMargin).
private let rowRightMargin: CGFloat = 10

// A view holding content, as wide as content fits plus padding on either side,
// height tall, content centred in it.
@MainActor
private func holderFor(_ content: NSView, _ padding: CGFloat, _ height: CGFloat) -> NSView {
    let fit = content.fittingSize
    let holder = NSView(frame: NSRect(x: 0, y: 0, width: fit.width + 2 * padding, height: height))
    content.frame = NSRect(x: padding, y: (height - fit.height) / 2, width: fit.width, height: fit.height)
    holder.addSubview(content)
    return holder
}

/// colour resolved in the app's appearance, as the capsule's controls are drawn.
@MainActor
private func setBackground(_ layer: CALayer?, _ colour: NSColor) {
    NSApplication.shared.effectiveAppearance.performAsCurrentDrawingAppearance {
        layer?.backgroundColor = colour.cgColor
    }
}

// A capsule of the row's material around content, width fitted to it with
// padding on either side. The row places it (placeCapsules); it never moves by
// autoresizing.
@MainActor
private func capsule(_ mode: String, _ content: NSView, _ padding: CGFloat) -> NSView {
    let holder = holderFor(content, padding, capsuleHeight)
    let frame = holder.frame
    if mode == "glass", NSClassFromString("NSGlassEffectView") != nil {
        // The control is the glass's content: only NSGlassEffectView's
        // contentView is drawn inside the glass. In v0.10.0 the control lay
        // beside the glass in a plain view, and the row's
        // NSGlassEffectContainerView, which draws its glass in a view above its
        // own content, drew the glass over the labels.
        let glass = NSGlassEffectView(frame: frame)
        glass.style = .regular
        glass.cornerRadius = capsuleHeight / 2
        holder.autoresizingMask = [.width, .height]
        glass.contentView = holder
        return glass
    }
    let wrapper: NSView
    if mode == "opaque" {
        wrapper = NSView(frame: frame)
    } else {
        let effect = NSVisualEffectView(frame: frame)
        effect.blendingMode = .withinWindow
        effect.material = .popover
        effect.state = .active
        wrapper = effect
    }
    wrapper.wantsLayer = true
    wrapper.layer?.cornerRadius = capsuleHeight / 2
    if mode == "opaque" {
        // Resolved in the app's appearance, as the capsule's controls are drawn:
        // a CGColor taken outside it is resolved in the system's, and was white
        // under white text with the app dark and the system light (runs
        // 34863293838 and 34864709919).
        setBackground(wrapper.layer, .controlBackgroundColor)
    }
    wrapper.addSubview(holder)
    return wrapper
}

@MainActor
private func button(_ title: String, _ tag: Int) -> NSButton {
    let b = NSButton(title: title, target: CapsuleTarget.shared, action: #selector(CapsuleTarget.pressed(_:)))
    b.isBordered = false
    b.tag = tag
    return b
}

private let contentViewSelector = NSSelectorFromString("contentView")

/// What a capsule holds: a glass's content view, else its first subview.
@MainActor
private func contentOf(_ wrapper: NSView) -> NSView? {
    if wrapper.responds(to: contentViewSelector) { return wrapper.value(forKey: "contentView") as? NSView }
    return wrapper.subviews.first
}

// A capsule that is one control from anywhere on it: a transparent button over
// the whole capsule, its content drawn underneath. What it says to a pointer and
// to VoiceOver is description.
@MainActor
private func coverWithOpener(_ wrapper: NSView, _ tag: Int, _ description: String) -> NSButton {
    let opener = button("", tag)
    opener.isTransparent = true
    opener.toolTip = description
    opener.setAccessibilityLabel(description)
    guard let holder = contentOf(wrapper) else { return opener }
    opener.frame = holder.bounds
    opener.autoresizingMask = [.width, .height]
    holder.addSubview(opener)
    return opener
}

@MainActor
private func label(_ text: String) -> NSTextField { NSTextField(labelWithString: text) }

private func systemFont(_ size: CGFloat, _ weight: CGFloat) -> NSFont {
    NSFont.systemFont(ofSize: size, weight: NSFont.Weight(rawValue: weight))
}

private func monoFont(_ size: CGFloat) -> NSFont { NSFont.monospacedSystemFont(ofSize: size, weight: .regular) }

// A label in font, coloured colour when there is one.
@MainActor
private func styled(_ text: String, _ font: NSFont?, _ colour: NSColor?) -> NSTextField {
    let l = label(text)
    if let font { l.font = font }
    if let colour { l.textColor = colour }
    return l
}

@MainActor
private func row(_ views: [NSView], _ spacing: CGFloat) -> NSStackView {
    let stack = NSStackView(views: views)
    stack.orientation = .horizontal
    stack.spacing = spacing
    return stack
}

// rgb is three components (0..1), or -1 first for no colour.
private func srgba(_ rgb: UnsafePointer<Double>?, _ alpha: CGFloat) -> NSColor? {
    guard let rgb, rgb[0] >= 0 else { return nil }
    return NSColor(srgbRed: rgb[0], green: rgb[1], blue: rgb[2], alpha: alpha)
}

private func srgb(_ rgb: UnsafePointer<Double>?) -> NSColor? { srgba(rgb, 1) }

@MainActor
private func widthOf(_ view: NSView?) -> CGFloat { view?.frame.width ?? 0 }

@MainActor
private func put(_ view: NSView?, _ x: CGFloat, _ shown: Bool) {
    guard let view else { return }
    view.setFrameOrigin(NSPoint(x: x, y: view.frame.origin.y))
    view.isHidden = !shown
    if shown { capsulesDrawn += 1 }
}

// The width of views side by side with the row's gaps between; nil ones take
// no room.
@MainActor
private func groupWidth(_ views: [NSView?]) -> CGFloat {
    let shown = views.compactMap { $0 }
    return shown.map(widthOf).reduce(0, +) + CGFloat(max(shown.count - 1, 0)) * capsuleGap
}

@MainActor
private func leftWidth() -> CGFloat { groupWidth([brandView, fleetCapsule, limitsCapsule, updateCapsule]) }

private func groupsWidth(_ left: CGFloat, _ right: CGFloat) -> CGFloat {
    left + (left > 0 && right > 0 ? capsuleGap : 0) + right
}

// placeCapsules lays the row out in rowWidth: the brand, the fleet, the limits
// and the update from the left edge; the theme at the right edge and the
// counters before it. A row with no room for the counters hides them; that is
// its minimum, and what is left when even it does not fit.
@MainActor
private func placeCapsules(_ rowWidth: CGFloat) {
    guard rowDrawn != nil else { return }
    // The row's width is the frame's arithmetic in floating point: a row laid
    // out at exactly a form's width still fits it.
    let slack: CGFloat = 0.01
    let counters = groupsWidth(leftWidth(), groupWidth(counterViews + [themeCapsule])) <= rowWidth + slack

    capsulesDrawn = 0
    var x: CGFloat = 0
    for view in [brandView, fleetCapsule, limitsCapsule, updateCapsule] {
        guard let view else { continue }
        put(view, x, true)
        x += widthOf(view) + capsuleGap
    }
    var edge = rowWidth
    if let themeCapsule {
        edge -= widthOf(themeCapsule)
        put(themeCapsule, edge, true)
        edge -= capsuleGap
    }
    for view in counterViews.reversed() {
        if !counters {
            put(view, 0, false)
            continue
        }
        edge -= widthOf(view)
        put(view, edge, true)
        edge -= capsuleGap
    }
}

// --- the app's appearance -------------------------------------------------------

// Every capsule takes the theme chosen in fleetdeck, whatever the system's: its
// controls inherit the app's appearance, and an opaque capsule's background is
// resolved in it. On the macOS 26 stand with real glass (run 34868250061) a
// capsule's glass took its tint from the board under it, so controls drawn in
// the system's mode were dark on dark glass or light on light.
private func appearanceName(_ appearance: NSAppearance?) -> String { appearance?.name.rawValue ?? "" }

@MainActor
private func setMinContentWidth(_ window: NSWindow?, _ width: CGFloat) {
    guard let window else { return }
    window.contentMinSize = NSSize(width: width, height: window.contentMinSize.height)
}

// A window narrower than its minimum grows to it, as one a person drags is
// stopped there: at once, its left edge where it is, no wider than its screen's
// visible frame. A screen narrower than the minimum leaves the row overlapping.
@MainActor
private func growToMinContentWidth(_ window: NSWindow?, _ width: CGFloat) {
    guard let window else { return }
    if window.styleMask.contains(.fullScreen) { return }  // the screen's width
    let content = window.contentView?.bounds.width ?? 0
    if content >= width { return }
    var frame = window.frame
    var wider = frame.width + width - content
    if let screen = window.screen ?? NSScreen.main { wider = min(wider, screen.visibleFrame.width) }
    if wider <= frame.width { return }
    frame.size.width = wider
    window.setFrame(frame, display: true)
}

@MainActor
private func clear(_ container: NSView) {
    for view in container.subviews { view.removeFromSuperview() }
    rowDrawn = nil
    brandView = nil; fleetCapsule = nil; limitsCapsule = nil; updateCapsule = nil; themeCapsule = nil
    limitsMenuDrawn = nil
    brandIconDrawn = nil; brandNameDrawn = nil; brandVersionDrawn = nil
    fleetDotDrawn = nil; fleetNameDrawn = nil; fleetOpenerDrawn = nil
    limitsLabelDrawn = nil; busyNameDrawn = nil; busyTextDrawn = nil; limitsOpenerDrawn = nil
    updateTextDrawn = nil; updateButtonDrawn = nil; themeDrawn = nil
    dotsDrawn = []
    counterViews = []; counterTextsDrawn = []; counterDotsDrawn = []
    capsulesDrawn = 0
    // No row, nothing for the window to keep room for.
    setMinContentWidth(container.window, 0)
}

@_cdecl("fd_capsules_clear")
public func capsulesClear(_ container: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let container = container
    autoreleasepool {
        MainActor.assumeIsolated { clear(Unmanaged<NSView>.fromOpaque(container).takeUnretainedValue()) }
    }
}

// --- the parts -----------------------------------------------------------------

// The app's icon, its name and its version: no capsule, as the page drew it.
@MainActor
private func drawBrand(_ bar: fd_bar) -> NSView {
    var views: [NSView] = []
    if let icon = NSApplication.shared.applicationIconImage {
        let image = NSImageView(image: icon)
        image.imageScaling = .scaleProportionallyUpOrDown
        image.translatesAutoresizingMaskIntoConstraints = false
        brandIconDrawn = image
        views.append(image)
    }
    let name = styled(text(bar.brandName), systemFont(14, 0.3), nil)
    brandNameDrawn = name
    views.append(name)
    let version = styled(text(bar.brandVersion), monoFont(11), .tertiaryLabelColor)
    brandVersionDrawn = version
    views.append(version)
    let content = row(views, 8)
    if let icon = brandIconDrawn {
        icon.widthAnchor.constraint(equalToConstant: 24).isActive = true
        icon.heightAnchor.constraint(equalToConstant: 24).isActive = true
    }
    return holderFor(content, 4, capsuleHeight)
}

@MainActor
private func drawFleet(_ bar: fd_bar) -> NSView {
    let dot = styled("■", systemFont(9, 0), srgb(bar.accentRGB))
    let name = label(text(bar.fleetName))
    fleetDotDrawn = dot
    fleetNameDrawn = name
    let c = capsule(text(bar.mode), row([dot, name, label("▾")], 7), capsulePadding)
    fleetOpenerDrawn = coverWithOpener(c, tagFleet, text(bar.fleetLabel))
    let count = max(0, min(Int(bar.fleetCount), maxFleets))
    fleetNamesDrawn = (0..<count).map { text(bar.fleetNames[$0]) }
    fleetWaitingDrawn = (0..<count).map { Int(bar.fleetWaiting[$0]) }
    fleetCurrentDrawn = (0..<count).map { bar.fleetCurrent[$0] != 0 }
    fleetAllDrawn = text(bar.fleetAll)
    fleetAddDrawn = text(bar.fleetAdd)
    return c
}

// The limits' word, a dot per limit in its level's colour -- a level indicator
// drew nothing on glass -- and the busiest one's name and number in its colour.
// The whole capsule opens the limits menu.
@MainActor
private func drawLimits(_ bar: fd_bar) -> NSView? {
    let count = max(0, min(Int(bar.limitCount), maxLimits))
    if count == 0 { return nil }
    dotsDrawn = (0..<count).map { styled("●", systemFont(8, 0), srgb(bar.limitRGB + 3 * $0)) }
    let limitsLabel = styled(text(bar.limitsLabel), nil, .secondaryLabelColor)
    let busyName = label(text(bar.busyName))
    let busyText = styled(text(bar.busyText), monoFont(11.5), srgb(bar.busyRGB))
    limitsLabelDrawn = limitsLabel
    busyNameDrawn = busyName
    busyTextDrawn = busyText
    let c = capsule(text(bar.mode), row([limitsLabel, row(dotsDrawn, 3), busyName, busyText, label("▾")], 7),
                    capsulePadding)
    limitsOpenerDrawn = coverWithOpener(c, tagLimits, text(bar.limitsTooltip))
    return c
}

// --- the limits menu -------------------------------------------------------------

private let menuWidth: CGFloat = 320

// A label at r in a menu item's view, cut at its end; right aligned when asked.
@MainActor
@discardableResult
private func textAt(_ view: NSView, _ text: String, _ font: NSFont?, _ colour: NSColor?, _ r: NSRect,
                    right: Bool = false) -> NSTextField {
    let l = styled(text, font, colour)
    l.lineBreakMode = .byTruncatingTail
    if right { l.alignment = .right }
    l.frame = r
    view.addSubview(l)
    return l
}

// A plain view's layer filled with colour, resolved in the app's appearance as
// an opaque capsule's background is.
@MainActor
private func filled(_ view: NSView, _ r: NSRect, _ colour: NSColor) {
    let v = NSView(frame: r)
    v.wantsLayer = true
    v.layer?.cornerRadius = r.height / 2
    setBackground(v.layer, colour)
    view.addSubview(v)
}

// An item drawn as view.
@MainActor
private func addViewItem(_ menu: NSMenu, _ view: NSView) {
    let item = NSMenuItem(title: "", action: nil, keyEquivalent: "")
    item.view = view
    menu.addItem(item)
}

// The page's limits table as a system menu: its head, every model with a row
// per window -- its title, a bar in its colour, when it resets, its number --
// then when each last spoke and the way to the limits' sources.
@MainActor
private func limitsMenu(_ bar: fd_bar) -> NSMenu {
    let menu = NSMenu(title: "")
    menu.autoenablesItems = false
    menu.minimumWidth = menuWidth

    let head = NSView(frame: NSRect(x: 0, y: 0, width: menuWidth, height: 28))
    textAt(head, text(bar.menuTitle), systemFont(13, 0.3), nil, NSRect(x: 14, y: 5, width: 150, height: 18))
    textAt(head, text(bar.menuNote), systemFont(11, 0), .tertiaryLabelColor,
           NSRect(x: menuWidth - 164, y: 6, width: 150, height: 16), right: true)
    addViewItem(menu, head)

    for m in 0..<Int(bar.menuModelCount) {
        let model = NSView(frame: NSRect(x: 0, y: 0, width: menuWidth, height: 26))
        textAt(model, "●", systemFont(9, 0), srgb(bar.menuModelRGB + 3 * m), NSRect(x: 14, y: 5, width: 12, height: 14))
        let name = textAt(model, text(bar.menuModelNames[m]), systemFont(13, 0.3), nil,
                          NSRect(x: 28, y: 4, width: 120, height: 18))
        let nameWidth = min(name.fittingSize.width, 120)
        name.frame = NSRect(x: 28, y: 4, width: nameWidth, height: 18)
        textAt(model, text(bar.menuModelKinds[m]), systemFont(11, 0), .secondaryLabelColor,
               NSRect(x: 36 + nameWidth, y: 5, width: menuWidth - 50 - nameWidth, height: 16))
        addViewItem(menu, model)

        for r in 0..<Int(bar.menuRowCount) where Int(bar.menuRowModel[r]) == m {
            let line = NSView(frame: NSRect(x: 0, y: 0, width: menuWidth, height: 38))
            let colour = srgb(bar.menuRowRGB + 3 * r)
            textAt(line, text(bar.menuRowTitles[r]), systemFont(12, 0), .secondaryLabelColor,
                   NSRect(x: 28, y: 12, width: 76, height: 16))
            var pct = bar.menuRowPct[r]
            if pct >= 0 {
                pct = min(pct, 100)
                filled(line, NSRect(x: 108, y: 22, width: 150, height: 4), .quaternaryLabelColor)
                if pct > 0, let colour { filled(line, NSRect(x: 108, y: 22, width: 150 * pct / 100, height: 4), colour) }
            }
            textAt(line, text(bar.menuRowNotes[r]), systemFont(10, 0), .tertiaryLabelColor,
                   NSRect(x: 108, y: 4, width: 150, height: 14))
            textAt(line, text(bar.menuRowTexts[r]), monoFont(12), colour,
                   NSRect(x: menuWidth - 62, y: 12, width: 48, height: 16), right: true)
            addViewItem(menu, line)
        }
    }

    menu.addItem(.separator())
    let updated = text(bar.menuUpdated)
    if !updated.isEmpty {
        let foot = NSView(frame: NSRect(x: 0, y: 0, width: menuWidth, height: 22))
        textAt(foot, updated, systemFont(10.5, 0), .tertiaryLabelColor, NSRect(x: 14, y: 4, width: menuWidth - 28, height: 14))
        addViewItem(menu, foot)
    }
    menu.addItem(menuItem(text(bar.menuSources), itemSources))
    return menu
}

@MainActor
private func drawUpdate(_ bar: fd_bar) -> NSView? {
    let updateText = text(bar.updateText)
    if updateText.isEmpty { return nil }
    let textView = label(updateText)
    let action = NSButton(title: text(bar.updateAction), target: CapsuleTarget.shared,
                          action: #selector(CapsuleTarget.pressed(_:)))
    action.tag = tagUpdate
    action.controlSize = .small
    let accent = srgb(bar.accentRGB)
    if let accent { action.bezelColor = accent }
    updateTextDrawn = textView
    updateButtonDrawn = action
    return capsule(text(bar.mode), row([styled("●", systemFont(7, 0), accent), textView, action], 7), capsulePadding)
}

// A counter: no glass, its colour's tint under its dot and text, as the page's
// pills.
@MainActor
private func drawCounter(_ bar: fd_bar, _ i: Int) -> NSView {
    let rgb = bar.counterRGB + 3 * i
    let dot = styled(bar.counterHollow[i] != 0 ? "○" : "●", systemFont(8, 0), srgb(rgb))
    let words = styled(text(bar.counterTexts[i]), systemFont(12, 0.23), srgb(rgb))
    counterDotsDrawn.append(dot)
    counterTextsDrawn.append(words)
    let pill = holderFor(row([dot, words], 6), pillPadding, pillHeight)
    pill.wantsLayer = true
    pill.layer?.cornerRadius = pillHeight / 2
    if let tint = srgba(rgb, 0.14) { pill.layer?.backgroundColor = tint.cgColor }
    var f = pill.frame
    f.origin.y = (capsuleHeight - pillHeight) / 2
    pill.frame = f
    return pill
}

// The theme as three segments -- light, the system's, dark -- each an SF
// Symbol where the system has them, its name a tooltip.
@MainActor
private func drawTheme(_ bar: fd_bar) -> NSView {
    let symbols = ["sun.max", "display", "moon"]
    let marks = ["☀", "◐", "☾"]
    let labels = [bar.themeLabels.0, bar.themeLabels.1, bar.themeLabels.2].map(text)
    let target = CapsuleTarget.shared, action = #selector(CapsuleTarget.pressed(_:))
    let images = (0..<3).compactMap { NSImage(systemSymbolName: symbols[$0], accessibilityDescription: labels[$0]) }
    let theme = images.count == 3
        ? NSSegmentedControl(images: images, trackingMode: .selectOne, target: target, action: action)
        : NSSegmentedControl(labels: marks, trackingMode: .selectOne, target: target, action: action)
    themeDrawn = theme
    theme.tag = tagTheme
    for i in 0..<3 { theme.setToolTip(labels[i], forSegment: i) }
    theme.selectedSegment = Int(bar.themeSegment)
    theme.setAccessibilityLabel(text(bar.themeLabel))
    // A capsule in the capsule, from macOS 26: with the same room on every side
    // the two are concentric.
    theme.borderShape = .capsule
    let padding = (capsuleHeight - theme.fittingSize.height) / 2
    if let accent = srgb(bar.accentRGB) { theme.selectedSegmentBezelColor = accent }
    // The gear for the Settings window, in the same capsule: the row has no
    // other way to them but the menu and Cmd+,.
    let settings = text(bar.settingsLabel)
    let gear = NSButton(image: NSImage(systemSymbolName: "gearshape", accessibilityDescription: settings) ?? NSImage(),
                        target: target, action: action)
    gear.tag = tagSettings
    gear.toolTip = settings
    gear.bezelStyle = .circular
    gear.isBordered = false
    let row = NSStackView(views: [theme, gear])
    row.spacing = 4
    row.frame.size = row.fittingSize
    return capsule(text(bar.mode), row, padding)
}

// The window's log says the capsules' material and the appearance they are
// drawn in, once each time either changes: glass, vibrancy and opaque take
// their colours from different places, and a stand's screenshot cannot tell
// them apart. A stand checks this wiring by it; whether the capsules can be
// read is for its screenshot.
@MainActor private var said = ""

@MainActor
private func draw(_ parent: NSView, _ bar: fd_bar) -> Double {
    clear(parent)
    let mode = text(bar.mode)
    let now = "\(mode), in \(appearanceName(NSApplication.shared.effectiveAppearance))"
    if now != said {
        said = now
        FileHandle.standardError.write(Data("fleetdeck-window: the capsules are drawn in \(now)\n".utf8))
    }

    let bounds = parent.bounds
    let rowView = CapsuleRow(frame: bounds)
    rowView.autoresizingMask = [.width, .height]
    let into = NSView(frame: NSRect(x: 0, y: 0, width: bounds.width, height: bounds.height))
    into.autoresizingMask = [.width, .height]
    rowView.contentView = into
    parent.addSubview(rowView)

    let brand = drawBrand(bar)
    brandView = brand
    into.addSubview(brand)
    let fleet = drawFleet(bar)
    fleetCapsule = fleet
    into.addSubview(fleet)
    limitsCapsule = drawLimits(bar)
    limitsMenuDrawn = limitsCapsule != nil && bar.menuModelCount > 0 ? limitsMenu(bar) : nil
    if let limitsCapsule { into.addSubview(limitsCapsule) }
    updateCapsule = drawUpdate(bar)
    if let updateCapsule { into.addSubview(updateCapsule) }
    for i in 0..<max(0, min(Int(bar.counterCount), maxCounters)) {
        let counter = drawCounter(bar, i)
        counterViews.append(counter)
        into.addSubview(counter)
    }
    let theme = drawTheme(bar)
    themeCapsule = theme
    into.addSubview(theme)

    rowDrawn = rowView
    placeCapsules(bounds.width)

    let rowMin = groupsWidth(leftWidth(), widthOf(themeCapsule))
    // The row runs across the bar from past the window's buttons to its right
    // margin, the panels under it: the window is as wide as the wider of the
    // two asks.
    let rowAsks = parent.frame.origin.x + rowMin + rowRightMargin
    let minWidth = max(rowAsks, bar.frameMinWidth)
    setMinContentWidth(parent.window, minWidth)
    growToMinContentWidth(parent.window, minWidth)
    return rowMin
}

@_cdecl("fd_capsules_draw")
public func capsulesDraw(_ container: UnsafeMutableRawPointer, _ bar: UnsafePointer<fd_bar>) -> Double {
    nonisolated(unsafe) let container = container, bar = bar
    return autoreleasepool {
        MainActor.assumeIsolated { draw(Unmanaged<NSView>.fromOpaque(container).takeUnretainedValue(), bar.pointee) }
    }
}

// --- for the tests ---------------------------------------------------------------

private func view(_ pointer: UnsafeMutableRawPointer) -> NSView {
    Unmanaged<NSView>.fromOpaque(pointer).takeUnretainedValue()
}

@_cdecl("fd_test_capsule_count")
public func testCapsuleCount() -> Int32 { MainActor.assumeIsolated { Int32(capsulesDrawn) } }

// The parts in order: the brand, the fleet, the limits, the update, each
// counter, the theme.
@MainActor
private func slot(_ i: Int) -> (name: String, view: NSView?) {
    switch i {
    case 0: return ("brand", brandView)
    case 1: return ("fleet", fleetCapsule)
    case 2: return ("limits", limitsCapsule)
    case 3: return ("update", updateCapsule)
    case 4..<(4 + counterViews.count): return ("counter", counterViews[i - 4])
    case 4 + counterViews.count: return ("theme", themeCapsule)
    default: return ("", nil)
    }
}

@_cdecl("fd_test_capsule_slots")
public func testCapsuleSlots() -> Int32 { MainActor.assumeIsolated { Int32(5 + counterViews.count) } }

private let slotName = ReturnedString()

@_cdecl("fd_test_capsule_slot_name")
public func testCapsuleSlotName(_ i: Int32) -> UnsafePointer<CChar> {
    slotName.hand(MainActor.assumeIsolated { slot(Int(i)).name })
}

@_cdecl("fd_test_capsule_slot_frame")
public func testCapsuleSlotFrame(_ i: Int32) -> fd_capsule_frame {
    MainActor.assumeIsolated {
        guard let v = slot(Int(i)).view else { return fd_capsule_frame(x: 0, w: 0, visible: 0) }
        return fd_capsule_frame(x: v.frame.origin.x, w: v.frame.width, visible: v.isHidden ? 0 : 1)
    }
}

@_cdecl("fd_test_capsule_slot_y")
public func testCapsuleSlotY(_ i: Int32) -> Double { MainActor.assumeIsolated { Double(slot(Int(i)).view?.frame.origin.y ?? -1) } }

@_cdecl("fd_test_capsule_slot_h")
public func testCapsuleSlotH(_ i: Int32) -> Double { MainActor.assumeIsolated { Double(slot(Int(i)).view?.frame.height ?? -1) } }

@_cdecl("fd_test_row_width")
public func testRowWidth() -> Double { MainActor.assumeIsolated { Double(rowDrawn?.bounds.width ?? -1) } }

@_cdecl("fd_test_min_content_width")
public func testMinContentWidth(_ container: UnsafeMutableRawPointer) -> Double {
    nonisolated(unsafe) let container = container
    return MainActor.assumeIsolated { Double(view(container).window?.contentMinSize.width ?? -1) }
}

@_cdecl("fd_test_row_passes_through")
public func testRowPassesThrough(_ container: UnsafeMutableRawPointer) -> Int32 {
    nonisolated(unsafe) let container = container
    return MainActor.assumeIsolated {
        guard let rowView = view(container).subviews.first else { return 0 }
        let r = rowView.frame
        // Between the left group and the right one: over the bar.
        return rowView.hitTest(NSPoint(x: r.midX, y: r.midY)) == nil ? 1 : 0
    }
}

// "counter3" is counter 3 of what; -1 when what is not one. As atoi, the rest
// need not be a number: "counterTint0" is counter 0 of "counter".
private func indexed(_ what: String, _ prefix: String) -> Int {
    guard what.hasPrefix(prefix), what.count > prefix.count else { return -1 }
    return Int(atoi(String(what.dropFirst(prefix.count))))
}

@MainActor
private func textView(_ what: String) -> NSTextField? {
    switch what {
    case "brandName": return brandNameDrawn
    case "brandVersion": return brandVersionDrawn
    case "fleetName": return fleetNameDrawn
    case "limitsLabel": return limitsLabelDrawn
    case "busyName": return busyNameDrawn
    case "busyText": return busyTextDrawn
    case "updateText": return updateTextDrawn
    default:
        let i = indexed(what, "counter")
        return i >= 0 && i < counterTextsDrawn.count ? counterTextsDrawn[i] : nil
    }
}

private let drawnText = ReturnedString()

@_cdecl("fd_test_text")
public func testText(_ what: UnsafePointer<CChar>) -> UnsafePointer<CChar> {
    let what = String(cString: what)
    return drawnText.hand(MainActor.assumeIsolated {
        switch what {
        case "limitsTooltip": return limitsOpenerDrawn?.toolTip ?? ""
        case "fleetLabel": return fleetOpenerDrawn?.accessibilityLabel() ?? ""
        case "updateAction": return updateButtonDrawn?.title ?? ""
        default: return textView(what)?.stringValue ?? ""
        }
    })
}

private func greenOf(_ colour: NSColor?) -> Double {
    guard let c = colour?.usingColorSpace(.sRGB) else { return -1 }
    return c.greenComponent
}

@_cdecl("fd_test_green")
public func testGreen(_ what: UnsafePointer<CChar>) -> Double {
    let what = String(cString: what)
    return MainActor.assumeIsolated {
        if what == "fleetDot" { return fleetDotDrawn.map { greenOf($0.textColor) } ?? -1 }
        if what == "busyText" { return busyTextDrawn.map { greenOf($0.textColor) } ?? -1 }
        var i = indexed(what, "dot")
        if i >= 0 { return i < dotsDrawn.count ? greenOf(dotsDrawn[i].textColor) : -1 }
        i = indexed(what, "counterTint")
        if i >= 0 {
            guard i < counterViews.count, let colour = counterViews[i].layer?.backgroundColor,
                  colour.numberOfComponents >= 3, let c = colour.components else { return -1 }
            return c[1]
        }
        i = indexed(what, "counter")
        if i >= 0 { return i < counterTextsDrawn.count ? greenOf(counterTextsDrawn[i].textColor) : -1 }
        return -1
    }
}

@_cdecl("fd_test_counter_hollow")
public func testCounterHollow(_ i: Int32) -> Int32 {
    MainActor.assumeIsolated {
        let i = Int(i)
        return i >= 0 && i < counterDotsDrawn.count && counterDotsDrawn[i].stringValue == "○" ? 1 : 0
    }
}

@_cdecl("fd_test_brand_has_icon")
public func testBrandHasIcon() -> Int32 { MainActor.assumeIsolated { brandIconDrawn?.image != nil ? 1 : 0 } }

@_cdecl("fd_test_theme_segments")
public func testThemeSegments() -> Int32 { MainActor.assumeIsolated { Int32(themeDrawn?.segmentCount ?? 0) } }

@_cdecl("fd_test_theme_selected")
public func testThemeSelected() -> Int32 { MainActor.assumeIsolated { Int32(themeDrawn?.selectedSegment ?? -1) } }

private let themeTooltip = ReturnedString()

@_cdecl("fd_test_theme_tooltip")
public func testThemeTooltip(_ i: Int32) -> UnsafePointer<CChar> {
    themeTooltip.hand(MainActor.assumeIsolated { themeDrawn?.toolTip(forSegment: Int(i)) ?? "" })
}

@_cdecl("fd_test_theme_segment_is_image")
public func testThemeSegmentIsImage(_ i: Int32) -> Int32 {
    MainActor.assumeIsolated { themeDrawn?.image(forSegment: Int(i)) != nil ? 1 : 0 }
}

@_cdecl("fd_test_segment_border_shape")
public func testSegmentBorderShape() -> Int { MainActor.assumeIsolated { themeDrawn?.borderShape.rawValue ?? -1 } }

// The theme's segments drawn into a bitmap of their own -- the control alone,
// not the screen -- and where the drawn fill starts in its top row, as a share
// of the fill's height. Drawn off screen, the control's track has nothing under
// it and only the selected segment's fill is left: a capsule's top row starts
// about half its height in, a rounded rectangle's a fifth. -1 when nothing is
// drawn.
@MainActor
private func topInsetOf(_ control: NSView) -> Double {
    autoreleasepool {
        let b = control.bounds
        guard let rep = control.bitmapImageRepForCachingDisplay(in: b) else { return -1 }
        control.cacheDisplay(in: b, to: rep)
        var top = -1, bottom = -1, left = -1
        for y in 0..<rep.pixelsHigh {
            for x in 0..<rep.pixelsWide {
                guard let c = rep.colorAt(x: x, y: y), c.alphaComponent > 0.08 else { continue }
                if top < 0 { top = y; left = x }
                bottom = y
                break
            }
        }
        return top >= 0 && bottom > top ? Double(left) / Double(bottom - top + 1) : -1
    }
}

@_cdecl("fd_test_selected_segment_top_inset")
public func testSelectedSegmentTopInset() -> Double {
    MainActor.assumeIsolated { themeDrawn.map(topInsetOf) ?? -1 }
}

// The same measure of a stand-in for the theme's segments: the same images,
// selection, size and place, as a rounded rectangle. On a 1x screen the drawn
// capsule's top row starts nearer its edge than on a 2x one (0.375 against
// 0.46), so the control is held to this reference drawn beside it, not to a
// number. -1 on a system without border shapes.
@_cdecl("fd_test_rounded_segment_top_inset")
public func testRoundedSegmentTopInset() -> Double {
    MainActor.assumeIsolated {
        guard let theme = themeDrawn else { return -1 }
        return autoreleasepool {
            let reference = NSSegmentedControl(frame: theme.frame)
            reference.segmentCount = theme.segmentCount
            for i in 0..<theme.segmentCount {
                if let image = theme.image(forSegment: i) { reference.setImage(image, forSegment: i) }
                if let text = theme.label(forSegment: i) { reference.setLabel(text, forSegment: i) }
            }
            reference.selectedSegment = theme.selectedSegment
            reference.borderShape = .roundedRectangle
            reference.frame = theme.frame
            theme.superview?.addSubview(reference)
            let out = topInsetOf(reference)
            reference.removeFromSuperview()
            return out
        }
    }
}

@MainActor
private func sendAction(_ control: NSControl) { control.sendAction(control.action, to: control.target) }

@_cdecl("fd_test_press_theme")
public func testPressTheme(_ i: Int32) {
    MainActor.assumeIsolated {
        guard let theme = themeDrawn else { return }
        theme.selectedSegment = Int(i)
        sendAction(theme)
    }
}

@MainActor
private func controlOf(_ what: String) -> NSControl? {
    switch what {
    case "fleet": return fleetOpenerDrawn
    case "limits": return limitsOpenerDrawn
    case "update": return updateButtonDrawn
    case "theme": return themeDrawn
    default: return nil
    }
}

@_cdecl("fd_test_press")
public func testPress(_ what: UnsafePointer<CChar>) {
    let what = String(cString: what)
    MainActor.assumeIsolated { if let control = controlOf(what) { sendAction(control) } }
}

@_cdecl("fd_test_capture_menus")
public func testCaptureMenus(_ on: Int32) { MainActor.assumeIsolated { captureMenus = on != 0 } }

@MainActor
private func capturedItem(_ i: Int32) -> NSMenuItem? {
    guard let menu = menuCaptured, i >= 0, Int(i) < menu.numberOfItems else { return nil }
    return menu.item(at: Int(i))
}

@_cdecl("fd_test_menu_items")
public func testMenuItems() -> Int32 { MainActor.assumeIsolated { Int32(menuCaptured?.numberOfItems ?? 0) } }

private let itemTitle = ReturnedString()

@_cdecl("fd_test_menu_item_title")
public func testMenuItemTitle(_ i: Int32) -> UnsafePointer<CChar> {
    itemTitle.hand(MainActor.assumeIsolated { capturedItem(i)?.title ?? "" })
}

@_cdecl("fd_test_menu_item_state")
public func testMenuItemState(_ i: Int32) -> Int32 {
    MainActor.assumeIsolated { Int32(capturedItem(i)?.state.rawValue ?? 0) }
}

@_cdecl("fd_test_menu_item_separator")
public func testMenuItemSeparator(_ i: Int32) -> Int32 {
    MainActor.assumeIsolated { capturedItem(i)?.isSeparatorItem == true ? 1 : 0 }
}

/// The badge's count.
@_cdecl("fd_test_menu_item_waiting")
public func testMenuItemWaiting(_ i: Int32) -> Int {
    MainActor.assumeIsolated { capturedItem(i)?.badge?.itemCount ?? 0 }
}

@_cdecl("fd_test_menu_pick")
public func testMenuPick(_ i: Int32) { MainActor.assumeIsolated { if let item = capturedItem(i) { menuPicked(item) } } }

@MainActor
private func contentHeight(_ view: NSView) -> CGFloat { view.window?.contentView?.bounds.height ?? 0 }

@_cdecl("fd_test_menu_x")
public func testMenuX() -> Double { MainActor.assumeIsolated { menuCapturedAt.x } }

@_cdecl("fd_test_menu_y")
public func testMenuY() -> Double {
    MainActor.assumeIsolated { menuCapturedUnder.map { contentHeight($0) - menuCapturedAt.y } ?? -1 }
}

@MainActor
private func inWindow(_ view: NSView) -> NSRect { view.convert(view.bounds, to: nil) }

@_cdecl("fd_test_menu_owner_x")
public func testMenuOwnerX() -> Double { MainActor.assumeIsolated { menuCapturedUnder.map { inWindow($0).origin.x } ?? -1 } }

@_cdecl("fd_test_menu_owner_bottom")
public func testMenuOwnerBottom() -> Double {
    MainActor.assumeIsolated { menuCapturedUnder.map { contentHeight($0) - inWindow($0).origin.y } ?? -1 }
}

private let itemViewText = ReturnedString()

@_cdecl("fd_test_menu_item_view_text")
public func testMenuItemViewText(_ i: Int32) -> UnsafePointer<CChar> {
    itemViewText.hand(MainActor.assumeIsolated {
        (capturedItem(i)?.view?.subviews ?? [])
            .compactMap { ($0 as? NSTextField)?.stringValue }
            .filter { !$0.isEmpty }
            .joined(separator: " | ")
    })
}

@_cdecl("fd_test_fleet_in_window")
public func testFleetInWindow() -> fd_capsule_frame {
    MainActor.assumeIsolated {
        guard let fleetCapsule else { return fd_capsule_frame(x: 0, w: 0, visible: 0) }
        let r = inWindow(fleetCapsule)
        return fd_capsule_frame(x: r.origin.x, w: r.width, visible: 1)
    }
}

@_cdecl("fd_test_fleet_bottom_in_window")
public func testFleetBottomInWindow() -> Double {
    MainActor.assumeIsolated { fleetCapsule.map { contentHeight($0) - inWindow($0).origin.y } ?? -1 }
}

@_cdecl("fd_test_click_reaches")
public func testClickReaches(_ what: UnsafePointer<CChar>) -> Int32 {
    let what = String(cString: what)
    return MainActor.assumeIsolated {
        guard let control = controlOf(what), let window = control.window, let content = window.contentView else { return 0 }
        // Laid out first, as a window on screen is before any click: until then a
        // glass's content view has no size, and a hit test stops at the glass.
        content.layoutSubtreeIfNeeded()
        let b = control.bounds
        let inWindow = control.convert(NSPoint(x: b.midX, y: b.midY), to: nil)
        // hitTest: takes the point in the content view's superview, whose
        // coordinates are the window's.
        let inSuper = content.superview.map { $0.convert(inWindow, from: nil) } ?? inWindow
        return content.hitTest(inSuper)?.isDescendant(of: control) == true ? 1 : 0
    }
}

// Whether a part's control is drawn inside its glass: a descendant of the
// contentView of the nearest NSGlassEffectView above it.
@_cdecl("fd_test_inside_glass")
public func testInsideGlass(_ what: UnsafePointer<CChar>) -> Int32 {
    let what = String(cString: what)
    return MainActor.assumeIsolated {
        guard let control = controlOf(what) else { return 0 }
        var v = control.superview
        while let current = v {
            if let glass = current as? NSGlassEffectView {
                guard let content = glass.contentView else { return 0 }
                return control.isDescendant(of: content) ? 1 : 0
            }
            v = current.superview
        }
        return 0
    }
}

private let slotAppearance = ReturnedString()

@_cdecl("fd_test_capsule_slot_appearance")
public func testCapsuleSlotAppearance(_ i: Int32) -> UnsafePointer<CChar> {
    slotAppearance.hand(MainActor.assumeIsolated {
        guard let wrapper = slot(Int(i)).view else { return "" }
        return appearanceName(contentOf(wrapper)?.appearance)
    })
}

private let appAppearance = ReturnedString()

@_cdecl("fd_test_app_appearance")
public func testAppAppearance() -> UnsafePointer<CChar> {
    appAppearance.hand(MainActor.assumeIsolated { appearanceName(NSApplication.shared.appearance) })
}

@_cdecl("fd_test_set_app_appearance")
public func testSetAppAppearance(_ name: UnsafePointer<CChar>?) {
    let name = text(name)
    MainActor.assumeIsolated {
        NSApplication.shared.appearance = name.isEmpty ? nil : NSAppearance(named: NSAppearance.Name(name))
    }
}

@_cdecl("fd_test_capsule_slot_background_brightness")
public func testCapsuleSlotBackgroundBrightness(_ i: Int32) -> Double {
    MainActor.assumeIsolated {
        guard let colour = slot(Int(i)).view?.layer?.backgroundColor, let c = colour.components else { return -1 }
        let n = colour.numberOfComponents
        return n >= 3 ? (c[0] + c[1] + c[2]) / 3 : n >= 1 ? c[0] : -1
    }
}
