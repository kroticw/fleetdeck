import Foundation

// What it means to drop a card into another column (web/js/boardmove.js), and
// the board's routes (web/js/api.js startWork, retryCommits, createCard,
// pickDirectory). Three rules: every write carries the stage the board drew the
// card in; a card its session keeps is moved only once the operator says so;
// a card with no session dropped into active is offered one.

/// A drop: the card, the column it was drawn in and the one it was dropped in.
/// live says an agent is keeping it right now (BoardTile.live).
public struct MoveRequest: Sendable, Equatable {
    public var path: String
    public var from: String
    public var to: String
    public var session: String
    public var live: Bool

    public init(path: String, from: String, to: String, session: String = "", live: Bool = false) {
        self.path = path
        self.from = from
        self.to = to
        self.session = session
        self.live = live
    }

    public init(_ tile: BoardTile, to: String) {
        self.init(path: tile.path, from: tile.stage, to: to, session: tile.session ?? "", live: tile.live)
    }
}

/// The three questions a drop can ask before anything is written.
public enum MoveQuestion: Sendable, Equatable {
    /// Its session is keeping the card.
    case held(session: String)
    /// Accepting the card puts its running session out.
    case accept(session: String)
    /// A card with no session dropped into active: start one. canStart false is
    /// a panel that starts none, and offers only the way out.
    case start(canStart: Bool)

    public func title(_ t: Strings) -> String {
        switch self {
        case .held: t["move_held_title"]
        case .accept: t["move_done_title"]
        case .start: t["start_session_title"]
        }
    }

    public func text(_ t: Strings) -> String {
        switch self {
        case .held(let session): "\(t["move_held_ask"]) \(session)"
        case .accept(let session): "\(t["move_done_ask"]) \(session)"
        case .start(let canStart): canStart ? t["start_session_ask"] : t["start_session_none"]
        }
    }

    public func go(_ t: Strings) -> String {
        switch self {
        case .held: t["move_held_go"]
        case .accept: t["move_done_go"]
        case .start: t["start_session_go"]
        }
    }

    public func cancel(_ t: Strings) -> String { t["move_cancel"] }

    public var goEnabled: Bool {
        if case .start(let canStart) = self { return canStart }
        return true
    }
}

/// What a drop came to. drawn is the stage to draw until the snapshot agrees,
/// nil when the card did not move; refused is the refusal's window (title
/// move_refused_title); report the after window (move_after_title): the steps
/// that failed around a move that did happen. begun says the board was told to
/// draw the move; a declined question begins nothing and refuses nothing.
public struct MoveOutcome: Sendable, Equatable {
    public var drawn: String?
    public var begun: MoveKind?
    public var refused: String?
    public var report: String?

    public init(drawn: String? = nil, begun: MoveKind? = nil, refused: String? = nil, report: String? = nil) {
        self.drawn = drawn
        self.begun = begun
        self.refused = refused
        self.report = report
    }
}

/// What POST /api/sessions answers: ok false is a dispatch that got part of the
/// way, the step that failed in steps.
public struct StartWork: Decodable, Sendable, Equatable {
    public var ok: Bool?
    public var session: String?
    public var steps: [CardWriteStep]

    public init(ok: Bool? = true, session: String? = nil, steps: [CardWriteStep] = []) {
        self.ok = ok
        self.session = session
        self.steps = steps
    }

    enum CodingKeys: String, CodingKey { case ok, session, steps }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        ok = try c.decodeIfPresent(Bool.self, forKey: .ok)
        session = try c.decodeIfPresent(String.self, forKey: .session)
        steps = try c.decodeIfPresent([CardWriteStep].self, forKey: .steps) ?? []
    }
}

/// A refusal in the page's words when the board sent a code this build has a
/// sentence for, the server's own otherwise.
public func refusalText(_ r: Refusal, _ t: Strings) -> String {
    let said = t.reason("card_refused", code: r.code)
    return said.isEmpty ? r.text : said
}

/// The reaches outside a move, replaced by a test.
public struct MoveCalls: Sendable {
    public var patch: @Sendable (_ path: String, _ field: String, _ value: String, _ expect: String) async throws(Refusal) -> CardWrite
    public var start: @Sendable (_ card: String) async throws(Refusal) -> StartWork

    public init(patch: @escaping @Sendable (String, String, String, String) async throws(Refusal) -> CardWrite,
                start: @escaping @Sendable (String) async throws(Refusal) -> StartWork) {
        self.patch = patch
        self.start = start
    }

    public init(client: PanelClient, lang: String) {
        self.init(patch: { path, field, value, expect throws(Refusal) in
            try await client.setCardField(path: path, field: field, value: value, expect: expect, lang: lang)
        }, start: { card throws(Refusal) in
            try await client.startWork(card: card, lang: lang)
        })
    }
}

/// moveCard is the board's onMove: it asks what has to be asked, tells begin
/// the moment nothing is left to ask, and writes. ask answers whether the
/// operator said go.
public func moveCard(_ m: MoveRequest, canStartWork: Bool, strings t: Strings, calls: MoveCalls,
                     ask: (MoveQuestion) async -> Bool, begin: (MoveKind) -> Void = { _ in }) async -> MoveOutcome {
    if m.to == "active" && m.session.isEmpty {
        guard await ask(.start(canStart: canStartWork)), canStartWork else { return MoveOutcome() }
        begin(.start)
        do {
            let result = try await calls.start(m.path)
            if result.ok == false {
                let failed = result.steps.first { !($0.error ?? "").isEmpty }
                return MoveOutcome(begun: .start, refused: failed?.error ?? t["start_session_failed"])
            }
            return MoveOutcome(drawn: m.to, begun: .start)
        } catch {
            return MoveOutcome(begun: .start, refused: refusalText(error, t))
        }
    }

    if m.live {
        let question: MoveQuestion = m.to == "done" ? .accept(session: m.session) : .held(session: m.session)
        guard await ask(question) else { return MoveOutcome() }
    }

    begin(.move)
    do {
        let result = try await calls.patch(m.path, "stage", m.to, m.from)
        // Only the steps that failed: a list of everything that worked is a
        // window the operator learns to dismiss unread.
        let failed = result.steps.filter { !($0.error ?? "").isEmpty }
        let report = failed.isEmpty ? nil : failed.map { "\($0.name): \($0.error!)" }.joined(separator: "\n")
        return MoveOutcome(drawn: m.to, begun: .move, report: report)
    } catch {
        return MoveOutcome(begun: .move, refused: refusalText(error, t))
    }
}

extension BoardState {
    /// Folds a move's outcome into what the board draws: answered, refused, or
    /// nothing for a move that was never begun.
    public mutating func finish(_ m: MoveRequest, _ outcome: MoveOutcome, now: Date = Date()) {
        if let drawn = outcome.drawn {
            answered(path: m.path, drawn: drawn, now: now)
        } else if outcome.begun != nil {
            refused(path: m.path, to: m.to, now: now)
        }
    }
}

// --- routes ------------------------------------------------------------------------

/// What POST /api/cards answers: committed, or written with its commit queued,
/// or written without it for reason. A thrown Refusal means nothing was written.
public struct CreatedCard: Sendable, Equatable {
    public var path: String
    public var committed: Bool
    public var queued: Bool
    public var reason: String

    public init(path: String, committed: Bool = true, queued: Bool = false, reason: String = "") {
        self.path = path
        self.committed = committed
        self.queued = queued
        self.reason = reason
    }
}

/// A file attached to a new card, its bytes as JSON carries them to Go's []byte.
public struct CardAttachment: Sendable, Equatable {
    public var name: String
    public var data: Data

    public init(name: String, data: Data) {
        self.name = name
        self.data = data
    }
}

/// Starting a session for a card waits for the session, its id in the card and
/// the task sent (up to three minutes on the server); the folder dialog waits
/// for as long as it is up.
private let startWorkTimeout: TimeInterval = 200
private let pickTimeout: TimeInterval = 24 * 60 * 60

extension PanelEndpoints {
    /// POST {card, lang}: a session started for a card.
    public var sessions: URL { inFleet("/api/sessions") }
    /// POST {}: the board's failed commits tried again.
    public var commitsRetry: URL { inFleet("/api/board/commits/retry") }
    /// POST {prompt}: the Finder's folder dialog, shown by the panel. Not in a fleet.
    public var pickDirectory: URL { URL(string: origin + "/api/pick-directory")! }
}

extension PanelClient {
    public func startWork(card: String, lang: String) async throws(Refusal) -> StartWork {
        let (data, status) = try await exchange(endpoints.sessions, method: "POST", body: ["card": card, "lang": lang],
                                                timeout: startWorkTimeout)
        guard (200..<300).contains(status) else { throw refusal(data, status) }
        return (try? JSONDecoder().decode(StartWork.self, from: data)) ?? StartWork(ok: nil)
    }

    public func retryCommits() async throws(Refusal) {
        let (data, status) = try await exchange(endpoints.commitsRetry, method: "POST", body: [:])
        guard status == 204 else { throw refusal(data, status) }
    }

    /// Creates a card in new. executor is sent only when chosen, attachments
    /// only when there are any.
    public func createCard(title: String, zone: String, repo: String = "", description: String = "",
                           attachments: [CardAttachment] = [], executor: String = "") async throws(Refusal) -> CreatedCard {
        var body: [String: Any] = ["title": title, "zone": zone, "repo": repo, "description": description]
        if !executor.isEmpty { body["executor"] = executor }
        if !attachments.isEmpty {
            body["attachments"] = attachments.map { ["name": $0.name, "data": $0.data.base64EncodedString()] }
        }
        let (data, status) = try await exchange(endpoints.cardWrite, method: "POST", body: body)
        guard status == 201 else { throw refusal(data, status) }
        // As with a card write: a commit that cannot be seen is not claimed.
        let object = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any]
        return CreatedCard(path: object?["path"] as? String ?? "", committed: object?["committed"] as? Bool == true,
                           queued: object?["queued"] as? Bool == true, reason: object?["reason"] as? String ?? "")
    }

    /// The folder the operator chose, as a card's repo holds it; "" when the
    /// dialog was cancelled.
    public func pickDirectory(prompt: String) async throws(Refusal) -> String {
        let (data, status) = try await exchange(endpoints.pickDirectory, method: "POST", body: ["prompt": prompt],
                                                timeout: pickTimeout)
        guard status == 200 else { throw refusal(data, status) }
        let object = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any]
        return object?["repo"] as? String ?? ""
    }
}
