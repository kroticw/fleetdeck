import AppKit
import FleetdeckCore
import WebKit

// The terminal of a card's docked session drawn natively (LiveTerminal.swift),
// behind the C interface of cmd/fleetdeck-window/nativedock_darwin.h. Go calls
// every entry point on the main thread. Only a card's review docks a session
// this way now (the card sheet is NativeCardSheet.swift), and the review
// around it is still the board's page (web/js/carddock.js): the page keeps the terminal's box and
// says where it is, and the frame lays the dock view over it (Frame.swift
// placeDock). The terminal fills that view while the page says it should be
// attached, and is let go when the place folds or goes.
//
// Esc typed into it is the session's: the keys never reach the page, so the
// card's own Esc capture (web/js/card.js onKey) does not see it, and a press
// on it never reaches the page either, so it is never "outside" the card.

nonisolated(unsafe) private var liveDocks: Int32 = 0

/// The type size the dock's terminal remembers: FONT_KEYS.screen, which
/// web/js/carddock.js gives its xterm.
private let dockFontKey = "fleetdeck-terminal-font-screen"

/// The dock's word on itself on a stand: whose terminal it holds, whether it
/// has attached and has the keys, and its terminal's frame in the board page's
/// CSS px -- the box the card sheet reports, which scripts/standcheck holds it to.
struct StandDockTerminal: Encodable {
    var report = "dockTerminal"
    var short: String
    var shown: Bool
    var attached: Bool
    var focused: Bool
    var x: Double
    var y: Double
    var w: Double
    var h: Double
}

@MainActor
private final class NativeDock {
    let container: NSView
    weak var board: NSView?
    let short: String
    private var themeChoice: String
    private let caller: SurfaceCaller
    private let feed = SnapshotFeed()
    private var endpoints: PanelEndpoints?
    private var snapshot: Snapshot?
    private var fontWriter: TerminalFontWriter?
    private(set) var terminal: LiveTerminal?
    /// The terminal's bridge has attached.
    private var attached = false
    private var standTimer: Timer?
    private var standSaid = ""

    init(container: NSView, board: NSView?, name: String, short: String, theme: String, onStand: Bool) {
        self.container = container
        self.board = board
        self.short = short
        themeChoice = theme
        caller = SurfaceCaller(name: name)
        liveDocks += 1
        guard onStand else { return }
        standTimer = Timer.scheduledTimer(withTimeInterval: 0.5, repeats: true) { [weak self] _ in
            MainActor.assumeIsolated { self?.reportOnStand() }
        }
    }

    deinit { liveDocks -= 1 }

    private var strings: Strings { Strings(language: snapshot?.language) }

    func load(_ page: String) {
        feed.stop()
        fontWriter?.cancel()
        endpoints = PanelEndpoints(page: page)
        caller.origin = endpoints?.origin
        guard let endpoints else { return }
        fontWriter = TerminalFontWriter(endpoints: endpoints)
        feed.start(endpoints.snapshot, apply: { [weak self] in self?.apply($0) }, lost: {})
    }

    /// Attaches a terminal over the dock view, laid out by now (the frame is
    /// placed before this is called), or lets the one there go.
    func attach(_ on: Bool) {
        guard on else {
            letGo()
            return
        }
        guard terminal == nil, let endpoints else { return }
        // No reconnect: a stream that ended says why and stays ended, as the
        // page's xterm did; folding and opening the place attaches a new one.
        let made = LiveTerminal(endpoints: endpoints, short: short, reconnect: false, fontKey: dockFontKey,
                                strings: strings, palette: palette())
        made.openCard = { [weak self] path in self?.caller.call("fleetdeckOpen", ["kind": "card", "path": path]) }
        made.onFontStep = { [weak self] value in self?.fontWriter?.write(value) }
        made.onReady = { [weak self] in
            guard let self else { return }
            attached = true
            caller.call("fleetdeckDockAttached", short)
        }
        if let snapshot {
            made.cards = snapshot.cards
            made.configuredFontSize = snapshot.terminalFontSize
        }
        made.frame = container.bounds
        made.autoresizingMask = [.width, .height]
        container.addSubview(made)
        terminal = made
        made.open()
    }

    /// The terminal stopped and gone; the keys it had go back to the board.
    private func letGo() {
        attached = false
        guard let terminal else { return }
        if let window = terminal.window, let responder = window.firstResponder as? NSView, responder.isDescendant(of: terminal) {
            if !(board.map { window.makeFirstResponder($0) } ?? false) { window.makeFirstResponder(nil) }
        }
        terminal.stop()
        terminal.removeFromSuperview()
        self.terminal = nil
    }

    private func apply(_ snap: Snapshot) {
        if snap != snapshot { snapshot = snap }
        guard let terminal else { return }
        terminal.strings = strings
        if terminal.cards != snap.cards { terminal.cards = snap.cards }
        terminal.configuredFontSize = snap.terminalFontSize
        recolour()
    }

    func focus() {
        guard let terminal, let window = terminal.window else { return }
        window.makeFirstResponder(terminal.terminal)
    }

    private var focused: Bool {
        guard let terminal else { return false }
        return terminal.window?.firstResponder === terminal.terminal
    }

    func setTheme(_ choice: String) {
        themeChoice = choice
        recolour()
    }

    private func palette() -> TerminalPalette {
        let system = NSApp?.effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        let dark = themeChoice == "dark" || (themeChoice != "light" && system)
        return TerminalPalette(dark: dark, accent: snapshot?.accent, terminalBackground: snapshot?.terminalBackground)
    }

    private func recolour() {
        let next = palette()
        if terminal?.palette != next { terminal?.palette = next }
    }

    /// One of the window's messages: theme.
    func receive(_ json: String) {
        guard let message = (try? JSONSerialization.jsonObject(with: Data(json.utf8))) as? [String: Any] else { return }
        if message["type"] as? String == "theme" { setTheme(message["choice"] as? String ?? "") }
    }

    /// The terminal's frame in the board page's CSS px, zero with none.
    private func pageFrame() -> CGRect {
        guard let terminal, let board else { return .zero }
        let zoom = (board as? WKWebView)?.pageZoom ?? 1
        return PageBox.inPage(board.convert(terminal.bounds, from: terminal), zoom: zoom,
                              viewHeight: board.bounds.height, flipped: board.isFlipped)
    }

    private func reportOnStand() {
        guard endpoints != nil else { return }
        let r = pageFrame()
        let report = StandDockTerminal(short: short, shown: !container.isHidden && terminal != nil, attached: attached,
                                       focused: focused, x: Double(r.minX), y: Double(r.minY), w: Double(r.width), h: Double(r.height))
        guard let text = standJSON(report), text != standSaid,
              let value = try? JSONSerialization.jsonObject(with: Data(text.utf8)) else { return }
        standSaid = text
        caller.call("fleetdeckStandReport", value)
    }

    func destroy() {
        standTimer?.invalidate()
        standTimer = nil
        feed.stop()
        fontWriter?.cancel()
        letGo()
    }

    /// The tests' view of the dock: its terminal, and where it is in the window.
    func state() -> String {
        var state: [String: Any] = ["terminal": terminal != nil, "inWindow": terminal?.window != nil, "focused": focused]
        if let terminal, let root = container.superview {
            let r = terminal.convert(terminal.bounds, to: root)
            state["frame"] = ["x": r.minX, "y": r.minY, "w": r.width, "h": r.height]
        }
        let data = (try? JSONSerialization.data(withJSONObject: state, options: [.sortedKeys])) ?? Data()
        return String(decoding: data, as: UTF8.self)
    }
}

private func dock(_ pointer: UnsafeMutableRawPointer) -> NativeDock {
    Unmanaged<NativeDock>.fromOpaque(pointer).takeUnretainedValue()
}

@_cdecl("fd_native_dock_create")
public func nativeDockCreate(_ container: UnsafeMutableRawPointer, _ board: UnsafeMutableRawPointer?, _ name: UnsafePointer<CChar>,
                             _ short: UnsafePointer<CChar>, _ theme: UnsafePointer<CChar>, _ onStand: Int32) -> UnsafeMutableRawPointer {
    let name = String(cString: name), short = String(cString: short), theme = String(cString: theme)
    nonisolated(unsafe) let container = container
    nonisolated(unsafe) let board = board
    let made = autoreleasepool {
        MainActor.assumeIsolated {
            NativeDock(container: Unmanaged<NSView>.fromOpaque(container).takeUnretainedValue(),
                       board: board.map { Unmanaged<NSView>.fromOpaque($0).takeUnretainedValue() },
                       name: name, short: short, theme: theme, onStand: onStand != 0)
        }
    }
    return Unmanaged.passRetained(made).toOpaque()
}

@_cdecl("fd_native_dock_load")
public func nativeDockLoad(_ pointer: UnsafeMutableRawPointer, _ url: UnsafePointer<CChar>) {
    let url = String(cString: url)
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { dock(pointer).load(url) } }
}

@_cdecl("fd_native_dock_attach")
public func nativeDockAttach(_ pointer: UnsafeMutableRawPointer, _ attached: Int32) {
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { dock(pointer).attach(attached != 0) } }
}

@_cdecl("fd_native_dock_receive")
public func nativeDockReceive(_ pointer: UnsafeMutableRawPointer, _ json: UnsafePointer<CChar>) {
    let json = String(cString: json)
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { dock(pointer).receive(json) } }
}

@_cdecl("fd_native_dock_focus")
public func nativeDockFocus(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { dock(pointer).focus() } }
}

@_cdecl("fd_native_dock_destroy")
public func nativeDockDestroy(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool {
        MainActor.assumeIsolated { dock(pointer).destroy() }
        Unmanaged<NativeDock>.fromOpaque(pointer).release()
    }
}

@_cdecl("fd_native_dock_live")
public func nativeDockLive() -> Int32 { liveDocks }

private let dockStateText = ReturnedString()

@_cdecl("fd_test_native_dock_run")
public func testNativeDockRun(_ pointer: UnsafeMutableRawPointer) -> UnsafePointer<CChar> {
    nonisolated(unsafe) let pointer = pointer
    let text = autoreleasepool { MainActor.assumeIsolated { dock(pointer).state() } }
    return dockStateText.hand(text)
}
