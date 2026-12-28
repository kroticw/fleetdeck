import Foundation

public struct TeamBusMessage: Decodable, Sendable, Equatable, Identifiable {
    public var id: String
    public var from: String
    public var to: String
    public var kind: String
    public var text: String
    public var createdAt: String?
}

public struct TeamDiffSummary: Decodable, Sendable, Equatable {
    public var worktree: String
    public var base: String
    public var files: [String]?
    public var additions: Int
    public var deletions: Int
    public var diff: String
    public var truncated: Bool?
    public var clean: Bool
}

public struct CardTeam: Decodable, Sendable, Equatable {
    public var allowed: [String]?
    public var jobs: [Participant]?
    public var messages: [TeamBusMessage]?
    public var diff: TeamDiffSummary?
    public var text: String?
    public var maxParallel: Int?
    public var maxAutonomousHops: Int?
    public var autonomousHops: Int?
    public var paused: Bool?
}

public struct Participant: Decodable, Sendable, Equatable, Identifiable {
    public var id, owner, provider, task, state, session, worktree, base, result: String
    public var handle: String?
    public var role: String?
    public var integrated: Bool?
    public var pruned: Bool?
    public var additions: Int?
    public var deletions: Int?
    public var integratedAt: String?
    public var retriedBy: String?
    public var pendingDelivery: Bool?
    public var needsDelivery: Bool { pendingDelivery == true && state == "running" && provider == "junie" }
    public var hasTerminal: Bool { !session.isEmpty }
    public var canRetry: Bool { !hasTerminal && state == "failed" && (retriedBy ?? "").isEmpty }
    public var displayHandle: String { "@\(handle.flatMap { $0.isEmpty ? nil : $0 } ?? String(id.prefix(6)).lowercased())" }
    public var effectiveRole: String { role.flatMap { $0.isEmpty ? nil : $0 } ?? "implementer" }
    public var isReadOnly: Bool { effectiveRole == "reviewer" || effectiveRole == "researcher" }
}

/// The panel's snapshot (internal/state.Snapshot, pushed on /ws) as the client
/// shows it. Fields it does not model are ignored, and any field may be absent:
/// Go omits the empty ones and marshals a slice it never filled as null.
public struct Snapshot: Decodable, Sendable, Equatable {
    public var sessions: [Session]
    /// Whole cards, or heads only (`/ws?cards=heads`): then body and links are empty.
    public var cards: [Card]
    /// The cards whose session is dead, and whose session is stopped (paths).
    public var orphanCards: [String]
    public var stoppedCards: [String]
    public var boardError: String?
    /// The board's commit queue; absent when everything is committed.
    public var boardCommits: CommitState?
    public var canStartWork: Bool
    public var teams: [String: CardTeam]
    public func participation(of session: String) -> (card: Card, job: Participant)? {
        guard !session.isEmpty else { return nil }
        for card in cards {
            if let id = card.id, let job = teams[id]?.jobs?.first(where: { $0.session == session }) {
                return (card, job)
            }
        }
        return nil
    }

    public func canResend(_ session: String) -> Bool {
        guard let (card, job) = participation(of: session), let id = card.id,
              job.needsDelivery, job.owner == card.session, card.stage != "done" else { return false }
        return teams[id]?.allowed?.contains(job.provider) == true
    }

    public func deliveryWarning(_ session: String, error: String) -> String {
        if !error.isEmpty { return error }
        guard let link = participation(of: session), link.job.state == "unknown" else { return "" }
        return link.job.result
    }

    public var teamEnabled: Bool
    public var junieModel, junieHelperModel: String
    public var antigravityEnabled: Bool
    public var junieEnabled: Bool
    public func junieLabel(helper: Bool) -> String {
        let id = helper ? junieHelperModel : junieModel
        return id.isEmpty || id == "junie-lite" ? "Junie Lite" : "Junie · " + id
    }
    /// The configured default can differ from the model Junie selected.
    public func junieChatLabel(short: String) -> String {
        guard let name = sessions.first(where: { $0.short == short })?.model?.trimmingCharacters(in: .whitespacesAndNewlines),
              !name.isEmpty else { return "Junie" }
        if name == "junie-lite" || name == "Junie Lite" { return "Junie Lite" }
        return "Junie · " + name
    }

    public var codexEnabled: Bool
    public var defaultExecutor: String?
    /// Moves when a document under the documentation roots appears, goes or changes.
    public var docsRevision: String?
    public var limits: Limits?
    public var limitsSource: String?
    public var limitsLabels: [String: String]
    public var codexLimits: Limits?
    /// Any other model's limits (web/js/header.js providerLimits).
    public var providers: [Provider]
    public var usageError: String?
    public var usageErrorKind: String?
    public var build: Build?
    /// When the panel took it, as Go marshals a time.Time (parseGoTime).
    public var at: String?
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
    public var executorView: String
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
        case orphanCards, stoppedCards, boardError, boardCommits, canStartWork, teams, teamEnabled, junieModel, junieHelperModel, junieEnabled, antigravityEnabled, codexEnabled, defaultExecutor
        case docsRevision, limits, limitsSource, limitsLabels, codexLimits, providers, usageError, usageErrorKind, build, at
        case daemonError, jobsError, language, theme, glass
        case executorView, terminalFontSize, accent, terminalBackground
        case orchestratorBriefPath, orchestratorBriefMissing, orchestratorBriefForeign
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        // Go marshals an empty slice it never filled as null.
        sessions = try c.decodeIfPresent([Session].self, forKey: .sessions) ?? []
        cards = try c.decodeIfPresent([Card].self, forKey: .cards) ?? []
        orphanCards = try c.decodeIfPresent([String].self, forKey: .orphanCards) ?? []
        stoppedCards = try c.decodeIfPresent([String].self, forKey: .stoppedCards) ?? []
        boardError = try c.decodeIfPresent(String.self, forKey: .boardError)
        boardCommits = try c.decodeIfPresent(CommitState.self, forKey: .boardCommits)
        canStartWork = try c.decodeIfPresent(Bool.self, forKey: .canStartWork) ?? false
        teams = try c.decodeIfPresent([String: CardTeam].self, forKey: .teams) ?? [:]
        teamEnabled = try c.decodeIfPresent(Bool.self, forKey: .teamEnabled) ?? false
        junieModel = try c.decodeIfPresent(String.self, forKey: .junieModel) ?? ""
        junieHelperModel = try c.decodeIfPresent(String.self, forKey: .junieHelperModel) ?? ""
        antigravityEnabled = try c.decodeIfPresent(Bool.self, forKey: .antigravityEnabled) ?? false
        junieEnabled = try c.decodeIfPresent(Bool.self, forKey: .junieEnabled) ?? false
        codexEnabled = try c.decodeIfPresent(Bool.self, forKey: .codexEnabled) ?? false
        defaultExecutor = try c.decodeIfPresent(String.self, forKey: .defaultExecutor)
        docsRevision = try c.decodeIfPresent(String.self, forKey: .docsRevision)
        limits = try c.decodeIfPresent(Limits.self, forKey: .limits)
        limitsSource = try c.decodeIfPresent(String.self, forKey: .limitsSource)
        limitsLabels = try c.decodeIfPresent([String: String].self, forKey: .limitsLabels) ?? [:]
        codexLimits = try c.decodeIfPresent(Limits.self, forKey: .codexLimits)
        providers = try c.decodeIfPresent([Provider].self, forKey: .providers) ?? []
        usageError = try c.decodeIfPresent(String.self, forKey: .usageError)
        usageErrorKind = try c.decodeIfPresent(String.self, forKey: .usageErrorKind)
        build = try c.decodeIfPresent(Build.self, forKey: .build)
        at = try c.decodeIfPresent(String.self, forKey: .at)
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
        executorView = try c.decodeIfPresent(String.self, forKey: .executorView) ?? "terminal"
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

/// One card as internal/board.Card marshals it. A head (`cards=heads`) has no
/// body and no links, and both read empty.
public struct Card: Decodable, Sendable, Equatable {
    public var doneOrder = 0
    public var path: String?
    public var id: String?
    public var zone: String?
    public var stage: String?
    public var progress: Int
    /// The short id of the session working it.
    public var session: String?
    public var executor: String?
    public var repo: String?
    public var worktree: String?
    public var dependsOn: [String] = []
    public var blockedBy: [String] = []
    public var created: String?
    public var title: String?
    public var body: String
    /// The note names its [[links]] point at, in the order the body has them.
    public var links: [String]
    /// Set when the frontmatter does not parse: the fields are not editable then.
    public var parseError: String?

    public init(path: String?, id: String?, title: String?, session: String? = nil, stage: String? = nil,
                zone: String? = nil, progress: Int = 0, executor: String? = nil, repo: String? = nil,
                worktree: String? = nil, dependsOn: [String] = [], blockedBy: [String] = [],
                created: String? = nil, body: String = "", links: [String] = [],
                parseError: String? = nil) {
        self.path = path
        self.id = id
        self.title = title
        self.session = session
        self.stage = stage
        self.zone = zone
        self.progress = progress
        self.executor = executor
        self.repo = repo
        self.worktree = worktree
        self.dependsOn = dependsOn
        self.blockedBy = blockedBy
        self.created = created
        self.body = body
        self.links = links
        self.parseError = parseError
    }

    enum CodingKeys: String, CodingKey {
        case path, id, zone, stage, progress, session, executor, repo, worktree, dependsOn, blockedBy, created, title, body, links, parseError, doneOrder
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        path = try c.decodeIfPresent(String.self, forKey: .path)
        id = try c.decodeIfPresent(String.self, forKey: .id)
        zone = try c.decodeIfPresent(String.self, forKey: .zone)
        stage = try c.decodeIfPresent(String.self, forKey: .stage)
        progress = try c.decodeIfPresent(Int.self, forKey: .progress) ?? 0
        session = try c.decodeIfPresent(String.self, forKey: .session)
        executor = try c.decodeIfPresent(String.self, forKey: .executor)
        repo = try c.decodeIfPresent(String.self, forKey: .repo)
        worktree = try c.decodeIfPresent(String.self, forKey: .worktree)
        dependsOn = try c.decodeIfPresent([String].self, forKey: .dependsOn) ?? []
        blockedBy = try c.decodeIfPresent([String].self, forKey: .blockedBy) ?? []
        created = try c.decodeIfPresent(String.self, forKey: .created)
        title = try c.decodeIfPresent(String.self, forKey: .title)
        body = try c.decodeIfPresent(String.self, forKey: .body) ?? ""
        links = try c.decodeIfPresent([String].self, forKey: .links) ?? []
        parseError = try c.decodeIfPresent(String.self, forKey: .parseError)
        doneOrder = try c.decodeIfPresent(Int.self, forKey: .doneOrder) ?? 0
    }
}

/// What the session list and the live terminal called a card before the
/// snapshot carried whole ones.
public typealias CardHead = Card

/// The board's commit queue (board.CommitState).
public struct CommitState: Decodable, Sendable, Equatable {
    public var queued: Int?
    public var failed: Int?
    public var error: String?
}

/// The account's usage windows (usage.Limits), times as Go marshals them.
public struct Limits: Decodable, Sendable, Equatable {
    public struct Window: Decodable, Sendable, Equatable {
        public var utilization: Double?
        public var resetsAt: String?
    }

    public var fiveHour: Window?
    public var sevenDay: Window?
    public var fetchedAt: String?
    public var spendLimit: Window?
}

/// One more model's limits: windows by id ("5h", "7d"), or an API key's balance.
public struct Provider: Decodable, Sendable, Equatable {
    public struct Window: Decodable, Sendable, Equatable {
        public var id: String
        public var utilization: Double?
        public var resetsAt: String?
    }

    public struct Balance: Decodable, Sendable, Equatable {
        public var amount: Double?
        public var total: Double?
        public var currency: String?
        public var spentToday: Double?
    }

    public var name: String?
    public var kind: String?
    public var windows: [Window]?
    public var balance: Balance?
    public var fetchedAt: String?
}

/// What the panel was built from (buildinfo.Fingerprint).
public struct Build: Decodable, Sendable, Equatable {
    public var version: String?
    public var executable: String?
    public var revision: String?
    public var modified: Bool?
    public var commitTime: String?
    public var builtAt: String?
    public var owner: Int?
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
    public var executorView: String?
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
        case short, executorView, sessionId, name, label, state, tempo, model, cwd, needs, detail, lifecycle, lastState
        case repo, cardPath, cardId, fleets, silentFor, unansweredFor, inCall, context, costUSD
        case dying, waiting, stalled
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        short = try c.decode(String.self, forKey: .short)
        executorView = try c.decodeIfPresent(String.self, forKey: .executorView)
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
