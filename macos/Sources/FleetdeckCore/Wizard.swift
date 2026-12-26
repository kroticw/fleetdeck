import Foundation

// The wizard, in two steps -- the folder of a panel that has no configuration
// yet, then the fleet's orchestrator -- the setup page (web/js/setup.js)
// drawn natively. The window hands it the address it was asked at
// (wizardPage in cmd/fleetdeck-window/wizard_darwin.go); the step it opens
// on, the rules of its form, the session list and the warning, and what the
// panel's answers come to are here, the drawing in FleetdeckWindowKit
// (Wizard.swift).

/// What the window hands the wizard when it puts it up.
public struct WizardPage: Decodable, Equatable, Sendable {
    /// The address on the panel's origin the wizard was asked at.
    public var url: String
    /// The fleet the wizard is run for; "" or nil is the panel's first.
    public var fleet: String?
    /// ui.language from the operator's config, until the snapshot says it.
    public var language: String?
    /// What the window's frame is drawn in: glass, vibrancy or opaque.
    public var glass: String?

    public init(url: String, fleet: String? = nil, language: String? = nil, glass: String? = nil) {
        self.url = url
        self.fleet = fleet
        self.language = language
        self.glass = glass
    }

    /// The panel's endpoints, in the wizard's fleet.
    public var endpoints: PanelEndpoints? {
        guard let base = PanelEndpoints(page: url) else { return nil }
        guard let fleet, !fleet.isEmpty else { return PanelEndpoints(page: base.origin + "/") }
        return PanelEndpoints(page: "\(base.origin)/?fleet=\(encodeURIComponent(fleet))")
    }
}

/// Where the wizard is: asking the panel, the folder, the orchestrator.
public enum WizardStep: String, Sendable {
    case loading, folder, orchestrator
}

/// What GET /api/setup says: the panel's setup surface answers with the
/// folder it proposes; a panel that is set up has no such route (404).
public enum SetupState: Equatable, Sendable {
    case folder(proposed: String)
    case configured
}

/// The folder step's form: one path.
public struct SetupForm: Equatable, Sendable {
    /// What the panel names the workspace inside a folder picked with the chooser.
    public static let workspaceName = "fleetdeck"

    public var path = ""

    public init(path: String = "") { self.path = path }

    /// The key of the words that stop it being sent, nil when it can go.
    public var refusal: String? {
        path.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "setup_path_required" : nil
    }

    /// POST /api/setup's body.
    public var body: [String: String] { ["path": path.trimmingCharacters(in: .whitespacesAndNewlines)] }

    /// A folder chosen: the workspace is made inside it.
    public mutating func chose(_ picked: String) {
        var folder = picked
        while folder.hasSuffix("/") { folder.removeLast() }
        guard !folder.isEmpty else { return }
        path = "\(folder)/\(Self.workspaceName)"
    }
}

/// How long the wizard waits for the panel to take over after setup: tries
/// times the pause. The panel swaps itself in right after the setup answers;
/// this is the margin, not the expected wait.
public enum Handover {
    public static let tries = 50
    public static let pause: Duration = .milliseconds(200)

    /// Asks until answers says yes, at most tries times, pausing between:
    /// whether the panel took over.
    public static func wait(tries: Int = tries, answers: () async -> Bool, pause: () async -> Void,
                            isolation: isolated (any Actor)? = #isolation) async -> Bool {
        for _ in 0..<tries {
            if await answers() { return true }
            await pause()
        }
        return false
    }
}

/// GET /api/orchestrator: what an appointment would write and send.
public struct OrchestratorPreview: Decodable, Equatable, Sendable {
    public var message: String
    public var path: String
    public var brief: String
    public var name: String
    public var workspace: String
    public var codex = false
    public var junie = false
    public var antigravity = false
    public var claudeModel: String?
    public var codexModel: String?
    public var junieModel: String?
    public var antigravityModel: String?
    public var board = ""
    public var canStart: Bool

    public init(message: String = "", path: String = "", brief: String = "", name: String = "", workspace: String = "",
                canStart: Bool = false) {
        self.message = message
        self.path = path
        self.brief = brief
        self.name = name
        self.workspace = workspace
        self.canStart = canStart
    }

    enum CodingKeys: String, CodingKey {
        case message, path, brief, name, workspace, canStart, codex, junie, antigravity, board
        case claudeModel, codexModel, junieModel, antigravityModel
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        message = try c.decodeIfPresent(String.self, forKey: .message) ?? ""
        path = try c.decodeIfPresent(String.self, forKey: .path) ?? ""
        brief = try c.decodeIfPresent(String.self, forKey: .brief) ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        workspace = try c.decodeIfPresent(String.self, forKey: .workspace) ?? ""
        claudeModel = try c.decodeIfPresent(String.self, forKey: .claudeModel)
        codexModel = try c.decodeIfPresent(String.self, forKey: .codexModel)
        junieModel = try c.decodeIfPresent(String.self, forKey: .junieModel)
        antigravityModel = try c.decodeIfPresent(String.self, forKey: .antigravityModel)
        codex = try c.decodeIfPresent(Bool.self, forKey: .codex) ?? false
        junie = try c.decodeIfPresent(Bool.self, forKey: .junie) ?? false
        antigravity = try c.decodeIfPresent(Bool.self, forKey: .antigravity) ?? false
        board = try c.decodeIfPresent(String.self, forKey: .board) ?? ""
        canStart = try c.decodeIfPresent(Bool.self, forKey: .canStart) ?? false
    }

    /// The new session section's sentence.
    public func newText(_ t: Strings) -> String {
        fill(t["wizard_new_text"], ["name": name, "path": workspace])
    }
}

/// Who is appointed: a new session, or a running one by its short id.
public enum Appointment: Equatable, Sendable {
    case new
    case codex
    case executor(String)
    case session(String)

    /// POST /api/orchestrator's body.
    public func body(lang: String) -> [String: Any] {
        switch self {
        case .codex: ["new": true, "executor": "codex", "lang": lang]
        case .executor(let id): id == "claude" ? ["new": true, "lang": lang] : ["new": true, "executor": id, "lang": lang]
        case .new: ["new": true, "lang": lang]
        case .session(let short): ["session": short, "lang": lang]
        }
    }
}

/// The verdict under an appointment's steps.
public func appointedKey(_ ok: Bool) -> String { ok ? "wizard_done" : "wizard_failed" }

/// {name} and the like in a sentence of the dictionary.
public func fill(_ sentence: String, _ values: [String: String]) -> String {
    values.reduce(sentence) { $0.replacingOccurrences(of: "{\($1.key)}", with: $1.value) }
}

/// The language code the panel is asked in.
public func langCode(_ t: Strings) -> String { t.russian ? "ru" : "en" }

// --- the orchestrator step's sessions -------------------------------------------------

/// How full a session's context is, in whole percent; nil when it does not say.
public func contextPercent(_ s: Session) -> Int? {
    guard let window = s.context?.window, window > 0 else { return nil }
    return Int((Double(s.context?.tokens ?? 0) / Double(window) * 100).rounded())
}

/// What a session is busy with, in the daemon's words: a question it waits
/// on first, then its detail; a message sent to it is signed as incoming.
public func wizardDoing(_ s: Session, _ t: Strings) -> String {
    if let needs = s.needs, !needs.isEmpty { return "\(t["wizard_waiting_for_you"]): \(envelopeText(needs, strings: t))" }
    if let letter = incomingMessage(s.detail) { return incomingText(letter, strings: t) }
    return envelopeText(s.detail ?? "", strings: t)
}

/// A session the orchestrator may be: a row of the list.
public struct WizardSession: Equatable, Sendable {
    public var short: String
    public var name: String
    public var current: Bool
    public var meta: String
    public var doing: String
    public var waiting: Bool
}

/// The sessions that may lead fleet, never one another fleet claims, nor one
/// going away (setup.js drawSessions, fleet.js belongsTo).
public func wizardCandidates(_ snap: Snapshot?, fleet: String) -> [Session] {
    (snap?.sessions ?? []).filter { !$0.short.isEmpty && !$0.dying && ($0.cardPath ?? "").isEmpty && ($0.lifecycle ?? "live") == "live" && ($0.fleets.isEmpty || $0.fleets.contains(fleet)) }
}

public func canAppoint(_ session: Session, in snapshot: Snapshot) -> Bool {
    !session.short.isEmpty && session.short != snapshot.orchestratorSession && !session.dying &&
        (session.lifecycle ?? "live") == "live" && session.state == "idle" &&
        (session.needs ?? "").isEmpty && (session.cardPath ?? "").isEmpty && session.fleets.isEmpty &&
        (!session.short.hasPrefix("codex:") || snapshot.codexEnabled) &&
        (!session.short.hasPrefix("junie:") || snapshot.junieEnabled) &&
        (!session.short.hasPrefix("antigravity:") || snapshot.antigravityEnabled)
}

/// The list's rows.
public func wizardRows(_ snap: Snapshot?, fleet: String, _ t: Strings) -> [WizardSession] {
    let current = snap?.orchestratorSession ?? ""
    return wizardCandidates(snap, fleet: fleet).map { s in
        let pct = contextPercent(s)
        let providerLabel = s.short.hasPrefix("codex:") ? "Codex" :
            s.short.hasPrefix("junie:") ? "Junie" :
            s.short.hasPrefix("antigravity:") ? "Antigravity" : ""
        let meta = [providerLabel, s.cwd ?? "", s.state ?? "", pct.map { fill(t["wizard_context"], ["n": String($0)]) } ?? ""]
            .filter { !$0.isEmpty }.joined(separator: " · ")
        return WizardSession(short: s.short, name: s.title, current: !current.isEmpty && s.short == current, meta: meta,
                             doing: wizardDoing(s, t), waiting: !(s.needs ?? "").isEmpty)
    }
}

/// Only the Claude session list depends on the daemon.
public func wizardListNote(_ snap: Snapshot?, fleet: String, _ t: Strings) -> String {
    let empty = wizardCandidates(snap, fleet: fleet).isEmpty
    if let snap, let err = snap.daemonError, !err.isEmpty {
        if snap.codexEnabled {
            return t[empty ? "claude_down_no_codex_sessions" : "claude_sessions_unavailable"]
        }
        return fill(t["wizard_daemon_down"], ["detail": err])
    }
    return empty ? t["wizard_no_sessions"] : ""
}

/// What the person reads before appointing a running session.
public struct WizardWarning: Equatable, Sendable {
    public var title: String
    public var lead: String
    public var items: [String]
    public var note: String
    public var button: String
}

/// The warning for the chosen session, nil when none is chosen or it is gone.
public func wizardWarning(_ snap: Snapshot?, fleet: String, chosen: String, _ t: Strings) -> WizardWarning? {
    let sessions = wizardCandidates(snap, fleet: fleet)
    guard !chosen.isEmpty, let s = sessions.first(where: { $0.short == chosen }) else { return nil }
    let name = s.title
    let doing = wizardDoing(s, t)
    var items = [t["wizard_warn_kept"], t["wizard_warn_context"]]
    if let pct = contextPercent(s) { items.append(fill(t["wizard_warn_context_now"], ["n": String(pct)])) }
    items += [t["wizard_warn_busy"], t["wizard_warn_final"]]
    let current = snap?.orchestratorSession ?? ""
    var note = ""
    if !current.isEmpty && current == chosen {
        note = t["wizard_warn_again"]
    } else if !current.isEmpty {
        let old = sessions.first { $0.short == current }?.title ?? current
        note = fill(t["wizard_warn_replaces"], ["old": old])
    }
    return WizardWarning(title: t["wizard_warn_title"],
                         lead: fill(t["wizard_warn_lead"], ["name": name, "doing": doing.isEmpty ? t["wizard_doing_unknown"] : doing]),
                         items: items, note: note, button: fill(t["wizard_appoint_button"], ["name": name]))
}

// --- the panel's routes -----------------------------------------------------------------

extension PanelClient {
    /// GET /api/setup: the folder step, with the folder the panel proposes, or
    /// a panel that is set up (404). No answer is the folder step with none.
    public func setupState() async -> SetupState {
        guard let answer = try? await exchange(URL(string: endpoints.origin + "/api/setup")!, method: "GET", body: nil) else {
            return .folder(proposed: "")
        }
        let (data, status) = answer
        if status == 404 { return .configured }
        struct Answer: Decodable { var `default`: String? }
        return .folder(proposed: (try? JSONDecoder().decode(Answer.self, from: data))?.default ?? "")
    }

    /// POST /api/setup {path}: what making the workspace did, step by step.
    public func runSetup(_ form: SetupForm) async throws(Refusal) -> FleetMade {
        let (data, status) = try await exchange(URL(string: endpoints.origin + "/api/setup")!, method: "POST", body: form.body, timeout: 120)
        guard status == 200 else { throw refusal(data, status) }
        return (try? JSONDecoder().decode(FleetMade.self, from: data)) ?? FleetMade(ok: false, steps: [])
    }

    /// Whether the panel itself answers now, not its setup surface: GET
    /// /api/snapshot is 200.
    public func panelAnswers() async -> Bool {
        let answer = try? await exchange(URL(string: endpoints.origin + "/api/snapshot")!, method: "GET", body: nil, timeout: 5)
        return answer?.1 == 200
    }

    /// GET /api/orchestrator?lang=: what an appointment in the wizard's fleet
    /// would write and send.
    public func orchestratorPreview(lang: String) async throws(Refusal) -> OrchestratorPreview {
        let (data, status) = try await exchange(endpoints.inFleet("/api/orchestrator?lang=\(encodeURIComponent(lang))"), method: "GET", body: nil)
        guard status == 200 else { throw refusal(data, status) }
        do {
            return try JSONDecoder().decode(OrchestratorPreview.self, from: data)
        } catch {
            throw Refusal(error.localizedDescription, status: status)
        }
    }

    /// POST /api/orchestrator: the appointment, step by step.
    public func appoint(_ who: Appointment, lang: String) async throws(Refusal) -> FleetMade {
        let (data, status) = try await exchange(endpoints.inFleet("/api/orchestrator"), method: "POST", body: who.body(lang: lang), timeout: 200)
        guard status == 200 else { throw refusal(data, status) }
        return (try? JSONDecoder().decode(FleetMade.self, from: data)) ?? FleetMade(ok: false, steps: [])
    }
}
