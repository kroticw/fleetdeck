import AppKit
import FleetdeckCore
import FleetdeckGoExports
import SwiftUI

// The start screen, behind the C interface of
// cmd/fleetdeck-window/startscreen_darwin.h: the start page (web/js/start.js,
// .start-* in web/app.css) drawn natively over the window's wall while no
// fleet's board is up. It reads the panel's snapshot stream itself, as the
// native board does, makes and deletes fleets through the panel's API, and says
// a fleet chosen -- and, for a stand, what it shows -- to the window through
// fleetdeckStartScreen. Its words and rules are FleetdeckCore's
// (StartScreen.swift). Go calls every entry point on the main thread.

nonisolated(unsafe) private var liveStartScreens: Int32 = 0

/// --col: a row's ground.
private let rowGround = Design.pair(0x14161c, 0xffffff, alpha: (0.035, 0.035))

@MainActor @Observable
final class StartScreenModel {
    private(set) var page: StartPage
    private(set) var snapshot: Snapshot?
    /// The snapshot stream lost its connection and has not had one since.
    private(set) var offline = false
    var formOpen = false
    var form = NewFleet()
    private(set) var error = ""
    private(set) var steps: [FleetStep] = []
    private(set) var status = ""
    private(set) var creating = false
    /// The panel answered 503: it makes no fleets, and the button stays off.
    private(set) var unavailable = false
    /// The fleet the delete dialog asks about.
    private(set) var deleting: String?
    private(set) var deleteError = ""
    private(set) var deleteBusy = false
    /// Bumped to put the keys into the name field.
    private(set) var focusName = 0

    @ObservationIgnored private let feed = SnapshotFeed()
    @ObservationIgnored private var client: PanelClient?
    @ObservationIgnored weak var view: NSView?
    @ObservationIgnored private var said = ""

    init(page: StartPage) {
        self.page = page
        liveStartScreens += 1
        show(page)
    }

    deinit { liveStartScreens -= 1 }

    var strings: Strings { Strings(language: snapshot?.language ?? page.language) }
    var rows: [StartRow] { startRows(snapshot, last: page.last ?? "") }
    var accent: Accent { Accent(preset: snapshot?.accent) }
    var opaque: Bool { page.glass == "opaque" }

    /// Put up, or asked for again (Cmd+R): the stream read afresh.
    func show(_ page: StartPage) {
        self.page = page
        if page.openNew == true { openForm() }
        guard let endpoints = PanelEndpoints(page: page.url) else { return }
        client = PanelClient(endpoints: endpoints)
        feed.start(endpoints.snapshot, apply: { [weak self] snap in self?.applied(snap) },
                   lost: { [weak self] in self?.lost() })
        reportLater()
    }

    func stop() { feed.stop() }

    func applied(_ snap: Snapshot) {
        snapshot = snap
        offline = false
        reportLater()
    }

    func lost() {
        offline = true
        reportLater()
    }

    /// A row pressed: the window opens the fleet's board.
    func open(_ fleet: String) {
        sayStart(#"{"action":"open","fleet":\#(jsonString(fleet))}"#)
    }

    func openForm() {
        formOpen = true
        focusName += 1
        reportLater()
    }

    func cancelForm() {
        formOpen = false
        error = ""
        reportLater()
    }

    /// The folder chooser, inside home as the new card form's.
    func choose(in window: NSWindow?) {
        let t = strings
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.canCreateDirectories = true
        panel.allowsMultipleSelection = false
        panel.message = t["start_choose_message"]
        panel.directoryURL = URL(fileURLWithPath: NSHomeDirectory())
        let finish: (NSApplication.ModalResponse) -> Void = { [weak self, weak panel] response in
            guard response == .OK, let url = panel?.url else { return }
            self?.chose(url.path)
        }
        if let window { panel.beginSheetModal(for: window, completionHandler: finish) } else { panel.begin(completionHandler: finish) }
    }

    /// A folder chosen: one outside home is refused, as the new card form's.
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
        guard !creating, !unavailable else { return }
        // What the last press left goes before this one is judged.
        error = ""
        steps = []
        status = ""
        if let refusal = form.refusal {
            error = strings[refusal]
            reportLater()
            return
        }
        guard let client else { return }
        creating = true
        reportLater()
        let fleet = form
        Task { [weak self] in
            do throws(Refusal) {
                let made = try await client.createFleet(fleet)
                guard let self else { return }
                self.steps = made.steps
                self.status = self.strings[made.statusKey]
            } catch {
                guard let self else { return }
                if error.status == 503 { self.unavailable = true }
                self.error = error.text
            }
            self?.creating = false
            self?.reportLater()
        }
    }

    func askDelete(_ fleet: String) {
        deleting = fleet
        deleteError = ""
        reportLater()
    }

    func cancelDelete() {
        guard !deleteBusy else { return }
        deleting = nil
        deleteError = ""
        reportLater()
    }

    func confirmDelete() {
        guard let fleet = deleting, !deleteBusy, let client else { return }
        deleteBusy = true
        deleteError = ""
        reportLater()
        Task { [weak self] in
            do throws(Refusal) {
                let kept = try await client.deleteFleet(fleet)
                guard let self else { return }
                self.deleting = nil
                self.status = deletedStatus(kept: kept, self.strings)
            } catch {
                self?.deleteError = error.text
            }
            self?.deleteBusy = false
            self?.reportLater()
        }
    }

    /// What it shows, for a stand's log and the window's tests.
    func report() -> String {
        let t = strings
        let size = view?.frame.size ?? .zero
        let shown = view.map { $0.window != nil && !$0.isHiddenOrHasHiddenAncestor } ?? false
        let fields: [String: Any] = [
            "report": "startScreen",
            "fleets": rows.map { ["name": $0.name, "last": $0.last, "sessions": $0.sessions, "waiting": $0.waiting, "deletable": $0.deletable] },
            "offline": offline, "newButton": t["start_new"], "formOpen": formOpen, "name": form.name, "path": form.path,
            "error": error, "steps": steps.map { $0.line(t) }, "status": status, "creating": creating, "unavailable": unavailable,
            "deleting": deleting ?? "", "deleteError": deleteError,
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
                    sayStart(now)
                }
            }
        }
    }
}

private func sayStart(_ message: String) {
    message.withCString { fleetdeckStartScreen(UnsafeMutablePointer(mutating: $0)) }
}

private func jsonString(_ text: String) -> String {
    let data = (try? JSONSerialization.data(withJSONObject: text, options: [.fragmentsAllowed])) ?? Data("\"\"".utf8)
    return String(data: data, encoding: .utf8) ?? "\"\""
}

// --- the drawing ---------------------------------------------------------------------------------

/// .start: one column on the wall, frosted on glass, solid with none.
struct StartRoot: View {
    let model: StartScreenModel

    var body: some View {
        let t = model.strings
        let shape = RoundedRectangle(cornerRadius: 26)
        ZStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    StartHead(intro: t["start_intro"])
                    if model.offline {
                        Text(t["start_offline"])
                            .foregroundStyle(Design.attn)
                            .lineSpacing(3)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(Design.gap)
                            .background(RoundedRectangle(cornerRadius: Design.radius).fill(Design.surface))
                            .overlay(RoundedRectangle(cornerRadius: Design.radius).strokeBorder(Design.border, lineWidth: 1))
                    }
                    VStack(spacing: 6) {
                        ForEach(model.rows, id: \.name) { row in FleetRow(row: row, model: model) }
                    }
                    Button(t["start_new"]) { model.openForm() }
                        .buttonStyle(CapsuleButtonStyle(height: Design.button, primary: true))
                        .padding(.top, Design.gap)
                    if model.formOpen { NewFleetSection(model: model) }
                    StartOutcome(model: model)
                    Text(t["start_footer"])
                        .font(Design.ui(12))
                        .foregroundStyle(Design.textFaint)
                        .lineSpacing(3)
                        .multilineTextAlignment(.center)
                        .frame(maxWidth: .infinity)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .font(Design.ui(Design.fsSm))
                .foregroundStyle(Design.text)
                .padding(28)
                .background {
                    if model.opaque {
                        shape.fill(Design.surfaceRaised)
                    } else {
                        shape.fill(.ultraThinMaterial).overlay(shape.fill(Design.surfaceOnGlass))
                    }
                }
                .overlay(shape.strokeBorder(model.opaque ? Design.borderStrong : Design.glassControlEdge, lineWidth: model.opaque ? 1 : 0.5))
                .shadow(color: Design.shadow, radius: 32, y: 24)
                .frame(maxWidth: 560)
                .padding(.horizontal, Design.gapLg)
                .padding(.vertical, 40)
                .frame(maxWidth: .infinity)
            }
            .scrollIndicators(.automatic)
            if let fleet = model.deleting { DeleteDialog(model: model, fleet: fleet) }
        }
        .environment(\.accent, model.accent)
    }
}

/// .start-head: the icon, the name, what the page is for.
private struct StartHead: View {
    let intro: String

    var body: some View {
        VStack(spacing: 10) {
            if let icon = NSApplication.shared.applicationIconImage {
                Image(nsImage: icon).resizable().frame(width: 64, height: 64).accessibilityHidden(true)
            }
            Text("fleetdeck").font(Design.ui(24, .bold)).tracking(-0.48)
            Text(intro).font(Design.ui(14)).foregroundStyle(Design.textMuted).lineSpacing(3)
                .multilineTextAlignment(.center)
        }
        .frame(maxWidth: .infinity)
    }
}

/// .start-fleet, and the delete button beside every fleet but the first.
private struct FleetRow: View {
    let row: StartRow
    let model: StartScreenModel
    @Environment(\.accent) private var accent
    @State private var hover = false

    var body: some View {
        let t = model.strings
        let shape = RoundedRectangle(cornerRadius: Design.radiusLg)
        HStack(spacing: Design.gap) {
            Button { model.open(row.name) } label: {
                HStack(spacing: Design.gapLg) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(row.name).font(Design.ui(14, .semibold)).lineLimit(1).truncationMode(.tail)
                        if row.last {
                            Text(t["start_last"])
                                .font(Design.ui(Design.fs2xs, .semibold))
                                .foregroundStyle(accent.color)
                                .padding(.horizontal, 8)
                                .padding(.vertical, 1)
                                .background(Capsule().fill(accent.soft))
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    HStack(alignment: .firstTextBaseline, spacing: Design.gapLg) {
                        Text("\(t["fleet_sessions"]): \(row.sessions)")
                        if row.waiting > 0 {
                            Text("\(t["fleet_waiting"]): \(row.waiting)").fontWeight(.bold).monospacedDigit().foregroundStyle(Design.danger)
                        }
                    }
                    .font(Design.ui(Design.fsXs))
                    .foregroundStyle(Design.textMuted)
                    .lineLimit(1)
                    .fixedSize()
                }
                .foregroundStyle(Design.text)
                .padding(EdgeInsets(top: 12, leading: 14, bottom: 12, trailing: 12))
                .background(shape.fill(hover ? Design.neutralSoft : rowGround))
                .overlay(shape.strokeBorder(Design.border, lineWidth: 1))
                .contentShape(shape)
            }
            .buttonStyle(.plain)
            .onHover { hover = $0 }
            if row.deletable {
                Button(t["start_delete"]) { model.askDelete(row.name) }
                    .buttonStyle(CapsuleButtonStyle(danger: true))
                    .accessibilityLabel("\(t["start_delete"]) \(row.name)")
            }
        }
    }
}

/// .start-new-form: the new fleet's name and folder, what making one writes
/// outside it, and the two actions.
private struct NewFleetSection: View {
    @Bindable var model: StartScreenModel
    @FocusState private var nameFocused: Bool

    var body: some View {
        let t = model.strings
        VStack(alignment: .leading, spacing: Design.gap) {
            Text(t["start_new_title"]).font(Design.ui(Design.fsSm, .bold))
            Text(t["start_new_text"]).lineSpacing(3).fixedSize(horizontal: false, vertical: true)
            Text(t["start_new_outside"]).font(Design.ui(Design.fsSm)).foregroundStyle(Design.textMuted)
                .lineSpacing(3).fixedSize(horizontal: false, vertical: true)
            HStack(spacing: Design.gap) {
                FieldName(text: t["start_new_name"])
                StartField(label: t["start_new_name"], text: $model.form.name).focused($nameFocused)
            }
            HStack(spacing: Design.gap) {
                FieldName(text: t["start_new_path"])
                StartField(label: t["start_new_path"], text: $model.form.path)
                Button(t["setup_choose"]) { model.choose(in: NSApp.keyWindow) }
                    .buttonStyle(CapsuleButtonStyle(height: Design.button))
            }
            if model.unavailable {
                Text(t["start_new_unavailable"]).foregroundStyle(Design.attn)
            }
            HStack(spacing: Design.gap) {
                Button(t["start_new_create"]) { model.create() }
                    .buttonStyle(CapsuleButtonStyle(height: Design.button, primary: true))
                    .disabled(model.creating || model.unavailable)
                Button(t["start_new_cancel"]) { model.cancelForm() }
                    .buttonStyle(CapsuleButtonStyle(height: Design.button))
            }
        }
        .padding(Design.gapLg)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: Design.radius).fill(Design.surface))
        .overlay(RoundedRectangle(cornerRadius: Design.radius).strokeBorder(Design.border, lineWidth: 1))
        .onAppear { nameFocused = true }
        .onChange(of: model.focusName) { nameFocused = true }
    }
}

/// .start-field-name: which box is which, on screen.
private struct FieldName: View {
    let text: String
    var body: some View {
        Text(text).font(Design.ui(Design.fsSm)).foregroundStyle(Design.textMuted).frame(width: 80, alignment: .leading)
    }
}

/// .setup-path: a box on --surface, rimmed; the wizard's too.
struct StartField: View {
    let label: String
    @Binding var text: String

    var body: some View {
        TextField("", text: $text)
            .textFieldStyle(.plain)
            .font(Design.ui(Design.fsSm))
            .autocorrectionDisabled()
            .accessibilityLabel(label)
            .padding(.horizontal, 6)
            .frame(height: Design.button)
            .background(RoundedRectangle(cornerRadius: Design.radiusSm).fill(Design.surface))
            .overlay(RoundedRectangle(cornerRadius: Design.radiusSm).strokeBorder(Design.borderStrong, lineWidth: 1))
    }
}

/// .setup-error, .setup-steps, .setup-status: what the last press came to.
private struct StartOutcome: View {
    let model: StartScreenModel

    var body: some View {
        let t = model.strings
        if !model.error.isEmpty {
            Text(model.error).foregroundStyle(Design.danger).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
        }
        if !model.steps.isEmpty {
            VStack(alignment: .leading, spacing: 2) {
                ForEach(Array(model.steps.enumerated()), id: \.offset) { _, step in
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text("•")
                        VStack(alignment: .leading, spacing: 0) {
                            Text(step.line(t)).foregroundStyle(step.refused ? Design.attn : Design.text)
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
        if !model.status.isEmpty {
            Text(model.status).fixedSize(horizontal: false, vertical: true)
        }
    }
}

/// The dialog that names the fleet before it is deleted (dialog.js, .start-delete-dialog).
private struct DeleteDialog: View {
    let model: StartScreenModel
    let fleet: String

    var body: some View {
        let t = model.strings
        ZStack {
            Rectangle().fill(dialogScrim).contentShape(Rectangle()).onTapGesture { model.cancelDelete() }
            DialogPanel(title: t["start_delete_title"], opaque: model.opaque, close: t["dialog_close"], onClose: model.cancelDelete) {
                Text(deleteQuestion(fleet, t)).lineSpacing(3).fixedSize(horizontal: false, vertical: true)
                if !model.deleteError.isEmpty {
                    Text(model.deleteError).foregroundStyle(Design.danger).fixedSize(horizontal: false, vertical: true)
                }
                HStack(spacing: Design.gap) {
                    Spacer()
                    Button(t["start_delete_cancel"]) { model.cancelDelete() }
                        .buttonStyle(CapsuleButtonStyle(height: Design.button))
                        .keyboardShortcut(.cancelAction)
                    Button(t["start_delete"]) { model.confirmDelete() }
                        .buttonStyle(CapsuleButtonStyle(height: Design.button, danger: true))
                        .disabled(model.deleteBusy)
                }
                .padding(.top, Design.gap)
            }
            .frame(width: 440)
        }
    }
}

// --- in the frame --------------------------------------------------------------------------------

final class StartScreenHost: NSHostingView<StartRoot> {
    override var acceptsFirstResponder: Bool { true }
}

extension Frame {
    /// Puts the start screen up on the window's wall, under a state
    /// screen and the band, or asks it for everything afresh if it is up; nil
    /// takes it down.
    func showStart(_ page: StartPage?) {
        guard let page else {
            guard let host = startScreen else { return }
            if let responder = window.firstResponder as? NSView, responder.isDescendant(of: host) {
                window.makeFirstResponder(board)
            }
            host.rootView.model.stop()
            host.removeFromSuperview()
            startScreen = nil
            applyBand()
            return
        }
        if let host = startScreen {
            host.rootView.model.show(page)
        } else {
            let model = StartScreenModel(page: page)
            let host = StartScreenHost(rootView: StartRoot(model: model))
            host.sizingOptions = []
            // Under the title bar, whose safe area would push the column down.
            host.safeAreaRegions = []
            host.frame = root.bounds
            host.autoresizingMask = [.width, .height]
            root.addSubview(host, positioned: .below, relativeTo: stateScreen ?? band)
            model.view = host
            startScreen = host
        }
        if stateScreen == nil { window.makeFirstResponder(startScreen) }
        applyBand()
    }
}

private func frame(_ pointer: UnsafeMutableRawPointer) -> Frame {
    Unmanaged<Frame>.fromOpaque(pointer).takeUnretainedValue()
}

@_cdecl("fd_frame_show_start")
public func frameShowStart(_ pointer: UnsafeMutableRawPointer, _ page: UnsafePointer<CChar>) {
    let text = String(cString: page)
    let page = text.isEmpty ? nil : try? JSONDecoder().decode(StartPage.self, from: Data(text.utf8))
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { frame(pointer).showStart(page) } }
}

@_cdecl("fd_start_screens_live")
public func startScreensLive() -> Int32 { liveStartScreens }

private let testStartText = ReturnedString()

/// For the window's tests: one command to the start screen up, then what it
/// shows as its stand report would say it, or null with none up.
///   snapshot:<json>     the stream's snapshot, the stream stopped
///   lost                the stream's connection lost
///   press:fleet:<name>  a row pressed
///   press:new           "Start a fleet"
///   fill:<name>|<path>  the form's two boxes
///   chose:<folder>      a folder chosen
///   press:create, press:cancel
///   press:delete:<name>, press:deleteCancel, press:deleteConfirm
@_cdecl("fd_test_start_screen_run")
public func testStartScreenRun(_ pointer: UnsafeMutableRawPointer, _ command: UnsafePointer<CChar>) -> UnsafePointer<CChar> {
    let command = String(cString: command)
    nonisolated(unsafe) let pointer = pointer
    let text = autoreleasepool {
        MainActor.assumeIsolated { () -> String in
            let f = frame(pointer)
            f.root.layoutSubtreeIfNeeded()
            guard let model = f.startScreen?.rootView.model else { return "null" }
            let (verb, rest) = command.firstIndex(of: ":").map { (String(command[..<$0]), String(command[command.index(after: $0)...])) } ?? (command, "")
            switch (verb, rest) {
            case ("snapshot", let json):
                model.stop()
                if let snap = try? Snapshot.decode(Data(json.utf8)) { model.applied(snap) }
            case ("lost", _): model.lost()
            case ("press", "new"): model.openForm()
            case ("press", "create"): model.create()
            case ("press", "cancel"): model.cancelForm()
            case ("press", "deleteCancel"): model.cancelDelete()
            case ("press", "deleteConfirm"): model.confirmDelete()
            case ("press", let what) where what.hasPrefix("fleet:"): model.open(String(what.dropFirst("fleet:".count)))
            case ("press", let what) where what.hasPrefix("delete:"): model.askDelete(String(what.dropFirst("delete:".count)))
            case ("fill", let both):
                let parts = both.split(separator: "|", maxSplits: 1, omittingEmptySubsequences: false).map(String.init)
                model.form = NewFleet(name: parts.first ?? "", path: parts.count > 1 ? parts[1] : "")
            case ("chose", let folder): model.chose(folder)
            default: break
            }
            f.root.layoutSubtreeIfNeeded()
            return model.report()
        }
    }
    return testStartText.hand(text)
}
