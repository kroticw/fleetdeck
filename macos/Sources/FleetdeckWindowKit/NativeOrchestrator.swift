import AppKit
import FleetdeckCore
import SwiftUI

// The orchestrator's panel drawn natively, in place of the web page's
// orchestrator surface (web/js/orchestrator.js, and the update panel of
// web/js/header.js and update.js), behind the C interface of
// cmd/fleetdeck-window/nativeorchestrator_darwin.h. Go calls every entry point
// on the main thread. Its calls to the window go out the way a page's do,
// through fleetdeckSurfaceMessage; the window answers a call that has an
// answer with a {"type":"reply"} message.
//
// The column is the pinned orchestrator session's live terminal
// (LiveTerminal.swift), held while the session is listed and the panel is
// open: folding lets it go, unfolding attaches anew. Everything said beside it
// lies over it, never in a row of its own, so nothing that comes and goes
// resizes the session for everyone watching it (live-terminal.md §6).

nonisolated(unsafe) private var liveOrchestrators: Int32 = 0

@MainActor @Observable
final class OrchestratorModel {
    let name: String
    let pending = RequestModel()
    private(set) var endpoints: PanelEndpoints?
    private(set) var snapshot: Snapshot?
    private(set) var connected = false
    private(set) var everConnected = false
    /// The window's word, or the panel's own fold button.
    private(set) var folded = false
    var glass: String
    /// The window's theme: "light", "dark", or anything else for the system's.
    private var themeChoice = ""
    /// The pinned session's terminal while the panel holds one.
    private(set) var terminal: LiveTerminal?
    private(set) var update = UpdateState()
    /// Time for what the update panel says, in ms, moved while it shows a wait.
    private(set) var now = OrchestratorModel.clock()

    @ObservationIgnored private var terminalFor: String?
    @ObservationIgnored private var terminalOpened = false
    @ObservationIgnored private var focusOnPlacement = false
    @ObservationIgnored private let feed = SnapshotFeed()
    @ObservationIgnored private let caller: SurfaceCaller
    @ObservationIgnored private var fontWriter: TerminalFontWriter?
    @ObservationIgnored private var repaint: Timer?
    @ObservationIgnored private var knownCall = 0
    /// A stand holds the update panel in the state it opened, unsettled.
    @ObservationIgnored let standUpdate: UpdateReport?
    /// Where the update panel, its words and the terminal lie, in the panel's
    /// coordinates, as SwiftUI last laid them out: for the stand's report.
    @ObservationIgnored var updateBox: CGRect?
    @ObservationIgnored var updateWords: CGRect?
    @ObservationIgnored var terminalBox: CGRect?

    init(name: String, glass: String, standOpen: String) {
        self.name = name
        self.glass = glass
        pending.defaultOrchestratorTerminal = true
        caller = SurfaceCaller(name: name)
        standUpdate = UpdateReport.stand(opened: standOpen)
        liveOrchestrators += 1
    }

    deinit { liveOrchestrators -= 1 }

    static func clock() -> Int { Int(Date().timeIntervalSince1970 * 1000) }

    var strings: Strings { Strings(language: snapshot?.language) }
    var screen: OrchestratorScreen { OrchestratorScreen.of(snapshot, folded: folded) }
    var notes: [OrchestratorNote] {
        OrchestratorNotes.of(snapshot, connected: connected, everConnected: everConnected, strings: strings)
    }
    var updateShown: UpdateShown { UpdateShown(update, now: now, strings: strings) }

    // --- the snapshot stream -----------------------------------------------------------

    func load(_ page: String) {
        stop()
        endpoints = PanelEndpoints(page: page)
        caller.origin = endpoints?.origin
        guard let endpoints else { return }
        fontWriter = TerminalFontWriter(endpoints: endpoints)
        feed.start(endpoints.snapshot, apply: { [weak self] in self?.apply($0) }, lost: { [weak self] in self?.connected = false })
        repaint = Timer.scheduledTimer(withTimeInterval: Double(UpdateState.repaintEvery) / 1000, repeats: true) { [weak self] _ in
            MainActor.assumeIsolated { self?.tick() }
        }
        call("fleetdeckPageLoaded", "panel")
        if let standUpdate {
            took(standUpdate)
        } else {
            // A panel misses every report sent before it was there.
            knownCall = caller.call("fleetdeckUpdateKnown", NSNull())
        }
    }

    func stop() {
        pending.reset()
        feed.stop()
        repaint?.invalidate()
        repaint = nil
        fontWriter?.cancel()
        dropTerminal()
    }

    func apply(_ snap: Snapshot) {
        if snap != snapshot { snapshot = snap }
        connected = true
        everConnected = true
        sync()
    }

    // --- the terminal -----------------------------------------------------------------

    /// Holds a terminal for the session the panel shows, and none when it shows
    /// none; reopened only when that session changes, as syncTerminal does.
    func sync() {
        if let endpoints {
            pending.bind(snapshot?.orchestratorSession ?? "", endpoints, strings)
            pending.configure(snapshot)
            pending.pollRequests(snapshot)
        }
        var wanted: String?
        if case .terminal(let short) = screen { wanted = short }
        if wanted != terminalFor {
            dropTerminal()
            if let wanted, let endpoints { holdTerminal(wanted, endpoints) }
        }
        guard let terminal, let snapshot else { return }
        terminal.strings = strings
        if terminal.cards != snapshot.cards { terminal.cards = snapshot.cards }
        terminal.configuredFontSize = snapshot.terminalFontSize
        recolour()
    }

    private func holdTerminal(_ short: String, _ endpoints: PanelEndpoints) {
        let made = LiveTerminal(endpoints: endpoints, short: short, reconnect: true,
                                fontKey: "fleetdeck-terminal-font-orchestrator", strings: strings, palette: TerminalPalette(themeChoice: themeChoice, snapshot: snapshot))
        made.openCard = { [weak self] path in self?.call("fleetdeckOpen", ["kind": "card", "path": path]) }
        made.onFontStep = { [weak self] value in self?.fontWriter?.write(value) }
        terminal = made
        terminalFor = short
        terminalOpened = false
    }

    private func dropTerminal() {
        focusOnPlacement = false
        guard let terminal else { return }
        // A focused terminal would be kept by the window as its first responder.
        if let window = terminal.window, let responder = window.firstResponder as? NSView, responder.isDescendant(of: terminal) {
            window.makeFirstResponder(nil)
        }
        terminal.stop()
        terminal.removeFromSuperview()
        self.terminal = nil
        terminalFor = nil
    }

    /// The terminal is in its pane with room: it attaches at the pane's size.
    func placed(_ view: LiveTerminal) {
        guard view === terminal, !terminalOpened else { return }
        terminalOpened = true
        view.open()
        if focusOnPlacement {
            focusOnPlacement = false
            view.window?.makeFirstResponder(view.terminal)
        }
    }

    /// The terminal takes the keys; the panel does when it has none.
    func focus(_ fallback: NSView) {
        if let terminal, let window = terminal.window {
            window.makeFirstResponder(terminal.terminal)
        } else {
            // An unfolded terminal joins the window on the next layout pass.
            focusOnPlacement = terminal != nil
            fallback.window?.makeFirstResponder(fallback)
        }
    }

    private func recolour() {
        let next = TerminalPalette(themeChoice: themeChoice, snapshot: snapshot)
        if terminal?.palette != next { terminal?.palette = next }
    }

    // --- the window -------------------------------------------------------------------

    func call(_ binding: String, _ args: Any) { caller.call(binding, args) }

    func fold(_ folded: Bool) {
        setFolded(folded)
        call("fleetdeckPanel", ["side": "orchestrator", "folded": folded])
    }

    func setFolded(_ folded: Bool) {
        guard folded != self.folded else { return }
        self.folded = folded
        sync()
    }

    func setTheme(_ choice: String) {
        themeChoice = choice
        recolour()
    }

    // --- the name ---------------------------------------------------------------------

    /// The head's name is being edited.
    var editingLabel = false
    private(set) var labelError = ""

    /// rename writes the pinned session's own name, as the sessions list's
    /// rename does (PATCH /api/sessions/{sessionId}/label); empty clears it.
    func rename(_ label: String) {
        editingLabel = false
        guard let session = OrchestratorScreen.session(snapshot), let id = session.sessionId,
              let url = endpoints?.label(sessionId: id) else { return }
        let next = label.trimmingCharacters(in: .whitespacesAndNewlines)
        Task { [weak self] in
            let failure = await SessionsModel.send(url, method: "PATCH", body: ["label": next], timeout: 30)
            guard let self else { return }
            if let failure {
                labelError = "\(strings["label_save_failed"]): \(failure)"
                return
            }
            labelError = ""
            // Shown at once; the next snapshot replaces it with the panel's own.
            if var snap = snapshot, let i = snap.sessions.firstIndex(where: { $0.short == session.short }) {
                snap.sessions[i].label = next
                snapshot = snap
            }
        }
    }

    func openWizard() {
        guard let endpoints else { return }
        call("fleetdeckNavigate", OrchestratorNotes.wizard(origin: endpoints.origin, fleet: endpoints.fleet))
    }

    /// A reply to one of the panel's calls: the version the window already knows of.
    func replied(id: Int, ok: Bool, value: Any?) {
        guard id == knownCall, ok, let value = value as? [String: Any],
              let data = try? JSONSerialization.data(withJSONObject: value),
              let report = try? JSONDecoder().decode(UpdateReport.self, from: data) else { return }
        // Only a found version: "none" could only undo a report that came meanwhile.
        if report.step == "available" { took(report) }
    }

    // --- the update -------------------------------------------------------------------

    func took(_ report: UpdateReport) {
        now = OrchestratorModel.clock()
        update = update.progress(report, now: now)
    }

    /// A press of the update, from its button or from the window's bar.
    func pressUpdate() {
        now = OrchestratorModel.clock()
        let pressed = update.press(now: now)
        update = pressed.state
        if pressed.start { call("fleetdeckUpdate", NSNull()) }
    }

    private func tick() {
        guard update.needsRepaint else { return }
        now = OrchestratorModel.clock()
        if standUpdate == nil { update = update.settle(now: now) }
    }
}

// --- drawing -------------------------------------------------------------------------------

private let foldedBelow: CGFloat = 100
private let space = "orchestrator"

struct OrchestratorRoot: View {
    let model: OrchestratorModel

    var body: some View {
        GeometryReader { geo in
            Group {
                if model.folded || geo.size.width < foldedBelow {
                    OrchestratorStrip(model: model)
                } else {
                    OrchestratorColumn(model: model, width: geo.size.width)
                }
            }
            .frame(width: geo.size.width, height: geo.size.height, alignment: .top)
        }
        .coordinateSpace(name: space)
        .foregroundStyle(Design.text)
        .environment(\.accent, Accent(preset: model.snapshot?.accent))
    }
}

private struct OrchestratorStrip: View {
    let model: OrchestratorModel
    @Environment(\.accent) private var accent

    var body: some View {
        let t = model.strings
        // The only way back keeps a round target 36 pt across (scripts/standcheck minUnfoldTarget).
        Button { model.fold(false) } label: {
            Text("»").font(Design.ui(Design.fsMd, .semibold)).foregroundStyle(accent.strong)
                .frame(width: 36, height: 36).contentShape(Circle())
        }
        .buttonStyle(.borderless)
        .background(Circle().fill(Design.surfaceRaised).overlay(Circle().strokeBorder(Design.borderStrong, lineWidth: 1)))
        .help(t["column_unfold"])
        .accessibilityLabel(t["column_unfold"])
        .padding(.top, 6)
    }
}

private struct OrchestratorColumn: View {
    let model: OrchestratorModel
    let width: CGFloat

    var body: some View {
        VStack(spacing: 0) {
            // There before the terminal is fitted, one line high for good: a
            // head that grew would resize the session.
            OrchestratorHead(model: model).frame(height: 56)
            RequestPanel(model: model.pending)
            ZStack(alignment: .top) {
                Screen(model: model)
                Notes(model: model, width: width)
            }
        }
    }
}

/// .o-head: the pinned session's mark, its name with the pencil that renames
/// it over its model and folder, and the context it has used.
private struct OrchestratorHead: View {
    @State private var changing = false
    let model: OrchestratorModel
    @State private var draft = ""
    @FocusState private var focused: Bool
    @Environment(\.accent) private var accent

    var body: some View {
        let t = model.strings
        let session = OrchestratorScreen.session(model.snapshot)
        HStack(spacing: 9) {
            if let snap = model.snapshot, !(snap.orchestratorSession ?? "").isEmpty, let endpoints = model.endpoints {
                Button { changing = true } label: { Image(systemName: "arrow.left.arrow.right") }
                    .help(t["switch_lead"]).accessibilityLabel(t["switch_lead"])
                    .sheet(isPresented: $changing) { TransferSheet(endpoints: endpoints, snapshot: snap, card: nil) }
            }
            if let session { Avatar(mark: sessionMark(session)) }
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: 6) {
                    if model.editingLabel, let session {
                        TextField(session.name.flatMap { $0.isEmpty ? nil : $0 } ?? session.short, text: $draft)
                            .textFieldStyle(.plain)
                            .font(Design.ui(Design.fsSm, .semibold))
                            .padding(.horizontal, 4)
                            .padding(.vertical, 1)
                            .background(RoundedRectangle(cornerRadius: Design.radiusSm).fill(Design.surface))
                            .overlay(RoundedRectangle(cornerRadius: Design.radiusSm).strokeBorder(accent.color, lineWidth: 1))
                            .focused($focused)
                            .onSubmit { finish(save: true) }
                            .onExitCommand { finish(save: false) }
                            .onChange(of: focused) { _, now in if !now { finish(save: true) } }
                            .onAppear {
                                draft = session.label ?? ""
                                focused = true
                            }
                    } else {
                        Text(session.map { pickerLabel($0) } ?? t["not_pinned"])
                            .font(Design.ui(Design.fsSm, .semibold)).lineLimit(1).truncationMode(.tail)
                            .help(session?.short ?? "")
                        // Always shown, never only on hover; disabled with nothing to name.
                        Button { model.editingLabel = true } label: { Text("✎") }
                            .buttonStyle(RoundIconButtonStyle(foreground: Design.textMuted))
                            .disabled(session?.sessionId == nil)
                            .help(t["edit_label"])
                            .accessibilityLabel(t["edit_label"])
                    }
                }
                if !model.labelError.isEmpty {
                    Text(model.labelError).font(Design.ui(Design.fs2xs)).foregroundStyle(Design.danger).lineLimit(1)
                        .help(model.labelError)
                } else if let session {
                    let meta = metaLine(model: session.model, cwd: session.cwd)
                    if !meta.isEmpty {
                        Text(meta).font(Design.mono(Design.fs2xs)).foregroundStyle(Design.textFaint).lineLimit(1).truncationMode(.tail)
                    }
                }
            }
            Spacer(minLength: Design.gapSm)
            if session != nil {
                SessionViewToggle(model: model.pending, strings: t)
            }
            if let session, let reading = contextReading(session.context) {
                ContextMeter(reading: reading, strings: t, width: 36, barFirst: false, levels: false)
            }
            RequestButton(model: model.pending)
            Button { model.fold(true) } label: { Text("«") }
                .buttonStyle(RoundIconButtonStyle())
                .help(t["column_fold"])
                .accessibilityLabel(t["column_fold"])
        }
        .padding(.horizontal, 12)
        .padding(.top, 2)
    }

    /// The operator's name for the session, else the daemon's, else its short id (pickerLabel in orchestrator.js).
    private func pickerLabel(_ s: Session) -> String {
        [s.label, s.name].compactMap { $0 }.first { !$0.isEmpty } ?? s.short
    }

    /// Enter and losing focus save, Esc discards; only the first of them counts.
    private func finish(save: Bool) {
        guard model.editingLabel else { return }
        if save { model.rename(draft) } else { model.editingLabel = false }
    }
}

private struct Screen: View {
    let model: OrchestratorModel

    var body: some View {
        let t = model.strings
        switch model.screen {
        case .terminal(let short):
            // ExecutorChat owns both views. Replacing it with a terminal
            // here would discard the live reply, draft and start time.
            if let api = model.endpoints {
                let showingTerminal = model.pending.terminalMode
                ExecutorChat(short: short, endpoints: api, strings: t, snapshot: model.snapshot,
                             pending: model.pending, terminal: model.terminal,
                             placed: { model.placed($0) },
                             onOpenCard: { model.call("fleetdeckOpen", ["kind": "card", "path": $0]) })
                    .id("chat:\(short)")
                    .onGeometryChange(for: CGRect?.self) { proxy in
                        showingTerminal ? proxy.frame(in: .named(space)) : nil
                    } action: { model.terminalBox = $0 }
                    .onDisappear { model.terminalBox = nil }
            } else if let terminal = model.terminal {
                TerminalHost(terminal: terminal) { model.placed($0) }
                    .id(ObjectIdentifier(terminal))
                    .onGeometryChange(for: CGRect.self) { $0.frame(in: .named(space)) } action: { model.terminalBox = $0 }
                    .onDisappear { model.terminalBox = nil }
            }
        case .stopped(let short):
            if let endpoints = model.endpoints {
                if !model.pending.terminalMode {
                    ExecutorChat(short: short, endpoints: apiOrEndpoints(endpoints), strings: t, snapshot: model.snapshot,
                                 pending: model.pending, terminal: nil,
                                 placed: { _ in },
                                 onOpenCard: { model.call("fleetdeckOpen", ["kind": "card", "path": $0]) })
                        .id("stopped-chat:\(short)")
                } else {
                    ResumeOrchestrator(short: short, endpoints: endpoints, strings: t).id(short)
                }
            }
        case .empty(let reason):
            VStack(alignment: .leading, spacing: 8) {
                Text(t["not_pinned"]).font(.headline)
                Text(t[reason]).font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                Button(t["orchestrator_wizard"]) { model.openWizard() }
                    .buttonStyle(.borderedProminent)
                    .help(t["orchestrator_wizard_hint"])
            }
            .padding(12)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        case .connecting:
            Text(t["connecting"]).font(.callout).foregroundStyle(.secondary)
                .padding(12)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        case .folded:
            Color.clear
        }
    }

    private func apiOrEndpoints(_ e: PanelEndpoints) -> PanelEndpoints { e }
}

private struct ResumeOrchestrator: View {
    let short: String
    let endpoints: PanelEndpoints
    let strings: Strings
    @State private var busy = false
    @State private var issue = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(strings["session_stopped"]).font(.headline)
            Button(strings[busy ? "dock_resuming" : "dock_resume"]) {
                busy = true
                issue = ""
                Task {
                    do throws(Refusal) {
                        try await PanelClient(endpoints: endpoints).resume(short: short)
                        // The snapshot feed replaces this view with the terminal.
                    } catch {
                        issue = error.text
                        busy = false
                    }
                }
            }
            .buttonStyle(.borderedProminent)
            .disabled(busy)
            if !issue.isEmpty { Text(issue).font(.callout).foregroundStyle(.secondary) }
        }
        .padding(12)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }
}

/// What lies over the top of the terminal: the update's panel, then the notes.
private struct Notes: View {
    let model: OrchestratorModel
    let width: CGFloat

    var body: some View {
        let shown = model.updateShown
        let panel = UpdateShown.panelShown(model.update, shown: shown, columnWidth: width,
                                           terminalHeight: model.terminal == nil ? nil : model.terminalBox?.height ?? 1)
        VStack(alignment: .leading, spacing: 6) {
            if panel {
                UpdatePanel(model: model, shown: shown)
            }
            ForEach(model.notes, id: \.text) { note in
                Text(note.text)
                    .font(.caption)
                    .foregroundStyle(note.problem ? AnyShapeStyle(.red) : AnyShapeStyle(.secondary))
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 4)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 8))
                    .allowsHitTesting(false)
            }
        }
        .padding(CGFloat(UpdateShown.inset))
        .onChange(of: panel) { if !panel { model.updateBox = nil } }
    }
}

private struct UpdatePanel: View {
    let model: OrchestratorModel
    let shown: UpdateShown

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(shown.text)
                .font(.callout)
                .foregroundStyle(shown.problem ? AnyShapeStyle(.red) : AnyShapeStyle(.primary))
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
                .onGeometryChange(for: CGRect.self) { $0.frame(in: .named(space)) } action: { model.updateWords = $0 }
            if let button = shown.button {
                Button(button.label) { model.pressUpdate() }
                    .controlSize(.small)
                    .disabled(!button.enabled)
            }
        }
        .padding(10)
        .background(model.glass == "opaque" ? AnyShapeStyle(Color(nsColor: .windowBackgroundColor)) : AnyShapeStyle(.regularMaterial),
                    in: RoundedRectangle(cornerRadius: 12))
        .onGeometryChange(for: CGRect.self) { $0.frame(in: .named(space)) } action: { model.updateBox = $0 }
        .accessibilityElement(children: .contain)
    }
}

/// The terminal's pane. It opens the terminal once the pane has room, so the
/// session is attached at the pane's size, not at a guess.
struct TerminalHost: NSViewRepresentable {
    weak var terminal: LiveTerminal?
    let placed: (LiveTerminal) -> Void

    func makeNSView(context: Context) -> TerminalSlot { TerminalSlot() }

    func updateNSView(_ slot: TerminalSlot, context: Context) {
        guard let terminal else { return }
        slot.placed = placed
        slot.hold(terminal)
    }
}

final class TerminalSlot: NSView {
    var placed: ((LiveTerminal) -> Void)?
    private weak var held: LiveTerminal?

    func hold(_ terminal: LiveTerminal) {
        guard held !== terminal else { return }
        held?.removeFromSuperview()
        held = terminal
        terminal.frame = bounds
        terminal.autoresizingMask = [.width, .height]
        addSubview(terminal)
        needsLayout = true
    }

    override func layout() {
        super.layout()
        guard let held, bounds.width > 0, bounds.height > 0 else { return }
        held.frame = bounds
        placed?(held)
    }
}

// --- the panel -----------------------------------------------------------------------------

@MainActor
private final class NativeOrchestratorPanel {
    let model: OrchestratorModel
    let ground: PanelGround
    let host: NSHostingView<OrchestratorRoot>

    private var standTimer: Timer?
    private var standSaid: [String: String] = [:]
    private let reportsUpdate: Bool

    init(container: NSView, name: String, glass: String, onStand: Bool, standOpen: String) {
        model = OrchestratorModel(name: name, glass: glass, standOpen: onStand ? standOpen : "")
        reportsUpdate = onStand && model.standUpdate != nil
        ground = PanelGround(frame: container.bounds)
        ground.paintsGround = glass == "opaque"
        ground.autoresizingMask = [.width, .height]
        host = NSHostingView(rootView: OrchestratorRoot(model: model))
        host.sizingOptions = []
        host.frame = ground.bounds
        host.autoresizingMask = [.width, .height]
        ground.addSubview(host)
        container.addSubview(ground)
        guard onStand else { return }
        standTimer = Timer.scheduledTimer(withTimeInterval: 0.5, repeats: true) { [weak self] _ in
            MainActor.assumeIsolated { self?.reportOnStand() }
        }
    }

    /// The reports the orchestrator page sent on a stand that the stand still
    /// gates on: its fit, the edges down its terminal, and, held in a state of
    /// Check for Updates…, its update panel.
    func reports() -> [any Encodable] {
        ground.layoutSubtreeIfNeeded()
        let probe = StandProbe(ground: ground, host: host, glass: model.glass, folded: model.folded)
        var out: [any Encodable] = [probe.fit(surface: "orchestrator")]
        // Folded, or with no session to show, the panel has no terminal and so
        // no bar down one: that is said, as the page said it, not left unsaid.
        if let terminal = model.terminal, terminal.window != nil {
            out.append(scroll(terminal.terminal))
        } else {
            out.append(StandTerminalScroll(barWidth: 0, knobOpacity: 0))
        }
        if reportsUpdate { out.append(updateReport()) }
        return out
    }

    /// SwiftTerm's scroller takes room only in the legacy style and shown; the
    /// overlay knob is its own view, faded out at rest.
    private func scroll(_ view: NSView) -> StandTerminalScroll {
        var bar: CGFloat = 0, knob: CGFloat = 0
        for sub in view.subviews where !sub.isHidden {
            if let scroller = sub as? NSScroller, scroller.scrollerStyle == .legacy, scroller.alphaValue > 0 {
                bar = scroller.frame.width
            }
            if sub.identifier?.rawValue == "SwiftTermOverlayScrollerIndicator" { knob = sub.alphaValue }
        }
        return StandTerminalScroll(barWidth: bar, knobOpacity: knob)
    }

    private func updateReport() -> StandUpdatePanel {
        let shown = model.updateShown
        let box = model.updateBox
        return StandUpdatePanel(text: shown.text, button: shown.button != nil, problem: shown.problem, shown: box != nil,
                                box: box, words: model.updateWords, termTop: model.terminalBox?.minY, pageWidth: host.bounds.width)
    }

    private func reportOnStand() {
        guard model.endpoints != nil else { return }
        for report in reports() {
            guard let text = standJSON(report),
                  let value = try? JSONSerialization.jsonObject(with: Data(text.utf8)) else { continue }
            let kind = String(describing: type(of: report))
            if standSaid[kind] == text { continue }
            standSaid[kind] = text
            model.call("fleetdeckStandReport", value)
        }
    }

    /// One of the window's messages: theme, glass, folded,
    /// focusTerminal, update, updateProgress, reply.
    func receive(_ json: String) {
        guard let message = (try? JSONSerialization.jsonObject(with: Data(json.utf8))) as? [String: Any] else { return }
        switch message["type"] as? String {
        case "theme":
            // The window gives the whole app the theme's appearance; a view's
            // own kept the native sessions panel alive past its destroy on
            // macOS 26. Only the terminal's colours follow.
            model.setTheme(message["choice"] as? String ?? "")
        case "glass":
            if let glass = message["glass"] as? String {
                model.glass = glass
                ground.paintsGround = glass == "opaque"
            }
        case "folded":
            model.setFolded(message["folded"] as? Bool == true)
        case "focusTerminal":
            focus()
        case "update":
            model.pressUpdate()
        case "updateProgress":
            model.took(UpdateReport(step: message["step"] as? String ?? "", reason: message["reason"] as? String ?? "",
                                    detail: message["detail"] as? String ?? ""))
        case "reply":
            model.replied(id: message["id"] as? Int ?? 0, ok: message["ok"] as? Bool == true, value: message["value"])
        default:
            break
        }
    }

    func focus() { model.focus(host) }

    func destroy() {
        standTimer?.invalidate()
        standTimer = nil
        model.stop()
        if let window = host.window, let responder = window.firstResponder as? NSView, responder.isDescendant(of: host) {
            window.makeFirstResponder(nil)
        }
        ground.removeFromSuperview()
    }

    /// The tests' view of the panel: what it shows, and whether the terminal has the keys.
    func state() -> String {
        ground.layoutSubtreeIfNeeded()
        var screen = ""
        switch model.screen {
        case .connecting: screen = "connecting"
        case .terminal(let short): screen = "terminal:\(short)"
        case .stopped(let short): screen = "stopped:\(short)"
        case .empty(let reason): screen = "empty:\(reason)"
        case .folded: screen = "folded"
        }
        let terminal = model.terminal
        let focused = terminal.map { $0.window?.firstResponder === $0.terminal } ?? false
        let state: [String: Any] = [
            "screen": screen, "terminal": terminal != nil, "inWindow": terminal?.window != nil, "focused": focused,
            "notes": model.notes.map(\.text), "update": model.updateShown.text, "folded": model.folded,
        ]
        let data = (try? JSONSerialization.data(withJSONObject: state, options: [.sortedKeys])) ?? Data()
        return String(decoding: data, as: UTF8.self)
    }
}

private func orchestrator(_ pointer: UnsafeMutableRawPointer) -> NativeOrchestratorPanel {
    Unmanaged<NativeOrchestratorPanel>.fromOpaque(pointer).takeUnretainedValue()
}

@_cdecl("fd_native_orchestrator_create")
public func nativeOrchestratorCreate(_ container: UnsafeMutableRawPointer, _ name: UnsafePointer<CChar>,
                                     _ glass: UnsafePointer<CChar>, _ onStand: Int32,
                                     _ standOpen: UnsafePointer<CChar>) -> UnsafeMutableRawPointer {
    let name = String(cString: name), glass = String(cString: glass), standOpen = String(cString: standOpen)
    nonisolated(unsafe) let container = container
    let made = autoreleasepool {
        MainActor.assumeIsolated {
            NativeOrchestratorPanel(container: Unmanaged<NSView>.fromOpaque(container).takeUnretainedValue(),
                                    name: name, glass: glass, onStand: onStand != 0, standOpen: standOpen)
        }
    }
    return Unmanaged.passRetained(made).toOpaque()
}

@_cdecl("fd_native_orchestrator_load")
public func nativeOrchestratorLoad(_ pointer: UnsafeMutableRawPointer, _ url: UnsafePointer<CChar>) {
    let url = String(cString: url)
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { orchestrator(pointer).model.load(url) } }
}

@_cdecl("fd_native_orchestrator_receive")
public func nativeOrchestratorReceive(_ pointer: UnsafeMutableRawPointer, _ json: UnsafePointer<CChar>) {
    let json = String(cString: json)
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { orchestrator(pointer).receive(json) } }
}

@_cdecl("fd_native_orchestrator_focus")
public func nativeOrchestratorFocus(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { orchestrator(pointer).focus() } }
}

@_cdecl("fd_native_orchestrator_destroy")
public func nativeOrchestratorDestroy(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool {
        MainActor.assumeIsolated { orchestrator(pointer).destroy() }
        Unmanaged<NativeOrchestratorPanel>.fromOpaque(pointer).release()
    }
}

@_cdecl("fd_native_orchestrator_live")
public func nativeOrchestratorLive() -> Int32 { liveOrchestrators }

private let orchestratorReportsText = ReturnedString()
private let orchestratorStateText = ReturnedString()

/// The panel's stand reports as laid out now, one JSON array, for the window's tests.
@_cdecl("fd_test_native_orchestrator_reports")
public func testNativeOrchestratorReports(_ pointer: UnsafeMutableRawPointer) -> UnsafePointer<CChar> {
    nonisolated(unsafe) let pointer = pointer
    let text = autoreleasepool {
        MainActor.assumeIsolated { "[" + orchestrator(pointer).reports().compactMap(standJSON).joined(separator: ",") + "]" }
    }
    return orchestratorReportsText.hand(text)
}

/// Hands the panel a snapshot as the stream would ("snapshot:<json>"), or
/// nothing (""), and answers what it shows, for the window's tests.
@_cdecl("fd_test_native_orchestrator_run")
public func testNativeOrchestratorRun(_ pointer: UnsafeMutableRawPointer, _ command: UnsafePointer<CChar>) -> UnsafePointer<CChar> {
    let command = String(cString: command)
    nonisolated(unsafe) let pointer = pointer
    let text = autoreleasepool {
        MainActor.assumeIsolated {
            let panel = orchestrator(pointer)
            if command.hasPrefix("snapshot:"), let snap = try? Snapshot.decode(Data(command.dropFirst("snapshot:".count).utf8)) {
                panel.model.apply(snap)
            }
            return panel.state()
        }
    }
    return orchestratorStateText.hand(text)
}
