import AppKit
import FleetdeckCore
import FleetdeckGoExports
import SwiftUI

// The wizard, behind the C interface of cmd/fleetdeck-window/wizard_darwin.h:
// the setup page (web/js/setup.js, .setup-* and .wizard-* in web/app.css)
// drawn natively on the window's wall. Asked of the panel, it opens on the
// folder step while the panel has no configuration (its setup surface answers
// /api/setup) and on the orchestrator step once it has one; it makes the
// workspace, waits for the panel to take over, and appoints the fleet's
// orchestrator through the panel's API, reading the sessions from the
// panel's snapshot stream. Open and Skip -- and, for a stand, what it shows
// -- go to the window through fleetdeckWizard. Its words and rules are
// FleetdeckCore's (Wizard.swift). Go calls every entry point on the main
// thread.

nonisolated(unsafe) private var liveWizards: Int32 = 0

@MainActor @Observable
final class WizardModel {
    private(set) var page: WizardPage
    private(set) var step: WizardStep = .loading

    // The folder step.
    var form = SetupForm()
    private(set) var creating = false

    // The orchestrator step.
    /// What the folder step did, carried into this one.
    private(set) var made: [FleetStep] = []
    private(set) var preview: OrchestratorPreview?
    private(set) var snapshot: Snapshot?
    private(set) var chosen = ""
    private(set) var busy = false
    /// An appointment went through: Open is offered.
    private(set) var appointed = false
    var briefShown = false

    // What the last press came to, on either step.
    private(set) var error = ""
    private(set) var steps: [FleetStep] = []
    private(set) var status = ""

    @ObservationIgnored private let feed = SnapshotFeed()
    @ObservationIgnored private var client: PanelClient?
    @ObservationIgnored weak var view: NSView?
    @ObservationIgnored private var said = ""
    /// Bumped by every show: an answer to an earlier one is not wanted.
    @ObservationIgnored private var round = 0

    init(page: WizardPage) {
        self.page = page
        liveWizards += 1
        show(page)
    }

    deinit { liveWizards -= 1 }

    var strings: Strings { Strings(language: snapshot?.language ?? page.language) }
    var fleet: String { page.fleet ?? "" }
    var accent: Accent { Accent(preset: snapshot?.accent) }
    var opaque: Bool { page.glass == "opaque" }
    var rows: [WizardSession] { wizardRows(snapshot, fleet: fleet, strings) }
    var listNote: String { wizardListNote(snapshot, fleet: fleet, strings) }
    var warning: WizardWarning? { wizardWarning(snapshot, fleet: fleet, chosen: chosen, strings) }
    var canAssign: Bool {
        guard let snapshot, (snapshot.orchestratorSession ?? "").isEmpty else { return false }
        return snapshot.sessions.contains { $0.short == chosen && canAppoint($0, in: snapshot) }
    }
    var selectedExecutor = "claude"
    var useCodex: Bool {
        get { selectedExecutor == "codex" }
        set { selectedExecutor = newValue ? "codex" : "claude" }
    }
    var canStart: Bool {
        guard (snapshot?.orchestratorSession ?? "").isEmpty else { return false }
        switch selectedExecutor {
        case "codex": return preview?.codex == true
        case "junie": return preview?.junie == true || snapshot?.junieEnabled == true
        case "antigravity": return preview?.antigravity == true || snapshot?.antigravityEnabled == true
        default: return preview?.canStart == true
        }
    }

    /// Put up, or asked for again (Cmd+R): the panel asked afresh which step.
    func show(_ page: WizardPage) {
        stop()
        round += 1
        self.page = page
        step = .loading
        form = SetupForm()
        creating = false
        made = []
        preview = nil
        selectedExecutor = "claude"
        snapshot = nil
        chosen = ""
        busy = false
        appointed = false
        clearOutcome()
        client = page.endpoints.map { PanelClient(endpoints: $0) }
        reportLater()
        guard let client else { return }
        let asked = round
        Task { [weak self] in
            let state = await client.setupState()
            guard let self, self.round == asked else { return }
            self.took(state)
        }
    }

    func stop() { feed.stop() }

    /// What the panel said of its setup.
    func took(_ state: SetupState) {
        switch state {
        case .folder(let proposed):
            step = .folder
            form = SetupForm(path: proposed)
        case .configured:
            enterOrchestrator(made: [])
        }
        reportLater()
    }

    private func clearOutcome() {
        error = ""
        steps = []
        status = ""
    }

    // --- the folder step ---------------------------------------------------------------

    /// The folder chooser, inside home as the start screen's.
    func choose(in window: NSWindow?) {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.canCreateDirectories = true
        panel.allowsMultipleSelection = false
        panel.message = strings["setup_choose_message"]
        panel.directoryURL = URL(fileURLWithPath: NSHomeDirectory())
        let finish: (NSApplication.ModalResponse) -> Void = { [weak self, weak panel] response in
            guard response == .OK, let url = panel?.url else { return }
            self?.chose(url.path)
        }
        if let window { panel.beginSheetModal(for: window, completionHandler: finish) } else { panel.begin(completionHandler: finish) }
    }

    /// A folder chosen: one outside home is refused.
    func chose(_ folder: String, home: String = NSHomeDirectory()) {
        let path = URL(fileURLWithPath: folder).standardizedFileURL.path
        let root = URL(fileURLWithPath: home).standardizedFileURL.path
        guard path == root || path.hasPrefix(root + "/") else {
            error = "\(folder) is not a folder inside the home directory \(home)"
            reportLater()
            return
        }
        error = ""
        form.chose(path)
        reportLater()
    }

    func create() {
        guard step == .folder, !creating else { return }
        clearOutcome()
        if let refusal = form.refusal {
            error = strings[refusal]
            reportLater()
            return
        }
        guard let client else { return }
        creating = true
        reportLater()
        let asked = round
        let setup = form
        Task { [weak self] in
            do throws(Refusal) {
                let made = try await client.runSetup(setup)
                guard let self, self.round == asked, self.tookSetup(made) else { return }
                let took = await Handover.wait(answers: { await client.panelAnswers() },
                                               pause: { try? await Task.sleep(for: Handover.pause) })
                guard self.round == asked else { return }
                self.handedOver(took, made: made.steps)
            } catch {
                guard let self, self.round == asked else { return }
                self.error = error.text
                self.creating = false
                self.reportLater()
            }
        }
    }

    /// What the setup did, step by step; whether it went through, and the
    /// panel is to be waited for until it takes over from its setup surface.
    func tookSetup(_ made: FleetMade) -> Bool {
        steps = made.steps
        status = strings[made.ok ? "setup_opening" : "setup_failed"]
        if !made.ok { creating = false }
        reportLater()
        return made.ok
    }

    /// The panel took over, or never did in the wait.
    func handedOver(_ took: Bool, made: [FleetStep]) {
        if took {
            enterOrchestrator(made: made)
            return
        }
        status = strings["setup_no_handover"]
        creating = false
        reportLater()
    }

    // --- the orchestrator step ---------------------------------------------------------

    func enterOrchestrator(made: [FleetStep]) {
        step = .orchestrator
        self.made = made
        creating = false
        clearOutcome()
        reportLater()
        guard let endpoints = page.endpoints, let client else { return }
        feed.start(endpoints.snapshot, apply: { [weak self] in self?.applied($0) }, lost: {})
        let asked = round
        let lang = langCode(strings)
        Task { [weak self] in
            do throws(Refusal) {
                let preview = try await client.orchestratorPreview(lang: lang)
                guard let self, self.round == asked else { return }
                self.previewed(preview)
            } catch {
                guard let self, self.round == asked else { return }
                self.error = error.text
                self.reportLater()
            }
        }
    }

    func previewed(_ preview: OrchestratorPreview) {
        self.preview = preview
        if !preview.canStart {
            if preview.codex { selectedExecutor = "codex" }
            else if preview.junie { selectedExecutor = "junie" }
            else if preview.antigravity { selectedExecutor = "antigravity" }
        }
        reportLater()
    }

    func applied(_ snap: Snapshot) {
        snapshot = snap
        // A session gone from the list is chosen no longer.
        if !wizardCandidates(snap, fleet: fleet).contains(where: { $0.short == chosen }) { chosen = "" }
        reportLater()
    }

    func choose(session short: String) {
        chosen = short
        reportLater()
    }

    func appointNew() {
        guard canStart else { return }
        appoint(.executor(selectedExecutor), working: strings["wizard_starting"])
    }

    func appointChosen() {
        guard canAssign else { return }
        appoint(.session(chosen), working: strings["wizard_working"])
    }

    private func appoint(_ who: Appointment, working: String) {
        guard step == .orchestrator, !busy, let client else { return }
        busy = true
        clearOutcome()
        status = working
        reportLater()
        let asked = round
        let lang = langCode(strings)
        Task { [weak self] in
            do throws(Refusal) {
                let made = try await client.appoint(who, lang: lang)
                guard let self, self.round == asked else { return }
                self.appointedWith(made)
            } catch {
                guard let self, self.round == asked else { return }
                self.error = error.text
                self.status = ""
                self.busy = false
                self.reportLater()
            }
        }
    }

    func appointedWith(_ made: FleetMade) {
        steps = made.steps
        status = strings[appointedKey(made.ok)]
        if made.ok { appointed = true }
        busy = false
        reportLater()
    }

    /// Open or Skip: the window opens the fleet's board.
    func leave() {
        stop()
        sayWizard(#"{"action":"open","fleet":\#(jsonString(fleet))}"#)
    }

    // --- the report ---------------------------------------------------------------------

    /// What it shows, for a stand's log and the window's tests.
    func report() -> String {
        let t = strings
        let size = view?.frame.size ?? .zero
        let shown = view.map { $0.window != nil && !$0.isHiddenOrHasHiddenAncestor } ?? false
        let fields: [String: Any] = [
            "report": "wizard", "step": step.rawValue, "fleet": fleet,
            "title": t[step == .orchestrator ? "wizard_title" : "setup_title"],
            "path": form.path, "creating": creating, "chooseButton": t["setup_choose"], "createButton": t["setup_create"],
            "made": made.map { $0.line(t) },
            "message": preview?.message ?? "", "canStart": canStart, "newEnabled": canStart && !busy,
            "sessions": rows.map { ["short": $0.short, "name": $0.name, "current": $0.current, "waiting": $0.waiting] },
            "listNote": listNote, "chosen": chosen, "warning": warning?.title ?? "", "appointButton": warning?.button ?? "",
            "busy": busy, "openShown": appointed, "skipButton": t["wizard_skip"],
            "error": error, "steps": steps.map { $0.line(t) }, "status": status,
            "shown": shown, "width": Double(size.width), "height": Double(size.height),
        ]
        let data = (try? JSONSerialization.data(withJSONObject: fields, options: [.sortedKeys, .withoutEscapingSlashes])) ?? Data()
        return String(data: data, encoding: .utf8) ?? "{}"
    }

    /// Says what it shows once AppKit has laid it out, when that changed.
    private func reportLater() {
        DispatchQueue.main.async { [weak self] in
            MainActor.assumeIsolated {
                guard let self, self.view != nil else { return }
                let now = self.report()
                if now != self.said {
                    self.said = now
                    sayWizard(now)
                }
            }
        }
    }
}

private func sayWizard(_ message: String) {
    message.withCString { fleetdeckWizard(UnsafeMutablePointer(mutating: $0)) }
}

private func jsonString(_ text: String) -> String {
    let data = (try? JSONSerialization.data(withJSONObject: text, options: [.fragmentsAllowed])) ?? Data("\"\"".utf8)
    return String(data: data, encoding: .utf8) ?? "\"\""
}

// --- the drawing ---------------------------------------------------------------------------------

/// .setup: one column on the wall, frosted on glass, solid with none.
struct WizardRoot: View {
    let model: WizardModel

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: 26)
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                switch model.step {
                case .loading:
                    ProgressView().controlSize(.small).frame(maxWidth: .infinity)
                case .folder:
                    FolderStep(model: model)
                case .orchestrator:
                    OrchestratorStep(model: model)
                }
            }
            .font(Design.ui(Design.fsSm))
            .foregroundStyle(Design.text)
            .padding(30)
            .background {
                if model.opaque {
                    shape.fill(Design.surfaceRaised)
                } else {
                    shape.fill(.ultraThinMaterial).overlay(shape.fill(Design.surfaceOnGlass))
                }
            }
            .overlay(shape.strokeBorder(model.opaque ? Design.borderStrong : Design.glassControlEdge, lineWidth: model.opaque ? 1 : 0.5))
            .shadow(color: Design.shadow, radius: 32, y: 24)
            .frame(maxWidth: 620)
            .padding(.horizontal, Design.gapLg)
            .padding(.vertical, 40)
            .frame(maxWidth: .infinity)
        }
        .scrollIndicators(.automatic)
        .environment(\.accent, model.accent)
    }
}

private func title(_ text: String) -> some View {
    Text(text).font(Design.ui(22, .bold)).tracking(-0.44).fixedSize(horizontal: false, vertical: true)
}

private func para(_ text: String) -> some View {
    Text(text).lineSpacing(4).fixedSize(horizontal: false, vertical: true)
}

/// The folder step: what is made, where, and the one row of controls.
private struct FolderStep: View {
    @Bindable var model: WizardModel
    @FocusState private var pathFocused: Bool

    var body: some View {
        let t = model.strings
        HStack(spacing: Design.gapLg) {
            if let icon = NSApplication.shared.applicationIconImage {
                Image(nsImage: icon).resizable().frame(width: 48, height: 48).accessibilityHidden(true)
            }
            title(t["setup_title"])
        }
        .padding(.top, Design.gapLg)
        para(t["setup_intro"])
        Bullets(items: [t["setup_board"], t["setup_docs"]])
        para(t["setup_outside"]).font(Design.ui(Design.fsSm)).foregroundStyle(Design.textMuted)
        HStack(spacing: Design.gap) {
            StartField(label: t["setup_path"], text: $model.form.path).focused($pathFocused)
            Button(t["setup_choose"]) { model.choose(in: NSApp.keyWindow) }
                .buttonStyle(CapsuleButtonStyle(height: Design.buttonLg))
            Button(t["setup_create"]) { model.create() }
                .buttonStyle(CapsuleButtonStyle(height: Design.buttonLg, primary: true))
                .disabled(model.creating)
        }
        Outcome(model: model)
            .onAppear { pathFocused = true }
    }
}

/// The orchestrator step.
private struct OrchestratorStep: View {
    @Bindable var model: WizardModel

    var body: some View {
        let t = model.strings
        if !model.made.isEmpty {
            VStack(alignment: .leading, spacing: Design.gapSm) {
                Text(t["wizard_setup_done"])
                StepLines(steps: model.made, strings: t)
            }
            .font(Design.ui(Design.fsSm))
            .foregroundStyle(Design.textMuted)
        }
        title(t["wizard_title"])
        para(t["wizard_intro"])
        MessageBlock(model: model)
        Section(title: t["wizard_new_title"]) {
            let hasExtra = model.preview?.codex == true || model.preview?.junie == true || model.preview?.antigravity == true ||
                model.snapshot?.junieEnabled == true || model.snapshot?.antigravityEnabled == true
            if hasExtra {
                Picker(t["new_card_executor"], selection: $model.selectedExecutor) {
                    Text("Claude Code").tag("claude").disabled(model.preview?.canStart != true)
                    if model.preview?.codex == true { Text("Codex").tag("codex") }
                    if model.preview?.junie == true || model.snapshot?.junieEnabled == true { Text("Junie").tag("junie") }
                    if model.preview?.antigravity == true || model.snapshot?.antigravityEnabled == true { Text("Antigravity").tag("antigravity") }
                }.pickerStyle(.segmented).disabled(model.busy)
            }
            let (execLabel, execModel): (String, String?) = switch model.selectedExecutor {
            case "codex": ("Codex", model.preview?.codexModel)
            case "junie": ("Junie", model.preview?.junieModel)
            case "antigravity": ("Antigravity", model.preview?.antigravityModel)
            default: ("Claude Code", model.preview?.claudeModel)
            }
            para(execLabel + " · " + (execModel.flatMap { $0.isEmpty ? nil : $0 } ?? t["set_model_default"]))
            para(model.selectedExecutor == "codex" ? (model.preview?.board ?? "") : (model.preview?.newText(t) ?? ""))
            if !(model.snapshot?.orchestratorSession ?? "").isEmpty {
                para(t["wizard_already_pinned"]).foregroundStyle(Design.attn)
            } else if !model.canStart {
                para(t["wizard_new_unavailable"]).foregroundStyle(Design.attn)
            }
            Button(t["wizard_new_button"]) { model.appointNew() }
                .buttonStyle(CapsuleButtonStyle(height: Design.buttonLg, primary: true))
                .disabled(!model.canStart || model.busy)
        }
        Section(title: t["wizard_existing_title"]) {
            para(t["wizard_existing_text"])
            if !model.listNote.isEmpty { para(model.listNote).foregroundStyle(Design.attn) }
            VStack(spacing: Design.gapSm) {
                ForEach(model.rows, id: \.short) { row in SessionChoice(row: row, model: model) }
            }
            if let warning = model.warning {
                Warning(warning: warning)
                if !model.canAssign { para(t["wizard_not_free"]).foregroundStyle(Design.attn) }
                Button(warning.button) { model.appointChosen() }
                    .buttonStyle(CapsuleButtonStyle(height: Design.buttonLg, primary: true))
                    .disabled(model.busy || !model.canAssign)
            }
        }
        Outcome(model: model)
        HStack(spacing: Design.gap) {
            if model.appointed {
                Button(t["wizard_open"]) { model.leave() }
                    .buttonStyle(CapsuleButtonStyle(height: Design.buttonLg, primary: true))
            }
            Button(t["wizard_skip"]) { model.leave() }
                .buttonStyle(CapsuleButtonStyle(height: Design.buttonLg))
        }
        Text(t["wizard_rerun_hint"]).font(Design.ui(Design.fsSm)).foregroundStyle(Design.textMuted)
    }
}

/// .wizard-message: the line sent, where the working order goes, and the
/// order itself behind a disclosure.
private struct MessageBlock: View {
    @Bindable var model: WizardModel

    var body: some View {
        let t = model.strings
        VStack(alignment: .leading, spacing: Design.gapSm) {
            para(t["wizard_message"])
            Text(model.preview?.message ?? "")
                .font(Design.mono(Design.fsSm))
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(Design.gap)
                .background(RoundedRectangle(cornerRadius: Design.radiusSm).fill(Design.surface))
                .overlay(RoundedRectangle(cornerRadius: Design.radiusSm).strokeBorder(Design.border, lineWidth: 1))
            Text("\(t["wizard_brief"]) \(Text(model.preview?.path ?? "").font(Design.mono(Design.fsSm)))")
                .lineSpacing(4).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            DisclosureGroup(t["wizard_brief_show"], isExpanded: $model.briefShown) {
                ScrollView {
                    Text(model.preview?.brief ?? "")
                        .font(Design.mono(Design.fsXs))
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(Design.gap)
                }
                .frame(maxHeight: 320)
                .background(RoundedRectangle(cornerRadius: Design.radiusSm).fill(Design.surface))
                .overlay(RoundedRectangle(cornerRadius: Design.radiusSm).strokeBorder(Design.border, lineWidth: 1))
            }
        }
    }
}

/// .wizard-section: a titled box on --surface.
private struct Section<Content: View>: View {
    let title: String
    @ViewBuilder let content: () -> Content

    var body: some View {
        VStack(alignment: .leading, spacing: Design.gap) {
            Text(title).font(Design.ui(Design.fsSm, .bold))
            content()
        }
        .padding(Design.gapLg)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: Design.radius).fill(Design.surface))
        .overlay(RoundedRectangle(cornerRadius: Design.radius).strokeBorder(Design.border, lineWidth: 1))
    }
}

/// .wizard-session: a running session to choose, the chosen one in the accent.
private struct SessionChoice: View {
    let row: WizardSession
    let model: WizardModel
    @Environment(\.accent) private var accent
    @State private var hover = false

    var body: some View {
        let t = model.strings
        let chosen = row.short == model.chosen
        let shape = RoundedRectangle(cornerRadius: Design.radiusSm)
        Button { model.choose(session: row.short) } label: {
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: Design.gap) {
                    Text(row.name).font(Design.ui(Design.fsSm, .semibold))
                    if row.current {
                        Text(t["wizard_current"]).font(Design.ui(Design.fsXs)).foregroundStyle(accent.strong)
                    }
                }
                if !row.meta.isEmpty {
                    Text(row.meta).font(Design.ui(Design.fsXs)).foregroundStyle(Design.textMuted)
                }
                if !row.doing.isEmpty {
                    Text(row.doing).font(Design.ui(Design.fsXs)).foregroundStyle(row.waiting ? Design.attn : Design.textMuted)
                        .lineLimit(3)
                }
            }
            .fixedSize(horizontal: false, vertical: true)
            .frame(maxWidth: .infinity, alignment: .leading)
            .foregroundStyle(Design.text)
            .padding(Design.gap)
            .background(shape.fill(hover ? Design.surfaceHover : Design.surface))
            .overlay(alignment: .leading) {
                if chosen { Rectangle().fill(accent.color).frame(width: 3) }
            }
            .clipShape(shape)
            .overlay(shape.strokeBorder(chosen ? accent.color : Design.border, lineWidth: 1))
            .contentShape(shape)
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .accessibilityAddTraits(chosen ? .isSelected : [])
    }
}

/// .wizard-warning: read before the button, set apart by a rule.
private struct Warning: View {
    let warning: WizardWarning

    var body: some View {
        VStack(alignment: .leading, spacing: Design.gapSm) {
            para(warning.title).fontWeight(.semibold).foregroundStyle(Design.attn)
            para(warning.lead)
            Bullets(items: warning.items)
            if !warning.note.isEmpty { para(warning.note).foregroundStyle(Design.textMuted) }
        }
        .padding(Design.gap)
        .padding(.leading, 3)
        .overlay(alignment: .leading) { Rectangle().fill(Design.attn).frame(width: 3) }
    }
}

private struct Bullets: View {
    let items: [String]

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            ForEach(Array(items.enumerated()), id: \.offset) { _, item in
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text("•")
                    para(item)
                }
            }
        }
    }
}

/// .setup-steps: what a write did, a refused step in the attention colour.
private struct StepLines: View {
    let steps: [FleetStep]
    let strings: Strings

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            ForEach(Array(steps.enumerated()), id: \.offset) { _, step in
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text("•")
                    VStack(alignment: .leading, spacing: 0) {
                        Text(step.line(strings)).foregroundStyle(step.refused ? Design.attn : Design.text)
                        if let detail = step.detail, !detail.isEmpty {
                            Text(detail).foregroundStyle(Design.textMuted)
                        }
                    }
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .font(Design.ui(Design.fsSm))
    }
}

/// .setup-error, .setup-steps, .setup-status: what the last press came to.
private struct Outcome: View {
    let model: WizardModel

    var body: some View {
        if !model.error.isEmpty {
            Text(model.error).foregroundStyle(Design.danger).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
        }
        if !model.steps.isEmpty { StepLines(steps: model.steps, strings: model.strings) }
        if !model.status.isEmpty { para(model.status) }
    }
}

// --- in the frame --------------------------------------------------------------------------------

final class WizardHost: NSHostingView<WizardRoot> {
    override var acceptsFirstResponder: Bool { true }
}

extension Frame {
    /// Puts the wizard up on the window's wall, under a state screen and the
    /// band, or asks the panel afresh if it is up; nil takes it down.
    func showWizard(_ page: WizardPage?) {
        guard let page else {
            guard let host = wizardScreen else { return }
            if let responder = window.firstResponder as? NSView, responder.isDescendant(of: host) {
                window.makeFirstResponder(board)
            }
            host.rootView.model.stop()
            host.removeFromSuperview()
            wizardScreen = nil
            applyBand()
            return
        }
        if let host = wizardScreen {
            host.rootView.model.show(page)
        } else {
            let model = WizardModel(page: page)
            let host = WizardHost(rootView: WizardRoot(model: model))
            host.sizingOptions = []
            // Under the title bar, whose safe area would push the column down.
            host.safeAreaRegions = []
            host.frame = root.bounds
            host.autoresizingMask = [.width, .height]
            root.addSubview(host, positioned: .below, relativeTo: stateScreen ?? band)
            model.view = host
            wizardScreen = host
        }
        if stateScreen == nil { window.makeFirstResponder(wizardScreen) }
        applyBand()
    }
}

private func frame(_ pointer: UnsafeMutableRawPointer) -> Frame {
    Unmanaged<Frame>.fromOpaque(pointer).takeUnretainedValue()
}

@_cdecl("fd_frame_show_wizard")
public func frameShowWizard(_ pointer: UnsafeMutableRawPointer, _ page: UnsafePointer<CChar>) {
    let text = String(cString: page)
    let page = text.isEmpty ? nil : try? JSONDecoder().decode(WizardPage.self, from: Data(text.utf8))
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { frame(pointer).showWizard(page) } }
}

@_cdecl("fd_wizards_live")
public func wizardsLive() -> Int32 { liveWizards }

private let testWizardText = ReturnedString()

/// For the window's tests: one command to the wizard up, then what it shows
/// as its stand report would say it, or null with none up. The panel's
/// answers are handed in rather than asked for.
///   state:folder:<proposed>   GET /api/setup's folder
///   state:configured          a panel set up: the orchestrator step
///   fill:<path>, chose:<folder>, press:create
///   setup:<json>              POST /api/setup's answer, the panel at once taking over
///   handover:none             the panel never took over
///   preview:<json>            GET /api/orchestrator's answer
///   snapshot:<json>           the stream's snapshot, the stream stopped
///   press:session:<short>, press:new, press:appoint
///   appointed:<json>          POST /api/orchestrator's answer
///   press:skip, press:open
@_cdecl("fd_test_wizard_run")
public func testWizardRun(_ pointer: UnsafeMutableRawPointer, _ command: UnsafePointer<CChar>) -> UnsafePointer<CChar> {
    let command = String(cString: command)
    nonisolated(unsafe) let pointer = pointer
    let text = autoreleasepool {
        MainActor.assumeIsolated { () -> String in
            let f = frame(pointer)
            f.root.layoutSubtreeIfNeeded()
            guard let model = f.wizardScreen?.rootView.model else { return "null" }
            let (verb, rest) = command.firstIndex(of: ":").map { (String(command[..<$0]), String(command[command.index(after: $0)...])) } ?? (command, "")
            let decoded = { (json: String) in try? JSONDecoder().decode(FleetMade.self, from: Data(json.utf8)) }
            switch (verb, rest) {
            case ("state", "configured"):
                model.took(.configured)
                model.stop()
            case ("state", let what) where what.hasPrefix("folder:"): model.took(.folder(proposed: String(what.dropFirst("folder:".count))))
            case ("fill", let path): model.form = SetupForm(path: path)
            case ("chose", let folder): model.chose(folder)
            case ("press", "create"): model.create()
            case ("setup", let json):
                if let made = decoded(json), model.tookSetup(made) {
                    model.handedOver(true, made: made.steps)
                    model.stop()
                }
            case ("handover", "none"): model.handedOver(false, made: [])
            case ("preview", let json):
                if let preview = try? JSONDecoder().decode(OrchestratorPreview.self, from: Data(json.utf8)) { model.previewed(preview) }
            case ("snapshot", let json):
                model.stop()
                if let snap = try? Snapshot.decode(Data(json.utf8)) { model.applied(snap) }
            case ("press", let what) where what.hasPrefix("session:"): model.choose(session: String(what.dropFirst("session:".count)))
            case ("press", "new"): model.appointNew()
            case ("press", "appoint"): model.appointChosen()
            case ("appointed", let json): if let made = decoded(json) { model.appointedWith(made) }
            case ("press", "skip"), ("press", "open"): model.leave()
            default: break
            }
            f.root.layoutSubtreeIfNeeded()
            return model.report()
        }
    }
    return testWizardText.hand(text)
}
