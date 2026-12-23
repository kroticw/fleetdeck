import Foundation

// What the native card sheet decides before it draws anything: a port of the
// rules in web/js/docnames.js (which document a link names), docauthor.js (who
// wrote a document and what that session is doing), doccards.js and
// cardtabs.js (the way back from a document, the tabs), and card.js (fields,
// repo, backlinks, what a write's answer says).

// --- documents ---------------------------------------------------------------------

/// One document under the documentation roots (GET /api/docs, server.Doc).
public struct Doc: Decodable, Equatable, Sendable {
    public var path: String
    /// Its path under its root, ".md" included.
    public var title: String
    public var root: String
    /// The session its frontmatter names as its author.
    public var session: String?
    public var created: String?

    public init(path: String, title: String, root: String, session: String? = nil, created: String? = nil) {
        self.path = path
        self.title = title
        self.root = root
        self.session = session
        self.created = created
    }

    enum CodingKeys: String, CodingKey { case path, title, root, session, created }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        path = try c.decodeIfPresent(String.self, forKey: .path) ?? ""
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        root = try c.decodeIfPresent(String.self, forKey: .root) ?? ""
        session = try c.decodeIfPresent(String.self, forKey: .session).flatMap { $0.isEmpty ? nil : $0 }
        created = try c.decodeIfPresent(String.self, forKey: .created)
    }

    /// How it is named on screen: its path under its root, without ".md" (docTitle).
    public var displayTitle: String {
        title.lowercased().hasSuffix(".md") ? String(title.dropLast(3)) : title
    }

    /// Every name a wiki link may give it: its path without ".md", or any tail
    /// of that path in whole segments, the root's own directory counted as the
    /// first segment (namesOf).
    var names: [String] {
        let root = self.root.split(separator: "/").last.map(String.init)
        let title = displayTitle.split(separator: "/").map(String.init)
        let parts = (root.map { [$0] } ?? []) + title
        return parts.indices.map { parts[$0...].joined(separator: "/") }
    }
}

extension Card {
    /// The note name a [[link]] to this card spells.
    public var noteName: String { WikiLinks.noteName(path ?? "") }
    /// Its title, or its note name when it has none.
    public var displayTitle: String { (title ?? "").isEmpty ? noteName : title! }
}

/// The document a wiki link names, or nil: no document has that name, or two
/// do, and a name two documents share opens neither (docForLink).
public func docForLink(_ docs: [Doc]?, _ name: String) -> Doc? {
    guard !name.isEmpty, let docs else { return nil }
    let matches = docs.filter { $0.names.contains(name) }
    return matches.count == 1 ? matches[0] : nil
}

/// The documents a card links to, in link order, each once. A link naming a
/// card stays the card's even when a document shares the name. Without a
/// documentation list there are none (documentsOf).
public func documentsOf(_ card: Card?, cards: [Card], docs: [Doc]?) -> [Doc] {
    guard let docs else { return [] }
    let cardNames = Set(cards.map(\.noteName))
    var seen = Set<String>()
    var found: [Doc] = []
    for name in card?.links ?? [] where !cardNames.contains(name) {
        guard let doc = docForLink(docs, name), seen.insert(doc.path).inserted else { continue }
        found.append(doc)
    }
    return found
}

/// The links a card has that open nothing, each once, in link order. Without
/// a documentation list none is called broken (brokenLinksOf).
public func brokenLinksOf(_ card: Card?, cards: [Card], docs: [Doc]?) -> [String] {
    guard let docs else { return [] }
    let cardNames = Set(cards.map(\.noteName))
    var found: [String] = []
    for name in card?.links ?? [] {
        if name.isEmpty || cardNames.contains(name) || found.contains(name) || docForLink(docs, name) != nil { continue }
        found.append(name)
    }
    return found
}

/// Every card that has doc among its documents (cardsLinkingTo).
public func cardsLinkingTo(_ doc: Doc?, cards: [Card], docs: [Doc]?) -> [Card] {
    guard let doc else { return [] }
    return cards.filter { documentsOf($0, cards: cards, docs: docs).contains { $0.path == doc.path } }
}

/// For every document a card links, the first card linking it, keyed by the
/// document's path (cardsByDocument).
public func cardsByDocument(cards: [Card], docs: [Doc]?) -> [String: Card] {
    guard let docs else { return [:] }
    var byName: [String: [Doc]] = [:]
    for doc in docs {
        for name in doc.names { byName[name, default: []].append(doc) }
    }
    let cardNames = Set(cards.map(\.noteName))
    var index: [String: Card] = [:]
    for card in cards {
        for name in card.links where !cardNames.contains(name) {
            guard let matches = byName[name], matches.count == 1, index[matches[0].path] == nil else { continue }
            index[matches[0].path] = card
        }
    }
    return index
}

// Up to the first line of exactly three dashes after the opening one: the
// block internal/board reads a document's author from.
private let frontmatter = try! NSRegularExpression(pattern: #"\A---\r?\n[\s\S]*?\r?\n---(?:\r?\n|\z)"#)

/// A document's text without its frontmatter. One never closed is left in,
/// so the document shows what is wrong with it (documentBody).
public func documentBody(_ text: String?) -> String {
    guard let text else { return "" }
    let ns = text as NSString
    guard let match = frontmatter.firstMatch(in: text, range: NSRange(location: 0, length: ns.length)) else { return text }
    return ns.replacingCharacters(in: match.range, with: "")
}

// --- authors -----------------------------------------------------------------------

/// Who wrote a document: the session its frontmatter names, or failing that
/// the card's session, and which of the two it is (authorOf).
public struct DocAuthor: Equatable, Sendable {
    public enum Source: Sendable { case document, card }
    public var short: String
    public var from: Source

    public static func of(_ doc: Doc?, card: Card?) -> DocAuthor? {
        if let short = doc?.session, !short.isEmpty { return DocAuthor(short: short, from: .document) }
        if let short = card?.session, !short.isEmpty { return DocAuthor(short: short, from: .card) }
        return nil
    }

    /// "written by 3f2a · from the document" (authorLine in card.js).
    public func line(_ strings: Strings) -> String {
        let from = strings[from == .document ? "card_doc_author_from_document" : "card_doc_author_from_card"]
        return "\(strings["card_doc_author"].replacingOccurrences(of: "{short}", with: short)) · \(from)"
    }
}

/// What a document's author is doing, as its tab's dot shows it (authorState).
public enum AuthorState: String, Sendable {
    case orchestrator, unknown, dead, stopped, stalled, waiting, working, idle, unreported

    public var wordKey: String { "author_state_\(rawValue)" }

    /// The orchestrator first, then where the session is in its life, and only
    /// for a live one whether it is stalled or waiting.
    public static func of(_ short: String, in snapshot: Snapshot?) -> AuthorState {
        if !short.isEmpty, short == snapshot?.orchestratorSession { return .orchestrator }
        guard let s = snapshot?.sessions.first(where: { $0.short == short }) else { return .unknown }
        if s.lifecycle == "dead" { return .dead }
        if s.lifecycle == "stopped" { return .stopped }
        if s.stalled { return .stalled }
        if s.isWaiting { return .waiting }
        if s.state == "idle" { return .idle }
        if s.state == "unknown" { return .unreported }
        return .working
    }
}

/// A live session's state as the board's badge says it (liveStates in board.js).
public enum LiveState: String, Sendable {
    case waiting, stalled, working, idle, unreported

    public var wordKey: String { "dock_state_\(rawValue)" }

    /// nil when the snapshot does not list the session.
    public static func of(_ short: String, in snapshot: Snapshot?) -> LiveState? {
        guard !short.isEmpty, let s = snapshot?.sessions.first(where: { $0.short == short }) else { return nil }
        if s.isWaiting { return .waiting }
        if s.stalled { return .stalled }
        return s.state == "idle" ? .idle : s.state == "unknown" ? .unreported : .working
    }
}

// --- tabs --------------------------------------------------------------------------

/// A card's tabs: the card itself, then one per document it links (cardtabs.js).
public enum CardTab: Equatable, Sendable {
    case card
    case doc(Doc)

    /// "card", or the document's path.
    public var key: String {
        switch self {
        case .card: "card"
        case .doc(let doc): doc.path
        }
    }

    public var doc: Doc? {
        if case .doc(let doc) = self { return doc }
        return nil
    }

    public func label(_ strings: Strings) -> String {
        switch self {
        case .card: strings["card_tab_card"]
        case .doc(let doc): WikiLinks.noteName(doc.path)
        }
    }

    /// Before the documents are listed there is only the card's tab.
    public static func of(_ card: Card?, cards: [Card], docs: [Doc]?) -> [CardTab] {
        [.card] + documentsOf(card, cards: cards, docs: docs).map(CardTab.doc)
    }

    /// The button counting the tabs that do not fit: "3 more".
    public static func moreLabel(_ hidden: Int, _ strings: Strings) -> String {
        strings["card_tabs_more"].replacingOccurrences(of: "{n}", with: String(hidden))
    }
}

// --- the card itself -----------------------------------------------------------------

extension Card {
    public enum ExecutorChange: Sendable { case assign, transfer }

    public var workerExecutor: String {
        if let executor, !executor.isEmpty { return executor }
        if session?.hasPrefix("antigravity:") == true { return "antigravity" }
        if session?.hasPrefix("junie:") == true { return "junie" }
        return session?.hasPrefix("codex:") == true ? "codex" : "claude"
    }

    /// A menu choice may update a preference, but can never reassign a live worker directly.
    public func executorChange(to target: String, codexEnabled: Bool, junieEnabled: Bool = false, antigravityEnabled: Bool = false) -> ExecutorChange? {
        guard parseError == nil, !(path ?? "").isEmpty, !(id ?? "").isEmpty,
              target != workerExecutor, target == "claude" || (target == "codex" && codexEnabled) || (target == "junie" && junieEnabled) || (target == "antigravity" && antigravityEnabled) else { return nil }
        if (session ?? "").isEmpty { return stage == "new" ? .assign : nil }
        return CardSheet.jumpStages.contains(stage ?? "") ? .transfer : nil
    }
}

public enum CardSheet {
    /// The two field vocabularies, exactly as internal/board/write.go accepts
    /// them; progress as strings, which is what the write route takes.
    public static let stages = ["new", "active", "review", "blocked", "done"]
    public static let progress = ["0", "10", "20", "40", "60", "80", "100"]
    /// The stages at which a card's session is worth jumping to.
    public static let jumpStages: Set<String> = ["active", "review", "blocked"]

    public struct Choice: Equatable, Sendable {
        public var value: String
        public var enabled: Bool
    }

    /// A field's options. A card holding a value the board does not allow is
    /// shown as it is, first and not choosable, rather than as a legal value.
    public static func choices(_ values: [String], current: String) -> [Choice] {
        let all = values.contains(current) ? values : [current] + values
        return all.map { Choice(value: $0, enabled: values.contains($0)) }
    }

    /// A typed repo as the board writes it (board.NormalizeRepo): "~", "$HOME"
    /// and "${HOME}" alone are the home directory, which is no repo, and in
    /// front of a path they are dropped, as are trailing slashes; "/" stays for
    /// the board to refuse (repoFromHome).
    public static func repoFromHome(_ value: String) -> String {
        var repo = value.trimmingCharacters(in: .whitespacesAndNewlines)
        for home in ["~", "$HOME", "${HOME}"] {
            if repo == home { return "" }
            if repo.hasPrefix(home + "/") {
                repo = String(repo.dropFirst(home.count + 1))
                break
            }
        }
        var trimmed = repo
        while trimmed.hasSuffix("/") { trimmed.removeLast() }
        return trimmed.isEmpty ? repo : trimmed
    }

    /// The cards whose links name this one, itself excluded.
    public static func backlinks(to path: String, in cards: [Card]) -> [Card] {
        let name = WikiLinks.noteName(path)
        return cards.filter { $0.path != path && $0.links.contains(name) }
    }

    /// Whether the card's session is dead (orphan) or stopped; never both.
    public static func standing(of path: String, in snapshot: Snapshot?) -> (orphan: Bool, stopped: Bool) {
        let orphan = snapshot?.orphanCards.contains(path) ?? false
        return (orphan, !orphan && (snapshot?.stoppedCards.contains(path) ?? false))
    }

    /// Whether the card's session id is a jump to it: work under way and a
    /// live session.
    public static func canJump(_ card: Card, orphan: Bool, stopped: Bool) -> Bool {
        !(card.session ?? "").isEmpty && !orphan && !stopped && jumpStages.contains(card.stage ?? "")
    }

    /// A card's number chip: its id, or the words for none, and what hovering says.
    public static func number(_ card: Card, _ strings: Strings) -> (text: String, hint: String, numbered: Bool) {
        if let id = card.id, !id.isEmpty { return (id, strings["card_number_hint"], true) }
        return (strings["card_no_number"], strings["card_no_number_hint"], false)
    }
}

// --- what a write's answer says ---------------------------------------------------------

/// What a field write leaves behind for the operator (onFieldChange): a
/// notice when the field was written and the commit did not happen, an error
/// when nothing was written, and the failed steps around the write.
public struct FieldOutcome: Equatable, Sendable {
    public enum Kind: Sendable { case notice, error }

    public var kind: Kind?
    public var reason: String
    public var steps: [CardWriteStep]

    /// nil when there is nothing to say: committed, and every step went well.
    public static func of(_ result: Result<CardWrite, Refusal>, _ strings: Strings) -> FieldOutcome? {
        switch result {
        case .success(let write):
            let failed = write.steps.filter { !($0.error ?? "").isEmpty }
            if write.committed && failed.isEmpty { return nil }
            return FieldOutcome(kind: write.committed ? nil : .notice, reason: write.committed ? "" : write.reason, steps: failed)
        case .failure(let refusal):
            // By the code when this build has words for it: the board's own
            // sentence names the rule and not the way out.
            let words = strings.reason("card_refused", code: refusal.code)
            return FieldOutcome(kind: .error, reason: words.isEmpty ? refusal.text : words, steps: [])
        }
    }

    /// Whether the control goes back to the card's value: nothing reached the file.
    public var written: Bool { kind != .error }

    /// The lines under the fields, each naming its field.
    public func lines(field: String, _ strings: Strings) -> [(text: String, error: Bool)] {
        var out: [(text: String, error: Bool)] = []
        if let kind {
            let what = strings[kind == .error ? "card_write_refused" : "card_not_committed"]
            out.append((reason.isEmpty ? "\(field): \(what)" : "\(field): \(what): \(reason)", kind == .error))
        }
        for step in steps { out.append(("\(field): \(step.name): \(step.error ?? "")", false)) }
        return out
    }
}
