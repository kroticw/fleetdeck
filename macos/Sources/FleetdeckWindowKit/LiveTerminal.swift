import AppKit
import Carbon.HIToolbox
import FleetdeckCore
import SwiftTerm

extension TerminalPalette {
    @MainActor init(themeChoice: String, snapshot: Snapshot?) {
        let system = NSApp?.effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        self.init(themeChoice: themeChoice, systemDark: system, snapshot: snapshot)
    }
}

private final class SessionTerminalView: TerminalView {
    var pasteImage: (() -> Bool)?

    override func paste(_ sender: Any) {
        if pasteImage?() != true { super.paste(sender) }
    }
}

// A session's live terminal drawn natively: SwiftTerm over
// GET /api/sessions/{short}/pty, the port of web/js/liveterminal.js (read
// docs/engineering/live-terminal.md first). One view for every place that
// shows a session's terminal — the orchestrator's panel, the session sheet,
// a card's dock — so the places cannot come to disagree.
//
// The rules that need no view are FleetdeckCore/LiveTerminalRules.swift, and
// following the pane and taking the session's size back from a bigger attacher
// are FleetdeckCore/SizeFollower.swift.
//
// What it has to say — a stream that ended, a key that could not go, that it
// cannot type, the size after a font step — it draws over the terminal and
// never beside it: a row that comes and goes resizes the pane, and every pane
// size is the session's, for everyone watching it. The same words are on its
// properties for an owner that wants them elsewhere (onStateChange).

@MainActor
public final class LiveTerminal: NSView, TerminalViewDelegate {
    // --- what the owner gives ---------------------------------------------------------

    /// The words, in the panel's language.
    public var strings: Strings {
        didSet { if strings.russian != oldValue.russian { refreshOverlays() } }
    }
    /// The colours; re-applied whenever they change.
    public var palette: TerminalPalette { didSet { applyPalette() } }
    /// The panel's one size for every terminal (snapshot.terminalFontSize).
    /// Above 0 it wins over the size remembered for this place; 0 leaves the
    /// remembered one. Taken as a step is, without onFontStep.
    public var configuredFontSize = 0 { didSet { adoptConfiguredFontSize() } }
    /// A step at this terminal, as the value to write to ui.terminal_font_size
    /// (0 for the default): the owner decides whether to write it, for example
    /// through TerminalFontWriter.
    public var onFontStep: ((Int) -> Void)?
    /// The cards a [[link]] can name (snapshot.cards); no cards, no links.
    public var cards: [CardHead] = []
    /// Opens a card by its path, when a wiki link is clicked.
    public var openCard: ((String) -> Void)?
    /// The bridge has attached.
    var onEnd: ((String, Bool) -> Void)?
    public var onReady: (() -> Void)?
    /// Any of the state below changed.
    public var onStateChange: (() -> Void)?

    // --- what it says -----------------------------------------------------------------

    /// The stream's own state: why it ended, or that it is being tried again; "" while up.
    public private(set) var streamError = ""
    /// What a key or a bridge refusal came to; "" once a key goes through.
    public private(set) var actionError = ""
    /// The stream shows the session but cannot type.
    public private(set) var readOnly = false
    /// The pane cannot be measured, so the session was given no size from it.
    public var unfitted: Bool { follower.unfitted }
    /// "13 px · session 76 × 25" for a moment after a font step; "" otherwise.
    public private(set) var sizeNote = ""
    public private(set) var fontSize: Int

    /// The one line the bottom overlay shows: the stream's state first.
    public var notice: String {
        if !streamError.isEmpty { return streamError }
        if !actionError.isEmpty { return actionError }
        if readOnly { return strings[short.hasPrefix("codex:") ? "terminal_codex_observer" : "terminal_read_only"] }
        if unfitted { return strings["terminal_not_fitted"] }
        return ""
    }

    // --- inside -----------------------------------------------------------------------

    public let terminal: TerminalView
    private let endpoints: PanelEndpoints
    private let short: String
    private let reconnect: Bool
    private let fontKey: String?

    private var socket: URLSessionWebSocketTask?
    /// Set by ready: keys go through only after it.
    private var attached = false
    private var writable = false
    /// Which opening is current: one that finds it moved on opens nothing.
    private var opening = 0
    private var failures = 0
    private var connecting: Task<Void, Never>?
    private var retry: Task<Void, Never>?
    private var reflow: GridRepaint?
    private var pendingGrid: Task<Void, Never>?
    private var sizeNoteTimer: Task<Void, Never>?
    private var sizeNoteDue = false
    private var sizeNoteAtLimit = false
    private var heldUntil = ContinuousClock.now

    /// How the application asked for mouse reports, followed through every
    /// stream into this view, as SwiftTerm's own state is.
    private var mouseEncoding = MouseEncodingTracker()
    private var wheel = WheelFollower()
    private var inputMonitor: Any?
    private var focusWatch: NSKeyValueObservation?

    /// The pane and the session's size: ResizeGate for the pane's own sizes,
    /// take-backs past it (see SizeFollower).
    private lazy var follower = SizeFollower(timers: TaskTimers(), host: SizeFollower.Host(
        fit: { [weak self] in self?.fitted() },
        screen: { [weak self] in
            let size = self?.terminal.terminalDimensions
            return Geometry(cols: size?.cols ?? 1, rows: size?.rows ?? 1)
        },
        widest: { [weak self] in
            // The session's screen, not the viewport: scrolled back, that is history.
            let screen = self?.terminal.terminalContentSnapshot(region: .history(maximumScrollbackRows: 0))
            return SizeFollower.widestRow(screen?.rows.map { $0.cells.map { TerminalCell(text: $0.text, width: $0.width) } } ?? [])
        },
        send: { [weak self] size in
            guard let self, attached, let socket else { return }
            socket.send(.string(TerminalProtocol.resizeFrame(size))) { _ in }
        },
        standing: { [weak self] in self?.changed() },
        settled: { [weak self] in
            guard let self, sizeNoteDue else { return }
            sizeNoteDue = false
            showSizeNote(atLimit: sizeNoteAtLimit)
        }))

    private let noticeLabel = OverlayLabel()
    private let sizeLabel = OverlayLabel()
    private let underline = PassThroughView()
    private var hovered: (row: Int, link: CellLink, path: String)?

    /// `fontKey` is where this place remembers its type size (UserDefaults),
    /// one per place as FONT_KEYS; nil remembers nothing. With `reconnect` a
    /// stream that ends for a reason that can pass is opened again by itself.
    public init(endpoints: PanelEndpoints, short: String, reconnect: Bool, fontKey: String?,
                strings: Strings, palette: TerminalPalette) {
        self.endpoints = endpoints
        self.short = short
        self.reconnect = reconnect
        self.fontKey = fontKey
        self.strings = strings
        self.palette = palette
        fontSize = fontKey.flatMap { TerminalFont.stored(UserDefaults.standard.object(forKey: $0)) } ?? TerminalFont.defaultSize
        // As xterm was built: \n is a new line, and 2000 rows of scrollback.
        let view = SessionTerminalView(frame: .zero, font: LiveTerminal.font(fontSize),
                                       options: TerminalOptions(convertEol: true, scrollback: 2000))
        terminal = view
        super.init(frame: .zero)
        view.pasteImage = { [weak self] in self?.pasteImage() ?? false }
        if !short.hasPrefix("antigravity:") { terminal.autoresizingMask = [.width, .height] }
        terminal.terminalDelegate = self
        // Plain addresses are no links: the window opens nothing for them.
        terminal.linkReporting = .none
        addSubview(terminal)
        underline.isHidden = true
        for view in [underline, noticeLabel, sizeLabel] as [NSView] { addSubview(view) }
        sizeLabel.alignment = .right
        applyPalette()
        addTrackingArea(NSTrackingArea(rect: .zero, options: [.mouseMoved, .mouseEnteredAndExited, .activeInKeyWindow, .inVisibleRect],
                                       owner: self))
        liveTerminals += 1
    }

    deinit { liveTerminals -= 1 }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError("not from a nib") }

    /// Connects. Call it once the view sits in its pane: the session is
    /// attached at the size the pane gives.
    public func open() {
        terminal.frame = bounds
        streamError = ""
        openStream()
    }

    /// Lets go of everything: no socket, task or timer is left.
    public func stop() {
        opening += 1
        pendingGrid?.cancel()
        pendingGrid = nil
        reflow = nil
        for task in [connecting, retry, sizeNoteTimer] { task?.cancel() }
        connecting = nil
        retry = nil
        sizeNoteTimer = nil
        closeSocket()
        follower.stop()
    }

    /// Text typed into the session, as a key button does.
    public func type(_ text: String) { sendBytes(Array(text.utf8)[...]) }

    /// One step of the type: 1 bigger, -1 smaller, 0 back to the default.
    public func stepFont(_ step: Int) {
        let next = TerminalFont.next(from: fontSize, step: step)
        guard next != fontSize else {
            // While earlier steps still wait to be fitted the note waits for them.
            if sizeNoteDue { sizeNoteAtLimit = step != 0 } else { showSizeNote(atLimit: step != 0) }
            return
        }
        setFont(next)
        if let fontKey {
            if next == TerminalFont.defaultSize { UserDefaults.standard.removeObject(forKey: fontKey) }
            else { UserDefaults.standard.set(next, forKey: fontKey) }
        }
        heldUntil = .now + TerminalFont.stepHold
        onFontStep?(TerminalFont.configValue(next))
        sizeNoteDue = true
        sizeNoteAtLimit = false
        follower.paneMoved()
    }

    // --- the stream -------------------------------------------------------------------

    private func openStream() {
        closeSocket()
        opening += 1
        let mine = opening
        connecting?.cancel()
        connecting = Task { [weak self] in await self?.connect(mine) }
    }

    private func connect(_ mine: Int) async {
        let answer = await fetchToken()
        guard mine == opening else { return }
        let token: String
        switch answer {
        case .token(let value): token = value
        case .refused(let why):
            let said = "\(strings["terminal_token_unavailable"]): \(why)"
            if reconnect { tryAgain(said) } else { setStreamError(said); onEnd?(said, false) }
            return
        }
        // The pane's own size, because attaching sets the session's for everyone.
        let geometry = fitted() ?? Geometry(cols: 80, rows: 24)
        let task = SocketCloses.session.webSocketTask(with: endpoints.pty(short: short, geometry: geometry))
        task.maximumMessageSize = TerminalProtocol.maxMessageBytes
        socket = task
        follower.connected(at: geometry)
        task.resume()
        do {
            try await task.send(.string(TerminalProtocol.authFrame(token: token)))
            while true {
                let message = try await task.receive()
                guard socket === task else { return }
                switch message {
                case .data(let data):
                    // Appended, never redrawn: the session's own output, in order.
                    // feed parses before it returns, so the piece is drawn once it is back.
                    let bytes = ArraySlice([UInt8](data))
                    if reflow != nil {
                        if reflow?.append(bytes) == true { fitGrid() }
                    } else {
                        feed(bytes)
                        if pendingGrid != nil && !follower.painting { requestGrid() }
                    }
                case .string(let text):
                    control(text)
                @unknown default:
                    break
                }
            }
        } catch {
            guard socket === task else { return }
            // The code the panel closed with, as the delegate heard it: after a
            // receive error task.closeCode may still be "invalid", which would
            // read a final 4000, 4001 or 4404 as a lost connection.
            let heard = await SocketCloses.shared.code(of: task)
            guard socket === task else { return }
            let reason = heard.reason.map { String(decoding: $0, as: UTF8.self) } ?? ""
            closed(code: heard.code, reason: reason)
        }
    }

    /// Fresh for every socket, never cached: the token lives as long as the
    /// panel's process.
    private func fetchToken() async -> TerminalProtocol.TokenAnswer {
        var request = URLRequest(url: endpoints.terminalToken, cachePolicy: .reloadIgnoringLocalAndRemoteCacheData)
        request.timeoutInterval = 10
        do {
            let (data, response) = try await URLSession.shared.data(for: request)
            return TerminalProtocol.token(status: (response as? HTTPURLResponse)?.statusCode ?? 0, body: data)
        } catch {
            return .refused(error.localizedDescription)
        }
    }

    private func control(_ text: String) {
        switch TerminalProtocol.control(text) {
        case .ready(let canWrite):
            writable = canWrite
            readOnly = !canWrite
            if attached {
                follower.ready(writable: canWrite)
                changed()
                return
            }
            attached = true
            failures = 0
            streamError = ""
            changed()
            onReady?()
            // The pane may have moved while the bridge was attaching.
            follower.ready(writable: canWrite)
        case .error(let message):
            actionError = message
            changed()
        case .unknown:
            break
        }
    }

    /// The terminal stays as it was: the last thing the session said is often
    /// what the operator needs while reading why it stopped.
    private func closed(code: Int, reason: String) {
        let wasAttached = attached
        socket = nil
        follower.closed()
        attached = false
        writable = false
        readOnly = false
        if reconnect && !TerminalReconnect.isFinal(code) {
            tryAgain(strings[TerminalReconnect.retriedKey(code)])
        } else {
            setStreamError(TerminalProtocol.closeMessage(code: code, reason: reason, strings: strings))
            onEnd?(streamError, wasAttached)
        }
    }

    private func tryAgain(_ why: String) {
        let delay = TerminalReconnect.delay(afterFailures: failures)
        failures += 1
        setStreamError("\(why) — \(strings["terminal_reconnecting"])")
        retry?.cancel()
        retry = Task { [weak self] in
            try? await Task.sleep(for: delay)
            guard !Task.isCancelled, let self else { return }
            retry = nil
            openStream()
        }
    }

    /// Its own close is not a lost connection: the socket is forgotten first.
    private func closeSocket() {
        let old = socket
        socket = nil
        attached = false
        writable = false
        readOnly = false
        follower.closed()
        old?.cancel(with: .normalClosure, reason: Data("panel closed".utf8))
    }

    private func sendBytes(_ bytes: ArraySlice<UInt8>) {
        guard attached, let socket else {
            actionError = strings["terminal_not_connected"]
            changed()
            return
        }
        // The read-only note follows the lease and clears when this view owns input.
        guard writable else { return }
        socket.send(.data(Data(bytes))) { _ in }
        if !actionError.isEmpty {
            actionError = ""
            changed()
        }
    }

    // --- the pane ---------------------------------------------------------------------

    /// The size to give the session, or nil when the pane has nothing to measure.
    private func fitted() -> Geometry? {
        let size = terminal.terminalDimensions
        return TerminalSizing.fitted(width: terminal.bounds.width, height: terminal.bounds.height, cols: size.cols, rows: size.rows)
    }

    // --- the type ---------------------------------------------------------------------

    private static func font(_ size: Int) -> NSFont {
        let points = CGFloat(size)
        return NSFont(name: "JetBrainsMono-Regular", size: points) ?? NSFont(name: "JetBrains Mono", size: points)
            ?? NSFont.monospacedSystemFont(ofSize: points, weight: .regular)
    }

    private func setFont(_ size: Int) {
        fontSize = size
        terminal.font = LiveTerminal.font(size)
        hideLink()
        changed()
    }

    private func adoptConfiguredFontSize() {
        guard configuredFontSize > 0, ContinuousClock.now >= heldUntil else { return }
        let size = TerminalFont.clamp(Double(configuredFontSize))
        guard size != fontSize else { return }
        setFont(size)
        follower.paneMoved()
    }

    private func showSizeNote(atLimit: Bool) {
        let size = terminal.terminalDimensions
        sizeNote = TerminalSizing.sizeNote(fontSize: fontSize, atLimit: atLimit, cols: size.cols, rows: size.rows, strings: strings)
        changed()
        sizeNoteTimer?.cancel()
        sizeNoteTimer = Task { [weak self] in
            try? await Task.sleep(for: TerminalSizing.sizeNoteShown)
            guard !Task.isCancelled, let self else { return }
            sizeNoteTimer = nil
            sizeNote = ""
            changed()
        }
    }

    /// Cmd with = / + / - / 0, while this terminal has the keys. AppKit offers a
    /// key equivalent to every view in the window, the terminal's after this.
    public override func performKeyEquivalent(with event: NSEvent) -> Bool {
        guard event.type == .keyDown, window?.firstResponder === terminal else { return super.performKeyEquivalent(with: event) }
        let flags = event.modifierFlags
        if expandAttachment(event) { return true }
        guard let step = TerminalFont.step(key: event.charactersIgnoringModifiers ?? "", command: flags.contains(.command),
                                           control: flags.contains(.control), option: flags.contains(.option)) else {
            return super.performKeyEquivalent(with: event)
        }
        stepFont(step)
        return true
    }

    // --- colours ----------------------------------------------------------------------

    private static func color(_ hex: String) -> NSColor {
        guard let (r, g, b) = TerminalPalette.rgb(hex) else { return .textColor }
        return NSColor(srgbRed: r, green: g, blue: b, alpha: 1)
    }

    private func applyPalette() {
        terminal.nativeBackgroundColor = LiveTerminal.color(palette.background)
        terminal.nativeForegroundColor = LiveTerminal.color(palette.foreground)
        terminal.caretColor = LiveTerminal.color(palette.cursor)
        terminal.selectedTextBackgroundColor = LiveTerminal.color(palette.selection)
        underline.color = LiveTerminal.color(palette.foreground)
        refreshOverlays()
    }

    // --- overlays ---------------------------------------------------------------------

    private func setStreamError(_ text: String) {
        streamError = text
        changed()
    }

    private func changed() {
        refreshOverlays()
        onStateChange?()
    }

    private func refreshOverlays() {
        let ground = LiveTerminal.color(palette.background).withAlphaComponent(0.92)
        let ink = LiveTerminal.color(palette.foreground)
        for (label, text) in [(noticeLabel, notice), (sizeLabel, sizeNote)] {
            label.stringValue = text
            label.isHidden = text.isEmpty
            label.textColor = ink
            label.backgroundColor = ground
        }
        needsLayout = true
    }

    /// The pane, watched as a ResizeObserver watches it: SwiftTerm says
    /// nothing when it is folded to no room at all.
    public override func setFrameSize(_ newSize: NSSize) {
        let moved = newSize != frame.size
        super.setFrameSize(newSize)
        guard moved else { return }
        guard short.hasPrefix("antigravity:") else { follower.paneMoved(); return }
        // A synchronized repaint addresses the old grid until its final
        // CSI ? 2026 l. Clamping those columns mid-frame loses text.
        guard reflow == nil else { return }
        guard attached && follower.painting else { fitGrid(); return }
        if pendingGrid == nil {
            pendingGrid = Task { [weak self] in
                try? await Task.sleep(for: .milliseconds(500))
                guard !Task.isCancelled else { return }
                self?.fitGrid()
            }
        }
    }

    private func feed(_ bytes: ArraySlice<UInt8>) {
        let piece = follower.arrived()
        mouseEncoding.feed(bytes)
        let previous = follower.completedPaints
        terminal.feed(byteArray: bytes)
        follower.parse(bytes, piece: piece)
        if short.hasPrefix("antigravity:"), !follower.painting, previous != follower.completedPaints {
            refreshPaint()
        }
    }

    // SwiftTerm's Core Graphics path draws a snapshot, not the live buffer.
    // A same-size layout updates its cursor and snapshot without changing
    // the cell count. Metal owns its snapshot and needs only a frame request.
    private func refreshPaint() {
        if !terminal.isUsingMetalRenderer && !terminal.inLiveResize {
            terminal.setFrameSize(terminal.frame.size)
        }
        terminal.requestRedraw()
    }

    public override func viewDidUnhide() {
        super.viewDidUnhide()
        if short.hasPrefix("antigravity:") { refreshPaint() }
    }

    private func requestGrid() {
        guard writable, let cell = cell(), bounds.width > 0, bounds.height > 0 else { fitGrid(); return }
        let size = Geometry(cols: Int(bounds.width / cell.width), rows: Int(bounds.height / cell.height))
        guard size.cols > 2, size.rows > 1, follower.requestGrid(size) else { fitGrid(); return }
        reflow = GridRepaint()
    }

    private func fitGrid() {
        pendingGrid?.cancel()
        pendingGrid = nil
        let redraw = reflow
        reflow = nil
        terminal.frame = bounds
        if let redraw, !redraw.bytes.isEmpty { feed(redraw.bytes[...]) }
        follower.paneMoved()
    }

    public override func layout() {
        super.layout()
        let inset: CGFloat = 6
        let width = max(0, bounds.width - inset * 2)
        noticeLabel.preferredMaxLayoutWidth = width
        let noticeHeight = min(noticeLabel.fittingSize.height, bounds.height / 2)
        noticeLabel.frame = NSRect(x: inset, y: inset, width: width, height: noticeHeight)
        let note = sizeLabel.fittingSize
        sizeLabel.frame = NSRect(x: max(inset, bounds.width - note.width - inset), y: bounds.height - note.height - inset,
                                 width: min(note.width, width), height: note.height)
    }

    // --- wiki links -------------------------------------------------------------------

    /// The cell grid: SwiftTerm draws rows from the top, cells of one size.
    private func cell(for dimensions: TerminalDimensions? = nil) -> CGSize? {
        let size = dimensions ?? terminal.terminalDimensions
        let whole = terminal.getOptimalFrameSize()
        guard size.cols > 0, size.rows > 0, whole.width > 0, whole.height > 0 else { return nil }
        return CGSize(width: whole.width / CGFloat(size.cols), height: whole.height / CGFloat(size.rows))
    }

    /// The link under a point in this view's coordinates.
    private func link(at point: NSPoint) -> (row: Int, link: CellLink, path: String)? {
        guard openCard != nil, !cards.isEmpty, let cell = cell() else { return nil }
        let local = terminal.convert(point, from: self)
        let col = Int(local.x / cell.width)
        let row = Int((terminal.bounds.height - local.y) / cell.height)
        // Plain rows need no cell widths. A candidate still needs the current
        // viewport to map wide characters to cells, including on mouse-down.
        guard local.x >= 0, local.y >= 0, row >= 0,
              terminal.visibleRowsText(row..<(row + 1)).first?.contains("[[") == true,
              let snapshot = terminal.terminalContentSnapshot(region: .viewport),
              row < snapshot.rows.count else { return nil }
        let cells = snapshot.rows[row].cells.map { TerminalCell(text: $0.text, width: $0.width) }
        for found in WikiLinks.inRow(cells) where found.start <= col && col < found.end {
            if let path = WikiLinks.cardPath(for: found.target, in: cards) { return (row, found, path) }
        }
        return nil
    }

    private func hideLink() {
        hovered = nil
        underline.isHidden = true
    }

    public override func mouseMoved(with event: NSEvent) {
        super.mouseMoved(with: event)
        let point = convert(event.locationInWindow, from: nil)
        guard let found = link(at: point), let cell = cell() else {
            if hovered != nil {
                hideLink()
                NSCursor.iBeam.set()
            }
            return
        }
        hovered = found
        let origin = terminal.convert(NSPoint(x: CGFloat(found.link.start) * cell.width,
                                              y: terminal.bounds.height - CGFloat(found.row + 1) * cell.height + 1), to: self)
        underline.frame = NSRect(x: origin.x, y: origin.y, width: CGFloat(found.link.end - found.link.start) * cell.width, height: 1)
        underline.isHidden = false
        NSCursor.pointingHand.set()
    }

    public override func mouseExited(with event: NSEvent) {
        super.mouseExited(with: event)
        hideLink()
    }

    /// A press on a link is the link's, not the session's.
    public override func hitTest(_ point: NSPoint) -> NSView? {
        let local = superview.map { convert(point, from: $0) } ?? point
        if bounds.contains(local), link(at: local) != nil { return self }
        return super.hitTest(point)
    }

    public override func mouseDown(with event: NSEvent) {
        guard let found = link(at: convert(event.locationInWindow, from: nil)) else {
            super.mouseDown(with: event)
            return
        }
        openCard?(found.path)
    }

    private func pasteImage() -> Bool {
        guard short.hasPrefix("codex:") else { return false }
        let types = NSPasteboard.general.types?.map(\.rawValue) ?? []
        switch TerminalPaste.action(session: short, types: types) {
        case .standard: return false
        case .send(let byte): send(source: terminal, data: [byte])
        case .unsupported:
            actionError = strings["terminal_image_format"]
            changed()
        }
        return true
    }

    private func expandAttachment(_ event: NSEvent) -> Bool {
        guard event.type == .keyDown, let window, event.window === window, window.firstResponder === terminal,
              let byte = TerminalShortcut.expand(session: short, key: event.charactersIgnoringModifiers ?? "",
                  physicalO: event.keyCode == kVK_ANSI_O,
                  controlOnly: event.modifierFlags.intersection([.control, .option, .shift, .command]) == .control) else { return false }
        send(source: terminal, data: [byte])
        return true
    }

    // SwiftTerm encodes Ctrl with the active layout. Recognize the physical
    // V key too, but leave every non-image keystroke to the terminal.
    private func handleInput(_ event: NSEvent) -> Bool {
        if event.type == .scrollWheel { return followWheel(event) }
        if expandAttachment(event) { return true }
        guard let window, event.window === window, window.firstResponder === terminal,
              event.modifierFlags.intersection([.control, .option, .shift, .command]) == .control,
              event.keyCode == kVK_ANSI_V || event.characters(byApplyingModifiers: []) == "v" else { return false }
        return pasteImage()
    }

    /// The wheel is taken before SwiftTerm sees it while this view is in a
    /// window: SwiftTerm's scrollWheel cannot be overridden from here, and it
    /// sends one report per wheel notch however far the notch asks to go.
    public override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        // The terminal taking the focus is a use of it (follower.used), as focusin is in the web.
        focusWatch = window?.observe(\.firstResponder, options: [.new]) { [weak self] window, _ in
            MainActor.assumeIsolated {
                guard let self, window.firstResponder === self.terminal else { return }
                self.follower.used()
            }
        }
        if window == nil {
            if let inputMonitor { NSEvent.removeMonitor(inputMonitor) }
            inputMonitor = nil
        } else if inputMonitor == nil {
            inputMonitor = NSEvent.addLocalMonitorForEvents(matching: [.scrollWheel, .keyDown]) { [weak self] event in
                let taken = MainActor.assumeIsolated { self?.handleInput(event) ?? false }
                return taken ? nil : event
            }
        }
    }

    /// A wheel event over the terminal of an application that tracks the
    /// mouse, as single-line reports (WheelFollower); true when it was taken.
    /// Shift held, and an application that does not track the mouse, are
    /// SwiftTerm's own: it scrolls its scrollback.
    private func followWheel(_ event: NSEvent) -> Bool {
        guard event.window === window, event.scrollingDeltaY != 0, !terminal.isHiddenOrHasHiddenAncestor else { return false }
        let point = terminal.convert(event.locationInWindow, from: nil)
        guard terminal.bounds.contains(point),
              let reports = wheelReports(at: point, delta: Double(event.scrollingDeltaY),
                                         mode: event.hasPreciseScrollingDeltas ? .pixel : .line,
                                         flags: event.modifierFlags) else { return false }
        if reports.count > 0 { follower.used() }
        for _ in 0..<reports.count { sendBytes(reports.bytes[...]) }
        return true
    }

    /// nil leaves the event to SwiftTerm. A fractional step is ours even
    /// before it adds up to a whole report.
    func wheelReports(at point: NSPoint, delta: Double, mode: WheelDeltaMode,
                      flags: NSEvent.ModifierFlags) -> (count: Int, bytes: [UInt8])? {
        guard !flags.contains(.shift), let input = terminal.terminalInputStateSnapshot(),
              input.mouseMode != .off, let cell = cell(for: input.dimensions) else {
            wheel = WheelFollower()
            return nil
        }
        let size = input.dimensions
        // AppKit counts up positive, the follower counts down positive.
        let lines = wheel.take(delta: -delta, mode: mode, cellHeight: cell.height, rows: size.rows)
        guard lines != 0 else { return (0, []) }
        let down = terminal.bounds.height - point.y
        let report = WheelReport.bytes(up: lines < 0, col: min(max(0, Int(point.x / cell.width)), size.cols - 1),
                                       row: min(max(0, Int(down / cell.height)), size.rows - 1),
                                       pixelX: Int(point.x), pixelY: Int(down),
                                       meta: flags.contains(.option), control: flags.contains(.control),
                                       encoding: mouseEncoding.encoding)
        return (abs(lines), report)
    }

    // --- TerminalViewDelegate -----------------------------------------------------------

    /// Typed keys, and what the terminal answers the session: as xterm's onData.
    public func send(source: TerminalView, data: ArraySlice<UInt8>) {
        follower.used()
        sendBytes(data)
    }

    public func sizeChanged(source: TerminalView, newCols: Int, newRows: Int) {
        hideLink()
        follower.paneMoved()
    }

    public func scrolled(source: TerminalView, position: Double) { hideLink() }
    public func setTerminalTitle(source: TerminalView, title: String) {}
    public func hostCurrentDirectoryUpdate(source: TerminalView, directory: String?) {}
    public func rangeChanged(source: TerminalView, startY: Int, endY: Int) {}
}

/// Debounces the steps taken at any terminal into one write of the panel's
/// size (PATCH /api/settings {"ui.terminal_font_size": n}), as main.js does.
@MainActor
public final class TerminalFontWriter {
    private let endpoints: PanelEndpoints
    private var pending: Task<Void, Never>?

    public init(endpoints: PanelEndpoints) { self.endpoints = endpoints }

    /// `value` as onFontStep gives it: 0 for the default.
    public func write(_ value: Int) {
        pending?.cancel()
        let url = endpoints.settings
        pending = Task {
            try? await Task.sleep(for: TerminalFont.writeDebounce)
            guard !Task.isCancelled else { return }
            if let failure = await SessionsModel.send(url, method: "PATCH", body: ["ui.terminal_font_size": value], timeout: 30) {
                NSLog("fleetdeck: the terminal size was not saved: %@", failure)
            }
        }
    }

    public func cancel() { pending?.cancel() }
}

/// A line over the terminal that the pointer goes through.
private final class OverlayLabel: NSTextField {
    init() {
        super.init(frame: .zero)
        isEditable = false
        isSelectable = false
        isBordered = false
        drawsBackground = true
        lineBreakMode = .byWordWrapping
        maximumNumberOfLines = 3
        font = .systemFont(ofSize: NSFont.smallSystemFontSize)
        isHidden = true
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError("not from a nib") }

    override func hitTest(_ point: NSPoint) -> NSView? { nil }
}

/// The hovered link's underline.
private final class PassThroughView: NSView {
    var color: NSColor = .textColor { didSet { needsDisplay = true } }
    override func hitTest(_ point: NSPoint) -> NSView? { nil }
    override func draw(_ dirtyRect: NSRect) {
        color.setFill()
        bounds.fill()
    }
}

/// The code and reason each terminal socket was closed with, as the
/// session's delegate hears them (URLSessionWebSocketDelegate didCloseWith).
final class SocketCloses: NSObject, URLSessionWebSocketDelegate, @unchecked Sendable {
    static let shared = SocketCloses()
    /// The terminals' session: one for the process, never invalidated.
    static let session = URLSession(configuration: .default, delegate: shared, delegateQueue: nil)

    private let lock = NSLock()
    // shortcut: a socket the panel closed itself may be heard and never asked
    // after, a few bytes each; clear them in closeSocket if terminals ever churn.
    private var heard: [Int: (code: Int, reason: Data?)] = [:]

    func urlSession(_ session: URLSession, webSocketTask: URLSessionWebSocketTask,
                    didCloseWith closeCode: URLSessionWebSocketTask.CloseCode, reason: Data?) {
        lock.withLock { heard[webSocketTask.taskIdentifier] = (closeCode.rawValue, reason) }
    }

    /// What the delegate heard of task's close, waited for a moment after the
    /// receive that failed: the two arrive in either order. With nothing heard
    /// it is what the task says, "invalid" for a connection that just went.
    func code(of task: URLSessionWebSocketTask) async -> (code: Int, reason: Data?) {
        let id = task.taskIdentifier
        for _ in 0..<25 {
            if let found = lock.withLock({ heard.removeValue(forKey: id) }) { return found }
            try? await Task.sleep(for: .milliseconds(20))
        }
        return (task.closeCode.rawValue, task.closeReason)
    }
}
