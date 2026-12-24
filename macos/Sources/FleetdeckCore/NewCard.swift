import Foundation

// Starting a card from the window (web/js/newcard.js): a title, a description,
// a zone, the repository, files, and who works it when Codex is set up. The
// form closes the moment Create is pressed and the board draws the card as
// being created; a refusal brings the form back with what was typed.

public let newCardZones = boardZones
public let newCardDefaultZone = "unplanned"
public let newCardExecutors = ["claude", "codex"]

/// The repositories on the board, latest card first, each once: what the repo
/// field suggests.
public func recentRepos(_ cards: [Card]) -> [String] {
    var seen = Set<String>()
    return cards.filter { !($0.repo ?? "").isEmpty }
        .sorted { ($0.created ?? "") > ($1.created ?? "") }
        .compactMap(\.repo)
        .filter { seen.insert($0).inserted }
}

/// One press of Create: what is sent, and what was typed, to put back on a refusal.
public struct NewCardSubmission: Sendable, Equatable {
    /// The title trimmed, as sent and as the board's ghost shows it.
    public var title: String
    public var zone: String
    public var repo: String
    /// Trimmed, as sent.
    public var description: String
    public var attachments: [CardAttachment]
    /// "" when no choice was offered: the panel's default applies.
    public var executor: String
    /// The title and description as typed.
    public var typedTitle: String
    public var typedDescription: String
}

public struct NewCardForm: Sendable {
    public var isOpen = false
    public var title = ""
    public var description = ""
    public var zone = newCardDefaultZone
    /// Kept after a card is made: the next one is usually for the same checkout.
    public var repo = ""
    public var executor = "claude"
    public private(set) var executors = ["claude"]
    public private(set) var executorOffered = false
    public private(set) var attachments: [CardAttachment] = []
    /// The repo field's suggestions, read when the form opens.
    public private(set) var repos: [String] = []
    public private(set) var error = ""
    /// After a folder was chosen: start an agent there first (new_card_pick_trust).
    public private(set) var showsTrustHint = false
    /// The folder dialog is up: Choose is off.
    public private(set) var picking = false
    /// What stays said after the form closed: a card written without its commit.
    public private(set) var note: String?

    public init() {}

    public mutating func open(_ snap: Snapshot?, keepExecutor: Bool = false) {
        executors = snap?.codexEnabled == true ? newCardExecutors : ["claude"]
        if snap?.junieEnabled == true { executors.append("junie") }
        if snap?.antigravityEnabled == true { executors.append("antigravity") }
        executorOffered = executors.count > 1
        if !keepExecutor {
            let preferred = snap?.defaultExecutor ?? "claude"
            executor = executors.contains(preferred) ? preferred : "claude"
        }
        repos = recentRepos(snap?.cards ?? [])
        isOpen = true
        error = ""
        note = nil
        showsTrustHint = false
    }

    public mutating func close() {
        isOpen = false
        error = ""
    }

    /// The window's new card capsule: a second press closes what the first opened.
    public mutating func toggle(_ snap: Snapshot?) {
        if isOpen { close() } else { open(snap) }
    }

    public mutating func attach(_ files: [CardAttachment]) { attachments += files }
    public mutating func detach(at index: Int) {
        if attachments.indices.contains(index) { attachments.remove(at: index) }
    }

    public mutating func dismissNote() { note = nil }

    /// Create: nil with the reason said when there is no title; otherwise the
    /// card to send, the form emptied (the repo stays) and closed.
    public mutating func submit(_ t: Strings) -> NewCardSubmission? {
        let text = title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else {
            error = t["new_card_title_required"]
            return nil
        }
        guard executors.contains(executor) else {
            error = t["new_card_choose_executor"]
            return nil
        }
        let sent = NewCardSubmission(title: text, zone: zone, repo: repo.trimmingCharacters(in: .whitespacesAndNewlines),
                                     description: description.trimmingCharacters(in: .whitespacesAndNewlines),
                                     attachments: attachments, executor: executorOffered ? executor : "",
                                     typedTitle: title, typedDescription: description)
        title = ""
        description = ""
        attachments = []
        repo = sent.repo
        close()
        return sent
    }

    /// The card was written; one written without its commit, and not queued
    /// for one, says so after the form has closed.
    public mutating func created(_ result: CreatedCard, _ t: Strings) {
        if !result.committed && !result.queued { note = "\(t["new_card_not_committed"]): \(result.reason)" }
    }

    /// The card was refused: the form comes back with what was typed and why.
    /// shortcut: a card typed into the reopened form meanwhile is replaced; keep
    /// both if that is ever reported.
    public mutating func failed(_ sent: NewCardSubmission, _ refusal: Refusal, snap: Snapshot?, _ t: Strings) {
        title = sent.typedTitle
        description = sent.typedDescription
        zone = sent.zone
        attachments = sent.attachments
        open(snap)
        if !sent.executor.isEmpty {
            if executors.contains(sent.executor) {
                executor = sent.executor
            } else {
                // Never silently reassign a refused draft, even if only one worker remains.
                executor = ""
                executorOffered = true
            }
        }
        // A repo rule is said in the page's words: the server's English does not explain it.
        let rule = (refusal.code ?? "").hasPrefix("repo_") ? t.reason("card_refused", code: refusal.code) : ""
        error = rule.isEmpty ? refusal.text : "repo: \(rule)"
        if executor.isEmpty { error += " " + t["new_card_choose_executor"] }
    }

    public mutating func pickStarted() {
        picking = true
        error = ""
    }

    /// The folder chosen, "" for a cancelled dialog, which keeps the repo.
    public mutating func picked(_ folder: String) {
        picking = false
        if !folder.isEmpty {
            repo = folder
            showsTrustHint = true
        }
    }

    public mutating func pickFailed(_ refusal: Refusal) {
        picking = false
        error = refusal.text
    }
}

/// The cards on their way, sent one at a time: the board takes one commit at a
/// time, and two at once would leave the second uncommitted.
public actor CardQueue {
    private var tail: Task<Void, Never>?

    public init() {}

    public func enqueue(_ work: @escaping @Sendable () async -> Void) {
        let before = tail
        tail = Task {
            await before?.value
            await work()
        }
    }
}

extension PanelClient {
    public func createCard(_ s: NewCardSubmission) async throws(Refusal) -> CreatedCard {
        try await createCard(title: s.title, zone: s.zone, repo: s.repo, description: s.description,
                             attachments: s.attachments, executor: s.executor)
    }
}
