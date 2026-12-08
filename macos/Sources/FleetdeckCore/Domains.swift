import Foundation

// The two windows that make and change the operator's domains, after
// web/js/domains.js: "New domain" from the session column's head, and a
// domain's repositories from the + on its head. The session list draws the
// domains; these only change them, and the next snapshot shows the change.

/// How many sessions and cards the snapshot has in one repository.
public struct RepoActivity: Equatable, Sendable {
    public var sessions = 0
    public var cards = 0

    public init(sessions: Int = 0, cards: Int = 0) {
        self.sessions = sessions
        self.cards = cards
    }

    /// "cards: 2 · sessions: 1", the parts there are.
    public func text(_ t: Strings) -> String {
        var parts: [String] = []
        if cards > 0 { parts.append("\(t["domain_cards"]): \(cards)") }
        if sessions > 0 { parts.append("\(t["domain_sessions"]): \(sessions)") }
        return parts.joined(separator: " · ")
    }
}

/// The sessions and cards per repository (activity): what tells a person which
/// of fifty repositories they actually use. A card's repo is spelled as a
/// person typed it, "~/" and a trailing slash or not.
public func domainActivity(_ snap: Snapshot?) -> [String: RepoActivity] {
    var counts: [String: RepoActivity] = [:]
    for s in snap?.sessions ?? [] {
        guard let repo = s.repo, !repo.isEmpty else { continue }
        counts[repo, default: RepoActivity()].sessions += 1
    }
    for c in snap?.cards ?? [] {
        var repo = Substring(c.repo ?? "")
        if repo.hasPrefix("~") { repo = repo.dropFirst() }
        while repo.hasPrefix("/") { repo = repo.dropFirst() }
        while repo.hasSuffix("/") { repo = repo.dropLast() }
        guard !repo.isEmpty else { continue }
        counts[String(repo), default: RepoActivity()].cards += 1
    }
    return counts
}

/// The domain a repository is in, by name, "" when none (ownerOf).
public func domainOwner(_ domains: [Domain], _ repo: String) -> String {
    domains.first { $0.repos.contains(repo) }?.name ?? ""
}

/// The repositories a person works in first, then the rest by name.
public func byActivity(_ repos: [String], _ counts: [String: RepoActivity]) -> [String] {
    let weight = { (r: String) in (counts[r]?.sessions ?? 0) * 1000 + (counts[r]?.cards ?? 0) }
    return repos.sorted { a, b in
        let wa = weight(a), wb = weight(b)
        return wa != wb ? wa > wb : a.localizedCompare(b) == .orderedAscending
    }
}

/// A repository offered in a list, with the words beside it.
public struct RepoRow: Equatable, Sendable {
    public var repo: String
    public var note: String
}

/// The "New domain" window's state.
public struct NewDomainForm: Equatable, Sendable {
    public var dir = ""
    public var found: [String] = []
    public var checked: Set<String> = []
    public var name = "" {
        didSet { named = !name.trimmingCharacters(in: .whitespaces).isEmpty }
    }
    public private(set) var named = false
    public var search = ""
    public var error = ""
    public var creating = false

    public init() {}

    /// A folder chosen: named after it unless a name was typed, its
    /// repositories listed, those no domain holds yet checked.
    public mutating func picked(dir: String, found: [String], domains: [Domain]) {
        self.dir = dir
        if !named {
            name = String(dir.split(separator: "/").last ?? "")
            named = false
        }
        self.found = found
        checked = Set(found.filter { domainOwner(domains, $0).isEmpty })
    }

    /// The search field is offered once the list is long.
    public var searchShown: Bool { found.count >= 8 }
    public var allChecked: Bool { checked.count == found.count }

    public mutating func toggle(_ repo: String) {
        if checked.contains(repo) { checked.remove(repo) } else { checked.insert(repo) }
    }

    public mutating func toggleAll() {
        checked = allChecked ? [] : Set(found)
    }

    /// The rows shown: by activity, filtered by the search, each with the
    /// domain it is in or what the snapshot has in it.
    public func rows(_ snap: Snapshot?, _ t: Strings) -> [RepoRow] {
        let counts = domainActivity(snap)
        let q = search.trimmingCharacters(in: .whitespaces).lowercased()
        return byActivity(found, counts).filter { q.isEmpty || $0.lowercased().contains(q) }.map { repo in
            let owner = domainOwner(snap?.domains ?? [], repo)
            return RepoRow(repo: repo, note: owner.isEmpty ? (counts[repo]?.text(t) ?? "") : "\(t["domain_in"]) \(owner)")
        }
    }

    /// What Create sends: the name trimmed, the folder and the checked repositories.
    public var submission: DomainSubmission {
        DomainSubmission(name: name.trimmingCharacters(in: .whitespaces), dir: dir, repos: found.filter { checked.contains($0) })
    }
}

public struct DomainSubmission: Equatable, Sendable {
    public var name: String
    public var dir: String
    public var repos: [String]
}

/// A domain's repositories window: the domain as it last knew it (a write
/// answers before the snapshot that carries it), the folder's repositories,
/// and the delete that asks twice.
public struct DomainRepos: Equatable, Sendable {
    public var name: String
    public var dir: String
    public var repos: [String]
    public var inDir: [String] = []
    public var rename: String
    public var search = ""
    public var error = ""
    public var confirming = false

    public init(name: String, dir: String, repos: [String]) {
        self.name = name
        self.dir = dir
        self.repos = repos
        rename = name
    }

    public init?(_ name: String, in domains: [Domain], known: DomainSubmission? = nil) {
        if let d = domains.first(where: { $0.name == name }) {
            self.init(name: d.name, dir: d.dir ?? "", repos: d.repos)
        } else if let known, known.name == name {
            self.init(name: known.name, dir: known.dir, repos: known.repos)
        } else {
            return nil
        }
    }

    public mutating func added(_ repo: String) { repos = (repos + [repo]).sorted() }
    public mutating func removed(_ repo: String) { repos.removeAll { $0 == repo } }

    /// The offers: the folder's repositories, then the recent ones the
    /// snapshot has activity in; none the domain holds, all by the search.
    public func offered(_ snap: Snapshot?, _ t: Strings) -> [(title: String, rows: [RepoRow])] {
        let counts = domainActivity(snap)
        let domains = snap?.domains ?? []
        let q = search.trimmingCharacters(in: .whitespaces).lowercased()
        let keep = { (r: String) in !repos.contains(r) && (q.isEmpty || r.lowercased().contains(q)) }
        let row = { (repo: String) -> RepoRow in
            let owner = domainOwner(domains, repo)
            return RepoRow(repo: repo, note: !owner.isEmpty && owner != name ? "\(t["domain_move_from"]) \(owner)" : (counts[repo]?.text(t) ?? ""))
        }
        let fromDir = byActivity(inDir.filter(keep), counts)
        let recent = byActivity(counts.keys.filter { keep($0) && !fromDir.contains($0) }, counts)
        var out: [(String, [RepoRow])] = []
        if !fromDir.isEmpty { out.append(("\(t["domain_in_dir"]) ~/\(dir)", fromDir.map(row))) }
        if !recent.isEmpty { out.append((t["domain_recent"], recent.map(row))) }
        return out
    }
}

extension PanelEndpoints {
    public var domains: URL { URL(string: "\(origin)/api/domains")! }
    public func domain(_ name: String) -> URL { URL(string: "\(origin)/api/domains/\(encodeURIComponent(name))")! }
    public func domainRepos(_ name: String) -> URL { URL(string: "\(origin)/api/domains/\(encodeURIComponent(name))/repos")! }
    public func domainRepo(_ name: String, repo: String) -> URL {
        URL(string: "\(origin)/api/domains/\(encodeURIComponent(name))/repos?repo=\(encodeURIComponent(repo))")!
    }
    public func repos(in dir: String) -> URL { URL(string: "\(origin)/api/repos?dir=\(encodeURIComponent(dir))")! }
}

extension PanelClient {
    /// A domain write: kept when the panel answers 204, refused in its words otherwise.
    private func domainCall(_ url: URL, _ method: String, _ body: [String: Any]?) async throws(Refusal) {
        let (data, status) = try await exchange(url, method: method, body: body)
        guard status == 204 else { throw refusal(data, status) }
    }

    public func createDomain(_ d: DomainSubmission) async throws(Refusal) {
        try await domainCall(endpoints.domains, "POST", ["name": d.name, "dir": d.dir, "repos": d.repos])
    }

    public func renameDomain(_ name: String, to: String) async throws(Refusal) {
        try await domainCall(endpoints.domain(name), "PATCH", ["name": to])
    }

    public func deleteDomain(_ name: String) async throws(Refusal) {
        try await domainCall(endpoints.domain(name), "DELETE", nil)
    }

    public func addDomainRepo(_ name: String, repo: String) async throws(Refusal) {
        try await domainCall(endpoints.domainRepos(name), "POST", ["repo": repo])
    }

    public func removeDomainRepo(_ name: String, repo: String) async throws(Refusal) {
        try await domainCall(endpoints.domainRepo(name, repo: repo), "DELETE", nil)
    }

    /// The repositories a folder (a path from home) offers.
    public func repos(in dir: String) async throws(Refusal) -> [String] {
        let (data, status) = try await exchange(endpoints.repos(in: dir), method: "GET", body: nil)
        guard status == 200 else { throw refusal(data, status) }
        struct Answer: Decodable { var repos: [String]? }
        return (try? JSONDecoder().decode(Answer.self, from: data))?.repos ?? []
    }
}
