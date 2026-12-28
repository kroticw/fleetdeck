import Foundation

// What the native session sheet decides before it draws anything: a port of
// the rules in web/js/session.js (its head and the cards it worked on) and
// web/js/requests.js (what a Codex session waits on). The view is
// FleetdeckWindowKit/NativeSessionSheet.swift.

// --- the head ------------------------------------------------------------------------

/// metaLine is the line under a session's name: its model and its folder, the
/// home directory written as ~ (metaLine in web/js/orchestrator.js).
public func metaLine(model: String?, cwd: String?) -> String {
    let folder = (cwd ?? "").replacing(#/^/(Users|home)/[^/]+/#, with: "~", maxReplacements: 1)
    return [model ?? "", folder].filter { !$0.isEmpty }.joined(separator: " · ")
}

/// The sheet's head for one session, as the snapshot has it: its mark, what it
/// is called, whether it waits, works or idles, its model and folder, its cost
/// and how full its context is. A session the snapshot does not list yet is
/// named by its short id, never by nothing.
public struct SessionHead: Equatable, Sendable {
    public enum State: String, Sendable {
        case waiting, idle, working, unreported, stopped, failed

        /// The key of its words: the panel's own verdict, never recomputed.
        public var wordKey: String {
            switch self {
            case .waiting: "dock_state_waiting"
            case .unreported: "dock_state_unreported"
            case .idle: "session_state_idle"
            case .working: "dock_state_working"
            case .stopped: "dock_state_stopped"
            case .failed: "chat_failed"
            }
        }
    }

    public var mark: String
    public var title: String
    public var state: State
    public var meta: String
    public var cost: String
    public var context: String

    public static func of(_ snapshot: Snapshot?, short: String) -> SessionHead {
        guard let s = snapshot?.sessions.first(where: { $0.short == short }) else {
            return SessionHead(mark: fromShort(short), title: short, state: .working, meta: "", cost: "", context: "")
        }
        if s.lifecycle == "stopped" || s.lifecycle == "dead" || s.state == "stopped" {
            return SessionHead(mark: sessionMark(s), title: s.title, state: .stopped,
                               meta: metaLine(model: s.model, cwd: s.cwd),
                               cost: costLabel(s) ?? "",
                               context: contextReading(s.context).map { "\($0.percent)%" } ?? "")
        }
        let pending = snapshot?.participation(of: short)?.job.needsDelivery == true
        let state: State
        if s.isWaiting || pending { state = .waiting }
        else {
            switch s.state {
            case "idle": state = .idle
            case "unknown": state = .unreported
            case "blocked", "error": state = .failed
            default: state = .working
            }
        }
        return SessionHead(mark: sessionMark(s), title: s.title, state: state, meta: metaLine(model: s.model, cwd: s.cwd),
                           cost: costLabel(s) ?? "", context: contextReading(s.context).map { "\($0.percent)%" } ?? "")
    }
}

// --- the cards it worked on -----------------------------------------------------------

/// One card a session worked on (internal/board.SessionCard), oldest first.
public struct SessionCard: Decodable, Equatable, Sendable {
    public var path: String?
    public var id: String?
    public var title: String?
    public var stage: String?
    public var created: String?
    public var archived: Bool

    enum CodingKeys: String, CodingKey { case path, id, title, stage, created, archived }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        path = try c.decodeIfPresent(String.self, forKey: .path)
        id = try c.decodeIfPresent(String.self, forKey: .id)
        title = try c.decodeIfPresent(String.self, forKey: .title)
        stage = try c.decodeIfPresent(String.self, forKey: .stage)
        created = try c.decodeIfPresent(String.self, forKey: .created)
        archived = try c.decodeIfPresent(Bool.self, forKey: .archived) ?? false
    }

    /// A card still on the board opens in the card sheet; an archived one is
    /// text, since the card sheet reads the board.
    public var openable: Bool { !archived }
    public var label: String { [title, path].compactMap { $0 }.first { !$0.isEmpty } ?? "" }

    /// What the pointer over it says: number and title, stage and day, and
    /// that it is archived.
    public func hint(_ strings: Strings) -> String {
        [
            [id, title].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " "),
            [stage, created].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", "),
            archived ? strings["session_card_archived"] : "",
        ].filter { !$0.isEmpty }.joined(separator: " — ")
    }
}

/// Why an answer is not there: the server's own words, or why there was none.
/// A refusal by one of the board's rules carries its code beside the words
/// (nil when the server sent none); status is 0 when no answer came at all.
public struct Refusal: Error, Equatable, Sendable {
    public var text: String
    public var code: String?
    public var status: Int
    public init(_ text: String, code: String? = nil, status: Int = 0) {
        self.text = text
        self.code = code
        self.status = status
    }
}

/// The one row of cards above the terminal: always one line, whatever it says.
public enum CardsRow: Equatable, Sendable {
    case loading
    case none
    case failed(String)
    case chain([SessionCard])
}

/// The history's bookkeeping. It is asked for when the session's cards in the
/// snapshot change (a card taken, closed or archived always shows there
/// first), and again with the next snapshot after a failure; of two answers
/// only the latest request's is drawn.
public struct CardsHistory: Sendable {
    public private(set) var row: CardsRow = .loading
    private var request = 0
    // Covers both an in-flight request and its successful result. A failure
    // releases the key so the next snapshot can start exactly one retry.
    private var lastKey: String?

    public init() {}

    /// The cards of short the snapshot holds, with what can change about them.
    public static func key(_ snapshot: Snapshot?, short: String) -> String {
        let origin = snapshot?.participation(of: short)?.card.id
        let cards = (snapshot?.cards ?? []).filter {
            ($0.session ?? "").trimmingCharacters(in: .whitespaces) == short || (origin != nil && $0.id == origin)
        }
        return cards.map { [$0.path ?? "", $0.stage ?? "", $0.title ?? ""].joined(separator: "\u{1F}") }
            .joined(separator: "\u{1E}")
    }

    /// A snapshot came: the number of the request to make, or nil for none.
    public mutating func snapshot(_ snapshot: Snapshot?, short: String) -> Int? {
        let key = CardsHistory.key(snapshot, short: short)
        if key == lastKey { return nil }
        lastKey = key
        request += 1
        return request
    }

    /// The answer to request number. An answer to an older request is dropped.
    public mutating func answered(_ number: Int, _ outcome: Result<[SessionCard], Refusal>) {
        guard number == request else { return }
        switch outcome {
        case .success(let cards):
            row = cards.isEmpty ? .none : .chain(cards)
        case .failure(let why):
            lastKey = nil
            row = .failed(why.text)
        }
    }

    /// Every answer still on its way is dropped: the sheet is going.
    public mutating func cancel() {
        request += 1
        lastKey = nil
    }
}

// --- what a Codex session waits on -------------------------------------------------------

/// One request a Codex session waits on (internal/server handleSessionRequests).
public struct CodexRequest: Decodable, Equatable, Sendable {
    public struct Question: Decodable, Equatable, Sendable {
        public var id: String
        public var header: String?
        public var question: String?
        public var options: [String]
        public var optionDescriptions: [String]?
        public var isOther: Bool
        public var isSecret: Bool

        enum CodingKeys: String, CodingKey { case id, header, question, options, optionDescriptions, isOther, isSecret }

        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
            header = try c.decodeIfPresent(String.self, forKey: .header)
            question = try c.decodeIfPresent(String.self, forKey: .question)
            isSecret = try c.decodeIfPresent(Bool.self, forKey: .isSecret) ?? false
            isOther = try c.decodeIfPresent(Bool.self, forKey: .isOther) ?? false
            options = try c.decodeIfPresent([String].self, forKey: .options) ?? []
            optionDescriptions = try c.decodeIfPresent([String].self, forKey: .optionDescriptions)
        }

        public func description(at index: Int) -> String? {
            guard let list = optionDescriptions, list.indices.contains(index) else { return nil }
            let text = list[index].trimmingCharacters(in: .whitespacesAndNewlines)
            return text.isEmpty ? nil : text
        }
    }

    public var kind: String
    public var token: String
    public var method: String?
    public var command: String?
    public var cwd: String?
    public var grantRoot: String?
    public var reason: String?
    public var questions: [Question]

    enum CodingKeys: String, CodingKey { case kind, token, method, command, cwd, grantRoot, reason, questions }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = try c.decodeIfPresent(String.self, forKey: .kind) ?? ""
        token = try c.decodeIfPresent(String.self, forKey: .token) ?? ""
        method = try c.decodeIfPresent(String.self, forKey: .method)
        command = try c.decodeIfPresent(String.self, forKey: .command)
        cwd = try c.decodeIfPresent(String.self, forKey: .cwd)
        grantRoot = try c.decodeIfPresent(String.self, forKey: .grantRoot)
        reason = try c.decodeIfPresent(String.self, forKey: .reason)
        questions = try c.decodeIfPresent([Question].self, forKey: .questions) ?? []
    }

    /// The answers an approval offers, in order.
    public static let decisions = ["accept", "decline", "cancel"]

    /// How the sheet shows a request: an approval with its three answers,
    /// questions each with its options, or words pointing to the terminal for
    /// what the sheet cannot answer.
    public enum Shape: Equatable, Sendable {
        case approval(title: String, command: String?, details: [String])
        case choose([Question])
        case inTerminal([String])
    }

    public func shape(_ t: Strings) -> Shape {
        switch kind {
        case "projectTrust":
            return .approval(title: t["request_project_trust"], command: command,
                             details: cwd.map { ["\(t["request_cwd"]): \($0)"] } ?? [])
        case "command", "fileChange":
            let details = [("request_cwd", cwd), ("request_grant_root", grantRoot), ("request_reason", reason)]
                .compactMap { key, value in value.flatMap { $0.isEmpty ? nil : "\(t[key]): \($0)" } }
            return .approval(title: t[kind == "command" ? "request_command" : "request_file_change"],
                             command: command.flatMap { $0.isEmpty ? nil : $0 }, details: details)
        case "userInput" where !questions.isEmpty && !questions.contains(where: \.isSecret):
            return .choose(questions)
        default:
            return .inTerminal(["\(t["request_in_terminal"]): \(method ?? "")"])
        }
    }
}

/// An answer to one request, as requests/respond takes it.
public struct RequestAnswer: Encodable, Equatable, Sendable {
    public var token: String
    public var decision: String?
    public var answers: [String: [String]]?

    public init(token: String, decision: String) {
        self.token = token
        self.decision = decision
    }

    public init(token: String, answers: [String: [String]]) {
        self.token = token
        self.answers = answers
    }
}

/// Local drafts belong to one request token. Changing a selection never
/// sends the reply. Only the explicit Send action uses the complete answer.
public struct RequestChoices: Equatable, Sendable {
    private var token: String?
    private var values: [String: String] = [:]

    public init() {}

    public subscript(_ id: String, in request: CodexRequest) -> String {
        get { token == request.token ? values[id] ?? "" : "" }
        set {
            if token != request.token {
                token = request.token
                values.removeAll()
            }
            values[id] = newValue
        }
    }

    public func answer(for request: CodexRequest) -> RequestAnswer? {
        guard !request.questions.isEmpty else { return nil }
        var answers: [String: [String]] = [:]
        for question in request.questions {
            let text = self[question.id, in: request]
            guard !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return nil }
            answers[question.id] = [text]
        }
        return RequestAnswer(token: request.token, answers: answers)
    }
}

/// When the requests are asked for again: while the session says it waits, or
/// while some are shown (they can go without it waiting), at most every 3 s.
public enum RequestPoll {
    public static let every: TimeInterval = 3

    public static func due(session: String, snapshot: Snapshot?, transfer: TransferView?, shown: Bool, now: Date, last: Date?) -> Bool {
        // A transfer sheet retains its opening snapshot. A later question
        // must still be discovered while the source is finishing its turn.
        let waitingForSource = transfer?.state == "waiting" && transfer?.source == session
        let waits = waitingForSource || (snapshot == nil && (session.hasPrefix("antigravity:") || session.hasPrefix("codex:")))
            || !(snapshot?.sessions.first { $0.short == session }?.needs ?? "").isEmpty
        return due(waits: waits, shown: shown, now: now, last: last)
    }

    public static func due(waits: Bool, shown: Bool, now: Date, last: Date?) -> Bool {
        guard waits || shown else { return false }
        guard let last else { return true }
        return now.timeIntervalSince(last) >= every
    }
}

/// A request arriving or replacing an old one must never open the panel.
public struct RequestDisclosure: Equatable, Sendable {
    private var tokens: [String] = []
    private var failed = false
    public private(set) var expanded = false
    public var available: Bool { failed || !tokens.isEmpty }

    public init() {}

    public mutating func update(tokens: [String], failed: Bool) {
        if self.tokens != tokens || (tokens.isEmpty && !failed) { expanded = false }
        self.tokens = tokens
        self.failed = failed
    }

    public mutating func toggle() {
        if available { expanded.toggle() }
    }
}
