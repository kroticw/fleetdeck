import Foundation

// What the native session list decides before it draws anything: a port of
// the rules in web/js/sessions.js, lifecycle.js, needs.js and fleet.js. The
// panel's verdicts (waiting, stalled) are read, never recomputed.

extension Session {
    /// An absent lifecycle reads as live, as on the Go side.
    public var isLive: Bool { lifecycle != "stopped" && lifecycle != "dead" }
    public var isResumable: Bool { lifecycle == "stopped" }
    public var isWaiting: Bool { waiting == .yes }

    /// Owed its next move, silent, for at least state.UnansweredLimit (16 min).
    public var leftUnanswered: Bool { unansweredFor > 0 && unansweredFor >= 16 * 60 * 1_000_000_000 }
}

// --- grouping ----------------------------------------------------------------------

public struct RepoGroup: Sendable, Equatable {
    public var repo: String
    public var sessions: [Session]
}

public struct SessionGroup: Sendable, Equatable {
    public enum Kind: Sendable { case domain, repo }
    public var kind: Kind
    /// What the group folds and is ordered by: domain:<name>, or the repo path.
    public var key: String
    public var domain: Domain?
    public var repo: String
    /// A domain's sessions in its own folder, and a subgroup per repository.
    public var own: [Session]
    public var subs: [RepoGroup]
    public var sessions: [Session]
}

/// groupByRepo splits sessions by repository, alphabetically, no repo last;
/// inside a group the given order holds.
public func groupByRepo(_ sessions: [Session]) -> [RepoGroup] {
    var order: [String] = []
    var groups: [String: [Session]] = [:]
    for s in sessions {
        let repo = s.repo ?? ""
        if groups[repo] == nil { order.append(repo) }
        groups[repo, default: []].append(s)
    }
    return order.sorted { a, b in
        if a.isEmpty != b.isEmpty { return b.isEmpty }
        return a.localizedCompare(b) == .orderedAscending
    }.map { RepoGroup(repo: $0, sessions: groups[$0]!) }
}

/// sessionGroups is the column's top-level groups: the domains first, in their
/// own order and even empty, then every other repository (groupByRepo).
public func sessionGroups(_ sessions: [Session], domains: [Domain]) -> [SessionGroup] {
    var owner: [String: Int] = [:]
    for (i, d) in domains.enumerated() {
        for repo in d.repos { owner[repo] = i }
        if let dir = d.dir { owner[dir] = i }
    }
    var taken = Array(repeating: [Session](), count: domains.count)
    var loose: [Session] = []
    for s in sessions {
        if let i = owner[s.repo ?? ""] { taken[i].append(s) } else { loose.append(s) }
    }
    let domainGroups = domains.enumerated().map { i, d in
        let list = taken[i]
        let own = list.filter { d.dir != nil && !(d.dir!.isEmpty) && $0.repo == d.dir }
        let ownShorts = Set(own.map(\.short))
        let subs = groupByRepo(list.filter { !ownShorts.contains($0.short) })
        return SessionGroup(kind: .domain, key: "domain:\(d.name)", domain: d, repo: d.dir ?? "", own: own, subs: subs,
                            sessions: own + subs.flatMap(\.sessions))
    }
    return domainGroups + groupByRepo(loose).map {
        SessionGroup(kind: .repo, key: $0.repo, domain: nil, repo: $0.repo, own: [], subs: [], sessions: $0.sessions)
    }
}

/// The order a person dragged things into, by key: top-level groups, the
/// repositories inside each domain, and the running sessions inside each group.
public struct SessionOrder: Codable, Sendable, Equatable {
    public var top: [String] = []
    public var subs: [String: [String]] = [:]
    public var sessions: [String: [String]] = [:]

    public init() {}

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        top = try c.decodeIfPresent([String].self, forKey: .top) ?? []
        subs = try c.decodeIfPresent([String: [String]].self, forKey: .subs) ?? [:]
        sessions = try c.decodeIfPresent([String: [String]].self, forKey: .sessions) ?? [:]
    }
}

/// byOrder puts the items saved names first, in that order, and the rest after
/// them as they came. A saved key with no item is passed over.
public func byOrder<T>(_ items: [T], key: (T) -> String, saved: [String]?) -> [T] {
    var rank: [String: Int] = [:]
    for (i, k) in (saved ?? []).enumerated() where rank[k] == nil { rank[k] = i }
    let placed = items.filter { rank[key($0)] != nil }.sorted { rank[key($0)]! < rank[key($1)]! }
    return placed + items.filter { rank[key($0)] == nil }
}

/// moveKey is keys with key taken out and put back before target, or after it.
public func moveKey(_ keys: [String], key: String, target: String, after: Bool) -> [String] {
    if key == target { return keys }
    var rest = keys.filter { $0 != key }
    guard let at = rest.firstIndex(of: target) else { return keys }
    rest.insert(key, at: after ? at + 1 : at)
    return rest
}

/// Waiting sessions first; everything else keeps its order. Stalled is not promoted.
public func waitingFirst(_ sessions: [Session]) -> [Session] {
    sessions.filter(\.isWaiting) + sessions.filter { !$0.isWaiting }
}

/// A group's running sessions as the column lists them.
public func sessionOrder(_ list: [Session], key: String, order: SessionOrder) -> [Session] {
    byOrder(waitingFirst(list.filter(\.isLive)), key: \.short, saved: order.sessions[key])
}

public func orderedGroups(_ sessions: [Session], domains: [Domain], order: SessionOrder) -> [SessionGroup] {
    byOrder(sessionGroups(sessions, domains: domains), key: \.key, saved: order.top).map { g in
        guard g.kind == .domain else { return g }
        var g = g
        g.subs = byOrder(g.subs, key: \.repo, saved: order.subs[g.key])
        return g
    }
}

/// A fleet's sessions split around the fleet shown (fleet.js groupSessions).
public struct FleetSplit: Sendable {
    public var multi: Bool
    public var own: [Session]
    public var unclaimed: [Session]
    public var others: [(name: String, sessions: [Session])]

    public init(_ snap: Snapshot) {
        multi = snap.fleets.count > 1
        guard multi else {
            own = snap.sessions
            unclaimed = []
            others = []
            return
        }
        let current = snap.fleet ?? ""
        var own: [Session] = [], unclaimed: [Session] = []
        let names = snap.fleets.filter { $0 != current }
        var byFleet = Dictionary(uniqueKeysWithValues: names.map { ($0, [Session]()) })
        for s in snap.sessions {
            if s.fleets.isEmpty { unclaimed.append(s) }
            else if s.fleets.contains(current) { own.append(s) }
            else { for f in s.fleets where byFleet[f] != nil { byFleet[f]!.append(s) } }
        }
        self.own = own
        self.unclaimed = unclaimed
        others = names.map { ($0, byFleet[$0]!) }
    }
}

// --- one row -----------------------------------------------------------------------

public enum Badge: Equatable, Sendable {
    case waiting, starting, unanswered(tool: String?), stalled, notReported
}

/// At most one badge, the most specific thing that can honestly be said.
public func badge(_ s: Session, starting: Bool) -> Badge? {
    let unknown = s.waiting == .unknown
    if s.isWaiting { return .waiting }
    if starting { return .starting }
    if unknown && s.leftUnanswered { return .unanswered(tool: s.inCall?.tool) }
    if s.stalled { return .stalled }
    if unknown { return .notReported }
    return nil
}

public enum RowState: String, Sendable {
    case waiting, stalled, starting, idle, working, unreported

    /// The i18n key the row says its state in.
    public var wordKey: String {
        switch self {
        case .waiting: "dock_state_waiting"
        case .stalled: "dock_state_stalled"
        case .starting: "session_state_starting"
        case .unreported: "dock_state_unreported"
        case .idle: "session_state_idle"
        case .working: "dock_state_working"
        }
    }
}

public func rowState(_ s: Session, starting: Bool) -> RowState {
    if s.isWaiting { return .waiting }
    if s.stalled { return .stalled }
    if starting { return .starting }
    return s.state == "idle" ? .idle : s.state == "unknown" ? .unreported : .working
}

public struct RowReason: Equatable, Sendable {
    /// The reason as the daemon wrote it, envelope included (the tooltip).
    public var raw: String
    /// The reason without its envelope (the line).
    public var text: String
    /// A message sent to the session, signed as incoming.
    public var incoming: String
}

/// reason is why a session is not moving: needs, or detail for a stalled or
/// unreported one, and a detail that is a message to it as incoming instead.
public func reason(_ s: Session, strings: Strings) -> RowReason {
    let stalled = s.stalled, unknown = s.waiting == .unknown
    let noNeeds = (s.needs ?? "").isEmpty
    var raw = ""
    if s.isWaiting || stalled || unknown {
        if (stalled || unknown) && noNeeds {
            raw = incomingMessage(s.detail) != nil ? "" : (s.detail ?? "")
        } else {
            raw = s.needs ?? ""
        }
    }
    let letter = (stalled || unknown) && noNeeds ? incomingMessage(s.detail) : nil
    return RowReason(raw: raw, text: envelopeText(raw, strings: strings),
                     incoming: letter.map { incomingText($0, strings: strings) } ?? "")
}

/// silentFor in nanoseconds as 12s, 3m, 2h or 1d; zero is not measured.
public func silentLabel(_ ns: Int64, strings: Strings) -> String {
    if ns == 0 { return strings["silent_unmeasured"] }
    let seconds = Double(ns) / 1e9
    if seconds < 60 { return "\(max(1, Int(seconds.rounded())))s" }
    let minutes = seconds / 60
    if minutes < 60 { return "\(Int(minutes))m" }
    let hours = minutes / 60
    if hours < 24 { return "\(Int(hours))h" }
    return "\(Int(hours / 24))d"
}

public struct ContextReading: Equatable, Sendable {
    public enum Level: Sendable { case cool, warm, hot }
    public var percent: Int
    /// The bar's fill, 0...100.
    public var fill: Int
    public var level: Level
    public var estimated: Bool

    public var label: String { estimated ? "\(percent)% ~" : "\(percent)%" }
}

/// The context bar, or nil when unknown: never a 0% bar for an absent reading.
public func contextReading(_ ctx: Session.Context?) -> ContextReading? {
    guard let ctx, let window = ctx.window, window > 0, let tokens = ctx.tokens else { return nil }
    let percent = Int((Double(tokens) / Double(window) * 100).rounded())
    let level: ContextReading.Level = percent >= 80 ? .hot : percent >= 50 ? .warm : .cool
    return ContextReading(percent: percent, fill: max(0, min(percent, 100)), level: level, estimated: ctx.estimated == true)
}

public func costLabel(_ s: Session) -> String? {
    s.costUSD.map { String(format: "$%.2f", $0) }
}

// --- starts ------------------------------------------------------------------------

/// How long a start may take before its row says it is slow.
public let startingSlowSeconds: TimeInterval = 5

public struct StartingRow: Equatable, Sendable {
    public var card: String
    public var name: String
    public var slow: Bool
}

/// A Go time.Time as JSON carries it (RFC 3339, nanoseconds), to the second.
public func parseGoTime(_ text: String) -> Date? {
    let whole = text.replacing(try! Regex(#"\.\d+"#), with: "")
    return ISO8601DateFormatter().date(from: whole)
}

/// isSlow says whether the start of card began more than startingSlowSeconds ago.
public func startIsSlow(_ start: Start, now: Date) -> Bool {
    guard let since = start.since.flatMap(parseGoTime) else { return false }
    return now.timeIntervalSince(since) > startingSlowSeconds
}

/// The starts the daemon lists no live session for yet, named by their card.
public func startingRows(_ snap: Snapshot, now: Date) -> [StartingRow] {
    let listed = Set(snap.sessions.filter(\.isLive).compactMap(\.cardPath))
    return snap.starting.filter { !listed.contains($0.card) }.map { start in
        let name: String
        if let card = snap.cards.first(where: { $0.path == start.card }) {
            name = [card.id, card.title].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " ")
        } else {
            name = start.card.split(separator: "/").last.map(String.init) ?? start.card
        }
        return StartingRow(card: start.card, name: name, slow: startIsSlow(start, now: now))
    }
}

// --- addresses ---------------------------------------------------------------------

/// Where the panel's page says the panel is: its snapshot stream and the
/// session endpoints the list writes to.
public struct PanelEndpoints: Equatable, Sendable {
    public let origin: String
    public let fleet: String?
    private let secure: Bool
    private let hostPort: String

    public init?(page: String) {
        guard let c = URLComponents(string: page), let scheme = c.scheme, let host = c.host,
              scheme == "http" || scheme == "https" else { return nil }
        secure = scheme == "https"
        hostPort = c.port.map { "\(host):\($0)" } ?? host
        origin = "\(scheme)://\(hostPort)"
        fleet = c.queryItems?.first { $0.name == "fleet" }?.value.flatMap { $0.isEmpty ? nil : $0 }
    }

    public var snapshot: URL {
        var c = URLComponents(string: origin)!
        c.scheme = secure ? "wss" : "ws"
        c.path = "/ws"
        c.queryItems = (fleet.map { [URLQueryItem(name: "fleet", value: $0)] } ?? []) + [URLQueryItem(name: "cards", value: "heads")]
        return c.url!
    }

    private func session(_ id: String, _ action: String) -> URL {
        var allowed = CharacterSet.urlPathAllowed
        allowed.remove("/")
        let escaped = id.addingPercentEncoding(withAllowedCharacters: allowed) ?? id
        return URL(string: "\(origin)/api/sessions/\(escaped)/\(action)")!
    }

    /// PATCH, {"label": ...}: keyed on the transcript UUID, never the short id.
    public func label(sessionId: String) -> URL { session(sessionId, "label") }
    /// POST, {}: a stopped session back with its history.
    public func resume(short: String) -> URL { session(short, "resume") }

    /// GET: the cards the session worked on, read from this fleet's board.
    public func cards(short: String) -> URL {
        fleetSession(short, "cards")
    }

    private func fleetSession(_ short: String, _ action: String) -> URL {
        var c = URLComponents(url: session(short, action), resolvingAgainstBaseURL: false)!
        if let fleet { c.queryItems = [URLQueryItem(name: "fleet", value: fleet)] }
        return c.url!
    }

    /// GET reads managed history. POST sends through the current fleet's transfer guard.
    public func conversation(id: String) -> URL { fleetSession(id, "conversation") }
    /// POST switches between native chat and PTY terminal view modes.
    public func sessionView(id: String) -> URL { fleetSession(id, "view") }
    /// POST mutates the session's follow-up message queue.
    public func sessionQueue(id: String) -> URL { fleetSession(id, "queue") }
    /// GET searches tracked/untracked worktree files for @file autocomplete.
    public func sessionFiles(id: String, query: String) -> URL {
        var c = URLComponents(url: session(id, "files"), resolvingAgainstBaseURL: false)!
        var items = [URLQueryItem(name: "q", value: query)]
        if let fleet { items.append(URLQueryItem(name: "fleet", value: fleet)) }
        c.queryItems = items
        return c.url!
    }
    /// GET fetches full redacted output of one tool call on demand.
    public func toolOutput(id: String, itemID: String) -> URL {
        fleetSession(id, "conversation/items/\(encodeURIComponent(itemID))/output")
    }
    /// WebSocket stream of sequenced chat events for one session.
    public func chatWS(id: String, after: UInt64 = 0) -> URL {
        var c = URLComponents(string: "\(origin)/ws/sessions/\(encodeURIComponent(id))/chat")!
        c.scheme = secure ? "wss" : "ws"
        var items: [URLQueryItem] = []
        if after > 0 { items.append(URLQueryItem(name: "after", value: String(after))) }
        if let fleet { items.append(URLQueryItem(name: "fleet", value: fleet)) }
        if !items.isEmpty { c.queryItems = items }
        return c.url!
    }
    /// WebSocket stream of Card Team updates and Team Bus events.
    public func teamWS(cardID: String, after: UInt64 = 0) -> URL {
        var c = URLComponents(string: "\(origin)/ws/cards/\(encodeURIComponent(cardID))/team")!
        c.scheme = secure ? "wss" : "ws"
        var items: [URLQueryItem] = []
        if after > 0 { items.append(URLQueryItem(name: "after", value: String(after))) }
        if let fleet { items.append(URLQueryItem(name: "fleet", value: fleet)) }
        if !items.isEmpty { c.queryItems = items }
        return c.url!
    }
    /// GET lists pending requests. POST answers one token explicitly.
    public func requests(id: String) -> URL { session(id, "requests") }
    public func respond(id: String) -> URL { session(id, "requests/respond") }

    /// GET, no-store, once per terminal socket.
    public var terminalToken: URL { URL(string: "\(origin)/api/terminal-token")! }
    /// PATCH, {"ui.terminal_font_size": n}.
    public var settings: URL { URL(string: "\(origin)/api/settings")! }

    /// The live terminal's socket: the short id, never the session id, at the
    /// fitted size. The token goes in the first frame, never in the address.
    public func pty(short: String, geometry: Geometry) -> URL {
        var c = URLComponents(url: session(short, "pty"), resolvingAgainstBaseURL: false)!
        c.scheme = secure ? "wss" : "ws"
        c.query = "cols=\(geometry.cols)&rows=\(geometry.rows)"
        return c.url!
    }
}
