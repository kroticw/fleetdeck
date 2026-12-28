import Foundation

// What the native review decides before it draws anything: a port of the rules
// in web/js/review.js. The diff as files of rows, every comment on the line
// the server traced it to or listed apart, the agent's replies under them, the
// rounds and whether one may be sent again, the unchanged context revealed
// around the hunks, the line range a click or a drag picks, and the words a
// failed write leaves to put back.
//
// A comment is placed where the server traced it (position), never where it
// was left (anchor): the line it was left on may hold other code now.

// --- the review, as GET /api/review answers it (internal/review.View) -------------

extension KeyedDecodingContainer {
    /// The value under key, or fallback when it is absent or null: Go writes
    /// a nil slice as null, and an older server may not send a field at all.
    fileprivate func value<T: Decodable>(_ key: Key, or fallback: T) throws -> T {
        try decodeIfPresent(T.self, forKey: key) ?? fallback
    }
}

public enum ReviewSide: String, Codable, Hashable, Sendable {
    case old, new

    /// Anything but "old" is the new side, as the page reads it.
    public init(from decoder: Decoder) throws {
        self = try decoder.singleValueContainer().decode(String.self) == "old" ? .old : .new
    }
}

/// One line of a hunk: kind "+", "-" or " "; old/new are 0 on the side the
/// line is not on (review.Line).
public struct ReviewLine: Decodable, Equatable, Sendable {
    public var kind: String
    public var old: Int
    public var new: Int
    public var text: String

    public init(kind: String, old: Int, new: Int, text: String) {
        self.kind = kind
        self.old = old
        self.new = new
        self.text = text
    }

    enum CodingKeys: String, CodingKey { case kind, old, new, text }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = try c.value(.kind, or: " ")
        old = try c.value(.old, or: 0)
        new = try c.value(.new, or: 0)
        text = try c.value(.text, or: "")
    }
}

public struct ReviewHunk: Decodable, Equatable, Sendable {
    public var oldStart: Int
    public var oldCount: Int
    public var newStart: Int
    public var newCount: Int
    public var lines: [ReviewLine]

    public init(oldStart: Int, oldCount: Int, newStart: Int, newCount: Int, lines: [ReviewLine]) {
        self.oldStart = oldStart
        self.oldCount = oldCount
        self.newStart = newStart
        self.newCount = newCount
        self.lines = lines
    }

    enum CodingKeys: String, CodingKey { case oldStart, oldCount, newStart, newCount, lines }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        oldStart = try c.value(.oldStart, or: 0)
        oldCount = try c.value(.oldCount, or: 0)
        newStart = try c.value(.newStart, or: 0)
        newCount = try c.value(.newCount, or: 0)
        lines = try c.value(.lines, or: [])
    }
}

/// One file of the diff. oldPath is "" for a new file, newPath "" for a
/// deleted one; a truncated file comes without hunks (review.DiffFile).
public struct ReviewFile: Decodable, Equatable, Sendable {
    public var oldPath: String
    public var newPath: String
    public var binary: Bool
    public var truncated: Bool
    public var hunks: [ReviewHunk]

    public init(oldPath: String, newPath: String, binary: Bool = false, truncated: Bool = false, hunks: [ReviewHunk]) {
        self.oldPath = oldPath
        self.newPath = newPath
        self.binary = binary
        self.truncated = truncated
        self.hunks = hunks
    }

    enum CodingKeys: String, CodingKey { case oldPath, newPath, binary, truncated, hunks }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        oldPath = try c.value(.oldPath, or: "")
        newPath = try c.value(.newPath, or: "")
        binary = try c.value(.binary, or: false)
        truncated = try c.value(.truncated, or: false)
        hunks = try c.value(.hunks, or: [])
    }

    /// "old → new" for a rename, the one path otherwise.
    public var name: String {
        if !oldPath.isEmpty, !newPath.isEmpty, oldPath != newPath { return "\(oldPath) → \(newPath)" }
        return newPath.isEmpty ? oldPath : newPath
    }
}

public struct ReviewBase: Decodable, Equatable, Sendable {
    public var ref: String
    public var commit: String

    public init(ref: String, commit: String) {
        self.ref = ref
        self.commit = commit
    }

    enum CodingKeys: String, CodingKey { case ref, commit }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        ref = try c.value(.ref, or: "")
        commit = try c.value(.commit, or: "")
    }
}

/// Where a comment was left, with the code it was left on (review.Anchor).
public struct ReviewAnchor: Decodable, Equatable, Sendable {
    public var commit: String
    public var path: String
    public var side: ReviewSide
    public var start: Int
    public var end: Int
    public var text: [String]
    public var before: [String]
    public var after: [String]

    public init(commit: String, path: String, side: ReviewSide, start: Int, end: Int,
                text: [String] = [], before: [String] = [], after: [String] = []) {
        self.commit = commit
        self.path = path
        self.side = side
        self.start = start
        self.end = end
        self.text = text
        self.before = before
        self.after = after
    }

    enum CodingKeys: String, CodingKey { case commit, path, side, start, end, text, before, after }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        commit = try c.value(.commit, or: "")
        path = try c.value(.path, or: "")
        side = try c.value(.side, or: .new)
        start = try c.value(.start, or: 0)
        end = try c.value(.end, or: 0)
        text = try c.value(.text, or: [])
        before = try c.value(.before, or: [])
        after = try c.value(.after, or: [])
    }

    /// The range a reply to this comment is anchored to: the same one.
    public var range: ReviewRange { ReviewRange(commit: commit, path: path, side: side, start: start, end: end) }
}

/// How a comment's anchor traced onto today's diff (review.State). A state
/// this client does not know is `unknown`: listed apart, with no words.
public enum ReviewPlaceState: String, Decodable, Equatable, Sendable {
    case inPlace = "in_place"
    case changed
    case deleted
    case fileGone = "file_gone"
    case unavailable
    case unknown

    public init(from decoder: Decoder) throws {
        self = ReviewPlaceState(rawValue: try decoder.singleValueContainer().decode(String.self)) ?? .unknown
    }

    /// in_place, changed and deleted sit on a line of the diff; the others
    /// have no line there.
    public var onLine: Bool { self == .inPlace || self == .changed || self == .deleted }

    /// The words a comment in this state carries, nil for one in place.
    public var wordsKey: String? {
        switch self {
        case .changed: "review_state_changed"
        case .deleted: "review_state_deleted"
        case .fileGone: "review_state_file_gone"
        case .unavailable: "review_state_unavailable"
        case .inPlace, .unknown: nil
        }
    }
}

/// Where an anchor stands in today's diff (review.Position).
public struct ReviewPosition: Decodable, Equatable, Sendable {
    public var path: String
    public var start: Int
    public var end: Int
    public var state: ReviewPlaceState

    public init(path: String = "", start: Int = 0, end: Int = 0, state: ReviewPlaceState = .unknown) {
        self.path = path
        self.start = start
        self.end = end
        self.state = state
    }

    enum CodingKeys: String, CodingKey { case path, start, end, state }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        path = try c.value(.path, or: "")
        start = try c.value(.start, or: 0)
        end = try c.value(.end, or: 0)
        state = try c.value(.state, or: .unknown)
    }

    /// "path:3", or "path:5–7" for a range.
    public var place: String { start == end ? "\(path):\(start)" : "\(path):\(start)–\(end)" }
}

/// One comment: round 0 is a draft (review.Comment, review.Placed). position
/// is absent in a write's answer, which carries the stored comments alone.
public struct ReviewComment: Decodable, Equatable, Sendable {
    public var id: String
    public var round: Int
    public var replyTo: String
    public var anchor: ReviewAnchor
    public var body: String
    public var created: String
    public var resolved: Bool
    public var position: ReviewPosition
    public var author: String
    public var authorHandle: String

    public init(id: String, round: Int, replyTo: String = "", anchor: ReviewAnchor, body: String,
                created: String = "", resolved: Bool = false, position: ReviewPosition,
                author: String = "", authorHandle: String = "") {
        self.id = id
        self.round = round
        self.replyTo = replyTo
        self.anchor = anchor
        self.body = body
        self.created = created
        self.resolved = resolved
        self.position = position
        self.author = author
        self.authorHandle = authorHandle
    }

    enum CodingKeys: String, CodingKey { case id, round, replyTo, anchor, body, created, resolved, position, author, authorHandle }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, or: "")
        round = try c.value(.round, or: 0)
        replyTo = try c.value(.replyTo, or: "")
        anchor = try c.value(.anchor, or: ReviewAnchor(commit: "", path: "", side: .new, start: 0, end: 0))
        body = try c.value(.body, or: "")
        created = try c.value(.created, or: "")
        resolved = try c.value(.resolved, or: false)
        position = try c.value(.position, or: ReviewPosition())
        author = try c.value(.author, or: "")
        authorHandle = try c.value(.authorHandle, or: "")
    }

    public var isDraft: Bool { round == 0 }
}

/// The agent's answer to one comment, parsed by the server out of replies.md
/// (review.Reply): status/commit/text when parsed, raw otherwise; partial when
/// it may still be being written.
public struct ReviewReply: Decodable, Equatable, Sendable {
    public var id: String
    public var status: String
    public var commit: String
    public var text: String
    public var raw: String
    public var parsed: Bool
    public var partial: Bool

    public init(id: String, status: String = "", commit: String = "", text: String = "", raw: String = "",
                parsed: Bool = false, partial: Bool = false) {
        self.id = id
        self.status = status
        self.commit = commit
        self.text = text
        self.raw = raw
        self.parsed = parsed
        self.partial = partial
    }

    enum CodingKeys: String, CodingKey { case id, status, commit, text, raw, parsed, partial }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, or: "")
        status = try c.value(.status, or: "")
        commit = try c.value(.commit, or: "")
        text = try c.value(.text, or: "")
        raw = try c.value(.raw, or: "")
        parsed = try c.value(.parsed, or: false)
        partial = try c.value(.partial, or: false)
    }
}

/// A round of comments handed to the session (review.Round). delivery is why
/// the session was not reached, "" when it was or nothing was recorded.
public struct ReviewRound: Decodable, Equatable, Sendable {
    public var n: Int
    public var sent: String
    public var head: String
    public var positions: [String: ReviewPosition]
    public var delivery: String
    public var author: String
    public var authorHandle: String
    public var verdict: String
    public var summary: String

    public init(n: Int, sent: String, head: String, positions: [String: ReviewPosition] = [:], delivery: String = "",
                author: String = "", authorHandle: String = "", verdict: String = "", summary: String = "") {
        self.n = n
        self.sent = sent
        self.head = head
        self.positions = positions
        self.delivery = delivery
        self.author = author
        self.authorHandle = authorHandle
        self.verdict = verdict
        self.summary = summary
    }

    enum CodingKeys: String, CodingKey { case n, sent, head, positions, delivery, author, authorHandle, verdict, summary }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        n = try c.value(.n, or: 0)
        sent = try c.value(.sent, or: "")
        head = try c.value(.head, or: "")
        positions = try c.value(.positions, or: [:])
        delivery = try c.value(.delivery, or: "")
        author = try c.value(.author, or: "")
        authorHandle = try c.value(.authorHandle, or: "")
        verdict = try c.value(.verdict, or: "")
        summary = try c.value(.summary, or: "")
    }
}

/// One card's review (GET /api/review, review.View).
public struct Review: Decodable, Equatable, Sendable {
    public var workdir: String
    public var head: String
    public var base: ReviewBase
    public var files: [ReviewFile]
    public var uncommitted: [String]
    public var comments: [ReviewComment]
    public var replies: [ReviewReply]
    public var rounds: [ReviewRound]
    public var rev: Int

    public init(workdir: String, head: String, base: ReviewBase, files: [ReviewFile] = [], uncommitted: [String] = [],
                comments: [ReviewComment] = [], replies: [ReviewReply] = [], rounds: [ReviewRound] = [], rev: Int = 0) {
        self.workdir = workdir
        self.head = head
        self.base = base
        self.files = files
        self.uncommitted = uncommitted
        self.comments = comments
        self.replies = replies
        self.rounds = rounds
        self.rev = rev
    }

    enum CodingKeys: String, CodingKey { case workdir, head, base, files, uncommitted, comments, replies, rounds, rev }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        workdir = try c.value(.workdir, or: "")
        head = try c.value(.head, or: "")
        base = try c.value(.base, or: ReviewBase(ref: "", commit: ""))
        files = try c.value(.files, or: [])
        uncommitted = try c.value(.uncommitted, or: [])
        comments = try c.value(.comments, or: [])
        replies = try c.value(.replies, or: [])
        rounds = try c.value(.rounds, or: [])
        rev = try c.value(.rev, or: 0)
    }
}

/// What a comment write answers: the stored comments at their new revision
/// (review.Comments). The page reads the review again after every write.
public struct ReviewComments: Decodable, Equatable, Sendable {
    public var rev: Int
    public var comments: [ReviewComment]
    public var rounds: [ReviewRound]

    public init(rev: Int, comments: [ReviewComment] = [], rounds: [ReviewRound] = []) {
        self.rev = rev
        self.comments = comments
        self.rounds = rounds
    }

    enum CodingKeys: String, CodingKey { case rev, comments, rounds }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        rev = try c.value(.rev, or: 0)
        comments = try c.value(.comments, or: [])
        rounds = try c.value(.rounds, or: [])
    }
}

/// What a send or a resend answers: the round, why the session was not
/// reached ("" when it was), and the comments as written.
public struct ReviewRoundAnswer: Decodable, Equatable, Sendable {
    public var round: Int
    public var delivery: String
    public var comments: ReviewComments

    public init(round: Int, delivery: String = "", comments: ReviewComments = ReviewComments(rev: 0)) {
        self.round = round
        self.delivery = delivery
        self.comments = comments
    }

    enum CodingKeys: String, CodingKey { case round, delivery, comments }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        round = try c.value(.round, or: 0)
        delivery = try c.value(.delivery, or: "")
        comments = try c.value(.comments, or: ReviewComments(rev: 0))
    }
}

/// Lines from.. of a file at a commit, and the file's length (GET /api/review/lines).
public struct ReviewLines: Decodable, Equatable, Sendable {
    public var from: Int
    public var total: Int
    public var lines: [String]

    public init(from: Int, total: Int, lines: [String]) {
        self.from = from
        self.total = total
        self.lines = lines
    }

    enum CodingKeys: String, CodingKey { case from, total, lines }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        from = try c.value(.from, or: 1)
        total = try c.value(.total, or: 0)
        lines = try c.value(.lines, or: [])
    }
}

// --- where a comment goes -------------------------------------------------------------

/// The line range a new comment is anchored to: what POST /api/review/comments takes.
public struct ReviewRange: Hashable, Sendable {
    public var commit: String
    public var path: String
    public var side: ReviewSide
    public var start: Int
    public var end: Int

    public init(commit: String, path: String, side: ReviewSide, start: Int, end: Int) {
        self.commit = commit
        self.path = path
        self.side = side
        self.start = start
        self.end = end
    }

    func covers(_ target: ReviewLineTarget) -> Bool {
        target.commit == commit && target.path == path && target.side == side
            && target.n >= min(start, end) && target.n <= max(start, end)
    }
}

/// One commentable line: a "-" line is the base's old side, every other line
/// the head's new side.
public struct ReviewLineTarget: Hashable, Sendable {
    public var commit: String
    public var path: String
    public var side: ReviewSide
    public var n: Int

    public init(commit: String, path: String, side: ReviewSide, n: Int) {
        self.commit = commit
        self.path = path
        self.side = side
        self.n = n
    }

    func sameFileAndSide(_ other: ReviewLineTarget) -> Bool {
        commit == other.commit && path == other.path && side == other.side
    }
}

extension Review {
    public func target(_ line: ReviewLine, in file: ReviewFile) -> ReviewLineTarget {
        line.kind == "-"
            ? ReviewLineTarget(commit: base.commit, path: file.oldPath, side: .old, n: line.old)
            : ReviewLineTarget(commit: head, path: file.newPath, side: .new, n: line.new)
    }

    /// The agent's answers to one comment.
    public func replies(for id: String) -> [ReviewReply] { replies.filter { $0.id == id } }

    /// How many drafts a send would hand over.
    public var draftCount: Int { comments.count(where: \.isDraft) }

    /// The base and head the diff is between, and the tree it was read from.
    public func baseLine(_ strings: Strings) -> String {
        "\(strings["review_base"]) \(base.ref) \(base.commit.prefix(8)) → \(head.prefix(8)) · \(workdir)"
    }

    /// base == head: said neutrally — a merged branch and a session that has
    /// not committed yet look the same from here.
    public var hasNoCommits: Bool { base.commit == head }
}

// --- the unchanged lines revealed around the hunks -------------------------------------

/// Lines read around the hunks, per new-side path, at the head they were read
/// from: kept across repaints, dropped when the head moves.
public struct ReviewContext: Equatable, Sendable {
    public struct Known: Equatable, Sendable {
        public var lines: [Int: String] = [:]
        /// The file's length once a read has said it.
        public var total: Int?
    }

    public private(set) var head = ""
    public private(set) var files: [String: Known] = [:]

    public init() {}

    /// Forgets everything read at another head.
    public mutating func follow(head: String) {
        guard head != self.head else { return }
        self = ReviewContext()
        self.head = head
    }

    /// Keeps lines read at head; an answer for a head no longer shown is dropped.
    public mutating func merge(path: String, head: String, _ got: ReviewLines) {
        guard head == self.head else { return }
        var known = files[path] ?? Known()
        known.total = got.total
        for (i, text) in got.lines.enumerated() { known.lines[got.from + i] = text }
        files[path] = known
    }

    func known(_ path: String) -> Known { files[path] ?? Known() }
}

/// How many unchanged lines one press of ↑ or ↓ reveals.
public let reviewExpandStep = 20
/// git's --unified=3 in internal/review.Git.RawDiff.
let reviewDiffContext = 3

/// One press offered on a gap: lines from...to to read at head.
public struct ReviewExpandOffer: Equatable, Sendable {
    public enum Kind: Equatable, Sendable { case down, up, all }
    public var kind: Kind
    public var from: Int
    public var to: Int
    /// How many lines the gap hides, for "show all".
    public var count: Int

    public func label(_ strings: Strings) -> String {
        switch kind {
        case .all: strings["review_expand_all"].replacingOccurrences(of: "{n}", with: String(count))
        case .down: "↓ " + strings["review_expand_step"].replacingOccurrences(of: "{n}", with: String(reviewExpandStep))
        case .up: "↑ " + strings["review_expand_step"].replacingOccurrences(of: "{n}", with: String(reviewExpandStep))
        }
    }
}

/// Unchanged new-side lines from...to not drawn yet; to nil is up to the
/// file's end, not known yet. ↓ reads under the hunk above, ↑ over the hunk
/// below; a short gap is one press.
public struct ReviewGap: Equatable, Sendable {
    public var path: String
    public var from: Int
    public var to: Int?
    public var offers: [ReviewExpandOffer]

    init(path: String, from: Int, to: Int?, up: Bool, down: Bool) {
        self.path = path
        self.from = from
        self.to = to
        let count = to.map { $0 - from + 1 }
        var offers: [ReviewExpandOffer] = []
        if let to, let count, count <= reviewExpandStep {
            offers = [ReviewExpandOffer(kind: .all, from: from, to: to, count: count)]
        } else {
            if down { offers.append(ReviewExpandOffer(kind: .down, from: from, to: from + reviewExpandStep - 1, count: count ?? 0)) }
            if up, let to { offers.append(ReviewExpandOffer(kind: .up, from: to - reviewExpandStep + 1, to: to, count: count ?? 0)) }
            if let to, let count { offers.append(ReviewExpandOffer(kind: .all, from: from, to: to, count: count)) }
        }
        self.offers = offers
    }
}

// --- the diff as rows ------------------------------------------------------------------

/// A row of a file: a diff or context line with the comments traced onto it,
/// or the expand controls of a gap.
public enum ReviewItem: Equatable, Sendable {
    case line(ReviewLine, ReviewLineTarget, comments: [ReviewComment])
    case expand(ReviewGap)
}

public struct ReviewFileView: Equatable, Sendable {
    public var file: ReviewFile
    public var items: [ReviewItem]
    public var name: String { file.name }
}

/// The review drawn: every file's rows, and the comments with no line shown
/// here, in the order they are listed above the diff.
public struct ReviewLayout: Equatable, Sendable {
    public var files: [ReviewFileView]
    public var detached: [ReviewComment]

    /// A side and a line of one path: an old-side anchor traces onto the
    /// base, so its key is an old-side line, never a same-numbered new one.
    struct Key: Hashable {
        var side: ReviewSide
        var path: String
        var n: Int
    }

    public init(_ review: Review, context: ReviewContext) {
        var placedOn: [Key: [ReviewComment]] = [:]
        var keyOrder: [Key] = []
        var detached: [ReviewComment] = []
        for c in review.comments {
            guard c.position.state.onLine else {
                detached.append(c)
                continue
            }
            let key = Key(side: c.anchor.side, path: c.position.path, n: c.position.end)
            if placedOn[key] == nil { keyOrder.append(key) }
            placedOn[key, default: []].append(c)
        }
        var shown = Set<Key>()

        func row(_ file: ReviewFile, _ line: ReviewLine) -> ReviewItem {
            var here: [ReviewComment] = []
            for key in [Key(side: .new, path: file.newPath, n: line.new), Key(side: .old, path: file.oldPath, n: line.old)] where key.n != 0 {
                shown.insert(key)
                here += placedOn[key] ?? []
            }
            return .line(line, review.target(line, in: file), comments: here)
        }

        // The unchanged new-side lines from...to (nil: to the file's end),
        // old = new + offset: what was revealed is drawn at the gap's edges,
        // what is left is one row of controls.
        func gap(_ items: inout [ReviewItem], _ file: ReviewFile, from: Int, to: Int?, offset: Int, up: Bool, down: Bool) {
            let known = context.known(file.newPath)
            let end: Int? = switch (to, known.total) {
            case let (to?, total?): min(to, total)
            case let (to, total): to ?? total
            }
            let drawn = { (n: Int) in ReviewLine(kind: " ", old: n + offset, new: n, text: known.lines[n] ?? "") }
            var top = from
            while top <= (end ?? .max), known.lines[top] != nil {
                items.append(row(file, drawn(top)))
                top += 1
            }
            guard let end else {
                items.append(.expand(ReviewGap(path: file.newPath, from: top, to: nil, up: false, down: down)))
                return
            }
            var bottom = end
            while bottom >= top, known.lines[bottom] != nil { bottom -= 1 }
            if top <= bottom { items.append(.expand(ReviewGap(path: file.newPath, from: top, to: bottom, up: up, down: down))) }
            if bottom < end { for n in (bottom + 1)...end { items.append(row(file, drawn(n))) } }
        }

        files = review.files.map { file in
            var items: [ReviewItem] = []
            let hunks = file.hunks
            // Only a file on both sides has unchanged code around its hunks.
            let expandable = !file.oldPath.isEmpty && !file.newPath.isEmpty && !hunks.isEmpty
            for (i, hunk) in hunks.enumerated() {
                if expandable {
                    let prev = i > 0 ? hunks[i - 1] : nil
                    let first = firstOf(hunk.newStart, hunk.newCount)
                    gap(&items, file, from: prev.map { pastOf($0.newStart, $0.newCount) } ?? 1, to: first - 1,
                        offset: firstOf(hunk.oldStart, hunk.oldCount) - first, up: true, down: prev != nil)
                }
                for line in hunk.lines { items.append(row(file, line)) }
            }
            // Fewer than the diff's context lines after the last change means
            // the file ends there: nothing below to expand.
            if expandable, let last = hunks.last {
                let trailing = last.lines.count - 1 - (last.lines.lastIndex { $0.kind != " " } ?? -1)
                if trailing >= reviewDiffContext {
                    let past = pastOf(last.newStart, last.newCount)
                    gap(&items, file, from: past, to: nil, offset: pastOf(last.oldStart, last.oldCount) - past, up: false, down: true)
                }
            }
            return ReviewFileView(file: file, items: items)
        }
        // A comment traced onto a line the diff does not show has a place,
        // but not on screen: listed apart as well.
        for key in keyOrder where !shown.contains(key) { detached += placedOn[key] ?? [] }
        self.detached = detached
    }

    /// Whether a row for this line is drawn: where a form about it can reopen.
    public func shows(_ target: ReviewLineTarget) -> Bool {
        files.contains { $0.items.contains { if case let .line(_, t, _) = $0 { t == target } else { false } } }
    }

    /// Whether this comment is drawn, on a line or listed apart.
    public func shows(comment id: String) -> Bool {
        detached.contains { $0.id == id } || files.contains {
            $0.items.contains { if case let .line(_, _, comments) = $0 { comments.contains { $0.id == id } } else { false } }
        }
    }
}

/// A hunk's first line and the line past it on one side. A side with no
/// lines (count 0) sits after its start line, so both are start + 1 there.
func firstOf(_ start: Int, _ count: Int) -> Int { count == 0 ? start + 1 : start }
func pastOf(_ start: Int, _ count: Int) -> Int { count == 0 ? start + 1 : start + count }

// --- one comment, as drawn ---------------------------------------------------------------

public enum ReviewAction: String, Equatable, Sendable {
    case edit, delete, resolve, reopen, reply
    public var labelKey: String { "review_\(rawValue)" }
}

public enum ReviewReplyView: Equatable, Sendable {
    /// The status in words, the commit ("" when none) and the text.
    case parsed(status: String, commit: String, text: String, partial: Bool)
    /// A section the server could not read, shown as it is.
    case raw(String, partial: Bool)
}

public struct ReviewCommentView: Equatable, Sendable {
    public var id: String
    /// "draft", or "round n".
    public var round: String
    /// What happened to the code under it, nil when it is in place.
    public var state: String?
    public var resolved: Bool
    /// The code it was left on, for every comment not in place: the only
    /// honest context for one whose line was rewritten, deleted or lost.
    public var original: String?
    public var body: String
    public var replies: [ReviewReplyView]
    public var actions: [ReviewAction]

    public init(_ c: ReviewComment, replies: [ReviewReply], strings: Strings) {
        id = c.id
        round = c.isDraft ? strings["review_draft"] : "\(strings["review_round"]) \(c.round)"
        state = c.position.state.wordsKey.map { strings[$0] }
        resolved = c.resolved
        original = c.position.state == .inPlace ? nil : c.anchor.text.joined(separator: "\n")
        body = c.body
        self.replies = replies.map { r in
            r.parsed
                ? .parsed(status: strings["review_reply_\(r.status)"], commit: r.commit, text: r.text, partial: r.partial)
                : .raw(r.raw, partial: r.partial)
        }
        // A draft is edited or deleted; a sent one resolved or reopened, and
        // answered while it is open.
        actions = c.isDraft ? [.edit, .delete] : (c.resolved ? [.reopen] : [.resolve, .reply])
    }
}

// --- the rounds --------------------------------------------------------------------------

public struct ReviewRoundRow: Equatable, Sendable {
    public var n: Int
    /// "round n · sent · head".
    public var title: String
    /// "not delivered: why", when the session was not reached.
    public var delivery: String?
    public var summary: String? = nil
    /// Said while nobody has answered the round.
    public var unanswered: String?
    /// Agent reviews forward results only. Operator rounds keep the normal resend action.
    public var forwardLabel: String? = nil
    public var offersNotify: Bool
    /// Off while a resend of this round is in flight.
    public var notifyEnabled: Bool
}

extension Review {
    public func roundRows(notifying: Set<Int>, strings: Strings) -> [ReviewRoundRow] {
        rounds.map { r in
            if !r.author.isEmpty || !r.authorHandle.isEmpty {
                let label: String
                switch r.verdict {
                case "approve": label = strings["review_approved"]
                case "changes_requested": label = strings["review_changes_requested"]
                default: label = strings["review_commented"]
                }
                let author = r.authorHandle.isEmpty ? r.author : r.authorHandle
                let status: String?
                switch r.delivery {
                case "pending", "delivered": status = nil // Legacy reviews may have been auto-forwarded.
                case "": status = strings["cross_review_forwarded"]
                default: status = "\(strings["review_not_delivered"]) \(r.delivery)"
                }
                return ReviewRoundRow(
                    n: r.n,
                    title: "\(strings["review_round"]) \(r.n) · \(author) · \(label) · \(r.sent)",
                    delivery: status, summary: r.summary.isEmpty ? nil : r.summary,
                    unanswered: nil,
                    forwardLabel: strings[r.delivery == "pending" ? "cross_review_forward" : "cross_review_forward_again"],
                    offersNotify: false, notifyEnabled: !notifying.contains(r.n))
            }
            let answered = comments.contains { $0.round == r.n && !replies(for: $0.id).isEmpty }
            return ReviewRoundRow(
                n: r.n,
                title: "\(strings["review_round"]) \(r.n) · \(r.sent) · \(r.head.prefix(8))",
                delivery: r.delivery.isEmpty ? nil : "\(strings["review_not_delivered"]) \(r.delivery)",
                unanswered: answered ? nil : strings["review_round_unanswered"].replacingOccurrences(of: "{n}", with: String(r.n)),
                offersNotify: !r.delivery.isEmpty || !answered,
                notifyEnabled: !notifying.contains(r.n))
        }
    }
}

// --- the page's state --------------------------------------------------------------------

/// What a failed write leaves: what the operator was writing about and the
/// words typed. The next layout puts the form back with the words in it, or,
/// when its place is gone, keeps the words on the page to copy.
public enum ReviewUnsent: Equatable, Sendable {
    case line(ReviewRange, text: String)
    case edit(id: String, text: String)
    case reply(id: String, text: String)

    public var text: String {
        switch self {
        case let .line(_, text), let .edit(_, text), let .reply(_, text): text
        }
    }
}

/// Where a failed write's words go back.
public enum ReviewReopen: Equatable, Sendable {
    /// The add form, under the row of the range's first line, for the whole range.
    case line(ReviewLineTarget, ReviewRange, text: String)
    case edit(id: String, text: String)
    case reply(id: String, text: String)
    /// Nowhere to reopen: the agent committed meanwhile. Shown read-only.
    case unsent(String)
}

/// The review page's state between paints, after renderReview's closure:
/// the review on screen, the context read around it, the line picks, the
/// send and resends in flight, and what a failed write left behind.
public struct ReviewState: Sendable {
    public private(set) var review: Review?
    public private(set) var context = ReviewContext()
    /// The one line under the header: what the last action came to.
    public private(set) var notice = ""
    public private(set) var sending = false
    public private(set) var notifying: Set<Int> = []
    /// The line a "+" was last clicked on, for a shift-click.
    private var lastAdd: ReviewLineTarget?
    /// A drag from a line's "+": the line it started on (n) and the one it is over now.
    private var drag: (from: ReviewLineTarget, over: Int)?
    /// The range a released drag picked, marked while its form is open.
    public private(set) var picked: ReviewRange?
    private var unsent: ReviewUnsent?

    public init() {}

    // Loading.

    public mutating func loaded(_ review: Review) {
        self.review = review
        context.follow(head: review.head)
    }

    /// The review stays as last read; the notice says why it is not newer.
    public mutating func loadFailed(_ refusal: Refusal, strings: Strings) {
        notice = "\(strings["review_load_failed"]): \(refusal.text)"
    }

    public func layout() -> ReviewLayout? { review.map { ReviewLayout($0, context: context) } }

    /// Send is offered while drafts wait and no send is in flight.
    public var canSend: Bool { !sending && (review?.draftCount ?? 0) > 0 }

    // Writes.

    public mutating func wrote() { notice = "" }

    /// A failed write keeps what was typed: the review is read again, and the
    /// next layout's reopen() puts it back.
    public mutating func writeFailed(_ refusal: Refusal, keeping unsent: ReviewUnsent?, strings: Strings) {
        notice = "\(strings["review_write_failed"]): \(refusal.text)"
        if let unsent { self.unsent = unsent }
    }

    /// Where the words a failed write left go back on this layout, once.
    public mutating func reopen(in layout: ReviewLayout) -> ReviewReopen? {
        guard let unsent else { return nil }
        self.unsent = nil
        switch unsent {
        case let .line(range, text):
            // Matched on the range's first line, where the operator clicked.
            let at = ReviewLineTarget(commit: range.commit, path: range.path, side: range.side, n: range.start)
            return layout.shows(at) ? .line(at, range, text: text) : .unsent(text)
        case let .edit(id, text):
            return layout.shows(comment: id) ? .edit(id: id, text: text) : .unsent(text)
        case let .reply(id, text):
            return layout.shows(comment: id) ? .reply(id: id, text: text) : .unsent(text)
        }
    }

    // Send and resend.

    /// false when a send is in flight or there is nothing on screen to send.
    public mutating func beginSend() -> Bool {
        guard !sending, review != nil else { return false }
        sending = true
        return true
    }

    public mutating func sent(_ result: Result<ReviewRoundAnswer, Refusal>, strings: Strings) {
        sending = false
        notice = Self.roundNotice(result, round: nil, strings: strings)
    }

    /// false while a resend of round n is in flight: one request per press.
    public mutating func beginNotify(_ n: Int) -> Bool {
        notifying.insert(n).inserted
    }

    public mutating func notified(_ n: Int, _ result: Result<ReviewRoundAnswer, Refusal>, strings: Strings) {
        notifying.remove(n)
        notice = Self.roundNotice(result, round: n, strings: strings)
    }

    static func roundNotice(_ result: Result<ReviewRoundAnswer, Refusal>, round: Int?, strings: Strings) -> String {
        switch result {
        case let .success(answer):
            let head = "\(strings["review_round"]) \(round ?? answer.round)"
            return answer.delivery.isEmpty
                ? "\(head): \(strings["review_sent"])"
                : "\(head): \(strings["review_not_delivered"]) \(answer.delivery)"
        case let .failure(refusal):
            return "\(strings["review_send_failed"]): \(refusal.text)"
        }
    }

    // Context.

    /// Lines read for path at head; dropped when the page has moved to another head.
    public mutating func expanded(path: String, head: String, _ lines: ReviewLines) {
        context.merge(path: path, head: head, lines)
    }

    public mutating func expandFailed(_ refusal: Refusal, strings: Strings) {
        notice = "\(strings["review_expand_failed"]): \(refusal.text)"
    }

    // Picking lines.

    /// A click on a line's "+": that line, or with shift after a click on
    /// the same file and side, the range between the two, in file order.
    public mutating func click(_ target: ReviewLineTarget, shift: Bool) -> ReviewRange {
        var start = target.n
        var end = target.n
        if shift, let last = lastAdd, last.sameFileAndSide(target) {
            start = min(last.n, target.n)
            end = max(last.n, target.n)
        }
        lastAdd = target
        return ReviewRange(commit: target.commit, path: target.path, side: target.side, start: start, end: end)
    }

    /// A press on a line's "+" with the main button.
    public mutating func pressed(_ target: ReviewLineTarget) {
        drag = (target, target.n)
    }

    /// The pointer over a line. A drag never leaves its file and side, and one
    /// whose button came up outside the window ends here.
    public mutating func moved(over target: ReviewLineTarget, buttonHeld: Bool) {
        guard let d = drag else { return }
        guard buttonHeld else {
            drag = nil
            return
        }
        if d.from.sameFileAndSide(target) { drag = (d.from, target.n) }
    }

    /// The pointer left the window: the release will never be heard.
    public mutating func cancelDrag() { drag = nil }

    /// The release: the range the drag covered, for a form under its last
    /// line, or nil when it was a press and release on one line, which the
    /// click handles.
    public mutating func released() -> ReviewRange? {
        guard let d = drag else { return nil }
        drag = nil
        guard d.from.n != d.over else { return nil }
        lastAdd = d.from
        let range = ReviewRange(commit: d.from.commit, path: d.from.path, side: d.from.side,
                                start: min(d.from.n, d.over), end: max(d.from.n, d.over))
        picked = range
        return range
    }

    /// The picked range's form closed: cancelled, escaped or submitted.
    public mutating func unpick() { picked = nil }

    /// Whether a line is marked: inside the drag going on, or the picked range.
    public func marked(_ target: ReviewLineTarget) -> Bool {
        if let d = drag {
            return ReviewRange(commit: d.from.commit, path: d.from.path, side: d.from.side, start: d.from.n, end: d.over).covers(target)
        }
        return picked?.covers(target) ?? false
    }
}

// --- the code's size ---------------------------------------------------------------------

/// The review's own type size (review.js, fontcontrols.js): stepped by A−, the
/// size (back to the default) and A+, in a terminal's range, and remembered
/// under a key of its own — the diff is read, not typed into.
public enum ReviewFont {
    public static let key = "fleetdeck-review-font"
    /// What the code was drawn at before it could be changed.
    public static let defaultSize = 16
    public static var minSize: Int { TerminalFont.minSize }
    public static var maxSize: Int { TerminalFont.maxSize }

    /// The remembered size, clamped, or the default.
    public static func stored(_ value: Any?) -> Int { TerminalFont.stored(value) ?? defaultSize }

    /// 1 bigger, -1 smaller, 0 back to the default.
    public static func next(from size: Int, step: Int) -> Int {
        step == 0 ? defaultSize : TerminalFont.clamp(Double(size + step))
    }

    /// What to remember: nil (forget) for the default, so a reset leaves
    /// storage as a first run left it.
    public static func remembered(_ size: Int) -> Int? { size == defaultSize ? nil : size }

    /// The three buttons at a size: the label of the middle one, and which are on.
    public static func controls(_ size: Int) -> (label: String, smaller: Bool, reset: Bool, bigger: Bool) {
        ("\(size) px", size > minSize, size != defaultSize, size < maxSize)
    }

    /// The three buttons' tooltips. The reset names the review's own default,
    /// not a terminal's: the page's said the terminal's 12 px.
    public static func help(_ strings: Strings) -> (smaller: String, reset: String, bigger: String) {
        (strings["review_font_smaller"],
         strings["review_font_reset"].replacingOccurrences(of: "{n}", with: String(defaultSize)),
         strings["review_font_bigger"])
    }
}
