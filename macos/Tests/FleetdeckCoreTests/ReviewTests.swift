import Foundation
import Testing
@testable import FleetdeckCore

// --- web/tests/review.test.js, the logic cases --------------------------------------
//
// Not ported, being the page's DOM and nothing the core decides: the form's
// cancel button and Escape, a second "+" focusing the open form, the form's
// button row, the .btn capsule classes, an open form surviving another
// comment's write, the way back (button and Escape), an Escape a form or the
// session took, the card's session mounted beside the diff, a card with no
// session, a repaint keeping each file's drawn height, and the uncommitted
// hint's node (the list itself is Review.uncommitted).

private let english = Strings(language: "en")
private let russian = Strings(language: "ru")

private let HEAD = "9ab41d7000000000000000000000000000000000"
private let BASE = String(repeating: "b", count: 40)
private let ROUND_HEAD = "4e1d0aa9" + String(repeating: "0", count: 32)

private func line(_ kind: String, _ old: Int, _ new: Int, _ text: String) -> ReviewLine {
    ReviewLine(kind: kind, old: old, new: new, text: text)
}

private func view(files: [ReviewFile]? = nil, comments: [ReviewComment] = [], replies: [ReviewReply] = [],
                  rounds: [ReviewRound] = [], head: String = HEAD, base: String = BASE, workdir: String = "/w") -> Review {
    Review(workdir: workdir, head: head, base: ReviewBase(ref: "origin/master", commit: base),
           files: files ?? [ReviewFile(oldPath: "a.go", newPath: "a.go", hunks: [
               ReviewHunk(oldStart: 1, oldCount: 1, newStart: 1, newCount: 2, lines: [
                   line(" ", 1, 1, "package a"),
                   line("+", 0, 2, "<img src=x onerror=alert(1)>"),
               ]),
           ])],
           comments: comments, replies: replies, rounds: rounds)
}

private func comment(_ id: String, round: Int = 1, resolved: Bool = false, body: String = "x",
                     anchor: ReviewAnchor = ReviewAnchor(commit: HEAD, path: "a.go", side: .new, start: 2, end: 2, text: ["x"]),
                     position: ReviewPosition = ReviewPosition(path: "a.go", start: 2, end: 2, state: .inPlace)) -> ReviewComment {
    ReviewComment(id: id, round: round, anchor: anchor, body: body, resolved: resolved, position: position)
}

/// A sent comment of round n, in place on line 2.
private func sent(_ id: String, _ round: Int) -> ReviewComment { comment(id, round: round, body: "note \(id)") }

private func reply(_ id: String, status: String = "fixed", commit: String = "", text: String = "done", raw: String = "",
                   parsed: Bool = true, partial: Bool = false) -> ReviewReply {
    ReviewReply(id: id, status: status, commit: commit, text: text, raw: raw, parsed: parsed, partial: partial)
}

private func newLine(_ n: Int, path: String = "a.go") -> ReviewLineTarget { ReviewLineTarget(commit: HEAD, path: path, side: .new, n: n) }

extension ReviewLayout {
    /// Every line row of file f: its new-side number (0 for a removed line),
    /// its old-side one, and the comment ids under it.
    fileprivate func rows(_ f: Int = 0) -> [(new: Int, old: Int, text: String, comments: [String])] {
        files[f].items.compactMap {
            if case let .line(l, _, comments) = $0 { (l.new, l.old, l.text, comments.map(\.id)) } else { nil }
        }
    }

    fileprivate func gaps(_ f: Int = 0) -> [ReviewGap] {
        files[f].items.compactMap { if case let .expand(g) = $0 { g } else { nil } }
    }

    fileprivate func target(new n: Int, _ f: Int = 0) -> ReviewLineTarget? {
        files[f].items.lazy.compactMap { if case let .line(l, t, _) = $0, l.new == n { t } else { nil } }.first
    }
}

private func layout(_ review: Review, _ context: ReviewContext = ReviewContext()) -> ReviewLayout {
    var context = context
    context.follow(head: review.head)
    return ReviewLayout(review, context: context)
}

@Suite struct ReviewDecodeTests {
    @Test func everyFieldOfTheViewIsRead() throws {
        let json = #"""
        {"workdir": "/w", "head": "h", "base": {"commit": "b", "ref": "origin/master"},
         "files": [{"oldPath": "a.go", "newPath": "b.go", "binary": false, "truncated": true, "hunks": null},
                   {"oldPath": "", "newPath": "n.go", "binary": true, "truncated": false,
                    "hunks": [{"oldStart": 0, "oldCount": 0, "newStart": 1, "newCount": 1, "lines": [{"kind": "+", "old": 0, "new": 1, "text": "x"}]}]}],
         "uncommitted": ["x.go"],
         "comments": [{"id": "c1", "round": 2, "replyTo": "c0", "anchor": {"commit": "b", "path": "a.go", "side": "old", "start": 4, "end": 5, "text": ["t"], "before": ["p"], "after": null},
                       "body": "why", "created": "2026-09-28T10:00:00+03:00", "resolved": true, "position": {"path": "b.go", "start": 6, "end": 7, "state": "changed"}}],
         "replies": [{"id": "c1", "status": "fixed", "commit": "4e1d0aa", "text": "t", "raw": "## c1", "parsed": true, "partial": true}],
         "rounds": [{"n": 1, "sent": "s", "head": "h", "positions": {"c1": {"path": "a.go", "start": 4, "end": 5, "state": "in_place"}}, "delivery": "gone"}],
         "rev": 7}
        """#
        let r = try JSONDecoder().decode(Review.self, from: Data(json.utf8))
        #expect(r.workdir == "/w" && r.head == "h" && r.rev == 7)
        #expect(r.base == ReviewBase(ref: "origin/master", commit: "b"))
        #expect(r.files[0] == ReviewFile(oldPath: "a.go", newPath: "b.go", truncated: true, hunks: []))
        #expect(r.files[0].name == "a.go → b.go")
        #expect(r.files[1].binary && r.files[1].hunks[0].lines == [line("+", 0, 1, "x")])
        #expect(r.files[1].name == "n.go")
        #expect(r.uncommitted == ["x.go"])
        #expect(r.comments == [ReviewComment(
            id: "c1", round: 2, replyTo: "c0",
            anchor: ReviewAnchor(commit: "b", path: "a.go", side: .old, start: 4, end: 5, text: ["t"], before: ["p"], after: []),
            body: "why", created: "2026-09-28T10:00:00+03:00", resolved: true,
            position: ReviewPosition(path: "b.go", start: 6, end: 7, state: .changed))])
        #expect(r.replies == [ReviewReply(id: "c1", status: "fixed", commit: "4e1d0aa", text: "t", raw: "## c1", parsed: true, partial: true)])
        #expect(r.rounds == [ReviewRound(n: 1, sent: "s", head: "h", positions: ["c1": ReviewPosition(path: "a.go", start: 4, end: 5, state: .inPlace)], delivery: "gone")])
    }

    // "null files, uncommitted, comments, replies and rounds do not crash the overlay"
    @Test func nullsAndAbsentFieldsAreEmpty() throws {
        let r = try JSONDecoder().decode(Review.self, from: Data(#"{"files": null, "uncommitted": null, "comments": null, "replies": null, "rounds": null}"#.utf8))
        #expect(r == Review(workdir: "", head: "", base: ReviewBase(ref: "", commit: "")))
        #expect(layout(r).files.isEmpty)
    }

    @Test func aStateThisClientDoesNotKnowIsUnknownAndListedApart() throws {
        let c = try JSONDecoder().decode(ReviewComment.self, from: Data(#"{"id": "c1", "position": {"state": "teleported"}}"#.utf8))
        #expect(c.position.state == .unknown)
        #expect(layout(view(comments: [c])).detached.map(\.id) == ["c1"])
        #expect(ReviewCommentView(c, replies: [], strings: english).state == nil)
    }
}

@Suite struct ReviewPlacementTests {
    // "diff text reaches the page as text, never as markup": the row carries it as it is.
    @Test func diffTextIsKeptAsItIs() {
        #expect(layout(view()).rows().map(\.text) == ["package a", "<img src=x onerror=alert(1)>"])
    }

    @Test func aCommentIsDrawnAtItsTracedPositionWithItsState() throws {
        let c = comment("c1", body: "wrap it",
                        anchor: ReviewAnchor(commit: "c", path: "a.go", side: .new, start: 1, end: 1, text: ["return err"]),
                        position: ReviewPosition(path: "a.go", start: 2, end: 2, state: .changed))
        let l = layout(view(comments: [c]))
        #expect(l.rows().map(\.comments) == [[], ["c1"]], "on new line 2, where it was traced, not line 1 where it was left")
        #expect(l.detached.isEmpty)
        let shown = ReviewCommentView(c, replies: [], strings: english)
        #expect(shown.state == english["review_state_changed"])
        #expect(shown.original == "return err", "a changed comment shows the code it was left on")
    }

    @Test func aCommentInPlaceShowsNoStateAndNoOriginal() {
        let shown = ReviewCommentView(comment("c1"), replies: [], strings: english)
        #expect(shown.state == nil)
        #expect(shown.original == nil)
    }

    @Test(arguments: [ReviewPlaceState.fileGone, .unavailable])
    func aCommentWhosePlaceIsUnknownIsListedApartNeverOnALine(state: ReviewPlaceState) {
        let c = comment("c1", anchor: ReviewAnchor(commit: "c", path: "gone.go", side: .new, start: 3, end: 3, text: ["old"]),
                        position: ReviewPosition(path: "gone.go", start: 3, end: 3, state: state))
        let l = layout(view(comments: [c]))
        #expect(l.rows().allSatisfy { $0.comments.isEmpty })
        #expect(l.detached.map(\.id) == ["c1"])
        #expect(ReviewCommentView(c, replies: [], strings: english).original == "old")
    }

    @Test func aDeletedCommentSitsOnItsLine() {
        let c = comment("c1", position: ReviewPosition(path: "a.go", start: 2, end: 2, state: .deleted))
        let l = layout(view(comments: [c]))
        #expect(l.rows()[1].comments == ["c1"])
        #expect(ReviewCommentView(c, replies: [], strings: russian).state == "код под замечанием удалён")
    }

    @Test func anOldSideCommentSitsUnderItsRemovedLineNotASameNumberedNewSideRow() {
        let files = [ReviewFile(oldPath: "a.go", newPath: "a.go", hunks: [
            ReviewHunk(oldStart: 4, oldCount: 2, newStart: 4, newCount: 1, lines: [
                line(" ", 4, 4, "package a"), line("-", 5, 0, "return err"), line("+", 0, 5, "return nil"),
            ]),
        ])]
        let c = comment("c1", anchor: ReviewAnchor(commit: BASE, path: "a.go", side: .old, start: 5, end: 5, text: ["return err"]),
                        position: ReviewPosition(path: "a.go", start: 5, end: 5, state: .inPlace))
        let rows = layout(view(files: files, comments: [c])).rows()
        #expect(rows.map(\.comments) == [[], ["c1"], []])
        #expect(rows[1].old == 5 && rows[1].new == 0)
    }

    @Test func aRangeCommentSitsUnderItsLastLine() {
        let c = comment("c1", position: ReviewPosition(path: "a.go", start: 1, end: 2, state: .inPlace))
        #expect(layout(view(comments: [c])).rows().map(\.comments) == [[], ["c1"]])
    }

    // Threads: every comment on one line, in order — a reply is a comment on
    // the same anchor — and the agent's answers under each.
    @Test func commentsOnOneLineStayTogetherInOrder() {
        let l = layout(view(comments: [sent("c1", 1), comment("c2", round: 0), sent("c3", 2)]))
        #expect(l.rows()[1].comments == ["c1", "c2", "c3"])
        let v = view(replies: [reply("c1"), reply("c2"), reply("c1", text: "again")])
        #expect(v.replies(for: "c1").map(\.text) == ["done", "again"])
    }

    @Test func aCommentNotOnALineShownHereIsListedWithWhereItWas() {
        func gone(_ id: String, _ start: Int, _ end: Int) -> ReviewComment {
            comment(id, anchor: ReviewAnchor(commit: "c", path: "gone.go", side: .new, start: start, end: end, text: ["old"]),
                    position: ReviewPosition(path: "gone.go", start: start, end: end, state: .unavailable))
        }
        let l = layout(view(comments: [gone("c1", 3, 3), gone("c2", 5, 7)]))
        #expect(l.detached.map(\.position.place) == ["gone.go:3", "gone.go:5–7"])
    }

    @Test func aCommentTracedOntoALineTheDiffDoesNotShowIsListedApartAfterTheUnplacedOnes() {
        let far = comment("c1", position: ReviewPosition(path: "a.go", start: 30, end: 30, state: .inPlace))
        let lost = comment("c2", position: ReviewPosition(path: "a.go", start: 3, end: 3, state: .unavailable))
        let l = layout(view(comments: [far, lost]))
        #expect(l.detached.map(\.id) == ["c2", "c1"])
        #expect(l.shows(comment: "c1"))
        #expect(!l.shows(comment: "c9"))
    }

    // "the base line names the working tree it was read from"
    @Test func theBaseLineNamesBaseHeadAndTheWorkingTree() {
        #expect(view(workdir: "/work/tree-7").baseLine(english) == "against origin/master bbbbbbbb → 9ab41d70 · /work/tree-7")
    }

    // "a branch with no commits on its base says so neutrally, not that it was merged"
    @Test func aBranchWithNoCommitsOnItsBaseSaysSo() {
        #expect(view(files: [], head: HEAD, base: HEAD).hasNoCommits)
        #expect(!view().hasNoCommits)
        #expect(!english["review_no_commits"].contains("merged"))
        #expect(!russian["review_no_commits"].contains("влит"))
    }

    // "the commit hint and the empty-branch line are written in both languages"
    @Test func theCommitHintAndTheEmptyBranchLineAreInBothLanguages() {
        #expect(english["review_commit_hint"].contains("commit"))
        #expect(russian["review_commit_hint"].contains("закоммит"))
        #expect(english["review_no_commits"] == "the branch has no commits on top of its base")
        #expect(russian["review_no_commits"] == "в ветке нет коммитов поверх базы")
        #expect(english["review_merged"] == "review_merged", "no such words")
    }
}

@Suite struct ReviewCommentTests {
    @Test func aDraftIsEditedOrDeleted() {
        let shown = ReviewCommentView(comment("c1", round: 0, body: "old text"), replies: [], strings: english)
        #expect(shown.actions == [.edit, .delete])
        #expect(shown.round == "draft")
        #expect(shown.body == "old text")
    }

    // "replying to a sent, unresolved comment adds a comment with its anchor and replyTo"
    @Test func aSentOpenCommentIsResolvedOrAnsweredOnItsOwnAnchor() {
        let c = comment("c1", body: "please fix", anchor: ReviewAnchor(commit: BASE, path: "a.go", side: .new, start: 2, end: 2, text: ["x"]))
        let shown = ReviewCommentView(c, replies: [], strings: english)
        #expect(shown.actions == [.resolve, .reply])
        #expect(shown.round == "round 1")
        #expect(c.anchor.range == ReviewRange(commit: BASE, path: "a.go", side: .new, start: 2, end: 2))
    }

    @Test func aResolvedCommentOffersNoReply() {
        let shown = ReviewCommentView(comment("c1", resolved: true), replies: [], strings: english)
        #expect(shown.actions == [.reopen])
        #expect(shown.resolved)
        #expect(shown.actions.map(\.labelKey) == ["review_reopen"])
    }

    @Test func aReplyIsShownParsedRawOrMarkedAsPossiblyStillBeingWritten() {
        let replies = [
            reply("c1", commit: "4e1d0aa", text: "wrapped it", raw: "## c1\n..."),
            reply("c2", status: "done-ish", text: "", raw: "## c2\nstatus: done-ish\n\n<b>raw</b>", parsed: false),
            reply("c3", text: "half", raw: "## c3", partial: true),
        ]
        let v = view(comments: [sent("c1", 1), sent("c2", 1), sent("c3", 1)], replies: replies)
        let shown = v.comments.map { ReviewCommentView($0, replies: v.replies(for: $0.id), strings: english) }
        #expect(shown[0].replies == [.parsed(status: "fixed", commit: "4e1d0aa", text: "wrapped it", partial: false)])
        #expect(shown[1].replies == [.raw("## c2\nstatus: done-ish\n\n<b>raw</b>", partial: false)], "an unparsed section is shown as it is")
        #expect(shown[2].replies == [.parsed(status: "fixed", commit: "", text: "half", partial: true)])
        #expect(ReviewCommentView(sent("c1", 1), replies: [reply("c1", status: "question")], strings: russian).replies
            == [.parsed(status: "вопрос", commit: "", text: "done", partial: false)])
    }
}

@Suite struct ReviewRoundTests {
    @Test func everyRoundIsListedWithItsTimeHeadAndFailedDeliveryAndAnUnansweredOneSaysSo() {
        let v = view(comments: [sent("c1", 1), sent("c2", 2)], replies: [reply("c1")], rounds: [
            ReviewRound(n: 1, sent: "2026-09-28T10:00:00+03:00", head: ROUND_HEAD),
            ReviewRound(n: 2, sent: "2026-09-28T11:00:00+03:00", head: ROUND_HEAD, delivery: "daemon gone"),
        ])
        let rows = v.roundRows(notifying: [], strings: english)
        #expect(rows.map(\.title) == ["round 1 · 2026-09-28T10:00:00+03:00 · 4e1d0aa9", "round 2 · 2026-09-28T11:00:00+03:00 · 4e1d0aa9"])
        #expect(rows[0].delivery == nil && rows[0].unanswered == nil)
        #expect(rows[1].delivery == "not delivered: daemon gone")
        #expect(rows[1].unanswered == "the agent has not answered round 2 yet")
    }

    @Test func aCompletedCrossReviewNeedsNoOperatorResend() {
        let result = ReviewRound(n: 1, sent: "now", head: "", delivery: "delivered", author: "codex",
                                 authorHandle: "@rev-1", verdict: "comment", summary: "Checked addition.")
        let row = view(rounds: [result]).roundRows(notifying: [], strings: english)[0]
        #expect(row.title.contains("@rev-1"))
        #expect(row.summary == "Checked addition.")
        #expect(row.delivery == nil)
        #expect(row.unanswered == nil)
        #expect(!row.offersNotify)
    }

    @Test func crossReviewForwardingIsManualAndScopedToOneRound() {
        let rounds = ["pending", "delivered", "", "offline"].enumerated().map { index, delivery in
            ReviewRound(n: index + 1, sent: "now", head: "", delivery: delivery,
                        author: "codex", authorHandle: "@rev", verdict: "comment", summary: "Result")
        }
        let review = view(rounds: rounds + [ReviewRound(n: 5, sent: "now", head: HEAD)])
        let rows = review.roundRows(notifying: [2], strings: Strings(language: "ru"))
        #expect(rows[0].forwardLabel == "Передать ведущему")
        #expect(rows[0].delivery == nil && rows[0].notifyEnabled)
        #expect(rows[1].forwardLabel == "Передать ещё раз")
        #expect(rows[1].delivery == nil && !rows[1].notifyEnabled)
        #expect(rows[2].forwardLabel == "Передать ещё раз")
        #expect(rows[2].delivery != nil)
        #expect(rows[3].delivery?.contains("offline") == true && rows[3].notifyEnabled)
        #expect(rows[4].forwardLabel == nil && rows[4].offersNotify)
    }

    @Test func aRoundNotDeliveredOrNotAnsweredOffersAResendAnAnsweredDeliveredOneDoesNot() {
        let v = view(comments: [sent("c1", 1), sent("c2", 2), sent("c3", 3)], replies: [reply("c1"), reply("c2")], rounds: [
            ReviewRound(n: 1, sent: "s", head: ROUND_HEAD),
            ReviewRound(n: 2, sent: "s", head: ROUND_HEAD, delivery: "daemon gone"),
            ReviewRound(n: 3, sent: "s", head: ROUND_HEAD),
        ])
        #expect(v.roundRows(notifying: [], strings: english).map(\.offersNotify) == [false, true, true])
        #expect(english["review_notify_again"] == "send the notification again")
    }

    @Test func aResendIsOneRequestPerPressTheButtonHeldWhileItIsInFlight() {
        var state = ReviewState()
        state.loaded(view(comments: [sent("c1", 1)], rounds: [ReviewRound(n: 1, sent: "s", head: ROUND_HEAD, delivery: "daemon gone")]))
        let got1 = state.beginNotify(1)
        #expect(got1)
        let got2 = state.beginNotify(1)
        #expect(!got2, "a second press while the first is in flight asks nothing")
        #expect(state.review!.roundRows(notifying: state.notifying, strings: english)[0].notifyEnabled == false)
        state.notified(1, .success(ReviewRoundAnswer(round: 1, delivery: "still gone")), strings: english)
        #expect(state.notice == "round 1: not delivered: still gone", "the result is shown")
        let got3 = state.beginNotify(1)
        #expect(got3, "pressable again once answered")
        state.notified(1, .failure(Refusal("offline")), strings: english)
        #expect(state.notice == "not sent: offline")
    }

    @Test func sendIsPressedOnceAndSentOnceAndAFailedDeliveryIsShownNotRetried() {
        var state = ReviewState()
        let got4 = state.beginSend()
        #expect(!got4, "nothing to send before the review is read")
        state.loaded(view(comments: [comment("c1", round: 0)]))
        #expect(state.canSend)
        let got5 = state.beginSend()
        #expect(got5)
        let got6 = state.beginSend()
        #expect(!got6)
        #expect(!state.canSend)
        state.sent(.success(ReviewRoundAnswer(round: 1, delivery: "daemon gone")), strings: english)
        #expect(state.notice == "round 1: not delivered: daemon gone")
        state.loaded(view(comments: [sent("c1", 1)]))
        #expect(!state.canSend, "no drafts left")
        state.loaded(view(comments: [comment("c2", round: 0)]))
        let got7 = state.beginSend()
        #expect(got7)
        state.sent(.success(ReviewRoundAnswer(round: 2)), strings: russian)
        #expect(state.notice == "раунд 2: отдано сессии")
    }
}

@Suite struct ReviewPickTests {
    // "a new comment is anchored to the head the page read"
    @Test func aNewCommentIsAnchoredToTheHeadThePageRead() throws {
        var state = ReviewState()
        let l = layout(view())
        let got8 = state.click(try #require(l.target(new: 2)), shift: false)
        #expect(got8 == ReviewRange(commit: HEAD, path: "a.go", side: .new, start: 2, end: 2))
    }

    @Test func aRemovedLineIsCommentedOnTheBasesOldSide() {
        let file = ReviewFile(oldPath: "o.go", newPath: "n.go", hunks: [])
        #expect(view().target(line("-", 5, 0, "x"), in: file) == ReviewLineTarget(commit: BASE, path: "o.go", side: .old, n: 5))
        #expect(view().target(line(" ", 5, 6, "x"), in: file) == ReviewLineTarget(commit: HEAD, path: "n.go", side: .new, n: 6))
    }

    @Test func shiftClickOnASecondLineAnchorsTheRangeBetweenThemOrdered() {
        var state = ReviewState()
        _ = state.click(newLine(3), shift: false)
        let got9 = state.click(newLine(2), shift: true)
        #expect(got9 == ReviewRange(commit: HEAD, path: "a.go", side: .new, start: 2, end: 3))
    }

    @Test func shiftClickInAnotherFileOrSideIsOneLine() {
        var state = ReviewState()
        _ = state.click(newLine(3), shift: false)
        let got10 = state.click(newLine(5, path: "b.go"), shift: true)
        #expect(got10.start == 5)
        _ = state.click(newLine(3), shift: false)
        let old = ReviewLineTarget(commit: BASE, path: "a.go", side: .old, n: 7)
        let got11 = state.click(old, shift: true)
        #expect(got11 == ReviewRange(commit: BASE, path: "a.go", side: .old, start: 7, end: 7))
    }

    @Test func draggingOverTheLinesBelowPicksTheRangeForAFormUnderTheLastOne() {
        var state = ReviewState()
        state.pressed(newLine(2))
        state.moved(over: newLine(3), buttonHeld: true)
        state.moved(over: newLine(4), buttonHeld: true)
        #expect((1...5).filter { state.marked(newLine($0)) } == [2, 3, 4], "the covered lines are marked while the drag goes on")
        let got12 = state.released()
        #expect(got12 == ReviewRange(commit: HEAD, path: "a.go", side: .new, start: 2, end: 4))
    }

    @Test func aDragUpwardIsOrdered() {
        var state = ReviewState()
        state.pressed(newLine(4))
        state.moved(over: newLine(2), buttonHeld: true)
        let got13 = state.released()
        #expect(got13 == ReviewRange(commit: HEAD, path: "a.go", side: .new, start: 2, end: 4))
    }

    @Test func aDragNeverSpansTwoSidesOrTwoFiles() {
        var state = ReviewState()
        state.pressed(newLine(3))
        state.moved(over: ReviewLineTarget(commit: BASE, path: "a.go", side: .old, n: 2), buttonHeld: true)
        state.moved(over: newLine(1, path: "b.go"), buttonHeld: true)
        state.moved(over: newLine(4), buttonHeld: true)
        state.moved(over: newLine(1, path: "b.go"), buttonHeld: true)
        #expect(!state.marked(newLine(1, path: "b.go")))
        let got14 = state.released()
        #expect(got14 == ReviewRange(commit: HEAD, path: "a.go", side: .new, start: 3, end: 4))
    }

    @Test func aPressAndReleaseOnOneLineLeavesTheFormToTheClick() {
        var state = ReviewState()
        state.pressed(newLine(3))
        let got15 = state.released()
        #expect(got15 == nil)
        #expect(state.picked == nil)
        let got16 = state.released()
        #expect(got16 == nil, "a release with no press is nothing")
    }

    @Test func aDraggedRangeStaysMarkedWhileItsFormIsOpenAndTheMarksGoWithIt() {
        var state = ReviewState()
        state.pressed(newLine(2))
        state.moved(over: newLine(4), buttonHeld: true)
        _ = state.released()
        #expect((1...5).filter { state.marked(newLine($0)) } == [2, 3, 4])
        state.unpick()
        #expect((1...5).filter { state.marked(newLine($0)) } == [])
    }

    @Test func aReleasedDragSetsTheShiftClicksStart() {
        var state = ReviewState()
        state.pressed(newLine(2))
        state.moved(over: newLine(4), buttonHeld: true)
        _ = state.released()
        let got17 = state.click(newLine(6), shift: true)
        #expect(got17 == ReviewRange(commit: HEAD, path: "a.go", side: .new, start: 2, end: 6))
    }

    @Test func aDragReleasedOutsideTheWindowIsForgottenNotTurnedIntoAFormByTheNextRelease() {
        var state = ReviewState()
        state.pressed(newLine(2))
        state.moved(over: newLine(3), buttonHeld: true)
        // Released outside: back over a row, no button is held any more.
        state.moved(over: newLine(4), buttonHeld: false)
        #expect((1...5).filter { state.marked(newLine($0)) } == [])
        let got18 = state.released()
        #expect(got18 == nil)

        state.pressed(newLine(2))
        state.moved(over: newLine(3), buttonHeld: true)
        state.cancelDrag()
        let got19 = state.released()
        #expect(got19 == nil, "leaving the page ends the drag too")
    }
}

@Suite struct ReviewUnsentTests {
    @Test func aFailedAddKeepsTheOperatorsTextAndReopensTheFormOnTheSameLine() {
        var state = ReviewState()
        state.loaded(view())
        let range = ReviewRange(commit: HEAD, path: "a.go", side: .new, start: 2, end: 2)
        state.writeFailed(Refusal("stale revision", status: 409), keeping: .line(range, text: "kept text"), strings: english)
        #expect(state.notice == "not saved: stale revision")
        state.loaded(view())
        let l = state.layout()!
        let got20 = state.reopen(in: l)
        #expect(got20 == .line(newLine(2), range, text: "kept text"))
        let got21 = state.reopen(in: l)
        #expect(got21 == nil, "put back once")
    }

    @Test func aFailedRangeAddReopensWhereItStartedForTheWholeRange() {
        var state = ReviewState()
        let range = ReviewRange(commit: HEAD, path: "a.go", side: .new, start: 1, end: 2)
        state.writeFailed(Refusal("x"), keeping: .line(range, text: "t"), strings: english)
        state.loaded(view())
        let got22 = state.reopen(in: state.layout()!)
        #expect(got22 == .line(newLine(1), range, text: "t"))
    }

    @Test func textTypedOnALineTheAgentCommittedOverMeanwhileIsKeptOnThePage() {
        var state = ReviewState()
        state.loaded(view())
        state.writeFailed(Refusal("stale revision"), keeping: .line(ReviewRange(commit: HEAD, path: "a.go", side: .new, start: 2, end: 2), text: "kept across a new head"), strings: english)
        state.loaded(view(files: [], head: String(repeating: "f", count: 40)))
        let got23 = state.reopen(in: state.layout()!)
        #expect(got23 == .unsent("kept across a new head"))
        #expect(english["review_unsent_text"] == "not saved — your text; the code under it has moved")
    }

    @Test func aFailedEditOrReplyReopensOnItsCommentWhileItIsThere() {
        var state = ReviewState()
        state.writeFailed(Refusal("x"), keeping: .edit(id: "c1", text: "new text"), strings: english)
        state.loaded(view(comments: [comment("c1", round: 0)]))
        let got24 = state.reopen(in: state.layout()!)
        #expect(got24 == .edit(id: "c1", text: "new text"))
        state.writeFailed(Refusal("x"), keeping: .reply(id: "c1", text: "thanks"), strings: english)
        state.loaded(view())
        let got25 = state.reopen(in: state.layout()!)
        #expect(got25 == .unsent("thanks"))
    }

    @Test func aWriteThatWentThroughClearsTheNotice() {
        var state = ReviewState()
        state.writeFailed(Refusal("x"), keeping: nil, strings: english)
        state.wrote()
        #expect(state.notice == "")
        state.loaded(view())
        let got26 = state.reopen(in: state.layout()!)
        #expect(got26 == nil)
    }

    @Test func aFailedReadKeepsTheReviewOnScreen() {
        var state = ReviewState()
        state.loaded(view())
        state.loadFailed(Refusal("gone"), strings: russian)
        #expect(state.notice == "ревью не прочиталось: gone")
        #expect(state.review == view())
    }
}

/// Two hunks with unchanged code between them: new 4...41 is hidden, and the
/// old side runs two lines behind. Three lines of context after the last
/// change: the file goes on below.
private func twoHunks() -> Review {
    view(files: [ReviewFile(oldPath: "a.go", newPath: "a.go", hunks: [
        ReviewHunk(oldStart: 1, oldCount: 1, newStart: 1, newCount: 3, lines: [
            line(" ", 1, 1, "package a"), line("+", 0, 2, "one"), line("+", 0, 3, "two"),
        ]),
        ReviewHunk(oldStart: 40, oldCount: 4, newStart: 42, newCount: 5, lines: [
            line(" ", 40, 42, "end"), line("+", 0, 43, "three"), line(" ", 41, 44, "a"), line(" ", 42, 45, "b"), line(" ", 43, 46, "c"),
        ]),
    ])])
}

/// What GET /api/review/lines answers for from...to of a file of total lines.
private func read(_ offer: ReviewExpandOffer, total: Int = 50) -> ReviewLines {
    ReviewLines(from: offer.from, total: total, lines: offer.from > min(offer.to, total) ? [] : (offer.from...min(offer.to, total)).map { "line \($0)" })
}

@Suite struct ReviewExpandTests {
    @Test func theUnchangedLinesBetweenTwoHunksAreExpandedAPageAtATimeThenWhole() throws {
        var state = ReviewState()
        state.loaded(twoHunks())
        var gap = try #require(state.layout()!.gaps().first)
        #expect(gap.offers.map(\.kind) == [.down, .up, .all], "a gap between hunks opens both ways")
        #expect(gap.offers.last!.label(english) == "show all 38 lines", "the gap says how many lines it hides")
        #expect(gap.offers[0].label(english) == "↓ 20 more lines")

        let up = gap.offers[1]
        #expect((up.from, up.to) == (22, 41))
        state.expanded(path: gap.path, head: HEAD, read(up))
        var rows = state.layout()!.rows()
        let last = try #require(rows.first { $0.new == 41 })
        #expect(last.old == 39, "with the old side's number filled in")
        #expect(last.text == "line 41")

        // 4...21 is left: short enough to be shown in one press.
        gap = try #require(state.layout()!.gaps().first)
        #expect(gap.offers.map(\.kind) == [.all])
        #expect((gap.offers[0].from, gap.offers[0].to) == (4, 21))
        state.expanded(path: gap.path, head: HEAD, read(gap.offers[0]))
        let l = state.layout()!
        #expect(l.rows().first { $0.new == 4 }?.old == 2)
        // The reads said the file has 50 lines, so its end, 47...50, is known too.
        #expect(l.gaps().count == 1, "a gap fully shown is gone")
        #expect(l.gaps()[0].offers.map(\.kind) == [.all])
        #expect((l.gaps()[0].from, l.gaps()[0].to) == (47, 50))
        rows = l.rows()
        let order = rows.map(\.new).filter { $0 != 0 }
        #expect(order == order.sorted(), "the lines are drawn in file order")
    }

    @Test func anExpandedContextLineIsCommentedOnLikeAnyOtherAtHead() throws {
        var state = ReviewState()
        state.loaded(twoHunks())
        state.expanded(path: "a.go", head: HEAD, read(ReviewExpandOffer(kind: .all, from: 4, to: 41, count: 38)))
        let target = try #require(state.layout()!.target(new: 12))
        let got27 = state.click(target, shift: false)
        #expect(got27 == ReviewRange(commit: HEAD, path: "a.go", side: .new, start: 12, end: 12))
        state.wrote()
        state.loaded(twoHunks())
        #expect(state.layout()!.shows(target), "the expanded lines survive the review being read again")
    }

    @Test func aboveTheFirstHunkExpandsUpwardOnlyAndBelowTheLastOneDownwardUntilTheFileEnds() throws {
        let v = view(files: [ReviewFile(oldPath: "a.go", newPath: "a.go", hunks: [
            ReviewHunk(oldStart: 30, oldCount: 3, newStart: 30, newCount: 4, lines: [
                line("+", 0, 30, "mid"), line(" ", 30, 31, "a"), line(" ", 31, 32, "b"), line(" ", 32, 33, "c"),
            ]),
        ])])
        var state = ReviewState()
        state.loaded(v)
        let gaps = state.layout()!.gaps()
        #expect(gaps.count == 2)
        #expect(gaps[0].offers.map(\.kind) == [.up, .all], "nothing is above the top of the file")
        #expect(gaps[1].to == nil)
        #expect(gaps[1].offers.map(\.kind) == [.down], "the end of the file is not known yet")
        let down = gaps[1].offers[0]
        #expect((down.from, down.to) == (34, 53))
        state.expanded(path: "a.go", head: HEAD, read(down, total: 35))
        let l = state.layout()!
        #expect(l.rows().contains { $0.new == 35 })
        #expect(l.gaps().count == 1, "the file's end reached, the lower control is gone")
    }

    @Test func aNewFileAndADeletedFileOfferNoExpansion() {
        let v = view(files: [
            ReviewFile(oldPath: "", newPath: "n.go", hunks: [ReviewHunk(oldStart: 0, oldCount: 0, newStart: 1, newCount: 1, lines: [line("+", 0, 1, "x")])]),
            ReviewFile(oldPath: "d.go", newPath: "", hunks: [ReviewHunk(oldStart: 1, oldCount: 1, newStart: 0, newCount: 0, lines: [line("-", 1, 0, "x")])]),
        ])
        let l = layout(v)
        #expect(l.gaps(0).isEmpty && l.gaps(1).isEmpty)
    }

    @Test func aLastHunkThatReachesTheEndOfTheFileOffersNothingBelowIt() {
        let v = view(files: [ReviewFile(oldPath: "a.go", newPath: "a.go", hunks: [
            ReviewHunk(oldStart: 30, oldCount: 2, newStart: 30, newCount: 3, lines: [
                line(" ", 30, 30, "a"), line("+", 0, 31, "added"), line(" ", 31, 32, "}"),
            ]),
        ])])
        let gaps = layout(v).gaps()
        #expect(gaps.count == 1, "only the lines above the hunk are hidden")
        #expect(gaps[0].offers.map(\.kind) == [.up, .all])
    }

    // "a comment being written survives an expand, on its line": its row is still drawn.
    @Test func aLineWithAFormOpenIsStillDrawnAfterAnExpand() throws {
        var state = ReviewState()
        state.loaded(twoHunks())
        let before = try #require(state.layout()!.target(new: 2))
        state.expanded(path: "a.go", head: HEAD, read(ReviewExpandOffer(kind: .up, from: 22, to: 41, count: 38)))
        #expect(state.layout()!.shows(before))
    }

    @Test func linesReadAtAnOldHeadAreDroppedAndANewHeadForgetsThem() {
        var state = ReviewState()
        state.loaded(twoHunks())
        state.expanded(path: "a.go", head: "0ld", read(ReviewExpandOffer(kind: .all, from: 4, to: 41, count: 38)))
        #expect(state.context.files.isEmpty, "an answer for a head no longer shown")
        state.expanded(path: "a.go", head: HEAD, read(ReviewExpandOffer(kind: .all, from: 4, to: 41, count: 38)))
        #expect(!state.context.files.isEmpty)
        state.loaded(view(files: twoHunks().files, head: String(repeating: "f", count: 40)))
        #expect(state.context.files.isEmpty)
    }

    @Test func aFailedReadSaysSo() {
        var state = ReviewState()
        state.expandFailed(Refusal("no such file"), strings: english)
        #expect(state.notice == "the lines could not be read: no such file")
    }
}

@Suite struct ReviewFontTests {
    @Test func theCodesSizeIsSteppedWithinTheTerminalsRangeAndRememberedApartFromIt() {
        #expect(ReviewFont.key == "fleetdeck-review-font")
        #expect(ReviewFont.defaultSize == 16)
        #expect(ReviewFont.stored(nil) == 16)
        #expect(ReviewFont.controls(16) == ("16 px", true, false, true), "at the default there is nothing to reset")
        var size = ReviewFont.next(from: ReviewFont.next(from: 16, step: 1), step: 1)
        #expect(size == 18)
        #expect(ReviewFont.remembered(size) == 18)
        size = ReviewFont.next(from: size, step: -1)
        #expect(ReviewFont.remembered(size) == 17)
        size = ReviewFont.next(from: size, step: 0)
        #expect(size == 16)
        #expect(ReviewFont.remembered(size) == nil, "the default is forgotten, not written")
        #expect(ReviewFont.stored("99") == TerminalFont.maxSize, "a stored size comes back, clamped")
        #expect(ReviewFont.controls(TerminalFont.maxSize).bigger == false)
        #expect(ReviewFont.controls(TerminalFont.minSize).smaller == false)
        #expect(ReviewFont.next(from: TerminalFont.maxSize, step: 1) == TerminalFont.maxSize)
        #expect(ReviewFont.stored("junk") == 16)
    }

    /// The page's reset said the terminal's 12 px; the review's own is 16.
    @Test func theResetSaysTheReviewsOwnDefault() {
        #expect(ReviewFont.help(Strings(language: "en")).reset == "back to 16 px")
        #expect(ReviewFont.help(Strings(language: "ru")).reset == "вернуть 16 px")
        #expect(!ReviewFont.help(Strings(language: "en")).smaller.isEmpty)
    }
}
