import Foundation

// The review's routes (internal/server/review.go), after web/js/api.js's
// fetchReview, fetchReviewLines, addReviewComment and the rest. Every write
// names the revision the page read; a write against an older one is refused
// with 409, which Refusal.isStale tells apart.

extension PanelEndpoints {
    /// GET: one card's review.
    public func review(card: String) -> URL { inFleet("/api/review?card=\(encodeURIComponent(card))") }

    /// GET: lines from...to of path at commit.
    public func reviewLines(card: String, commit: String, path: String, from: Int, to: Int) -> URL {
        inFleet("/api/review/lines?card=\(encodeURIComponent(card))&commit=\(encodeURIComponent(commit))"
            + "&path=\(encodeURIComponent(path))&from=\(from)&to=\(to)")
    }

    /// POST adds a comment, PATCH edits a draft.
    public var reviewComments: URL { inFleet("/api/review/comments") }

    /// DELETE: one draft, at the revision the page read.
    public func reviewComment(card: String, id: String, rev: Int) -> URL {
        inFleet("/api/review/comments?card=\(encodeURIComponent(card))&id=\(encodeURIComponent(id))&rev=\(rev)")
    }

    public var reviewResolve: URL { inFleet("/api/review/resolve") }
    public var reviewSend: URL { inFleet("/api/review/send") }
    public var reviewNotify: URL { inFleet("/api/review/notify") }
}

extension Refusal {
    /// The review changed since the page read it (review.ErrStale): read it
    /// again and keep what was typed.
    public var isStale: Bool { status == 409 }
}

/// The server holds a send or a resend for up to two minutes
/// (reviewTimeout); the request waits a little longer than that.
private let reviewRoundTimeout: TimeInterval = 150

extension PanelClient {
    public func review(card: String) async throws(Refusal) -> Review {
        try await decoded(endpoints.review(card: card), method: "GET", body: nil)
    }

    /// Lines from...to of path at commit, clamped by the server to the file
    /// and to a page of lines; total is the file's length.
    public func reviewLines(card: String, commit: String, path: String, from: Int, to: Int) async throws(Refusal) -> ReviewLines {
        try await decoded(endpoints.reviewLines(card: card, commit: commit, path: path, from: from, to: to), method: "GET", body: nil)
    }

    /// Leaves a comment on range; replyTo names the comment it answers. The
    /// code under it is read by the server, never sent from here.
    public func addComment(card: String, rev: Int, range: ReviewRange, body: String, replyTo: String = "") async throws(Refusal) -> ReviewComments {
        try await decoded(endpoints.reviewComments, method: "POST", body: [
            "card": card, "rev": rev, "commit": range.commit, "path": range.path, "side": range.side.rawValue,
            "start": range.start, "end": range.end, "body": body, "replyTo": replyTo,
        ])
    }

    public func editComment(card: String, rev: Int, id: String, body: String) async throws(Refusal) -> ReviewComments {
        try await decoded(endpoints.reviewComments, method: "PATCH", body: ["card": card, "rev": rev, "id": id, "body": body])
    }

    public func deleteComment(card: String, id: String, rev: Int) async throws(Refusal) -> ReviewComments {
        try await decoded(endpoints.reviewComment(card: card, id: id, rev: rev), method: "DELETE", body: nil)
    }

    public func resolve(card: String, rev: Int, id: String, resolved: Bool) async throws(Refusal) -> ReviewComments {
        try await decoded(endpoints.reviewResolve, method: "POST", body: ["card": card, "rev": rev, "id": id, "resolved": resolved])
    }

    /// Freezes the drafts into a round and tells the session, in lang when
    /// given. Never repeated here: a second one is a second message to the agent.
    public func send(card: String, rev: Int, lang: String? = nil) async throws(Refusal) -> ReviewRoundAnswer {
        var body: [String: Any] = ["card": card, "rev": rev]
        if let lang { body["lang"] = lang }
        return try await decoded(endpoints.reviewSend, method: "POST", body: body, timeout: reviewRoundTimeout)
    }

    /// Tells the session about round once more, on the operator's press.
    public func notify(card: String, rev: Int, round: Int, lang: String? = nil) async throws(Refusal) -> ReviewRoundAnswer {
        var body: [String: Any] = ["card": card, "rev": rev, "round": round]
        if let lang { body["lang"] = lang }
        return try await decoded(endpoints.reviewNotify, method: "POST", body: body, timeout: reviewRoundTimeout)
    }

    private func decoded<T: Decodable>(_ url: URL, method: String, body: [String: Any]?,
                                       timeout: TimeInterval = 30) async throws(Refusal) -> T {
        let (data, status) = try await exchange(url, method: method, body: body, timeout: timeout)
        guard (200..<300).contains(status) else { throw refusal(data, status) }
        do {
            return try JSONDecoder().decode(T.self, from: data)
        } catch {
            throw Refusal(error.localizedDescription, status: status)
        }
    }
}
