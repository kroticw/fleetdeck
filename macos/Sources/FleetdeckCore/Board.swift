import Foundation

// What the native board decides before it draws anything: a port of
// web/js/board.js. The columns, each tile's contents, the folded done column,
// "Find card", where a drop may land, and the moves and new cards the board
// draws before the snapshot carries them.

/// The board's stages, in the order its columns stand. A card in any other
/// stage is drawn in a column of its own, other.
public let boardStages = ["new", "active", "review", "blocked", "done"]
public let otherStage = "other"

/// The zones the board knows; anything else is drawn as none.
public let boardZones = ["urgent", "unplanned", "planned", "niceToHave"]

/// The one column with the "new card" button: a card is only ever created new.
public let addStage = "new"

/// How long a write may go unanswered before its card says the panel is slow,
/// how long an answered move is drawn without the snapshot agreeing, and how
/// long a refused move says so on its card (SLOW_MS, SETTLE_MS, FAILED_MS).
public let boardSlow: TimeInterval = 3
public let boardSettle: TimeInterval = 10
public let boardFailedShown: TimeInterval = 5

/// What a tile's badge says about the card's session: a listed session's
/// state, or the card's mark for a session that is stopped or dead.
public enum CardBadge: Sendable, Equatable {
    case live(LiveState)
    case stopped, dead

    /// The dictionary key of the badge's word.
    public var wordKey: String {
        switch self {
        case .live(let state): state.wordKey
        case .stopped: "dock_state_stopped"
        case .dead: "session_dead"
        }
    }
}

/// Each listed session's state as a badge says it, by short id: waiting before
/// stalled before working, read off the panel's verdicts.
public func liveStates(_ snap: Snapshot?) -> [String: LiveState] {
    var live: [String: LiveState] = [:]
    for s in snap?.sessions ?? [] where !s.short.isEmpty {
        live[s.short] = s.isWaiting ? .waiting : s.stalled ? .stalled : .working
    }
    return live
}

/// Whether "Find card" finds card: query in its number or title, any case.
/// An empty query finds every card.
public func cardMatches(_ card: Card, _ query: String) -> Bool {
    let q = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    if q.isEmpty { return true }
    return "\(card.id ?? "") \(card.title ?? "")".lowercased().contains(q)
}

/// Where a drop of a card lands, as far as the board can tell before asking.
public enum DropVerdict: Sendable, Equatable {
    /// The card's own column: no move.
    case source
    /// A column the board is known to refuse; the drop is still taken, and the
    /// board's refusal says why.
    case refused
    /// The move goes ahead, or is asked about.
    case open
}

/// The stages the board refuses a card with no session (active offers one).
private let needSession: Set<String> = ["review", "blocked", "done"]

public func dropVerdict(from: String, session: String, to stage: String) -> DropVerdict {
    if stage == from { return .source }
    if !boardStages.contains(stage) { return .refused }
    if session.isEmpty && needSession.contains(stage) { return .refused }
    return .open
}

// --- folding ------------------------------------------------------------------------

/// Each stage keeps its own width. Until the first drag, empty columns
/// still shrink and filled ones return to their original size.
public struct BoardWidths: Sendable {
    private var sizes: [String: Double] = [:]
    private static let minimum = 120.0
    private static func key(_ stage: String) -> String { "fleetdeck-board-width-\(stage)" }

    public init(_ defaults: UserDefaults) {
        for stage in boardStages + [otherStage] {
            let value = defaults.double(forKey: Self.key(stage))
            if value.isFinite && value >= Self.minimum { sizes[stage] = value.rounded() }
        }
    }

    public func width(_ stage: String, empty: Bool) -> Double {
        sizes[stage] ?? (empty ? Self.minimum : 214)
    }

    public mutating func resize(_ stage: String, to width: Double) {
        guard width.isFinite else { return }
        sizes[stage] = max(Self.minimum, width.rounded())
    }

    public func save(_ stage: String, _ defaults: UserDefaults) {
        if let width = sizes[stage] { defaults.set(width, forKey: Self.key(stage)) }
    }
}

/// Done is the one column that folds, and it is folded until the operator
/// opens it; the choice is kept in defaults (the page's localStorage key).
public enum BoardFolds {
    public static let foldable: Set<String> = ["done"]
    public static let key = "fleetdeck-board-folded"

    public static func folded(_ defaults: UserDefaults = .standard) -> Set<String> {
        guard let kept = defaults.array(forKey: key) else { return foldable }
        return Set(kept.compactMap { $0 as? String }.filter(foldable.contains))
    }

    @discardableResult
    public static func toggle(_ stage: String, _ defaults: UserDefaults = .standard) -> Set<String> {
        var folded = folded(defaults)
        if folded.contains(stage) { folded.remove(stage) } else if foldable.contains(stage) { folded.insert(stage) }
        defaults.set(folded.sorted(), forKey: key)
        return folded
    }
}

// --- what is drawn -----------------------------------------------------------------

/// What a card says about a move the board asked for and has not seen land.
public enum TileStatus: Sendable, Equatable {
    case saving, starting, slow, failed

    public var wordKey: String {
        switch self {
        case .saving: "card_saving"
        case .starting: "card_starting"
        case .slow: "card_slow"
        case .failed: "card_move_failed"
        }
    }
}

/// One card as the board draws it.
public struct BoardTile: Sendable, Equatable, Identifiable {
    public var path: String
    /// The title, or the file's name for a card with none.
    public var title: String
    /// One of boardZones, or "none".
    public var zone: String
    /// The card's number; nil draws "no number" (card_no_number).
    public var number: String?
    /// The short id of the card's session, nil when it has none.
    public var session: String?
    /// The badge, nil for a card with no session or one no list knows.
    public var badge: CardBadge?
    /// The progress, clamped to 0...100: the badge's number and the bar's width.
    public var progress: Int
    /// A bar is drawn for a card with a session or with progress.
    public var showsBar: Bool
    /// The stage the card is drawn in: what a drop writes against (expect).
    public var stage: String
    /// The session is dead (orphan) or stopped: drawn marked, and nobody's to lose.
    public var orphan: Bool
    public var stopped: Bool
    /// Set when the frontmatter does not parse: the tile is the file's name and this.
    public var broken: String?
    public var status: TileStatus?
    public var dependsOn: [String] = []
    public var blockedBy: [String] = []

    public var id: String { path }
    /// A card being written cannot be dragged again: its stage on the server is
    /// not yet the one it is drawn in.
    public var draggable: Bool { status == nil || status == .failed }
    /// An agent is keeping the card right now: a drop asks before writing over it.
    public var live: Bool { session != nil && !orphan && !stopped }
}

/// A card created from the form and not yet read by the board.
public struct BoardGhost: Sendable, Equatable, Identifiable {
    public var id: Int
    public var title: String
    public var zone: String
    public var slow: Bool
    /// card_creating, or card_slow.
    public var wordKey: String { slow ? "card_slow" : "card_creating" }
}

public struct BoardColumn: Sendable, Equatable, Identifiable {
    public var stage: String
    public var tiles: [BoardTile]
    public var ghosts: [BoardGhost]
    /// A folded column is a strip with its name and count, and still a drop target.
    public var folded: Bool
    public var foldable: Bool
    public var id: String { stage }
    public var count: Int { tiles.count }
    public var recentCount: Int?
    public var olderExpanded = false
    public var recent: ArraySlice<BoardTile> { tiles.prefix(recentCount ?? count) }
    public var older: ArraySlice<BoardTile> { tiles.dropFirst(recentCount ?? count) }
    /// No card and no ghost: a column that may shrink, never vanish.
    public var empty: Bool { tiles.isEmpty && ghosts.isEmpty }
    public var carriesAdd: Bool { stage == addStage }
}

public enum BoardView: Sendable, Equatable {
    /// The board failed to load: not an empty board.
    case error(String)
    case columns([BoardColumn])
}

func basename(_ path: String) -> String {
    path.split(separator: "/", omittingEmptySubsequences: false).last.map(String.init) ?? path
}

/// One card's tile from the snapshot's facts about it.
public func boardTile(_ c: Card, orphans: Set<String>, stopped: Set<String>, live: [String: LiveState],
                      status: TileStatus? = nil) -> BoardTile {
    let path = c.path ?? ""
    let progress = max(0, min(100, c.progress))
    if let error = c.parseError {
        return BoardTile(path: path, title: basename(path), zone: "none", number: nil, session: nil, badge: nil,
                         progress: progress, showsBar: false, stage: c.stage ?? "", orphan: false, stopped: false,
                         broken: error, status: status)
    }
    let session = c.session.flatMap { $0.isEmpty ? nil : $0 }
    let dead = session != nil && orphans.contains(path)
    let isStopped = session != nil && !dead && stopped.contains(path)
    let badge: CardBadge? = session.flatMap { dead ? .dead : isStopped ? .stopped : live[$0].map(CardBadge.live) }
    let title = c.title.flatMap { $0.isEmpty ? nil : $0 } ?? basename(path)
    return BoardTile(path: path, title: title, zone: boardZones.contains(c.zone ?? "") ? c.zone! : "none",
                     number: c.id.flatMap { $0.isEmpty ? nil : $0 }, session: session, badge: badge,
                     progress: progress, showsBar: session != nil || progress > 0, stage: c.stage ?? "",
                     orphan: dead, stopped: isStopped, broken: nil, status: status,
                     dependsOn: c.dependsOn, blockedBy: c.blockedBy)
}

private func higherNumber(_ a: Card, _ b: Card) -> Bool {
    func number(_ card: Card) -> Int {
        guard let id = card.id, id.hasPrefix("T-") else { return 0 }
        return Int(id.dropFirst(2)) ?? 0
    }
    let left = number(a), right = number(b)
    return left == right ? (a.path ?? "") < (b.path ?? "") : left > right
}

/// The columns of one snapshot, without what the board is waiting on:
/// BoardState.view draws those on top. A nil snapshot is an empty board.
public func boardView(_ snap: Snapshot?, query: String = "", folded: Set<String> = BoardFolds.foldable,
                      showOlder: Bool = false, ghosts: [BoardGhost] = [], status: [String: TileStatus] = [:]) -> BoardView {
    if let error = snap?.boardError, !error.isEmpty { return .error(error) }
    let orphans = Set(snap?.orphanCards ?? []), stopped = Set(snap?.stoppedCards ?? [])
    let live = liveStates(snap)
    let cards = snap?.cards ?? []
    func tile(_ card: Card) -> BoardTile {
        boardTile(card, orphans: orphans, stopped: stopped, live: live, status: status[card.path ?? ""])
    }
    let tiles = cards.filter { $0.stage != "done" && cardMatches($0, query) }.map(tile)
    var columns = boardStages.map { stage -> BoardColumn in
        if stage == "done" {
            // Partition before filtering so a search never promotes an old card.
            let ranked = cards.filter { $0.stage == stage }.sorted {
                if $0.doneOrder != $1.doneOrder { return $0.doneOrder > $1.doneOrder }
                return higherNumber($0, $1)
            }
            let recent = ranked.prefix(15).filter { cardMatches($0, query) }.sorted(by: higherNumber)
            let older = ranked.dropFirst(15).filter { cardMatches($0, query) }.sorted(by: higherNumber)
            let searching = !query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !(recent.isEmpty && older.isEmpty)
            return BoardColumn(stage: stage, tiles: (recent + older).map(tile), ghosts: [],
                               folded: folded.contains(stage) && !searching, foldable: !searching,
                               recentCount: recent.count, olderExpanded: searching || showOlder)
        }
        return BoardColumn(stage: stage, tiles: tiles.filter { $0.stage == stage }, ghosts: stage == addStage ? ghosts : [],
                           folded: folded.contains(stage), foldable: BoardFolds.foldable.contains(stage))
    }
    columns.append(BoardColumn(stage: otherStage, tiles: tiles.filter { !boardStages.contains($0.stage) }, ghosts: [],
                               folded: false, foldable: false))
    return .columns(columns)
}

// --- what the board waits on ---------------------------------------------------------

/// A move the board has asked for: a plain write, or a session started for the card.
public enum MoveKind: String, Sendable, Equatable {
    case move, start
}

/// The moves the board has asked for and not seen land, the refusals still
/// said on their cards, the cards created and not yet read, and "Find card"
/// (renderBoard's own state, pendingView's rules).
public struct BoardState: Sendable {
    struct Pending: Sendable, Equatable {
        var stage: String
        var kind: MoveKind
        var since: Date
        var answeredAt: Date?
    }

    struct Failed: Sendable, Equatable {
        var until: Date
        var to: String
    }

    struct Ghost: Sendable, Equatable {
        var id: Int
        var title: String
        var zone: String
        var since: Date
        var path: String?
        var createdAt: Date?
    }

    var pending: [String: Pending] = [:]
    var failed: [String: Failed] = [:]
    var ghosts: [Ghost] = []
    private var ghostCount = 0
    /// What "Find card" holds; "" draws every card.
    public var query = ""
    public var showOlder = false

    public init() {}

    /// Only the inputs to boardView and local moves affect column contents.
    /// Search, folds and timers also request redraws directly.
    package func needsColumnUpdate(from old: Snapshot?, to next: Snapshot) -> Bool {
        guard let old, pending.isEmpty, failed.isEmpty, ghosts.isEmpty else { return true }
        if old.cards != next.cards || old.boardError != next.boardError ||
            old.orphanCards != next.orphanCards || old.stoppedCards != next.stoppedCards {
            return true
        }
        return old.sessions != next.sessions && liveStates(old) != liveStates(next)
    }

    /// Nothing is left to ask: from here the card is drawn in its new column,
    /// marked as being written. A refusal still said on it is over.
    public mutating func begin(path: String, to: String, kind: MoveKind, now: Date = Date()) {
        failed[path] = nil
        pending[path] = Pending(stage: to, kind: kind, since: now)
    }

    /// The server said yes; drawn is the stage to draw until the snapshot agrees.
    public mutating func answered(path: String, drawn: String, now: Date = Date()) {
        var entry = pending[path] ?? Pending(stage: drawn, kind: .move, since: now)
        entry.stage = drawn
        entry.answeredAt = now
        pending[path] = entry
    }

    /// A begun move that did not happen: the card goes back and says so for a
    /// while. One the operator declined was never begun, and is not refused.
    public mutating func refused(path: String, to: String, now: Date = Date()) {
        pending[path] = nil
        failed[path] = Failed(until: now.addingTimeInterval(boardFailedShown), to: to)
    }

    /// A card on its way from the form: drawn at once in the new column.
    public mutating func creating(title: String, zone: String, now: Date = Date()) -> Int {
        ghostCount += 1
        ghosts.append(Ghost(id: ghostCount, title: title, zone: zone, since: now))
        return ghostCount
    }

    /// Written: the ghost waits for the snapshot to carry path, or SETTLE.
    public mutating func created(_ id: Int, path: String, now: Date = Date()) {
        guard let i = ghosts.firstIndex(where: { $0.id == id }) else { return }
        ghosts[i].path = path
        ghosts[i].createdAt = now
    }

    /// Refused: the form reopens with what was typed, and the ghost goes.
    public mutating func createFailed(_ id: Int) {
        ghosts.removeAll { $0.id == id }
    }

    /// The snapshot as the board draws it, with everything it waits on on top.
    /// Entries the snapshot no longer has a card for, and ones out of time, are
    /// pruned here rather than by timers.
    public mutating func view(_ snap: Snapshot?, folded: Set<String> = BoardFolds.folded(), now: Date = Date()) -> BoardView {
        var statuses: [String: TileStatus] = [:]
        var drawn = snap
        if var s = snap {
            var seen = Set<String>()
            s.cards = s.cards.map { card in
                let path = card.path ?? ""
                seen.insert(path)
                if let refusal = failed[path] {
                    if now >= refusal.until || card.stage == refusal.to {
                        failed[path] = nil
                    } else {
                        statuses[path] = .failed
                        return card
                    }
                }
                guard let want = pending[path] else { return card }
                var moved = card
                if want.stage == "done" { moved.doneOrder = .max }
                if let answeredAt = want.answeredAt {
                    if card.stage == want.stage || now.timeIntervalSince(answeredAt) > boardSettle {
                        pending[path] = nil
                        return card
                    }
                    moved.stage = want.stage
                    return moved
                }
                // Never let go by the clock: the server bounds its own waits.
                moved.stage = want.stage
                statuses[path] = now.timeIntervalSince(want.since) > boardSlow ? .slow : want.kind == .start ? .starting : .saving
                return moved
            }
            pending = pending.filter { seen.contains($0.key) }
            failed = failed.filter { seen.contains($0.key) }
            drawn = s
        }
        let carried = Set((snap?.cards ?? []).compactMap(\.path))
        ghosts.removeAll { g in
            (g.path.map(carried.contains) ?? false) || (g.createdAt.map { now.timeIntervalSince($0) > boardSettle } ?? false)
        }
        let shown = ghosts.map {
            BoardGhost(id: $0.id, title: $0.title, zone: boardZones.contains($0.zone) ? $0.zone : "none",
                       slow: $0.createdAt == nil && now.timeIntervalSince($0.since) > boardSlow)
        }
        return boardView(drawn, query: query, folded: folded, showOlder: showOlder, ghosts: shown, status: statuses)
    }

    /// When the board has to be drawn again with no new snapshot: the first
    /// moment a mark changes (slow, settled, a refusal over). nil when nothing waits.
    public func nextRedraw(after now: Date) -> Date? {
        var times: [Date] = []
        for p in pending.values {
            times.append(p.answeredAt.map { $0.addingTimeInterval(boardSettle) } ?? p.since.addingTimeInterval(boardSlow))
        }
        times += failed.values.map(\.until)
        for g in ghosts {
            times.append(g.createdAt.map { $0.addingTimeInterval(boardSettle) } ?? g.since.addingTimeInterval(boardSlow))
        }
        return times.filter { $0 > now }.min().map { $0.addingTimeInterval(0.05) }
    }
}

// --- the tab row --------------------------------------------------------------------

/// The centre column's sections (web/js/sections.js), in the tab row's order;
/// the first is the one showing at startup. The settings are a window of
/// their own in the app (Settings.swift).
public enum BoardSection: String, CaseIterable, Sendable {
    case board, docs

    public var labelKey: String { "tab_\(rawValue)" }
}
