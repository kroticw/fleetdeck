import Foundation

// The panel's settings as the Settings window shows and writes them, after
// web/js/settings.js: the page GET /api/settings answers, the choices each
// control offers, and the values a control writes with PATCH /api/settings
// (cmd/fleetdeck/settings.go is the server's side).

/// One setting's value as the page carries it.
public enum SettingValue: Equatable, Sendable, Decodable {
    case bool(Bool)
    case int(Int)
    case string(String)
    case list([String])

    public init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() {
            self = .string("")
        } else if let b = try? c.decode(Bool.self) {
            self = .bool(b)
        } else if let n = try? c.decode(Int.self) {
            self = .int(n)
        } else if let s = try? c.decode(String.self) {
            self = .string(s)
        } else {
            self = .list(try c.decode([String].self))
        }
    }

    public var text: String {
        switch self {
        case .bool(let b): String(b)
        case .int(let n): String(n)
        case .string(let s): s
        case .list(let l): l.joined(separator: "\n")
        }
    }
}

/// How a key's value is carried and written (settingKind).
public enum SettingKind: Sendable {
    case string, bool, int, list
}

/// Every key the settings write, with its kind: the server's own list.
public let settingKinds: [String: SettingKind] = [
    "executors.antigravity.enabled": .bool,
    "executors.antigravity.model": .string,
    "helpers.antigravity.model": .string,
    "executors.junie.enabled": .bool,
    "executors.junie.model": .string,
    "executors.junie.effort": .string,
    "helpers.allowed": .list,
    "helpers.claude.model": .string,
    "helpers.claude.effort": .string,
    "helpers.claude.permission_mode": .string,
    "helpers.claude.sandbox": .bool,
    "helpers.codex.model": .string,
    "helpers.codex.effort": .string,
    "helpers.codex.sandbox": .string,
    "helpers.codex.approval_policy": .string,
    "helpers.junie.model": .string,
    "helpers.junie.effort": .string,
    "helpers.junie.trust": .string,
    "workers.model": .string, "workers.effort": .string, "workers.permission_mode": .string, "workers.sandbox": .bool,
    "default_executor": .string,
    "executors.codex.board_write": .bool, "executors.codex.enabled": .bool, "executors.codex.model": .string, "executors.codex.effort": .string,
    "executors.codex.sandbox": .string, "executors.codex.approval_policy": .string, "executors.codex.home": .string,
    "executors.codex.profile": .string,
    "notify.enabled.waiting": .bool, "notify.enabled.failed": .bool, "notify.enabled.silent": .bool,
    "notify.enabled.card_blocked": .bool, "notify.silence_after": .string,
    "usage.enabled": .bool, "usage.labels.claude": .string, "usage.labels.codex": .string,
    "server.port": .int, "daemon.poll_interval": .string, "agent.command": .list, "agent.config_dir": .string,
    "statusline.wrap": .string, "statusline.rate_limits_path": .string,
    "ui.theme": .string, "ui.terminal_font_size": .int, "ui.accent": .string, "ui.glass": .string,
    "ui.terminal_background": .string, "ui.language": .string, "ui.executor_view": .string,
]

/// A value as a write sends it.
public enum SettingWrite: Equatable, Sendable {
    case bool(Bool)
    case int(Int)
    case number(Double)
    case string(String)
    case list([String])
    case null

    var json: Any {
        switch self {
        case .bool(let b): b
        case .int(let n): n
        case .number(let d): d
        case .string(let s): s
        case .list(let l): l
        case .null: NSNull()
        }
    }

    /// What a field's text writes, in the kind its key holds (valueOf): a
    /// number for an int ("" is 0, and what is no number goes as null, for the
    /// panel to refuse in its own words), one argument per non-empty line for a list.
    public init(_ text: String, kind: SettingKind) {
        switch kind {
        case .bool:
            self = .bool(text == "true")
        case .int:
            let t = text.trimmingCharacters(in: .whitespaces)
            if t.isEmpty {
                self = .int(0)
            } else if let n = Int(t) {
                self = .int(n)
            } else if let d = Double(t), d.isFinite {
                self = .number(d)
            } else {
                self = .null
            }
        case .list:
            self = .list(text.split(separator: "\n", omittingEmptySubsequences: false)
                .map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty })
        case .string:
            self = .string(text)
        }
    }

    /// The text of key written as its kind; a key no setting has, as words.
    public init(key: String, text: String) {
        self.init(text, kind: settingKinds[key] ?? .string)
    }
}

public struct ClaudeChoices: Decodable, Equatable, Sendable {
    public var version: String
    public var versionError: String
    public var defaultModel: String
    public var models: [String]
    public var efforts: [String]
    public var defaultPermissionMode: String
    public var permissionModes: [String]

    enum CodingKeys: String, CodingKey {
        case version, versionError, defaultModel, models, efforts, defaultPermissionMode, permissionModes
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        version = try c.decodeIfPresent(String.self, forKey: .version) ?? ""
        versionError = try c.decodeIfPresent(String.self, forKey: .versionError) ?? ""
        defaultModel = try c.decodeIfPresent(String.self, forKey: .defaultModel) ?? ""
        models = try c.decodeIfPresent([String].self, forKey: .models) ?? []
        efforts = try c.decodeIfPresent([String].self, forKey: .efforts) ?? []
        defaultPermissionMode = try c.decodeIfPresent(String.self, forKey: .defaultPermissionMode) ?? ""
        permissionModes = try c.decodeIfPresent([String].self, forKey: .permissionModes) ?? []
    }
}

public struct CodexModel: Decodable, Equatable, Sendable {
    public var id: String
    public var displayName: String?
    public var isDefault: Bool
    public var efforts: [String]

    enum CodingKeys: String, CodingKey { case id, displayName, isDefault = "default", efforts }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        displayName = try c.decodeIfPresent(String.self, forKey: .displayName)
        isDefault = try c.decodeIfPresent(Bool.self, forKey: .isDefault) ?? false
        efforts = try c.decodeIfPresent([String].self, forKey: .efforts) ?? []
    }
}

public struct CodexChoices: Decodable, Equatable, Sendable {
    public var version: String
    public var versionError: String
    public var models: [CodexModel]
    public var modelsError: String

    enum CodingKeys: String, CodingKey { case version, versionError, models, modelsError }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        version = try c.decodeIfPresent(String.self, forKey: .version) ?? ""
        versionError = try c.decodeIfPresent(String.self, forKey: .versionError) ?? ""
        models = try c.decodeIfPresent([CodexModel].self, forKey: .models) ?? []
        modelsError = try c.decodeIfPresent(String.self, forKey: .modelsError) ?? ""
    }
}

/// One choice a control offers: the value it writes, its words, and the keys
/// it writes together instead, for a choice that sets two (the approvals).
public struct SettingOption: Equatable, Sendable {
    public var value: String
    public var label: String
    public var disabled = false
    public var writes: [String: String]?

    public init(_ value: String, _ label: String, disabled: Bool = false, writes: [String: String]? = nil) {
        self.value = value
        self.label = label
        self.disabled = disabled
        self.writes = writes
    }
}

/// What the "Other…" choice of Claude's model stands for: no model's name.
public let otherModel = "\u{0}other"

/// The settings' sections, in their order (SECTIONS).
public enum SettingsSection: String, CaseIterable, Sendable {
    case executors, notify, panel, look

    public var labelKey: String { "set_nav_\(rawValue)" }
}

/// The approval presets the Codex card offers, as the two keys they write (APPROVALS).
public struct Approval: Sendable {
    public let id: String
    public let sandbox: String
    public let policy: String
    public var labelKey: String { "set_appr_\(id)" }
    public var hintKey: String { "set_appr_\(id)_hint" }
}

public let approvals = [
    Approval(id: "read", sandbox: "read-only", policy: "on-request"),
    Approval(id: "auto", sandbox: "workspace-write", policy: "on-request"),
    Approval(id: "full", sandbox: "danger-full-access", policy: "never"),
]

/// The accent presets (theme.js ACCENTS), the first the one when unset.
public let accentPresets = ["indigo", "blue", "teal", "violet", "rose", "graphite"]

/// GET /api/settings: every value, the keys that take a restart, and what
/// the executors offer.
public struct SettingsPage: Decodable, Equatable, Sendable {
    public var values: [String: SettingValue]
    public var restart: [String]
    public var claude: ClaudeChoices
    public var codex: CodexChoices
    public var antigravity: CodexChoices?
    public var junie: CodexChoices?

    public static func decode(_ data: Data) throws -> SettingsPage {
        try JSONDecoder().decode(SettingsPage.self, from: data)
    }

    public func string(_ key: String) -> String {
        if case .string(let s)? = values[key] { return s }
        return values[key]?.text ?? ""
    }

    public func bool(_ key: String) -> Bool {
        if case .bool(let b)? = values[key] { return b }
        return false
    }

    public func int(_ key: String) -> Int {
        if case .int(let n)? = values[key] { return n }
        return 0
    }

    public func list(_ key: String) -> [String] {
        if case .list(let l)? = values[key] { return l }
        return []
    }

    /// Whether key takes effect only at the panel's next start.
    public func needsRestart(_ key: String) -> Bool { restart.contains(key) }

    /// "Other…" picked for Claude's model: it asks for a name rather than
    /// writing one, so the page holds a blank one until it is typed.
    public mutating func askOtherModel() {
        let now = string("workers.model")
        values["workers.model"] = .string(now.isEmpty ? " " : now)
    }

    // --- the Claude Code card ------------------------------------------------------------

    /// The model's choices: the default named, the other aliases, "Other…".
    /// other is whether the model set is none of them, and asks for its name.
    public func claudeModels(_ t: Strings) -> (options: [SettingOption], chosen: String, other: Bool) {
        let c = claude
        let rest = c.models.filter { $0 != c.defaultModel }
        let model = string("workers.model")
        let other = !model.isEmpty && !rest.contains(model)
        let options = [SettingOption("", "\(capital(c.defaultModel)) \(t["set_model_default"])")]
            + rest.map { SettingOption($0, capital($0)) } + [SettingOption(otherModel, t["set_model_other"])]
        return (options, other ? otherModel : model, other)
    }

    public func claudeModes(_ t: Strings) -> [SettingOption] {
        let c = claude
        return [SettingOption("", "\(c.defaultPermissionMode) \(t["set_model_default"])")]
            + c.permissionModes.filter { $0 != c.defaultPermissionMode }.map { SettingOption($0, $0) }
    }

    public func claudeEfforts(_ t: Strings) -> [SettingOption] {
        [SettingOption("", t["set_effort_auto"])] + claude.efforts.map { SettingOption($0, $0) }
    }

    /// The card's status line: the CLI's version found, or why not.
    public func claudeStatus(_ t: Strings) -> (ok: Bool, words: String) {
        let c = claude
        if !c.version.isEmpty { return (true, "\(t["set_connected"]) · \(t["set_claude_required"])") }
        return (false, c.versionError.isEmpty ? t["set_not_found"] : c.versionError)
    }

    // --- the Codex card --------------------------------------------------------------------

    /// The model's choices, nil when Codex listed none: a field then.
    public func codexModels(_ t: Strings) -> [SettingOption]? {
        let models = codex.models
        guard !models.isEmpty else { return nil }
        // Unset is an option of its own: Codex then picks the model, and the
        // one it calls its default is named, not shown as chosen.
        let fallback = models.first { $0.isDefault }
        var options = [SettingOption("", fallback.map { "\(t["set_model_codex_default"]) — \($0.id)" } ?? t["set_model_codex_default"])]
        options += models.map { SettingOption($0.id, $0.id) }
        let current = string("executors.codex.model")
        if !current.isEmpty, !models.contains(where: { $0.id == current }) { options.append(SettingOption(current, current)) }
        return options
    }

    public func codexEfforts(_ t: Strings) -> [SettingOption] {
        let current = string("executors.codex.model")
        let chosen = codex.models.first { $0.id == current } ?? codex.models.first { $0.isDefault }
        var options = [SettingOption("", t["set_effort_auto"])] + (chosen?.efforts ?? []).map { SettingOption($0, $0) }
        let effort = string("executors.codex.effort")
        if !effort.isEmpty, !options.contains(where: { $0.value == effort }) { options.append(SettingOption(effort, effort)) }
        return options
    }

    /// The approval preset the two keys make, nil for none of them.
    public var approval: Approval? {
        approvals.first { $0.sandbox == string("executors.codex.sandbox") && $0.policy == string("executors.codex.approval_policy") }
    }

    public func approvalOptions(_ t: Strings) -> [SettingOption] {
        approvals.map {
            SettingOption($0.id, t[$0.labelKey], writes: ["executors.codex.sandbox": $0.sandbox, "executors.codex.approval_policy": $0.policy])
        }
    }

    public func codexStatus(_ t: Strings) -> (ok: Bool, words: String) {
        let enabled = bool("executors.codex.enabled")
        if !enabled { return (false, t["set_codex_off"]) }
        if !codex.version.isEmpty { return (true, t["set_connected"]) }
        return (false, codex.versionError.isEmpty ? t["set_not_found"] : codex.versionError)
    }

    public func antigravityModelAvailable(helper: Bool) -> Bool {
        let override = helper ? string("helpers.antigravity.model") : ""
        let selected = override.isEmpty ? string("executors.antigravity.model") : override
        return selected.isEmpty || antigravity?.models.contains { $0.id == selected } == true
    }

    public func junieModel(helper: Bool) -> String {
        let id = string(helper ? "helpers.junie.model" : "executors.junie.model")
        return id.isEmpty ? "junie-lite" : id
    }

    public func helperEfforts(_ provider: String, _ t: Strings) -> [SettingOption] {
        let model = string("helpers.\(provider).model")
        let inherited = provider == "codex" ? "executors.codex" : "workers"
        let selected = model.isEmpty ? string("\(inherited).model") : model
        let options = provider == "codex" ? codex.models.first { selected.isEmpty ? $0.isDefault : $0.id == selected }?.efforts ?? [] : claude.efforts
        let current = string("\(inherited).effort")
        let label = current.isEmpty ? t["set_inherit"] : "\(t["set_inherit"]) · \(current)"
        return [SettingOption("", label)] + options.map { SettingOption($0, $0) }
    }

    public func defaultExecutors() -> [SettingOption] {
        var options = [SettingOption("claude", "Claude Code"), SettingOption("codex", "Codex", disabled: !bool("executors.codex.enabled"))]
        if bool("executors.antigravity.enabled") { options.append(SettingOption("antigravity", "Antigravity")) }
        if values["executors.junie.enabled"] != nil {
            options.append(SettingOption("junie", "Junie", disabled: !bool("executors.junie.enabled")))
        }
        return options
    }

    // --- the look -------------------------------------------------------------------------

    public func executorViews(_ t: Strings) -> [SettingOption] {
        [SettingOption("terminal", t["team_terminal"]), SettingOption("chat", t["set_native_chat"])]
    }

    public func themes(_ t: Strings) -> [SettingOption] {
        [SettingOption("", t["set_theme_auto"]), SettingOption("light", t["set_theme_light"]), SettingOption("dark", t["set_theme_dark"])]
    }

    /// Each language named in itself, findable by someone who cannot read the one on screen.
    public func languages(_ t: Strings) -> [SettingOption] {
        [SettingOption("", t["set_language_auto"]), SettingOption("en", "English"), SettingOption("ru", "Русский")]
    }

    public func glasses(_ t: Strings) -> [SettingOption] {
        [SettingOption("", t["set_glass_full"]), SettingOption("reduced", t["set_glass_reduced"]), SettingOption("opaque", t["set_glass_opaque"])]
    }

    public func grounds(_ t: Strings) -> [SettingOption] {
        [SettingOption("", t["set_term_bg_theme"]), SettingOption("dark", t["set_term_bg_dark"])]
    }

    /// The accent shown chosen: the first preset for one unset or unknown.
    public var accent: String {
        let a = string("ui.accent")
        return accentPresets.contains(a) ? a : accentPresets[0]
    }

    /// The terminals' size shown, and what A− and A+ write: the default
    /// written as 0, each step held to the range.
    public var fontSize: Int { int("ui.terminal_font_size") == 0 ? TerminalFont.defaultSize : int("ui.terminal_font_size") }

    public func fontStep(_ by: Int) -> Int {
        let n = min(TerminalFont.maxSize, max(TerminalFont.minSize, fontSize + by))
        return n == TerminalFont.defaultSize ? 0 : n
    }
}

func capital(_ s: String) -> String { s.isEmpty ? s : s.prefix(1).uppercased() + s.dropFirst() }

extension PanelClient {
    /// The settings page (GET endpoints.settings).
    public func settings() async throws(Refusal) -> SettingsPage {
        let (data, status) = try await exchange(endpoints.settings, method: "GET", body: nil)
        guard (200..<300).contains(status) else { throw refusal(data, status) }
        do { return try SettingsPage.decode(data) } catch { throw Refusal(error.localizedDescription, status: status) }
    }

    /// Writes values, each under its config key, and answers the page anew.
    public func writeSettings(_ values: [String: SettingWrite]) async throws(Refusal) -> SettingsPage {
        let (data, status) = try await exchange(endpoints.settings, method: "PATCH", body: values.mapValues(\.json))
        guard (200..<300).contains(status) else { throw refusal(data, status) }
        do { return try SettingsPage.decode(data) } catch { throw Refusal(error.localizedDescription, status: status) }
    }
}
