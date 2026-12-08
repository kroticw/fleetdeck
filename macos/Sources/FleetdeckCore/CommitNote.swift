import Foundation

// The board's failed commits, said above the board (web/js/commitnote.js): how
// many, why, Retry, and a cross that closes the note until the queue says
// something else. A left-over index.lock comes with how to remove it by hand;
// the panel itself removes nothing.

/// What the note says, when it says anything.
public struct CommitNoteShown: Sendable, Equatable {
    /// "<commits_failed>: <n> — <why>".
    public var text: String
    /// The lock git could not take, when that is why: the hint (commits_lock_hint)
    /// and the command to remove it are drawn under the text.
    public var lock: String?
    /// The command for the lock: rm '<path>'.
    public var command: String? { lock.map { "rm '\($0)'" } }
}

public struct CommitNote: Sendable {
    private var last: CommitState?
    /// A refusal of the retry itself, shown while the queue still says what it
    /// said when the retry was refused.
    private var refused = ""
    private var refusedOver = ""
    /// What the queue said when the operator closed the note.
    private var closedOver: String?
    /// Retry is pressed and not yet answered: its button is off.
    public private(set) var retrying = false

    public init() {}

    private static func said(_ c: CommitState?) -> String { "\(c?.failed ?? 0)\u{0}\(c?.error ?? "")" }

    public mutating func update(_ snap: Snapshot?) {
        last = snap?.boardCommits
        let now = CommitNote.said(last)
        if !refused.isEmpty && now != refusedOver { refused = "" }
        if closedOver != nil && now != closedOver { closedOver = nil }
    }

    public mutating func close() { closedOver = CommitNote.said(last) }

    public mutating func retryStarted() {
        retrying = true
        refused = ""
    }

    /// The retry's answer: nil is done, a refusal is said until the queue moves.
    public mutating func retryAnswered(_ refusal: Refusal?) {
        retrying = false
        if let refusal {
            refused = refusal.text
            refusedOver = CommitNote.said(last)
        }
    }

    public func shown(_ t: Strings) -> CommitNoteShown? {
        let failed = last?.failed ?? 0
        guard failed > 0, CommitNote.said(last) != closedOver else { return nil }
        let why = refused.isEmpty ? (last?.error ?? "") : refused
        return CommitNoteShown(text: "\(t["commits_failed"]): \(failed)\(why.isEmpty ? "" : " — \(why)")", lock: lockPath(why))
    }
}

/// git's own words for a lock it could not take, the path quoted in them.
func lockPath(_ text: String) -> String? {
    let pattern = /Unable to create '([^']*index\.lock)': File exists/
    return text.firstMatch(of: pattern).map { String($0.1) }
}
