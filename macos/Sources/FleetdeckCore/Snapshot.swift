import Foundation

/// The part of the panel's snapshot (internal/state.Snapshot, pushed on /ws) the
/// client shows. Fields it does not model are ignored.
public struct Snapshot: Decodable, Sendable, Equatable {
    public var sessions: [Session]
    /// Card heads only (`/ws?cards=heads`): the list names a card, never reads it.
    public var cards: [CardHead]
    public var starting: [Start]
    public var domains: [Domain]
    public var orchestratorSession: String?
    public var fleet: String?
    public var fleets: [String]
    public var daemonError: String?
    public var jobsError: String?
    public var language: String?
    public var theme: String?
    public var glass: String?
    /// The terminals' type size (ui.terminal_font_size), 0 for the default.
    public var terminalFontSize: Int
    /// The accent preset (empty is indigo) and the terminals' ground ("dark",
    /// or empty to follow the theme).
    public var accent: String?
    public var terminalBackground: String?
    /// The pinned orchestrator's working order: where it belongs, and whether
    /// it is not on disk or is a file fleetdeck did not write (never both).
    public var orchestratorBriefPath: String?
    public var orchestratorBriefMissing: Bool
    public var orchestratorBriefForeign: Bool

    enum CodingKeys: String, CodingKey {
        case sessions, cards, starting, domains, orchestratorSession, fleet, fleets
        case daemonError, jobsError, language, theme, glass
        case terminalFontSize, accent, terminalBackground
        case orchestratorBriefPath, orchestratorBriefMissing, orchestratorBriefForeign
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        // Go marshals an empty slice it never filled as null.
        sessions = try c.decodeIfPresent([Session].self, forKey: .sessions) ?? []
        cards = try c.decodeIfPresent([CardHead].self, forKey: .cards) ?? []
        starting = try c.decodeIfPresent([Start].self, forKey: .starting) ?? []
        domains = try c.decodeIfPresent([Domain].self, forKey: .domains) ?? []
        orchestratorSession = try c.decodeIfPresent(String.self, forKey: .orchestratorSession)
        fleet = try c.decodeIfPresent(String.self, forKey: .fleet)
        fleets = try c.decodeIfPresent([String].self, forKey: .fleets) ?? []
        daemonError = try c.decodeIfPresent(String.self, forKey: .daemonError)
        jobsError = try c.decodeIfPresent(String.self, forKey: .jobsError)
        language = try c.decodeIfPresent(String.self, forKey: .language)
        theme = try c.decodeIfPresent(String.self, forKey: .theme)
        glass = try c.decodeIfPresent(String.self, forKey: .glass)
        terminalFontSize = try c.decodeIfPresent(Int.self, forKey: .terminalFontSize) ?? 0
        accent = try c.decodeIfPresent(String.self, forKey: .accent)
        terminalBackground = try c.decodeIfPresent(String.self, forKey: .terminalBackground)
        orchestratorBriefPath = try c.decodeIfPresent(String.self, forKey: .orchestratorBriefPath)
        orchestratorBriefMissing = try c.decodeIfPresent(Bool.self, forKey: .orchestratorBriefMissing) ?? false
        orchestratorBriefForeign = try c.decodeIfPresent(Bool.self, forKey: .orchestratorBriefForeign) ?? false
    }

    public static func decode(_ data: Data) throws -> Snapshot {
        try JSONDecoder().decode(Snapshot.self, from: data)
    }
}

public struct CardHead: Decodable, Sendable, Equatable {
    public var path: String?
    public var id: String?
    public var title: String?
    /// The short id of the session working it, and where it stands: what
    /// tells the session sheet a session's history may have changed.
    public var session: String?
    public var stage: String?

    public init(path: String?, id: String?, title: String?, session: String? = nil, stage: String? = nil) {
        self.path = path
        self.id = id
        self.title = title
        self.session = session
        self.stage = stage
    }
}

/// A card whose worker is being started (state.Start).
public struct Start: Decodable, Sendable, Equatable {
    public var card: String
    /// When the start began, as Go marshals a time.Time (parseGoTime).
    public var since: String?
}

public struct Domain: Decodable, Sendable, Equatable {
    public var name: String
    public var dir: String?
    public var repos: [String]

    enum CodingKeys: String, CodingKey { case name, dir, repos }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decode(String.self, forKey: .name)
        dir = try c.decodeIfPresent(String.self, forKey: .dir)
        repos = try c.decodeIfPresent([String].self, forKey: .repos) ?? []
    }
}

/// The panel's word on whether a person must answer (state.SessionView.WaitingVerdict).
public enum Waiting: String, Sendable, Equatable {
    case yes, no, unknown
}

/// One daemon session as the snapshot carries it (daemon.Session plus the
/// panel's enrichments and verdicts).
public struct Session: Decodable, Sendable, Identifiable, Equatable {
    public struct Context: Decodable, Sendable, Equatable {
        public var tokens: Int?
        public var window: Int?
        public var estimated: Bool?
    }

    public struct Call: Decodable, Sendable, Equatable {
        public var tool: String?
    }

    public var short: String
    public var sessionId: String?
    public var name: String?
    public var label: String?
    public var state: String?
    public var tempo: String?
    public var model: String?
    public var cwd: String?
    /// Absent and empty differ: absent means the source never said.
    public var needs: String?
    public var detail: String?
    public var lifecycle: String?
    public var lastState: String?
    public var repo: String?
    public var cardPath: String?
    public var cardId: String?
    public var fleets: [String]
    /// Go time.Duration, nanoseconds; zero means not measured.
    public var silentFor: Int64
    public var unansweredFor: Int64
    public var inCall: Call?
    public var context: Context?
    public var costUSD: Double?
    public var dying: Bool
    public var waiting: Waiting
    public var stalled: Bool

    public var id: String { short }

    /// What the session is called on screen: the operator's label, then the
    /// session's own name, then its short id.
    public var title: String {
        for candidate in [label, name] {
            if let candidate, !candidate.isEmpty { return candidate }
        }
        return short
    }

    enum CodingKeys: String, CodingKey {
        case short, sessionId, name, label, state, tempo, model, cwd, needs, detail, lifecycle, lastState
        case repo, cardPath, cardId, fleets, silentFor, unansweredFor, inCall, context, costUSD
        case dying, waiting, stalled
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        short = try c.decode(String.self, forKey: .short)
        sessionId = try c.decodeIfPresent(String.self, forKey: .sessionId)
        name = try c.decodeIfPresent(String.self, forKey: .name)
        label = try c.decodeIfPresent(String.self, forKey: .label)
        state = try c.decodeIfPresent(String.self, forKey: .state)
        tempo = try c.decodeIfPresent(String.self, forKey: .tempo)
        model = try c.decodeIfPresent(String.self, forKey: .model)
        cwd = try c.decodeIfPresent(String.self, forKey: .cwd)
        needs = try c.decodeIfPresent(String.self, forKey: .needs)
        detail = try c.decodeIfPresent(String.self, forKey: .detail)
        lifecycle = try c.decodeIfPresent(String.self, forKey: .lifecycle)
        lastState = try c.decodeIfPresent(String.self, forKey: .lastState)
        repo = try c.decodeIfPresent(String.self, forKey: .repo)
        cardPath = try c.decodeIfPresent(String.self, forKey: .cardPath)
        cardId = try c.decodeIfPresent(String.self, forKey: .cardId)
        fleets = try c.decodeIfPresent([String].self, forKey: .fleets) ?? []
        silentFor = try c.decodeIfPresent(Int64.self, forKey: .silentFor) ?? 0
        unansweredFor = try c.decodeIfPresent(Int64.self, forKey: .unansweredFor) ?? 0
        inCall = try c.decodeIfPresent(Call.self, forKey: .inCall)
        context = try c.decodeIfPresent(Context.self, forKey: .context)
        costUSD = try c.decodeIfPresent(Double.self, forKey: .costUSD)
        dying = try c.decodeIfPresent(Bool.self, forKey: .dying) ?? false
        // A verdict the panel did not send is unknown: nobody judged it.
        waiting = try c.decodeIfPresent(String.self, forKey: .waiting).flatMap(Waiting.init(rawValue:)) ?? .unknown
        stalled = try c.decodeIfPresent(Bool.self, forKey: .stalled) ?? false
    }
}
