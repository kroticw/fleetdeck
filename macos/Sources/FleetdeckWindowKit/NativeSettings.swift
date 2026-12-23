import AppKit
import FleetdeckCore
import SwiftUI

// The panel's settings in a window of their own, in place of the board page's
// settings section (web/js/settings.js, .settings and .set-* in web/app.css),
// behind the C interface of cmd/fleetdeck-window/nativesettings_darwin.h. Go
// calls every entry point on the main thread. Every key the section offers,
// in its sections and order: each change is written at once (PATCH
// /api/settings) and the window drawn again from the panel's answer, so what
// is on screen is what the file holds. The window follows the app's theme
// and draws with the accent the settings hold.

nonisolated(unsafe) private var liveSettings: Int32 = 0

@MainActor @Observable
final class SettingsModel {
    private(set) var page: SettingsPage? {
        didSet { if page?.string("ui.language") != oldValue?.string("ui.language") { retitle?(strings["tab_settings"]) } }
    }
    /// Called with the window's title when the language the page holds changes.
    @ObservationIgnored var retitle: ((String) -> Void)?
    private(set) var loadError = ""
    /// The last write's refusal, in the panel's words; "" after one kept.
    var error = ""
    var section: SettingsSection = .executors
    /// Bumped to bring section into view.
    private(set) var scrollAsk = 0
    var advancedOpen = false
    private(set) var savingDefaults = false

    @ObservationIgnored private(set) var endpoints: PanelEndpoints?
    @ObservationIgnored private var client: PanelClient?
    @ObservationIgnored private let tasks = PanelTasks()

    init() { liveSettings += 1 }
    deinit { liveSettings -= 1 }

    var strings: Strings {
        let lang = page?.string("ui.language") ?? ""
        return Strings(language: lang.isEmpty ? nil : lang)
    }

    func load(_ url: String) {
        stop()
        endpoints = PanelEndpoints(page: url)
        client = endpoints.map { PanelClient(endpoints: $0) }
        page = nil
        error = ""
        refresh()
    }

    /// The page read again, the one shown kept until it answers.
    func refresh() {
        guard let client else {
            loadError = "no panel address"
            return
        }
        loadError = ""
        tasks.run { [weak self] in
            let result: Result<SettingsPage, Refusal>
            do throws(Refusal) { result = .success(try await client.settings()) } catch { result = .failure(error) }
            guard let self, !Task.isCancelled else { return }
            switch result {
            case .success(let p): page = p
            case .failure(let refusal): if page == nil { loadError = refusal.text }
            }
        }
    }

    func stop() {
        tasks.cancelAll()
    }

    /// A page as the panel answered it, for a test with no panel.
    func took(_ p: SettingsPage) {
        page = p
        loadError = ""
    }

    func show(_ s: SettingsSection) {
        section = s
        scrollAsk += 1
    }

    /// A change written at once; the page drawn again from the answer, or the
    /// refusal said over it and nothing applied.
    func write(_ values: [String: SettingWrite]) {
        guard let client, page != nil else { return }
        let defaults = values["helpers.allowed"] != nil
        if defaults { savingDefaults = true }
        tasks.run { [weak self] in
            defer { if defaults { self?.savingDefaults = false } }
            let result: Result<SettingsPage, Refusal>
            do throws(Refusal) { result = .success(try await client.writeSettings(values)) } catch { result = .failure(error) }
            guard let self, !Task.isCancelled else { return }
            switch result {
            case .success(let p):
                page = p
                error = ""
            case .failure(let refusal):
                error = refusal.text
            }
        }
    }

    func write(_ key: String, _ value: SettingWrite) { write([key: value]) }

    /// A choice: its pair of keys when it sets two, its value in the key's kind otherwise.
    func choose(_ key: String, _ option: SettingOption) {
        guard !option.disabled else { return }
        if let pair = option.writes {
            write(pair.mapValues { .string($0) })
        } else {
            write(key, SettingWrite(key: key, text: option.value))
        }
    }

    /// "Other…" asks for a name rather than writing one.
    func pickModel(_ value: String) {
        if value == otherModel {
            page?.askOtherModel()
        } else {
            write("workers.model", .string(value))
        }
    }
}

// --- the window --------------------------------------------------------------------------------

/// The Settings window: closed by Esc and Cmd+W as by its button, hidden and
/// opened again where it was.
@MainActor
final class NativeSettings {
    let model = SettingsModel()
    let window: NSWindow
    private var monitor: Any?

    init() {
        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1040, height: 760),
                          styleMask: [.titled, .closable, .miniaturizable, .resizable], backing: .buffered, defer: true)
        window.isReleasedWhenClosed = false
        window.minSize = NSSize(width: 760, height: 480)
        let host = NSHostingView(rootView: SettingsRoot(model: model))
        host.sizingOptions = []
        window.contentView = host
        window.title = model.strings["tab_settings"]
        model.retitle = { [weak window] in window?.title = $0 }
        window.center()
        // Opened again where the operator left it, across launches too.
        window.setFrameAutosaveName("fleetdeck.settings")
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
            MainActor.assumeIsolated { self?.key(event) ?? false } ? nil : event
        }
    }

    private func key(_ event: NSEvent) -> Bool {
        guard event.window === window else { return false }
        let flags = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
        if event.keyCode == 53 || (flags == .command && event.charactersIgnoringModifiers == "w") {
            window.orderOut(nil)
            return true
        }
        return false
    }

    func load(_ url: String) { model.load(url) }

    func show(_ section: String) {
        if model.page != nil { model.refresh() }
        if let s = SettingsSection(rawValue: section) { model.show(s) }
        window.makeKeyAndOrderFront(nil)
    }

    func destroy() {
        if let monitor { NSEvent.removeMonitor(monitor) }
        monitor = nil
        model.stop()
        model.retitle = nil
        window.orderOut(nil)
        window.contentView = nil
        window.close()
    }

    /// The tests' view of the window.
    func state() -> String {
        window.contentView?.layoutSubtreeIfNeeded()
        let t = model.strings
        var state: [String: Any] = [
            "loaded": model.page != nil, "loadError": model.loadError, "error": model.error, "section": model.section.rawValue,
            "visible": window.isVisible, "title": window.title,
        ]
        if let p = model.page {
            let claude = p.claudeModels(t)
            state["claudeModel"] = claude.other ? "other" : claude.chosen
            state["codexModels"] = p.codexModels(t)?.map(\.value) ?? []
            state["codexEfforts"] = p.codexEfforts(t).map(\.value)
            state["approval"] = p.approval?.id ?? ""
            state["accent"] = p.accent
            state["restart"] = settingKinds.keys.filter(p.needsRestart).sorted()
            state["keys"] = p.values.count
        }
        let data = (try? JSONSerialization.data(withJSONObject: state, options: [.sortedKeys])) ?? Data()
        return String(decoding: data, as: UTF8.self)
    }
}

// --- the look ---------------------------------------------------------------------------------

/// web/app.css :root's --set-* tokens.
private enum SetInk {
    static let card = Design.pair(0x14161c, 0xffffff, alpha: (0.035, 0.035))
    static let line = Design.border
    static let track = Design.neutralSoft
    static let selected = Design.glassControlHover
    static let control = Design.textMuted
    static let muted = Design.textMuted
    static let off = Design.track
}

struct SettingsRoot: View {
    let model: SettingsModel

    var body: some View {
        let t = model.strings
        Group {
            if let page = model.page {
                SettingsLayout(model: model, page: page)
            } else if !model.loadError.isEmpty {
                Text("\(t["set_load_error"]) \(model.loadError)").foregroundStyle(Design.danger).padding(32)
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            } else {
                Text(t["set_loading"]).foregroundStyle(SetInk.muted).padding(32)
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            }
        }
        .font(Design.ui(Design.fsSm))
        .foregroundStyle(Design.text)
        .background(Design.surface)
        .environment(\.accent, Accent(preset: model.page?.accent))
    }
}

private struct SettingsLayout: View {
    let model: SettingsModel
    let page: SettingsPage

    var body: some View {
        let t = model.strings
        ScrollViewReader { proxy in
            HStack(alignment: .top, spacing: 24) {
                // .set-nav: the sections, the shown one on the track.
                VStack(alignment: .leading, spacing: 4) {
                    ForEach(SettingsSection.allCases, id: \.self) { s in
                        Button {
                            model.show(s)
                        } label: {
                            Text(t[s.labelKey])
                                .foregroundStyle(s == model.section ? Design.text : SetInk.control)
                                .padding(.vertical, 9).padding(.horizontal, 12)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .background(RoundedRectangle(cornerRadius: 8).fill(s == model.section ? SetInk.track : .clear))
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityAddTraits(s == model.section ? .isSelected : [])
                    }
                }
                .frame(width: 200)
                .padding(.top, 16)
                ScrollView {
                    SettingsMain(model: model, page: page)
                        .padding(.top, 8).padding(.bottom, 32).padding(.trailing, 32)
                }
            }
            .padding(.leading, 32)
            .onChange(of: model.scrollAsk) { _, _ in
                withAnimation(.easeInOut(duration: 0.2)) { proxy.scrollTo(model.section.rawValue, anchor: .top) }
            }
            .onAppear { proxy.scrollTo(model.section.rawValue, anchor: .top) }
        }
    }
}

private struct SettingsMain: View {
    @State private var helpers = false
    let model: SettingsModel
    let page: SettingsPage

    var body: some View {
        let t = model.strings
        VStack(alignment: .leading, spacing: 20) {
            if !model.error.isEmpty {
                Text("\(t["set_error"]) \(model.error)").foregroundStyle(Design.danger).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true).accessibilityAddTraits(.isStaticText)
            }
            VStack(alignment: .leading, spacing: 4) {
                H1(text: t["set_nav_executors"])
                Text(t[helpers ? "set_helper_access" : "set_exec_hint"]).foregroundStyle(SetInk.muted)
            }
            .id(SettingsSection.executors.rawValue)
            Segmented(options: [SettingOption("worker", t["set_worker_role"]), SettingOption("helper", t["set_helper_role"])],
                      chosen: helpers ? "helper" : "worker", label: t["set_nav_executors"]) { helpers = $0.value == "helper" }
            if helpers {
                HelperDefaults(model: model, page: page)
            }
            HStack(alignment: .top, spacing: 16) {
                ClaudeCard(model: model, page: page, helper: helpers)
                CodexCard(model: model, page: page, helper: helpers)
            }
            .id(helpers)
            AntigravityCard(model: model, page: page, helper: helpers)
            JunieCard(model: model, page: page, helper: helpers)
                .id(helpers ? "junie-helper" : "junie-worker")
            if !helpers {
                Card(row: true) {
                    Titles(title: t["set_default_exec"], hint: t["set_default_exec_hint"], heading: true)
                    Spacer(minLength: 8)
                    Segmented(options: page.defaultExecutors(), chosen: page.string("default_executor"), label: t["set_default_exec"]) {
                        model.choose("default_executor", $0)
                    }
                }
            }
            H1(text: t["set_nav_notify"]).padding(.top, 12).id(SettingsSection.notify.rawValue)
            NotifyCard(model: model, page: page)
            H1(text: t["set_nav_panel"]).padding(.top, 12).id(SettingsSection.panel.rawValue)
            PanelCard(model: model, page: page)
            H1(text: t["set_nav_look"]).padding(.top, 12).id(SettingsSection.look.rawValue)
            LookCards(model: model, page: page)
            Text(t["set_saved_note"]).font(Design.ui(Design.fsXs)).foregroundStyle(SetInk.muted)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

// --- the cards ---------------------------------------------------------------------------------

private struct HelperDefaults: View {
    let model: SettingsModel
    let page: SettingsPage

    var body: some View {
        let t = model.strings
        let selected = page.list("helpers.allowed")
        Card {
            Titles(title: t["set_helper_defaults"], hint: t["set_helper_hint"], heading: true)
            HelperChoices(selected: selected, codex: page.bool("executors.codex.enabled"), junie: page.bool("executors.junie.enabled"), antigravity: page.bool("executors.antigravity.enabled"),
                          junieLabel: page.junieModel(helper: true) == "junie-lite" ? "Junie Lite" : "Junie") { id in
                let next = selected.contains(id) ? selected.filter { $0 != id } : selected + [id]
                model.write("helpers.allowed", .list(next))
            }
            .disabled(model.savingDefaults)
        }
    }
}

private struct ClaudeCard: View {
    let model: SettingsModel
    let page: SettingsPage
    let helper: Bool
    private var prefix: String { helper ? "helpers.claude." : "workers." }
    @State private var custom = false

    var body: some View {
        let t = model.strings
        let c = page.claude
        let status = page.claudeStatus(t)
        let models = page.claudeModels(t)
        let value = page.string(prefix + "model")
        let other = helper ? (custom || (!value.isEmpty && !c.models.contains(value))) : models.other
        Card {
            HStack(spacing: 12) {
                Titles(title: "Claude Code", hint: c.version.isEmpty ? t["set_not_found"] : "CLI \(c.version)", heading: true, small: false)
                Spacer()
                if !helper { Switch(on: true, label: "Claude Code", disabled: true) {} }
            }
            Status(ok: status.ok, words: helper && status.ok ? t["set_connected"] : status.words)
            Field(label: t["set_model"]) {
                if helper {
                    let options = [SettingOption("", t["set_inherit"])] + c.models.map { SettingOption($0, $0.capitalized) }
                        + [SettingOption(otherModel, t["set_model_other"])]
                    Select(options: options, chosen: other ? otherModel : value) {
                        custom = $0.value == otherModel
                        if !custom { model.choose(prefix + "model", $0) }
                    }
                } else {
                    Select(options: models.options, chosen: models.chosen) { model.pickModel($0.value) }
                }
            }
            if other {
                Field(label: t["set_model_other_label"]) { TextInput(model: model, key: prefix + "model") }
            }
            Field(label: t["set_effort"]) {
                Select(options: helper ? page.helperEfforts("claude", t) : page.claudeEfforts(t), chosen: page.string(prefix + "effort")) {
                    model.choose(prefix + "effort", $0)
                }
            }
            Field(label: t["set_permissions"]) {
                Select(options: page.claudeModes(t), chosen: page.string(prefix + "permission_mode")) { model.choose(prefix + "permission_mode", $0) }
            }
            HStack(spacing: 12) {
                Titles(title: t["set_sandbox"], hint: t["set_sandbox_hint"])
                Spacer()
                let key = prefix + "sandbox"
                Switch(on: page.bool(key), label: t["set_sandbox"]) { model.write(key, .bool(!page.bool(key))) }
            }
        }
    }
}

private struct CodexCard: View {
    let model: SettingsModel
    let page: SettingsPage
    let helper: Bool
    private var prefix: String { helper ? "helpers.codex." : "executors.codex." }

    var body: some View {
        let t = model.strings
        let c = page.codex
        let enabled = page.bool("executors.codex.enabled")
        let status = page.codexStatus(t)
        let approval = approvals.first { $0.sandbox == page.string(prefix + "sandbox") && $0.policy == page.string(prefix + "approval_policy") }
        Card {
            HStack(spacing: 12) {
                Titles(title: "Codex", hint: c.version.isEmpty ? t["set_not_found"] : "codex-cli \(c.version)", heading: true, small: false)
                Spacer()
                if !helper { Switch(on: enabled, label: "Codex") { model.write("executors.codex.enabled", .bool(!enabled)) } }
            }
            Status(ok: status.ok, words: status.words)
            Field(label: t["set_model"]) {
                if let options = page.codexModels(t) {
                    let choices = helper ? [SettingOption("", t["set_inherit"])] + c.models.map { SettingOption($0.id, $0.id) } : options
                    Select(options: choices, chosen: page.string(prefix + "model")) {
                        if helper { model.write([prefix + "model": .string($0.value), prefix + "effort": .string("")]) }
                        else { model.choose("executors.codex.model", $0) }
                    }
                } else {
                    TextInput(model: model, key: prefix + "model", placeholder: t[helper ? "set_inherit" : "set_model_codex_default"])
                }
            }
            if !c.modelsError.isEmpty, enabled { Small(text: c.modelsError) }
            Field(label: t["set_effort"]) {
                Select(options: helper ? page.helperEfforts("codex", t) : page.codexEfforts(t), chosen: page.string(prefix + "effort")) {
                    model.choose(prefix + "effort", $0)
                }
                Small(text: t["set_effort_codex_hint"])
            }
            Field(label: t["set_approvals"]) {
                Segmented(options: page.approvalOptions(t), chosen: approval?.id ?? "", wide: true, label: t["set_approvals"]) { option in
                    if let setting = approvals.first(where: { $0.id == option.value }) {
                        model.write([prefix + "sandbox": .string(setting.sandbox), prefix + "approval_policy": .string(setting.policy)])
                    }
                }
                Small(text: t[approval?.hintKey ?? "set_appr_codex_hint"])
            }
            if !helper {
                if page.string("executors.codex.sandbox") == "workspace-write" {
                    let allowed = page.bool("executors.codex.board_write")
                    HStack {
                        Text(t["set_board_write"])
                        Spacer()
                        Switch(on: allowed, label: t["set_board_write"]) { model.write("executors.codex.board_write", .bool(!allowed)) }
                    }
                }
                HStack(alignment: .top, spacing: 10) {
                    Field(label: "CODEX_HOME") { TextInput(model: model, key: "executors.codex.home", placeholder: "~/.codex") }
                    Field(label: t["set_profile"]) { TextInput(model: model, key: "executors.codex.profile", placeholder: t["set_profile_none"]) }
                }
            }
        }
    }
}

private struct JunieCard: View {
    let model: SettingsModel
    let page: SettingsPage
    let helper: Bool
    @State private var pending: String?
    private var prefix: String { helper ? "helpers.junie." : "executors.junie." }
    private func choose(_ id: String) {
        model.write([prefix + "model": .string(id), prefix + "effort": .string("")])
    }

    var body: some View {
        let t = model.strings
        let enabled = page.bool("executors.junie.enabled")
        let catalog = page.junie?.models ?? []
        let selected = page.junieModel(helper: helper)
        let current = catalog.first { $0.id == selected }
        let version = page.junie?.version ?? ""
        let error = [page.junie?.versionError, page.junie?.modelsError].compactMap { $0 }.first { !$0.isEmpty }
        let hasLite = catalog.contains { $0.id == "junie-lite" }
        Card {
            HStack {
                Titles(title: "Junie", hint: version.isEmpty ? t["set_not_found"] : "CLI \(version)", heading: true, small: false)
                Spacer()
                if !helper { Switch(on: enabled, label: "Junie") { model.write("executors.junie.enabled", .bool(!enabled)) } }
            }
            Status(ok: enabled && current != nil, words: enabled ? (error ?? (current == nil ? t["set_not_found"] : t["set_junie_catalog"])) : t["set_codex_off"])
            if !hasLite, error == nil { Small(text: t["set_junie_lite_missing"]) }
            HStack(alignment: .top, spacing: 12) {
                Field(label: t["set_model"]) {
                    let choices = catalog.map { SettingOption($0.id, $0.displayName ?? $0.id) }
                    Select(options: choices, chosen: selected) { option in
                        guard selected != option.value else { return }
                        if option.value == "junie-lite" { choose(option.value) } else { pending = option.value }
                    }.disabled(catalog.isEmpty)
                }
                Field(label: t["set_effort"]) {
                    let levels = current?.efforts ?? []
                    Select(options: [SettingOption("", t["set_effort_auto"])] + levels.map { SettingOption($0, $0) },
                           chosen: page.string(prefix + "effort")) { model.choose(prefix + "effort", $0) }
                        .disabled(levels.isEmpty)
                }
            }
            if helper {
                let trust = page.string("helpers.junie.trust")
                let mode = trust.isEmpty ? "empty" : trust
                Field(label: t["set_junie_trust"]) {
                    Select(options: ["ask", "empty", "all"].map { SettingOption($0, t["set_trust_\($0)"]) }, chosen: mode) {
                        model.choose("helpers.junie.trust", $0)
                    }
                    Small(text: t["set_trust_\(mode)_hint"])
                }
            } else {
                Small(text: t["set_junie_permissions"])
            }
        }
        .alert(t["set_junie_paid"], isPresented: Binding(get: { pending != nil }, set: { if !$0 { pending = nil } }), presenting: pending) { id in
            Button(t["set_junie_use"]) { choose(id) }
            Button(t["review_cancel"], role: .cancel) {}
        } message: { id in
            Text("\(id) · \(t["set_junie_charge"])")
        }
    }
}

private struct NotifyCard: View {
    let model: SettingsModel
    let page: SettingsPage

    var body: some View {
        let t = model.strings
        Card(list: true) {
            Row(title: t["set_notify_waiting"], hint: t["set_notify_waiting_hint"]) { toggle("notify.enabled.waiting", t["set_notify_waiting"]) }
            Row(title: t["set_notify_failed"]) { toggle("notify.enabled.failed", t["set_notify_failed"]) }
            Row(title: t["set_notify_blocked"]) { toggle("notify.enabled.card_blocked", t["set_notify_blocked"]) }
            Row(title: t["set_notify_silent"], hint: t["set_notify_silent_hint"], last: true) {
                HStack(spacing: 12) {
                    InlineLabel(text: t["set_threshold"]) { TextInput(model: model, key: "notify.silence_after", width: 64) }
                    toggle("notify.enabled.silent", t["set_notify_silent"])
                }
            }
        }
    }

    private func toggle(_ key: String, _ label: String) -> some View {
        Switch(on: page.bool(key), label: label) { model.write(key, .bool(!page.bool(key))) }
    }
}

private struct PanelCard: View {
    @Bindable var model: SettingsModel
    let page: SettingsPage

    var body: some View {
        let t = model.strings
        Card(list: true) {
            Row(title: t["set_usage"], hint: t["set_usage_hint"]) {
                Switch(on: page.bool("usage.enabled"), label: t["set_usage"]) { model.write("usage.enabled", .bool(!page.bool("usage.enabled"))) }
            }
            Row(title: t["set_usage_labels"], hint: t["set_usage_labels_hint"]) {
                HStack(spacing: 12) {
                    InlineLabel(text: "Claude") { TextInput(model: model, key: "usage.labels.claude", placeholder: t["set_usage_label_claude"]) }
                    InlineLabel(text: "Codex") { TextInput(model: model, key: "usage.labels.codex", placeholder: t["set_usage_label_codex"]) }
                }
            }
            Row(title: t["set_port"], hint: t["set_port_hint"], badge: restart("server.port")) {
                TextInput(model: model, key: "server.port", width: 80)
            }
            Row(title: t["set_poll"], hint: t["set_poll_hint"], badge: restart("daemon.poll_interval")) {
                TextInput(model: model, key: "daemon.poll_interval", width: 80)
            }
            // <details>: the rarely touched keys, folded until asked for.
            VStack(alignment: .leading, spacing: 0) {
                Button {
                    model.advancedOpen.toggle()
                } label: {
                    HStack(spacing: 6) {
                        Image(systemName: "triangle.fill").font(.system(size: 7)).rotationEffect(.degrees(model.advancedOpen ? 180 : 90))
                        Text(t["set_advanced"])
                    }
                    .foregroundStyle(SetInk.control)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                if model.advancedOpen {
                    VStack(alignment: .leading, spacing: 10) {
                        Field(label: t["set_agent_command"], badge: restart("agent.command")) {
                            TextInput(model: model, key: "agent.command", lines: 2)
                        }
                        Field(label: t["set_agent_dir"], badge: restart("agent.config_dir")) {
                            TextInput(model: model, key: "agent.config_dir", placeholder: "~/.claude")
                        }
                        Field(label: t["set_statusline_wrap"], badge: restart("statusline.wrap")) { TextInput(model: model, key: "statusline.wrap") }
                        Field(label: t["set_statusline_limits"], badge: restart("statusline.rate_limits_path")) {
                            TextInput(model: model, key: "statusline.rate_limits_path")
                        }
                    }
                    .padding(.top, 12)
                }
            }
            .padding(.vertical, 12)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private func restart(_ key: String) -> String { page.needsRestart(key) ? model.strings["set_restart"] : "" }
}

private struct LookCards: View {
    let model: SettingsModel
    let page: SettingsPage

    var body: some View {
        let t = model.strings
        let size = page.fontSize
        Card(list: true) {
            Row(title: t["set_theme"], hint: t["set_theme_hint"], heading: true) {
                Segmented(options: page.themes(t), chosen: page.string("ui.theme"), label: t["set_theme"]) { model.choose("ui.theme", $0) }
            }
            Row(title: t["set_language"], hint: t["set_language_hint"], heading: true) {
                Segmented(options: page.languages(t), chosen: page.string("ui.language"), label: t["set_language"]) { model.choose("ui.language", $0) }
            }
            Row(title: t["set_executor_view"], hint: t["set_executor_hint"], heading: true, stack: true) {
                Segmented(options: page.executorViews(t), chosen: page.string("ui.executor_view") == "chat" ? "chat" : "terminal",
                          label: t["set_executor_view"]) { model.choose("ui.executor_view", $0) }
            }
            Row(title: t["set_accent"], hint: t["set_accent_hint"], heading: true, stack: true) {
                Swatches(model: model, chosen: page.accent)
            }
            Row(title: t["set_glass"], hint: t["set_glass_hint"], heading: true, last: true) {
                Segmented(options: page.glasses(t), chosen: page.string("ui.glass"), label: t["set_glass"]) { model.choose("ui.glass", $0) }
            }
        }
        Card(list: true) {
            HStack(spacing: 16) {
                VStack(alignment: .leading, spacing: 6) {
                    Text(t["set_font"]).font(Design.ui(15, .semibold))
                    Text(t["set_font_hint"]).foregroundStyle(SetInk.muted).fixedSize(horizontal: false, vertical: true)
                    // .set-preview: the size as a terminal draws it.
                    Text("$ fleetdeck runtime --key codex:4317cfac")
                        .font(Design.mono(CGFloat(size)))
                        .foregroundStyle(SetInk.control)
                        .lineLimit(1).truncationMode(.tail)
                        .padding(.vertical, 6).padding(.horizontal, 8)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(RoundedRectangle(cornerRadius: 6).fill(Design.codeBg))
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                Stepper(model: model, page: page)
            }
            .padding(.vertical, 12)
            .overlay(alignment: .bottom) { Rectangle().fill(SetInk.line).frame(height: 1) }
            Row(title: t["set_term_bg"], hint: t["set_term_bg_hint"], heading: true, last: true) {
                Segmented(options: page.grounds(t), chosen: page.string("ui.terminal_background"), label: t["set_term_bg"]) {
                    model.choose("ui.terminal_background", $0)
                }
            }
        }
    }
}

// --- the controls ----------------------------------------------------------------------------

/// .set-h1.
private struct H1: View {
    let text: String
    var body: some View { Text(text).font(Design.ui(22, .semibold)) }
}

/// .set-card: a card of fields 16 in, or a list of rows (.set-list), or one row (.set-row-card).
private struct Card<Content: View>: View {
    var list = false
    var row = false
    @ViewBuilder let content: () -> Content

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: 12)
        Group {
            if row {
                HStack(spacing: 16) { content() }.padding(16)
            } else if list {
                VStack(alignment: .leading, spacing: 0) { content() }.padding(.vertical, 4).padding(.horizontal, 16)
            } else {
                VStack(alignment: .leading, spacing: 12) { content() }.padding(16)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(shape.fill(SetInk.card))
        .overlay(shape.strokeBorder(SetInk.line, lineWidth: 1))
    }
}

/// .set-titles: a title and the words under it.
private struct Titles: View {
    let title: String
    var hint = ""
    /// An h2 (15 semibold) rather than a row's title.
    var heading = false
    /// The hint at 12 (.set-small), or at the section's 13.
    var small = true
    var badge = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: 8) {
                Text(title).font(heading ? Design.ui(15, .semibold) : Design.ui(Design.fsSm))
                if !badge.isEmpty { RestartBadge(text: badge) }
            }
            if !hint.isEmpty {
                Text(hint).font(Design.ui(small && !heading ? Design.fsXs : Design.fsSm)).foregroundStyle(SetInk.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }
}

/// .set-row: titles and a control, ruled under unless last.
private struct Row<Control: View>: View {
    let title: String
    var hint = ""
    var heading = false
    var badge = ""
    var last = false
    /// .set-row-stack: the control under the titles.
    var stack = false
    @ViewBuilder let control: () -> Control

    var body: some View {
        Group {
            if stack {
                VStack(alignment: .leading, spacing: 12) {
                    Titles(title: title, hint: hint, heading: heading, badge: badge)
                    control()
                }
            } else {
                HStack(spacing: 16) {
                    Titles(title: title, hint: hint, heading: heading, badge: badge)
                    Spacer(minLength: 16)
                    control()
                }
            }
        }
        .padding(.vertical, 12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overlay(alignment: .bottom) { if !last { Rectangle().fill(SetInk.line).frame(height: 1) } }
    }
}

/// .set-field: a muted label over its control.
private struct Field<Control: View>: View {
    let label: String
    var badge = ""
    @ViewBuilder let control: () -> Control

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                Text(label).foregroundStyle(SetInk.muted)
                if !badge.isEmpty { RestartBadge(text: badge) }
            }
            control()
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// .set-inline-label: a muted label beside its narrow field.
private struct InlineLabel<Control: View>: View {
    let text: String
    @ViewBuilder let control: () -> Control

    var body: some View {
        HStack(spacing: 8) {
            Text(text).foregroundStyle(SetInk.muted)
            control()
        }
    }
}

private struct Small: View {
    let text: String
    var body: some View {
        Text(text).font(Design.ui(Design.fsXs)).foregroundStyle(SetInk.muted).fixedSize(horizontal: false, vertical: true)
    }
}

/// .set-badge: "after a restart".
private struct RestartBadge: View {
    let text: String
    var body: some View {
        Text(text).font(Design.ui(Design.fs2xs)).foregroundStyle(Design.attn)
            .padding(.vertical, 1).padding(.horizontal, 8)
            .background(Capsule().fill(Design.attnSoft))
            .fixedSize()
    }
}

/// .set-status: a dot and the words, in --ok when found.
private struct Status: View {
    let ok: Bool
    let words: String
    var body: some View {
        HStack(spacing: 6) {
            Circle().frame(width: 8, height: 8)
            Text(words).fixedSize(horizontal: false, vertical: true)
        }
        .foregroundStyle(ok ? Design.ok : SetInk.muted)
    }
}

/// .set-switch: a 40 by 24 track, the accent when on, its knob sliding.
private struct Switch: View {
    let on: Bool
    let label: String
    var disabled = false
    let action: () -> Void
    @Environment(\.accent) private var accent

    var body: some View {
        Button(action: action) {
            ZStack(alignment: on ? .trailing : .leading) {
                Capsule().fill(on ? accent.color : SetInk.off)
                Circle().fill(Color.white).frame(width: 18, height: 18).padding(3)
            }
            .frame(width: 40, height: 24)
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .disabled(disabled)
        .opacity(disabled ? 0.6 : 1)
        .accessibilityLabel(label)
        .accessibilityValue(on ? "1" : "0")
        .accessibilityAddTraits(.isToggle)
    }
}

/// .set-segmented: the choices on the track, the chosen one raised; wide
/// shares the room evenly.
private struct Segmented: View {
    let options: [SettingOption]
    let chosen: String
    var wide = false
    let label: String
    let pick: (SettingOption) -> Void

    var body: some View {
        HStack(spacing: 2) {
            ForEach(options, id: \.value) { o in
                let on = o.value == chosen
                Button { pick(o) } label: {
                    Text(o.label)
                        .foregroundStyle(on ? Design.text : SetInk.control)
                        .lineLimit(1)
                        .padding(.vertical, 6).padding(.horizontal, wide ? 4 : 16)
                        .frame(maxWidth: wide ? .infinity : nil)
                        .background(RoundedRectangle(cornerRadius: 6).fill(on ? SetInk.selected : .clear))
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(o.disabled)
                .opacity(o.disabled ? 0.45 : 1)
                .accessibilityAddTraits(on ? .isSelected : [])
            }
        }
        .padding(3)
        .background(RoundedRectangle(cornerRadius: 8).fill(SetInk.track))
        .fixedSize(horizontal: !wide, vertical: false)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(label)
    }
}

/// A <select class="set-input">: the chosen option's words in the field,
/// the options in a menu.
private struct Select: View {
    let options: [SettingOption]
    let chosen: String
    let pick: (SettingOption) -> Void

    var body: some View {
        Menu {
            ForEach(options, id: \.value) { o in
                Button { pick(o) } label: {
                    if o.value == chosen { Label(o.label, systemImage: "checkmark") } else { Text(o.label) }
                }
            }
        } label: {
            HStack {
                Text(options.first { $0.value == chosen }?.label ?? chosen).lineLimit(1)
                Spacer(minLength: 4)
                Image(systemName: "chevron.up.chevron.down").font(.system(size: 9, weight: .semibold)).foregroundStyle(SetInk.muted)
            }
            .modifier(InputBox())
            .contentShape(Rectangle())
        }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
    }
}

/// .set-input's box: 7 by 8 in, rimmed, on the track.
private struct InputBox: ViewModifier {
    var focused = false
    @Environment(\.accent) private var accent

    func body(content: Content) -> some View {
        content
            .padding(.vertical, 7).padding(.horizontal, 8)
            .background(RoundedRectangle(cornerRadius: 8).fill(SetInk.track))
            .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(SetInk.line, lineWidth: 1))
            .overlay(RoundedRectangle(cornerRadius: 8).inset(by: -3).stroke(accent.strong, lineWidth: 2).opacity(focused ? 1 : 0))
    }
}

/// A text setting (.set-input, the textarea for a list): written when the
/// field is left or Return pressed, and only when it changed.
private struct TextInput: View {
    let model: SettingsModel
    let key: String
    var placeholder = ""
    var width: CGFloat?
    /// A textarea of this many rows, in the mono font (agent.command).
    var lines = 0
    @State private var text = ""
    @FocusState private var focused: Bool

    var body: some View {
        let value = model.page?.values[key]?.text ?? ""
        Group {
            if lines > 0 {
                TextEditor(text: $text)
                    .font(Design.mono(Design.fsXs))
                    .scrollContentBackground(.hidden)
                    .frame(height: CGFloat(lines) * 18 + 4)
            } else {
                // The placeholder muted, as the page's ::placeholder: not a value.
                TextField("", text: $text, prompt: Text(placeholder).foregroundStyle(Design.textFaint))
                    .textFieldStyle(.plain)
                    .onSubmit(commit)
            }
        }
        .focused($focused)
        .modifier(InputBox(focused: focused))
        .frame(width: width)
        .onAppear { text = value }
        .onChange(of: value) { _, now in if !focused { text = now } }
        .onChange(of: focused) { _, now in if !now { commit() } }
        .accessibilityLabel(key)
    }

    private func commit() {
        guard text != (model.page?.values[key]?.text ?? "") else { return }
        model.write(key, SettingWrite(key: key, text: text))
    }
}

/// .set-swatches: each accent's dot in its own colour, the chosen one ringed.
private struct Swatches: View {
    let model: SettingsModel
    let chosen: String

    var body: some View {
        let t = model.strings
        Flow(spacing: 8, rowSpacing: 8) {
            ForEach(accentPresets, id: \.self) { preset in
                let on = preset == chosen
                let dot = Accent(preset: preset).color
                Button { model.write("ui.accent", .string(preset)) } label: {
                    VStack(spacing: 7) {
                        Circle().fill(dot).frame(width: 30, height: 30)
                            .overlay(Circle().inset(by: -4).stroke(dot, lineWidth: 2).opacity(on ? 1 : 0))
                        Text(t["accent_\(preset)"]).font(Design.ui(Design.fsXs, on ? .semibold : .medium))
                    }
                    .padding(EdgeInsets(top: 10, leading: 6, bottom: 8, trailing: 6))
                    .frame(width: 82)
                    .background(RoundedRectangle(cornerRadius: 14).fill(on ? Design.neutralSoft : .clear))
                    .overlay(RoundedRectangle(cornerRadius: 14).strokeBorder(on ? Design.borderStrong : .clear, lineWidth: 1))
                    .contentShape(Rectangle())
                }
                .buttonStyle(HoverButtonStyle(radius: 14))
                .accessibilityAddTraits(on ? .isSelected : [])
            }
        }
    }
}

/// .set-stepper: A−, the size (back to the default), A+.
private struct Stepper: View {
    let model: SettingsModel
    let page: SettingsPage

    var body: some View {
        let t = model.strings
        let size = page.fontSize
        HStack(spacing: 2) {
            step("A−", page.fontStep(-1), enabled: size > TerminalFont.minSize, label: t["set_font_smaller"])
            Button { model.write("ui.terminal_font_size", .int(0)) } label: {
                Text("\(size)").frame(minWidth: 44).frame(height: 30)
                    .background(RoundedRectangle(cornerRadius: 6).fill(SetInk.selected)).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("\(t["set_font_reset"]) \(TerminalFont.defaultSize)")
            step("A+", page.fontStep(1), enabled: size < TerminalFont.maxSize, label: t["set_font_bigger"])
        }
        .padding(3)
        .background(RoundedRectangle(cornerRadius: 8).fill(SetInk.track))
        .fixedSize()
    }

    private func step(_ glyph: String, _ value: Int, enabled: Bool, label: String) -> some View {
        Button { model.write("ui.terminal_font_size", .int(value)) } label: {
            Text(glyph).foregroundStyle(SetInk.control).frame(width: 36, height: 30).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!enabled)
        .opacity(enabled ? 1 : 0.45)
        .accessibilityLabel(label)
    }
}

// --- the C interface ---------------------------------------------------------------------------

private func nativeSettings(_ pointer: UnsafeMutableRawPointer) -> NativeSettings {
    Unmanaged<NativeSettings>.fromOpaque(pointer).takeUnretainedValue()
}

@_cdecl("fd_native_settings_create")
public func nativeSettingsCreate() -> UnsafeMutableRawPointer {
    let made = autoreleasepool { MainActor.assumeIsolated { NativeSettings() } }
    return Unmanaged.passRetained(made).toOpaque()
}

@_cdecl("fd_native_settings_load")
public func nativeSettingsLoad(_ pointer: UnsafeMutableRawPointer, _ url: UnsafePointer<CChar>) {
    let url = String(cString: url)
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { nativeSettings(pointer).load(url) } }
}

@_cdecl("fd_native_settings_show")
public func nativeSettingsShow(_ pointer: UnsafeMutableRawPointer, _ section: UnsafePointer<CChar>) {
    let section = String(cString: section)
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { nativeSettings(pointer).show(section) } }
}

@_cdecl("fd_native_settings_destroy")
public func nativeSettingsDestroy(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool {
        MainActor.assumeIsolated { nativeSettings(pointer).destroy() }
        Unmanaged<NativeSettings>.fromOpaque(pointer).release()
    }
}

@_cdecl("fd_native_settings_live")
public func nativeSettingsLive() -> Int32 { liveSettings }

private let settingsStateText = ReturnedString()

/// Drives the window as the panel and the operator would, for the window's
/// tests (nativesettings_darwin.h), and answers what it shows.
@_cdecl("fd_test_native_settings_run")
public func testNativeSettingsRun(_ pointer: UnsafeMutableRawPointer, _ command: UnsafePointer<CChar>) -> UnsafePointer<CChar> {
    let command = String(cString: command)
    nonisolated(unsafe) let pointer = pointer
    let text = autoreleasepool {
        MainActor.assumeIsolated { () -> String in
            let s = nativeSettings(pointer)
            let (verb, rest) = command.firstIndex(of: ":").map { (String(command[..<$0]), String(command[command.index(after: $0)...])) }
                ?? (command, "")
            switch verb {
            case "page":
                if let p = try? SettingsPage.decode(Data(rest.utf8)) { s.model.took(p) }
            case "section":
                if let section = SettingsSection(rawValue: rest) { s.model.show(section) }
            case "write":
                if let object = (try? JSONSerialization.jsonObject(with: Data(rest.utf8))) as? [String: Any] {
                    s.model.write(object.mapValues { SettingWrite(json: $0) })
                }
            default:
                break
            }
            return s.state()
        }
    }
    return settingsStateText.hand(text)
}

private extension SettingWrite {
    init(json: Any) {
        switch json {
        case let n as NSNumber where CFGetTypeID(n) == CFBooleanGetTypeID(): self = .bool(n.boolValue)
        case let n as Int: self = .int(n)
        case let l as [String]: self = .list(l)
        case let s as String: self = .string(s)
        default: self = .null
        }
    }
}

private struct AntigravityCard: View {
    let model: SettingsModel
    let page: SettingsPage
    let helper: Bool

    var body: some View {
        let t = model.strings
        let enabled = page.bool("executors.antigravity.enabled")
        let key = helper ? "helpers.antigravity.model" : "executors.antigravity.model"
        let catalog = page.antigravity?.models ?? []
        let selected = page.string(key)
        let error = [page.antigravity?.versionError, page.antigravity?.modelsError].compactMap { $0 }.first { !$0.isEmpty }
        let available = page.antigravityModelAvailable(helper: helper)
        Card {
            HStack {
                Titles(title: "Antigravity", hint: page.antigravity?.version ?? "", heading: true, small: false)
                Spacer()
                if !helper {
                    Switch(on: enabled, label: "Antigravity") { model.write("executors.antigravity.enabled", .bool(!enabled)) }
                }
            }
            if enabled {
                Status(ok: error == nil && available, words: error ?? (available ? t["set_connected"] : t["agy_model_missing"]))
                Field(label: t["set_model"]) {
                    let choices = [SettingOption("", t[helper ? "agy_inherit" : "agy_auto"])] + catalog.map { SettingOption($0.id, $0.displayName ?? $0.id) }
                    Select(options: choices, chosen: selected) { model.choose(key, $0) }
                }
            }
        }
    }
}
