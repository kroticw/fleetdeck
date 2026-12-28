import AppKit
import FleetdeckCore

// The live terminal's hooks for the window's tests
// (cmd/fleetdeck-window/liveterminal_darwin.h). Nothing calls them in the app.

nonisolated(unsafe) var liveTerminals: Int32 = 0

@MainActor
private final class LiveTerminalProbe {
    let view: LiveTerminal
    var opened: [String] = []

    init(container: NSView) {
        view = LiveTerminal(endpoints: PanelEndpoints(page: "http://127.0.0.1:1/")!, short: "probe", reconnect: false,
                            fontKey: nil, strings: Strings(language: "en"), palette: TerminalPalette(dark: true))
        view.cards = [CardHead(path: "/board/active/T-1 fix.md", id: "T-1", title: nil)]
        view.frame = NSRect(x: 0, y: 0, width: 600, height: 300)
        container.addSubview(view)
        view.openCard = { [weak self] path in self?.opened.append(path) }
    }

    // A SwiftUI update can outlive a closed sheet. Keeping the old view
    // values alive must not keep the stopped terminal alive with them.
    private func retainedByViews() -> Bool {
        let api = PanelEndpoints(page: "http://127.0.0.1:1/")!
        let strings = Strings(language: "en")
        weak var observed: LiveTerminal?
        let views = autoreleasepool {
            let terminal = LiveTerminal(endpoints: api, short: "probe", reconnect: false,
                                        fontKey: nil, strings: strings, palette: TerminalPalette(dark: true))
            observed = terminal
            let host = TerminalHost(terminal: terminal, placed: { _ in })
            let chat = ExecutorChat(short: "probe", endpoints: api, strings: strings, snapshot: nil,
                                    pending: RequestModel(), terminal: terminal, placed: { _ in })
            terminal.stop()
            return (host, chat)
        }
        testTurnRunLoop(0.3)
        return withExtendedLifetime(views) { observed != nil }
    }

    /// One command, then the state as JSON. Commands: "feed:<text>",
    /// "type:<text>", "step:<n>", "frame:<w>,<h>", "click:<col>,<row>",
    /// "language:<code>", "scroll:<row>", "wheel:<lines>[,shift]", or "".
    func run(_ command: String) -> String {
        let (verb, rest) = command.firstIndex(of: ":").map { (String(command[..<$0]), String(command[command.index(after: $0)...])) }
            ?? (command, "")
        let numbers = rest.split(separator: ",").compactMap { Double($0) }
        var wheelBytes = [UInt8]()
        var tookWheel = false
        switch verb {
        case "retained": return retainedByViews() ? "true" : "false"
        case "wheel" where !numbers.isEmpty:
            let point = NSPoint(x: 1, y: view.terminal.bounds.height - 1)
            if let reports = view.wheelReports(at: point, delta: numbers[0], mode: .line,
                                               flags: rest.hasSuffix(",shift") ? [.shift] : []) {
                tookWheel = true
                for _ in 0..<reports.count { wheelBytes += reports.bytes }
            }
        case "feed": view.terminal.feed(text: rest)
        case "type": view.type(rest)
        case "language":
            view.layoutSubtreeIfNeeded()
            view.strings = Strings(language: rest)
        case "scroll": view.terminal.scrollTo(row: Int(numbers.first ?? 0))
        case "step": view.stepFont(Int(numbers.first ?? 0))
        case "frame" where numbers.count == 2: view.frame.size = NSSize(width: numbers[0], height: numbers[1])
        case "click" where numbers.count == 2:
            // The middle of the cell, in the view's coordinates.
            let size = view.terminal.terminalDimensions
            let whole = view.terminal.getOptimalFrameSize()
            let cell = NSSize(width: whole.width / CGFloat(size.cols), height: whole.height / CGFloat(size.rows))
            let point = NSPoint(x: (numbers[0] + 0.5) * cell.width, y: view.bounds.height - (numbers[1] + 0.5) * cell.height)
            let inSuper = view.convert(point, to: view.superview)
            if view.hitTest(inSuper) === view, let window = view.window {
                let event = NSEvent.mouseEvent(with: .leftMouseDown, location: view.convert(point, to: nil), modifierFlags: [],
                                               timestamp: 0, windowNumber: window.windowNumber, context: nil,
                                               eventNumber: 0, clickCount: 1, pressure: 1)
                if let event { view.mouseDown(with: event) }
            }
        default: break
        }
        let size = view.terminal.terminalDimensions
        let state: [String: Any] = [
            "wheel": wheelBytes, "taken": tookWheel,
            "cols": size.cols, "rows": size.rows, "fontSize": view.fontSize, "notice": view.notice,
            "sizeNote": view.sizeNote, "unfitted": view.unfitted, "opened": opened, "needsLayout": view.needsLayout,
        ]
        let data = (try? JSONSerialization.data(withJSONObject: state, options: [.sortedKeys])) ?? Data()
        return String(decoding: data, as: UTF8.self)
    }
}

private let probeText = ReturnedString()

@_cdecl("fd_test_live_terminal_create")
public func testLiveTerminalCreate(_ container: UnsafeMutableRawPointer) -> UnsafeMutableRawPointer {
    nonisolated(unsafe) let container = container
    let made = autoreleasepool {
        MainActor.assumeIsolated { LiveTerminalProbe(container: Unmanaged<NSView>.fromOpaque(container).takeUnretainedValue()) }
    }
    return Unmanaged.passRetained(made).toOpaque()
}

@_cdecl("fd_test_live_terminal_run")
public func testLiveTerminalRun(_ pointer: UnsafeMutableRawPointer, _ command: UnsafePointer<CChar>) -> UnsafePointer<CChar> {
    let command = String(cString: command)
    nonisolated(unsafe) let pointer = pointer
    let text = autoreleasepool {
        MainActor.assumeIsolated { Unmanaged<LiveTerminalProbe>.fromOpaque(pointer).takeUnretainedValue().run(command) }
    }
    return probeText.hand(text)
}

@_cdecl("fd_test_live_terminal_destroy")
public func testLiveTerminalDestroy(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool {
        MainActor.assumeIsolated {
            let probe = Unmanaged<LiveTerminalProbe>.fromOpaque(pointer).takeUnretainedValue()
            probe.view.stop()
            probe.view.removeFromSuperview()
        }
        Unmanaged<LiveTerminalProbe>.fromOpaque(pointer).release()
    }
}

/// How many live terminals are not freed yet.
@_cdecl("fd_live_terminals")
public func liveTerminalCount() -> Int32 { liveTerminals }
