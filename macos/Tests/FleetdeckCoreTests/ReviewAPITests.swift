import Foundation
import Testing
@testable import FleetdeckCore

// The review's routes, through PanelAPITests' stub: an extension of that
// suite, so its cases take turns with the others on the one stub.
extension PanelAPITests {
    private func json(_ request: StubProtocol.Seen?) -> NSDictionary? {
        request?.raw.flatMap { try? JSONSerialization.jsonObject(with: $0) as? NSDictionary }
    }

    @Test func aReviewIsReadInTheFleetAndToleratesNulls() async throws {
        answer(200, #"{"workdir": "/w", "head": "abc", "base": {"ref": "origin/master", "commit": "def"}, "files": null, "uncommitted": null, "comments": null, "replies": null, "rounds": null, "rev": 3}"#)
        let review = try await client.review(card: "/b/cards/T-057.md")
        #expect(review == Review(workdir: "/w", head: "abc", base: ReviewBase(ref: "origin/master", commit: "def"), rev: 3))
        let request = try #require(seen.first)
        #expect(request.method == "GET")
        #expect(request.url == "http://127.0.0.1:7777/api/review?card=%2Fb%2Fcards%2FT-057.md&fleet=work%20one")
    }

    @Test func linesAreAskedForByCommitPathAndRange() async throws {
        answer(200, #"{"from": 22, "total": 50, "lines": ["a", "b"]}"#)
        let lines = try await client.reviewLines(card: "/b/T-1.md", commit: "9ab41d7", path: "dir/a b.go", from: 22, to: 41)
        #expect(lines == ReviewLines(from: 22, total: 50, lines: ["a", "b"]))
        #expect(seen.first?.url == "http://127.0.0.1:7777/api/review/lines?card=%2Fb%2FT-1.md&commit=9ab41d7&path=dir%2Fa%20b.go&from=22&to=41&fleet=work%20one")
    }

    @Test func aCommentIsPostedWithItsRangeRevisionAndReplyTo() async throws {
        answer(200, #"{"version": 1, "card": "T-1", "rev": 1, "nextId": 2, "comments": [{"id": "c1", "round": 0, "replyTo": "", "anchor": {"commit": "abc", "path": "a.go", "side": "new", "start": 2, "end": 3, "text": ["x"], "before": null, "after": null}, "body": "b", "created": "t", "resolved": false}], "rounds": null}"#)
        let range = ReviewRange(commit: "abc", path: "a.go", side: .new, start: 2, end: 3)
        let written = try await client.addComment(card: "/b/T-1.md", rev: 0, range: range, body: "name it", replyTo: "c0")
        #expect(written.rev == 1)
        #expect(written.comments.first?.anchor.range == range)
        let request = try #require(seen.first)
        #expect(request.method == "POST")
        #expect(request.url == "http://127.0.0.1:7777/api/review/comments?fleet=work%20one")
        #expect(request.contentType == "application/json")
        #expect(json(request) == ["card": "/b/T-1.md", "rev": 0, "commit": "abc", "path": "a.go", "side": "new",
                                  "start": 2, "end": 3, "body": "name it", "replyTo": "c0"] as NSDictionary)
    }

    @Test func aNewCommentAnswersNothingByDefault() async throws {
        answer(200, #"{"rev": 1}"#)
        _ = try await client.addComment(card: "c", rev: 0, range: ReviewRange(commit: "abc", path: "a.go", side: .old, start: 1, end: 1), body: "x")
        #expect(json(seen.first)?["replyTo"] as? String == "")
        #expect(json(seen.first)?["side"] as? String == "old")
    }

    @Test func anEditIsAPatchOfTheDraftsBody() async throws {
        answer(200, #"{"rev": 2}"#)
        _ = try await client.editComment(card: "/b/T-1.md", rev: 1, id: "c1", body: "new text")
        #expect(seen.first?.method == "PATCH")
        #expect(json(seen.first) == ["card": "/b/T-1.md", "rev": 1, "id": "c1", "body": "new text"] as NSDictionary)
    }

    @Test func aDeleteNamesCardIdAndRevisionInTheQuery() async throws {
        answer(200, #"{"rev": 2}"#)
        _ = try await client.deleteComment(card: "/b/T-1.md", id: "c1", rev: 1)
        #expect(seen.first?.method == "DELETE")
        #expect(seen.first?.url == "http://127.0.0.1:7777/api/review/comments?card=%2Fb%2FT-1.md&id=c1&rev=1&fleet=work%20one")
    }

    @Test func aResolveSendsABool() async throws {
        answer(200, #"{"rev": 2}"#)
        _ = try await client.resolve(card: "/b/T-1.md", rev: 1, id: "c1", resolved: true)
        #expect(seen.first?.url == "http://127.0.0.1:7777/api/review/resolve?fleet=work%20one")
        #expect(json(seen.first) == ["card": "/b/T-1.md", "rev": 1, "id": "c1", "resolved": true] as NSDictionary)
    }

    @Test func aSendAnswersTheRoundAndItsDelivery() async throws {
        answer(200, #"{"round": 1, "delivery": "daemon gone", "comments": {"rev": 2, "comments": [], "rounds": [{"n": 1, "sent": "s", "head": "h", "positions": null, "delivery": "daemon gone"}]}}"#)
        let answer = try await client.send(card: "/b/T-1.md", rev: 1, lang: "ru")
        #expect(answer.round == 1)
        #expect(answer.delivery == "daemon gone")
        #expect(answer.comments.rounds == [ReviewRound(n: 1, sent: "s", head: "h", delivery: "daemon gone")])
        #expect(seen.first?.url == "http://127.0.0.1:7777/api/review/send?fleet=work%20one")
        #expect(json(seen.first) == ["card": "/b/T-1.md", "rev": 1, "lang": "ru"] as NSDictionary)
    }

    // web/tests/review.test.js "a resend is one request per press": the body.
    @Test func aResendNamesItsRound() async throws {
        answer(200, #"{"round": 1, "delivery": "", "comments": {"rev": 3}}"#)
        _ = try await client.notify(card: "/b/cards/T-057.md", rev: 0, round: 1)
        #expect(seen.first?.url == "http://127.0.0.1:7777/api/review/notify?fleet=work%20one")
        #expect(json(seen.first) == ["card": "/b/cards/T-057.md", "rev": 0, "round": 1] as NSDictionary)
    }

    @Test func aStaleRevisionIsAStaleRefusal() async throws {
        answer(409, #"{"error": "the review has changed since this page read it"}"#)
        let refusal = await #expect(throws: Refusal.self) {
            try await client.editComment(card: "c", rev: 0, id: "c1", body: "x")
        }
        #expect(refusal == Refusal("the review has changed since this page read it", status: 409))
        #expect(refusal?.isStale == true)
    }

    @Test func otherRefusalsAreNotStale() async throws {
        answer(424, #"{"error": "not a git working tree"}"#)
        let refusal = await #expect(throws: Refusal.self) { try await client.review(card: "c") }
        #expect(refusal?.text == "not a git working tree")
        #expect(refusal?.isStale == false)
    }
}
