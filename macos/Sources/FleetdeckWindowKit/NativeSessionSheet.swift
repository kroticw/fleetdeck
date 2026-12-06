import AppKit
import FleetdeckCore
import SwiftUI

// The session sheet drawn natively over the board, in place of the board
// page's #session-panel (web/js/session.js, requests.js), behind the C
// interface of cmd/fleetdeck-window/nativesheet_darwin.h. Go calls every entry
// point on the main thread; the frame gives the sheet its place and the scrim
// around it (Frame.swift). Its calls to the window go out the way a page's do,
// through fleetdeckSurfaceMessage, and are fired and forgotten.
//
// Top to bottom: the head, the one row of cards the session worked on, and
// its live terminal (LiveTerminal.swift). Both rows are there, at their
// height, before the terminal is fitted, and never change it: every pane size
// is the session's, for everyone watching it (live-terminal.md §6). What comes
// and goes -- a Codex session's requests, the terminal's own notices -- lies
// over the terminal.

nonisolated(unsafe) private var liveSheets: Int32 = 0

/// The type size the sheet's terminal remembers (FONT_KEYS.screen in web/js/terminalfont.js).
private let screenFontKey = "fleetdeck-terminal-font-screen"

@MainActor @Observable
final class SessionSheetModel {
    let name: String
    let short: String
    private(set) var endpoints: PanelEndpoints?
    private(set) var snapshot: Snapshot?
    private(set) var history = CardsHistory()
    private(set) var requests: [CodexRequest] = []
    /// What the last answer or reading of the requests came to, in the server's words.
    private(set) var requestsSaid = ""
    private(set) var answering = false
    private(set) var choices: [String: RequestChoices] = [:]
    private(set) var terminal: LiveTerminal?
    /// The terminal's bridge has attached.
    private(set) var attached = false

    @ObservationIgnored private var themeChoice: String
    @ObservationIgnored private var terminalOpened = false
    @ObservationIgnored private var wantsFocus = false
    @ObservationIgnored private var requestsAt: Date?
    @ObservationIgnored private var tasks: [Task<Void, Never>] = []
    @ObservationIgnored private let feed = SnapshotFeed()
    @ObservationIgnored private let caller: SurfaceCaller
    @ObservationIgnored private var fontWriter: TerminalFontWriter?

    init(name: String, short: String, theme: String) {
        self.name = name
        self.short = short
        themeChoice = theme
        caller = SurfaceCaller(name: name)
        liveSheets += 1
    }

    deinit { liveSheets -= 1 }

    var strings: Strings { Strings(language: snapshot?.language) }
    var head: SessionHead { SessionHead.of(snapshot, short: short) }
    var isCodex: Bool { short.hasPrefix("codex:") }

    // --- the stream and the terminal ----------------------------------------------------

    func load(_ page: String) {
        stop()
        endpoints = PanelEndpoints(page: page)
        caller.origin = endpoints?.origin
        guard let endpoints else { return }
        fontWriter = TerminalFontWriter(endpoints: endpoints)
        feed.start(endpoints.snapshot, apply: { [weak self] in self?.apply($0) }, lost: {})
        // No reconnect: a stream that ended says why and stays ended, as the
        // page's sheet did; opening the session again opens a new one.
        let made = LiveTerminal(endpoints: endpoints, short: short, reconnect: false, fontKey: screenFontKey,
                                strings: strings, palette: palette())
        made.openCard = { [weak self] path in self?.openCard(path) }
        made.onFontStep = { [weak self] value in self?.fontWriter?.write(value) }
        made.onReady = { [weak self] in self?.attached = true }
        terminal = made
        terminalOpened = false
        if isCodex { refreshRequests() }
    }

    func stop() {
        feed.stop()
        fontWriter?.cancel()
        tasks.forEach { $0.cancel() }
        tasks = []
        history.cancel()
        guard let terminal else { return }
        if let window = terminal.window, let responder = window.firstResponder as? NSView, responder.isDescendant(of: terminal) {
            window.makeFirstResponder(nil)
        }
        terminal.stop()
        terminal.removeFromSuperview()
        self.terminal = nil
    }

    func apply(_ snap: Snapshot) {
        if snap != snapshot { snapshot = snap }
        if let request = history.snapshot(snap, short: short) { readCards(request) }
        pollRequests()
        guard let terminal else { return }
        terminal.strings = strings
        if terminal.cards != snap.cards { terminal.cards = snap.cards }
        terminal.configuredFontSize = snap.terminalFontSize
        recolour()
    }

    /// The terminal is in its pane with room: it attaches at the pane's size,
    /// and takes the keys if the window gave them to the sheet.
    func placed(_ view: LiveTerminal) {
        guard view === terminal, !terminalOpened else { return }
        terminalOpened = true
        view.open()
        // SwiftUI lays the pane out before it is in the window: the keys are
        // given once it is, on the next turn.
        if wantsFocus { DispatchQueue.main.async { [weak self] in self?.takeKeys() } }
    }

    func focus(_ fallback: NSView) {
        wantsFocus = true
        // A terminal not placed yet takes the keys once it is (placed).
        if terminal == nil { fallback.window?.makeFirstResponder(fallback) } else if terminalOpened { takeKeys() }
    }

    private func takeKeys() {
        guard let terminal, let window = terminal.window else { return }
        window.makeFirstResponder(terminal.terminal)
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

    // --- the window ---------------------------------------------------------------------

    func call(_ binding: String, _ args: Any) { caller.call(binding, args) }

    /// A card opens in the window's card sheet, in this one's place.
    func openCard(_ path: String) { call("fleetdeckOpen", ["kind": "card", "path": path]) }
    func close() { call("fleetdeckSheet", "close") }

    // --- the cards it worked on -------------------------------------------------------------

    private func readCards(_ request: Int) {
        guard let url = endpoints?.cards(short: short) else { return }
        tasks.append(Task { [weak self] in
            let got: Result<[SessionCard]?, Refusal> = await SessionSheetModel.get(url)
            guard !Task.isCancelled, let self else { return }
            history.answered(request, got.map { $0 ?? [] })
        })
    }

    // --- a Codex session's requests ----------------------------------------------------------

    private func pollRequests() {
        guard isCodex else { return }
        let waits = !(snapshot?.sessions.first { $0.short == short }?.needs ?? "").isEmpty
        let shown = !requests.isEmpty || !requestsSaid.isEmpty
        if RequestPoll.due(waits: waits, shown: shown, now: Date(), last: requestsAt) { refreshRequests() }
    }

    private func refreshRequests() {
        requestsAt = Date()
        guard let url = endpoints?.requests(id: short) else { return }
        tasks.append(Task { [weak self] in
            let got: Result<[CodexRequest]?, Refusal> = await SessionSheetModel.get(url)
            guard !Task.isCancelled, let self else { return }
            switch got {
            case .success(let list): requests = list ?? []
            case .failure(let why):
                requests = []
                if requestsSaid.isEmpty { requestsSaid = why.text }
            }
            let tokens = Set(requests.map(\.token))
            choices = choices.filter { tokens.contains($0.key) }
        })
    }

    /// Every answer is an explicit press, sent once; whatever it came to, what
    /// is pending now is read again.
    func answer(_ body: RequestAnswer) {
        guard !answering, let url = endpoints?.respond(id: short) else { return }
        answering = true
        requestsSaid = ""
        tasks.append(Task { [weak self] in
            let failure = await SessionSheetModel.post(url, body)
            guard !Task.isCancelled, let self else { return }
            answering = false
            if let failure { requestsSaid = failure.text }
            refreshRequests()
        })
    }

    func choose(_ option: String, question: String, in request: CodexRequest) {
        var made = choices[request.token] ?? RequestChoices()
        let answer = made.choose(option, for: question, in: request)
        choices[request.token] = made
        if let answer { self.answer(answer) }
    }

    // --- the panel's answers -------------------------------------------------------------

    nonisolated static func get<T: Decodable & Sendable>(_ url: URL) async -> Result<T, Refusal> {
        var request = URLRequest(url: url)
        request.timeoutInterval = 30
        request.cachePolicy = .reloadIgnoringLocalCacheData
        return await exchange(request).flatMap { data in
            do { return .success(try JSONDecoder().decode(T.self, from: data)) } catch { return .failure(Refusal(error.localizedDescription)) }
        }
    }

    nonisolated static func post(_ url: URL, _ body: RequestAnswer) async -> Refusal? {
        var request = URLRequest(url: url)
        request.httpMethod = "POST"
        request.timeoutInterval = 30
        // The server's guard answers 415 to anything else (internal/server/guard.go).
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = try? JSONEncoder().encode(body)
        if case .failure(let why) = await exchange(request) { return why }
        return nil
    }

    /// The body of a 2xx answer, or the error the panel gave ({"error": ...}),
    /// or why there was no answer.
    nonisolated private static func exchange(_ request: URLRequest) async -> Result<Data, Refusal> {
        do {
            let (data, response) = try await URLSession.shared.data(for: request)
            let code = (response as? HTTPURLResponse)?.statusCode ?? 0
            if (200..<300).contains(code) { return .success(data) }
            let said = (try? JSONSerialization.jsonObject(with: data) as? [String: Any])?["error"] as? String
            return .failure(Refusal(said ?? "HTTP \(code)"))
        } catch {
            return .failure(Refusal(error.localizedDescription))
        }
    }
}

// --- drawing -------------------------------------------------------------------------------

/// The rows above the terminal, each one line high for good (.s-head, .s-cards).
private let headHeight: CGFloat = 58
private let cardsHeight: CGFloat = 36

/// #session-panel: the head edge to edge over a rule, then the cards row and
/// the terminal in its rounded box, on the sheet's raised surface.
struct SessionSheetRoot: View {
    let model: SessionSheetModel

    var body: some View {
        VStack(spacing: 0) {
            SheetHead(model: model)
                .padding(.horizontal, 14)
                .frame(height: headHeight)
                .overlay(alignment: .bottom) { Rectangle().fill(Design.border).frame(height: 1) }
            VStack(spacing: Design.gap) {
                CardsRowView(model: model).frame(height: cardsHeight)
                ZStack(alignment: .bottom) {
                    if let terminal = model.terminal {
                        TerminalHost(terminal: terminal) { model.placed($0) }
                            .id(ObjectIdentifier(terminal))
                    }
                    RequestsView(model: model)
                }
                .padding(Design.gap)
                .background(RoundedRectangle(cornerRadius: Design.radius).fill(Design.surface))
                .overlay(RoundedRectangle(cornerRadius: Design.radius).strokeBorder(Design.border, lineWidth: 1))
                .clipShape(RoundedRectangle(cornerRadius: Design.radius))
            }
            .padding(.horizontal, Design.gapLg)
            .padding(.top, Design.gap)
            .padding(.bottom, Design.gapLg)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .font(Design.ui(Design.fsSm))
        .foregroundStyle(Design.text)
        .background(Design.surfaceRaised)
        .environment(\.accent, Accent(preset: model.snapshot?.accent))
    }
}

/// .s-head: the mark, the name with its state, model and folder under it; the
/// cost, the context and the round close button at the end.
private struct SheetHead: View {
    let model: SessionSheetModel

    var body: some View {
        let t = model.strings
        let head = model.head
        HStack(spacing: 10) {
            Avatar(mark: head.mark, size: 34, fontSize: 12)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 8) {
                    // The name is the list's own, and two sessions may share it:
                    // the short id under the pointer tells them apart.
                    Text(head.title).font(Design.ui(15, .semibold)).lineLimit(1).truncationMode(.tail).help(model.short)
                    StateChip(state: head.state, words: t[head.state.wordKey])
                }
                Text(head.meta).font(Design.mono(Design.fs2xs)).foregroundStyle(Design.textFaint)
                    .lineLimit(1).truncationMode(.middle)
            }
            Spacer(minLength: 8)
            Group {
                if !head.cost.isEmpty { Text(head.cost) }
                if !head.context.isEmpty { Text("ctx \(head.context)").help(t["context"]) }
            }
            .font(Design.mono(11.5))
            .foregroundStyle(Design.textMuted)
            .fixedSize()
            Button { model.close() } label: { Text("✕") }
                .buttonStyle(RoundIconButtonStyle(size: Design.button, foreground: Design.textMuted))
                .help(t["close_session"])
                .accessibilityLabel(t["close_session"])
        }
    }
}

/// .s-state: the session's state as a pill with a dot, in the accent while it
/// works, the attention colour while it waits, quiet when idle.
private struct StateChip: View {
    let state: SessionHead.State
    let words: String
    @Environment(\.accent) private var accent

    var body: some View {
        switch state {
        case .waiting: Badge(text: words, fill: Design.attnSoft, foreground: Design.attn, dot: true)
        case .idle: Badge(text: words, dot: true)
        case .working: Badge(text: words, fill: accent.soft, foreground: accent.color, dot: true)
        }
    }
}

/// .s-cards: one line whatever it says -- loading, none, failed, or the chain,
/// which scrolls sideways when it is long.
private struct CardsRowView: View {
    let model: SessionSheetModel

    var body: some View {
        let t = model.strings
        ScrollView(.horizontal) {
            HStack(spacing: Design.gapSm) {
                SectionLabel(text: t["session_cards"]).padding(.trailing, Design.gapSm)
                switch model.history.row {
                case .loading:
                    Text(t["session_cards_loading"]).foregroundStyle(Design.textMuted)
                case .none:
                    Text(t["session_cards_none"]).foregroundStyle(Design.textMuted)
                case .failed(let why):
                    Text("\(t["session_cards_failed"]): \(why)").fontWeight(.semibold).foregroundStyle(Design.danger)
                case .chain(let cards):
                    ForEach(Array(cards.enumerated()), id: \.offset) { i, card in
                        if i > 0 { Text("→").foregroundStyle(Design.textMuted) }
                        CardChip(card: card, hint: card.hint(t)) { model.openCard(card.path ?? "") }
                    }
                }
            }
            .font(Design.ui(Design.fsXs))
            .lineLimit(1)
            .padding(.top, 2)
            .frame(maxHeight: .infinity, alignment: .top)
        }
        .scrollIndicators(.automatic)
    }
}

/// .s-card: number, title and stage on a quiet capsule; an archived card is
/// dashed and does not open.
private struct CardChip: View {
    let card: SessionCard
    let hint: String
    let open: () -> Void

    var body: some View {
        let label = HStack(spacing: 6) {
            if let id = card.id, !id.isEmpty { Text(id).font(Design.mono(Design.fsXs, .semibold)).monospacedDigit() }
            // shortcut: cut by characters, not by the page's 28em; a ScrollView
            // proposes no width, so a frame cannot truncate here. Measure if it matters.
            Text(card.label.count > 44 ? card.label.prefix(43) + "…" : card.label)
            if let stage = card.stage, !stage.isEmpty { Text(stage).foregroundStyle(Design.textMuted) }
        }
        .font(Design.ui(Design.fsXs, .medium))
        .foregroundStyle(Design.text)
        .padding(.horizontal, 9)
        .frame(height: 24)
        if card.openable {
            Button(action: open) { label }
                .buttonStyle(HoverButtonStyle(radius: 999, fill: Design.neutralSoft))
                .help(hint)
        } else {
            label
                .background(Capsule().fill(Design.neutralSoft))
                .overlay(Capsule().strokeBorder(Design.borderStrong, style: StrokeStyle(lineWidth: 1, dash: [3, 2])))
                .opacity(0.75)
                .help(hint)
        }
    }
}

/// A Codex session's requests, over the foot of its terminal while there are any.
private struct RequestsView: View {
    let model: SessionSheetModel

    var body: some View {
        if !model.requests.isEmpty || !model.requestsSaid.isEmpty {
            VStack(alignment: .leading, spacing: 10) {
                if !model.requestsSaid.isEmpty {
                    Text(model.requestsSaid).font(.callout).foregroundStyle(.red).fixedSize(horizontal: false, vertical: true)
                }
                ForEach(Array(model.requests.enumerated()), id: \.offset) { _, request in
                    RequestRow(model: model, request: request)
                }
            }
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 10))
            .padding(8)
        }
    }
}

private struct RequestRow: View {
    let model: SessionSheetModel
    let request: CodexRequest

    var body: some View {
        let t = model.strings
        VStack(alignment: .leading, spacing: 6) {
            switch request.shape(t) {
            case .approval(let title, let command, let details):
                Text(title).font(.callout.bold())
                if let command { Text(command).font(.callout.monospaced()).textSelection(.enabled) }
                ForEach(details, id: \.self) { Text($0).font(.caption).foregroundStyle(.secondary) }
                HStack {
                    ForEach(CodexRequest.decisions, id: \.self) { decision in
                        Button(t["request_\(decision)"]) { model.answer(RequestAnswer(token: request.token, decision: decision)) }
                    }
                }
                .disabled(model.answering)
            case .choose(let questions):
                ForEach(questions, id: \.id) { q in
                    Text(q.header.flatMap { $0.isEmpty ? nil : $0 } ?? t["request_question"]).font(.callout.bold())
                    if let asked = q.question { Text(asked).font(.callout) }
                    HStack {
                        ForEach(q.options, id: \.self) { option in
                            let chosen = model.choices[request.token]?.chosen[q.id] == option
                            Button(option) { model.choose(option, question: q.id, in: request) }
                                .buttonStyle(chosen ? AnyButtonStyle(.borderedProminent) : AnyButtonStyle(.bordered))
                        }
                    }
                    .disabled(model.answering)
                }
            case .inTerminal(let lines):
                ForEach(lines, id: \.self) { Text($0).font(.callout).foregroundStyle(.secondary) }
            }
        }
    }
}

/// A button style chosen at run time.
private struct AnyButtonStyle: PrimitiveButtonStyle {
    private let make: (Configuration) -> AnyView

    init<S: PrimitiveButtonStyle>(_ style: S) { make = { AnyView(style.makeBody(configuration: $0)) } }

    func makeBody(configuration: Configuration) -> some View { make(configuration) }
}

// --- the sheet -------------------------------------------------------------------------------

/// The sheet's word on itself on a stand: that it is open on short, what its
/// cards row says, whether its terminal attached and has the keys, and its size.
struct StandSessionSheet: Encodable {
    var report = "sessionSheet"
    var short: String
    var cards: String
    var attached: Bool
    var focused: Bool
    var width: Int
    var height: Int
}

@MainActor
private final class NativeSessionSheet {
    let model: SessionSheetModel
    let host: NSHostingView<SessionSheetRoot>

    private var standTimer: Timer?
    private var standSaid = ""

    init(container: NSView, name: String, short: String, theme: String, onStand: Bool) {
        model = SessionSheetModel(name: name, short: short, theme: theme)
        host = NSHostingView(rootView: SessionSheetRoot(model: model))
        // The sheet's size is the frame's to set, never the content's.
        host.sizingOptions = []
        host.frame = container.bounds
        host.autoresizingMask = [.width, .height]
        container.addSubview(host)
        guard onStand else { return }
        standTimer = Timer.scheduledTimer(withTimeInterval: 0.5, repeats: true) { [weak self] _ in
            MainActor.assumeIsolated { self?.reportOnStand() }
        }
    }

    private func cardsWord() -> String {
        switch model.history.row {
        case .loading: "loading"
        case .none: "none"
        case .failed: "failed"
        case .chain(let cards): "chain:\(cards.count)"
        }
    }

    private var focused: Bool {
        guard let terminal = model.terminal else { return false }
        return terminal.window?.firstResponder === terminal.terminal
    }

    func report() -> StandSessionSheet {
        StandSessionSheet(short: model.short, cards: cardsWord(), attached: model.attached, focused: focused,
                          width: Int(host.bounds.width.rounded()), height: Int(host.bounds.height.rounded()))
    }

    private func reportOnStand() {
        guard model.endpoints != nil, let text = standJSON(report()),
              let value = try? JSONSerialization.jsonObject(with: Data(text.utf8)), text != standSaid else { return }
        standSaid = text
        model.call("fleetdeckStandReport", value)
    }

    /// One of the window's messages: theme.
    func receive(_ json: String) {
        guard let message = (try? JSONSerialization.jsonObject(with: Data(json.utf8))) as? [String: Any] else { return }
        if message["type"] as? String == "theme" { model.setTheme(message["choice"] as? String ?? "") }
    }

    func focus() { model.focus(host) }

    func destroy() {
        standTimer?.invalidate()
        standTimer = nil
        model.stop()
        if let window = host.window, let responder = window.firstResponder as? NSView, responder.isDescendant(of: host) {
            window.makeFirstResponder(nil)
        }
        host.removeFromSuperview()
    }

    /// The tests' view of the sheet: its head, its cards row, its terminal.
    func state() -> String {
        host.layoutSubtreeIfNeeded()
        let head = model.head
        let state: [String: Any] = [
            "title": head.title, "mark": head.mark, "state": head.state.rawValue, "meta": head.meta,
            "cards": cardsWord(), "terminal": model.terminal != nil, "inWindow": model.terminal?.window != nil,
            "focused": focused, "requests": model.requests.count,
        ]
        let data = (try? JSONSerialization.data(withJSONObject: state, options: [.sortedKeys])) ?? Data()
        return String(decoding: data, as: UTF8.self)
    }
}

private func sheet(_ pointer: UnsafeMutableRawPointer) -> NativeSessionSheet {
    Unmanaged<NativeSessionSheet>.fromOpaque(pointer).takeUnretainedValue()
}

@_cdecl("fd_native_sheet_create")
public func nativeSheetCreate(_ container: UnsafeMutableRawPointer, _ name: UnsafePointer<CChar>, _ short: UnsafePointer<CChar>,
                              _ theme: UnsafePointer<CChar>, _ onStand: Int32) -> UnsafeMutableRawPointer {
    let name = String(cString: name), short = String(cString: short), theme = String(cString: theme)
    nonisolated(unsafe) let container = container
    let made = autoreleasepool {
        MainActor.assumeIsolated {
            NativeSessionSheet(container: Unmanaged<NSView>.fromOpaque(container).takeUnretainedValue(),
                               name: name, short: short, theme: theme, onStand: onStand != 0)
        }
    }
    return Unmanaged.passRetained(made).toOpaque()
}

@_cdecl("fd_native_sheet_load")
public func nativeSheetLoad(_ pointer: UnsafeMutableRawPointer, _ url: UnsafePointer<CChar>) {
    let url = String(cString: url)
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { sheet(pointer).model.load(url) } }
}

@_cdecl("fd_native_sheet_receive")
public func nativeSheetReceive(_ pointer: UnsafeMutableRawPointer, _ json: UnsafePointer<CChar>) {
    let json = String(cString: json)
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { sheet(pointer).receive(json) } }
}

@_cdecl("fd_native_sheet_focus")
public func nativeSheetFocus(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { sheet(pointer).focus() } }
}

@_cdecl("fd_native_sheet_destroy")
public func nativeSheetDestroy(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool {
        MainActor.assumeIsolated { sheet(pointer).destroy() }
        Unmanaged<NativeSessionSheet>.fromOpaque(pointer).release()
    }
}

@_cdecl("fd_native_sheet_live")
public func nativeSheetLive() -> Int32 { liveSheets }

private let sheetStateText = ReturnedString()

/// Hands the sheet a snapshot as the stream would ("snapshot:<json>"), or
/// nothing (""), and answers what it shows, for the window's tests.
@_cdecl("fd_test_native_sheet_run")
public func testNativeSheetRun(_ pointer: UnsafeMutableRawPointer, _ command: UnsafePointer<CChar>) -> UnsafePointer<CChar> {
    let command = String(cString: command)
    nonisolated(unsafe) let pointer = pointer
    let text = autoreleasepool {
        MainActor.assumeIsolated {
            let made = sheet(pointer)
            if command.hasPrefix("snapshot:"), let snap = try? Snapshot.decode(Data(command.dropFirst("snapshot:".count).utf8)) {
                made.model.apply(snap)
            }
            return made.state()
        }
    }
    return sheetStateText.hand(text)
}
