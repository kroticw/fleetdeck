import Foundation

// The update control, ported from web/js/update.js: what a press does, what
// each report from the window (cmd/fleetdeck-window: runUpdate, the watch,
// Check for Updates…) turns it into, and the words a person reads. The window
// does the work; this is what is seen of it. The native orchestrator panel
// draws it over the top of its terminal.
//
// One rule of the page's is not here: the page asked before an update when a
// terminal held text typed and not sent. The native panel has no text inputs
// to hold any (the operator's decision), so a press starts the update at once.

/// One report from the window, as the page's fleetdeckUpdateProgress took it.
public struct UpdateReport: Codable, Equatable, Sendable {
    public var step: String
    public var reason: String
    public var detail: String

    public init(step: String, reason: String = "", detail: String = "") {
        self.step = step
        self.reason = reason
        self.detail = detail
    }

    enum CodingKeys: String, CodingKey { case step, reason, detail }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        step = try c.decodeIfPresent(String.self, forKey: .step) ?? ""
        reason = try c.decodeIfPresent(String.self, forKey: .reason) ?? ""
        detail = try c.decodeIfPresent(String.self, forKey: .detail) ?? ""
    }

    /// The report a stand holds the control in, by what it opened
    /// (FLEETDECK_STAND_OPEN check-*; STAND_UPDATE in web/js/update.js). The
    /// particulars are what scripts/standcheck looks for in the words.
    public static let stand: [String: UpdateReport] = [
        "check-checking": UpdateReport(step: "checking"),
        "check-latest": UpdateReport(step: "latest", detail: "v1.0.0"),
        "check-failed": UpdateReport(
            step: "check-failed", reason: "offline",
            detail: #"Head "https://github.com/kroticw/fleetdeck/releases/latest": dial tcp: lookup github.com: no such host"#),
        "check-available": UpdateReport(step: "available", detail: "v1.1.0"),
    ]

    /// The stand's report among what it opened, comma-separated; nil for none.
    public static func stand(opened: String) -> UpdateReport? {
        opened.split(separator: ",").lazy.compactMap { stand[String($0)] }.first
    }
}

/// The control's state. Times are milliseconds on any one clock.
public struct UpdateState: Equatable, Sendable {
    public enum Phase: String, Sendable {
        case idle, available, cannot, running, done, current, busy, failed, checking, latest, checkFailed
    }

    public var phase: Phase = .idle
    /// The running update's step, "press" before the window's first report.
    public var step = ""
    public var detail = ""
    public var reason = ""
    /// When the shown wait began: a running step, a check, an answer to one.
    public var since = 0
    /// The version on offer before a check, kept through it.
    public var offer = ""
    /// A failed or refused press whose version the window took back: no button.
    public var withdrawn = false

    public init() {}

    /// A wait longer than this shows how long it has been.
    public static let waitShownAfter = 2000
    /// How often a running update is repainted.
    public static let repaintEvery = 250
    /// How long the answer to Check for Updates… stays with nothing to install.
    public static let checkShown = 10_000

    private static func running(_ step: String, _ detail: String, _ now: Int) -> UpdateState {
        var s = UpdateState()
        s.phase = .running
        s.step = step
        s.detail = detail
        s.since = now
        return s
    }

    private static func with(_ phase: Phase, detail: String = "", reason: String = "", since: Int = 0, offer: String = "") -> UpdateState {
        var s = UpdateState()
        s.phase = phase
        s.detail = detail
        s.reason = reason
        s.since = since
        s.offer = offer
        return s
    }

    /// The state after a press, and whether the update is to start. A running
    /// or finished update and a build that cannot update start nothing.
    public func press(now: Int) -> (state: UpdateState, start: Bool) {
        switch phase {
        case .running, .done, .cannot: (self, false)
        default: (UpdateState.running("press", "", now), true)
        }
    }

    /// An update running or just done: nothing the window finds or is asked
    /// to check knocks those out of the way.
    private var busyWithAPress: Bool { phase == .running || phase == .done }

    /// The version on offer, or "".
    public var offered: String { phase == .available ? detail : offer }

    /// One report from the window folded in.
    public func progress(_ r: UpdateReport, now: Int) -> UpdateState {
        switch r.step {
        case "done": return .with(.done, detail: r.detail)
        case "current": return .with(.current, detail: r.detail)
        case "busy": return .with(.busy)
        case "failed": return .with(.failed, detail: r.detail, reason: r.reason)
        case "cannot": return .with(.cannot, reason: r.reason)
        case "available", "none":
            // Found by the window's own looking. It never interrupts a press,
            // nor takes a failed press's words away: it only says whether there
            // is still something to try again with.
            if busyWithAPress { return self }
            if phase == .failed || phase == .busy {
                var s = self
                s.withdrawn = r.step == "none"
                return s
            }
            return r.step == "available" ? .with(.available, detail: r.detail) : UpdateState()
        case "checking":
            if busyWithAPress { return self }
            return .with(.checking, since: now, offer: offered)
        case "latest":
            if busyWithAPress { return self }
            return .with(.latest, detail: r.detail, since: now)
        case "check-failed":
            if busyWithAPress { return self }
            return .with(.checkFailed, detail: r.detail, reason: r.reason, since: now, offer: offered)
        default:
            // A new step starts its own clock: the time shown is this step's.
            if phase == .running && step == r.step { return self }
            return .running(r.step, r.detail, now)
        }
    }

    /// The answer to a check taken away once shown checkShown, back to the
    /// version on offer before it, if any.
    public func settle(now: Int) -> UpdateState {
        guard phase == .latest || phase == .checkFailed, now - since >= UpdateState.checkShown else { return self }
        return offer.isEmpty ? UpdateState() : .with(.available, detail: offer)
    }

    /// Whether time passing changes what is shown: a wait's time, an answer to take away.
    public var needsRepaint: Bool { [.running, .checking, .latest, .checkFailed].contains(phase) }
}

/// What the control shows: its words, whether they say a problem, and its
/// button, if any.
public struct UpdateShown: Equatable, Sendable {
    public struct Button: Equatable, Sendable {
        public var label: String
        public var enabled: Bool
    }

    public var text: String
    public var problem: Bool
    public var button: Button?

    /// Nothing to show: no words and no button.
    public var isEmpty: Bool { text.isEmpty && button == nil }

    private static let stepKeys = [
        "press": "update_step_press",
        "check": "update_step_check",
        "build": "update_step_build",
        "download": "update_step_download",
        "verify": "update_step_verify",
        "handover": "update_step_handover",
        "handover:alive": "update_step_alive",
        "handover:panel": "update_step_panel",
        "handover:swapped": "update_step_swapped",
        "handover:done": "update_step_swapped",
    ]

    /// The dictionary key of one of the window's reason codes, which it spells
    /// "seal:wrong-team" (reasonKey).
    public static func reasonKey(_ prefix: String, _ reason: String) -> String {
        "\(prefix)_" + reason.replacingOccurrences(of: ":", with: "_").replacingOccurrences(of: "-", with: "_")
    }

    /// The sentence for a reason code, or "" when there is none to say.
    private static func reasonText(_ prefix: String, _ reason: String, _ t: Strings) -> String {
        guard !reason.isEmpty else { return "" }
        let key = reasonKey(prefix, reason)
        let text = t[key]
        return text == key ? "" : text
    }

    private static func fill(_ key: String, _ values: [String: String], _ t: Strings) -> String {
        var text = t[key]
        for (name, value) in values { text = text.replacingOccurrences(of: "{\(name)}", with: value) }
        return text
    }

    /// A commit is shown short; a version tag is already short.
    private static func short(_ rev: String) -> String { String(rev.prefix(7)) }

    private static func waited(_ text: String, since: Int, now: Int, _ t: Strings) -> String {
        let waited = now - since
        return waited >= UpdateState.waitShownAfter ? text + " " + fill("update_elapsed", ["n": "\(waited / 1000)"], t) : text
    }

    public init(text: String = "", problem: Bool = false, button: Button? = nil) {
        self.text = text
        self.problem = problem
        self.button = button
    }

    public init(_ s: UpdateState, now: Int, strings t: Strings) {
        let press = Button(label: t["update_button"], enabled: true)
        switch s.phase {
        case .running:
            let text = UpdateShown.fill(UpdateShown.stepKeys[s.step] ?? "update_step_press",
                                        ["rev": UpdateShown.short(s.detail), "version": s.detail], t)
            self.init(text: UpdateShown.waited(text, since: s.since, now: now, t),
                      button: Button(label: t["update_button"], enabled: false))
        case .done:
            self.init(text: UpdateShown.fill("update_done", ["rev": UpdateShown.short(s.detail)], t))
        case .current:
            self.init(text: UpdateShown.fill("update_current", ["rev": UpdateShown.short(s.detail)], t))
        case .available:
            self.init(text: UpdateShown.fill("update_available", ["version": s.detail], t), button: press)
        case .busy:
            self.init(text: t["update_busy"], problem: true, button: s.withdrawn ? nil : press)
        case .checking:
            self.init(text: UpdateShown.waited(t["update_checking"], since: s.since, now: now, t))
        case .latest:
            self.init(text: UpdateShown.fill("update_latest", ["version": s.detail], t))
        case .checkFailed:
            let why = UpdateShown.reasonText("update_check_reason", s.reason, t)
            let text = why.isEmpty
                ? UpdateShown.fill("update_check_failed", ["detail": s.detail], t)
                : UpdateShown.fill("update_check_failed_because", ["why": why, "detail": s.detail], t)
            self.init(text: text, problem: true, button: s.offer.isEmpty ? nil : press)
        case .failed:
            let why = UpdateShown.reasonText("update_reason", s.reason, t)
            let text = why.isEmpty
                ? UpdateShown.fill("update_failed", ["detail": s.detail], t)
                : UpdateShown.fill("update_failed_because", ["why": why, "detail": s.detail], t)
            self.init(text: text, problem: true, button: s.withdrawn ? nil : press)
        case .cannot:
            let why = UpdateShown.reasonText("update_cannot", s.reason, t)
            self.init(text: why.isEmpty ? t["update_cannot_other"] : why, problem: true)
        case .idle:
            self.init()
        }
    }

    /// How far the panel stands in from the column's sides and the terminal's top.
    public static let inset: Double = 8
    /// Narrower than this the panel has no room for words and stays hidden.
    public static let minWidth: Double = 120

    /// Whether the panel over the terminal shows: there is a terminal with
    /// room for it, something to say, and it is not a version on offer, which
    /// is the window's bar's to show (T-226). panelPlace in web/js/update.js.
    public static func panelShown(_ s: UpdateState, shown: UpdateShown, columnWidth: Double, terminalHeight: Double?) -> Bool {
        guard let terminalHeight, terminalHeight > 0, columnWidth - 2 * inset >= minWidth else { return false }
        return !shown.isEmpty && s.phase != .available
    }
}
