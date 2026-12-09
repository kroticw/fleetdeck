import Foundation

// The start screen, the screen the window opens on: the fleets the panel
// serves, what is waiting in each, a new fleet and deleting one -- the start
// page (web/js/start.js) drawn natively. The window hands it the start address
// (startPage in cmd/fleetdeck-window/startscreen_darwin.go); the rows, the
// form's rules and what the panel's answers come to are here, the drawing in
// FleetdeckWindowKit (StartScreen.swift).

/// What the window hands the start screen when it puts it up.
public struct StartPage: Decodable, Equatable, Sendable {
    /// The start address on the panel's origin.
    public var url: String
    /// The new fleet form open from the start: "New fleet…" in the bar, "#new".
    public var openNew: Bool?
    /// The fleet the window last showed a board of, marked on its row.
    public var last: String?
    /// ui.language from the operator's config, until the snapshot says it.
    public var language: String?
    /// What the window's frame is drawn in: glass, vibrancy or opaque.
    public var glass: String?

    public init(url: String, openNew: Bool? = nil, last: String? = nil, language: String? = nil, glass: String? = nil) {
        self.url = url
        self.openNew = openNew
        self.last = last
        self.language = language
        self.glass = glass
    }
}

/// A fleet's row: its name, the mark of the one last shown, its running
/// sessions -- its own and the ones no fleet claims -- and the questions
/// waiting in it, counted on the fleet that claims them alone. The first
/// fleet is the configuration itself and is never offered for deletion.
public struct StartRow: Encodable, Equatable, Sendable {
    public var name: String
    public var last: Bool
    public var sessions: Int
    public var waiting: Int
    public var deletable: Bool

    public init(name: String, last: Bool = false, sessions: Int = 0, waiting: Int = 0, deletable: Bool = false) {
        self.name = name
        self.last = last
        self.sessions = sessions
        self.waiting = waiting
        self.deletable = deletable
    }
}

/// The rows of snap's fleets, in its order (start.js draw).
public func startRows(_ snap: Snapshot?, last: String) -> [StartRow] {
    let sessions = snap?.sessions ?? []
    return (snap?.fleets ?? []).enumerated().map { index, name in
        StartRow(name: name, last: !last.isEmpty && name == last,
                 sessions: sessions.filter { $0.isLive && ($0.fleets.isEmpty || $0.fleets.contains(name)) }.count,
                 waiting: sessions.filter { $0.fleets.contains(name) && $0.isWaiting }.count,
                 deletable: index > 0)
    }
}

/// The new fleet form: a name and a folder.
public struct NewFleet: Equatable, Sendable {
    public var name = ""
    public var path = ""

    public init(name: String = "", path: String = "") {
        self.name = name
        self.path = path
    }

    /// The key of the words that stop it being sent, nil when it can go.
    public var refusal: String? {
        if name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return "start_name_required" }
        if path.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return "setup_path_required" }
        return nil
    }

    /// POST /api/fleets's body.
    public var body: [String: String] {
        ["name": name.trimmingCharacters(in: .whitespacesAndNewlines), "path": path.trimmingCharacters(in: .whitespacesAndNewlines)]
    }

    /// A folder chosen: the fleet's own folder is made inside it, under the
    /// name being given, the shape the wizard offers.
    public mutating func chose(_ picked: String) {
        var folder = picked
        while folder.count > 1 && folder.hasSuffix("/") { folder.removeLast() }
        guard !folder.isEmpty else { return }
        let named = name.trimmingCharacters(in: .whitespacesAndNewlines)
        path = named.isEmpty ? folder : "\(folder)/\(named)"
    }
}

/// One step of what making a fleet did, as `fleetdeck init` prints it.
public struct FleetStep: Decodable, Equatable, Sendable {
    public var name: String
    public var note: String?
    public var detail: String?
    public var error: String?

    public init(name: String, note: String? = nil, detail: String? = nil, error: String? = nil) {
        self.name = name
        self.note = note
        self.detail = detail
        self.error = error
    }

    /// The step's line, a refused one with the panel's own reason
    /// (web/js/steplist.js showSteps).
    public func line(_ t: Strings) -> String {
        if let error, !error.isEmpty { return "\(name): \(t["setup_skipped"]): \(error)" }
        return "\(name): \(note ?? "")"
    }

    public var refused: Bool { !(error ?? "").isEmpty }
}

/// POST /api/fleets's answer.
public struct FleetMade: Decodable, Equatable, Sendable {
    public var ok: Bool
    public var steps: [FleetStep]

    public init(ok: Bool, steps: [FleetStep]) {
        self.ok = ok
        self.steps = steps
    }

    enum CodingKeys: String, CodingKey { case ok, steps }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        ok = try c.decodeIfPresent(Bool.self, forKey: .ok) ?? false
        steps = try c.decodeIfPresent([FleetStep].self, forKey: .steps) ?? []
    }

    /// The key of the verdict under the steps. A refusal at the panel step
    /// comes after the fleet was written: its folder and its configuration
    /// line are there, and only this panel does not serve it.
    public var statusKey: String {
        if ok { return "start_made" }
        return steps.contains { $0.name == "panel" && $0.refused } ? "start_not_served" : "start_failed"
    }
}

/// The question the delete dialog asks about fleet.
public func deleteQuestion(_ fleet: String, _ t: Strings) -> String {
    t["start_delete_confirm"].replacingOccurrences(of: "{fleet}", with: fleet)
}

/// What a deletion came to: what it kept on the disk, outside the fleet's
/// folder, named.
public func deletedStatus(kept: [String], _ t: Strings) -> String {
    kept.isEmpty ? t["start_deleted"] : "\(t["start_deleted_kept"]) \(kept.joined(separator: ", "))"
}

extension PanelClient {
    /// POST /api/fleets {name, path}: what making the fleet did, step by step.
    /// 503 is a panel that makes no fleets (a stand).
    public func createFleet(_ fleet: NewFleet) async throws(Refusal) -> FleetMade {
        let (data, status) = try await exchange(URL(string: endpoints.origin + "/api/fleets")!, method: "POST", body: fleet.body, timeout: 120)
        guard status == 200 else { throw refusal(data, status) }
        do {
            return try JSONDecoder().decode(FleetMade.self, from: data)
        } catch {
            throw Refusal(error.localizedDescription, status: status)
        }
    }

    /// DELETE /api/fleets/{name}: what the deletion left on the disk.
    public func deleteFleet(_ name: String) async throws(Refusal) -> [String] {
        let url = URL(string: "\(endpoints.origin)/api/fleets/\(encodeURIComponent(name))")!
        let (data, status) = try await exchange(url, method: "DELETE", body: nil, timeout: 120)
        guard status == 200 else { throw refusal(data, status) }
        struct Answer: Decodable { var kept: [String]? }
        return (try? JSONDecoder().decode(Answer.self, from: data))?.kept ?? []
    }
}
