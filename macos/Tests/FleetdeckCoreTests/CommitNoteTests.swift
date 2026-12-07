import Foundation
import Testing
@testable import FleetdeckCore

// --- web/tests/commitnote.test.js ------------------------------------------------------

private let english = Strings(language: "en")

private func commits(_ json: String) throws -> Snapshot {
    try Snapshot.decode(Data(#"{"cards": [], "boardCommits": \#(json)}"#.utf8))
}

private let empty = try! Snapshot.decode(Data(#"{"cards": []}"#.utf8))

@Suite struct CommitNoteTests {
    @Test func nothingIsSaidWhileTheBoardsCommitsKeepUp() throws {
        var note = CommitNote()
        note.update(empty)
        #expect(note.shown(english) == nil)
        note.update(try commits(#"{"queued": 3}"#))
        #expect(note.shown(english) == nil, "commits on their way are no news")
    }

    @Test func failedCommitsAreSaidWithTheirCountAndTheReason() throws {
        var note = CommitNote()
        note.update(try commits(#"{"failed": 2, "error": "git commit timed out after 30s, likely a commit-signing passphrase prompt"}"#))
        #expect(note.shown(english)?.text == "Board writes not committed: 2 — git commit timed out after 30s, likely a commit-signing passphrase prompt")
    }

    @Test func theNoteGoesOnceTheDebtIsPaid() throws {
        var note = CommitNote()
        note.update(try commits(#"{"failed": 1, "error": "no PIN"}"#))
        note.retryStarted()
        #expect(note.retrying)
        note.retryAnswered(nil)
        #expect(!note.retrying)
        note.update(empty)
        #expect(note.shown(english) == nil)
    }

    @Test func aRetryThePanelRefusedSaysWhy() throws {
        var note = CommitNote()
        note.update(try commits(#"{"failed": 1, "error": "no PIN"}"#))
        note.retryStarted()
        note.retryAnswered(Refusal("this panel has no board commit queue"))
        #expect(note.shown(english)?.text.contains("no board commit queue") == true)
        #expect(!note.retrying, "the operator cannot try again")
    }

    @Test func aRefusedRetryGivesWayToTheQueuesNextWord() throws {
        var note = CommitNote()
        note.update(try commits(#"{"failed": 1, "error": "no PIN"}"#))
        note.retryAnswered(Refusal("this panel has no board commit queue"))
        note.update(try commits(#"{"failed": 2, "error": "index.lock held"}"#))
        let text = try #require(note.shown(english)?.text)
        #expect(text.contains("index.lock held"))
        #expect(!text.contains("no board commit queue"))
    }

    @Test func theReasonIsSaidWhole() throws {
        let long = "stage cards/T-177.md: fatal: Unable to create '/b/.git/index.lock': File exists. Another git process seems to be running in this repository, or the lock file may be stale: exit status 128"
        var note = CommitNote()
        note.update(try commits(#"{"failed": 1, "error": "\#(long)"}"#))
        #expect(note.shown(english)?.text.hasSuffix("exit status 128") == true)
    }

    @Test func theCrossClosesItAndTheSameFailureSaidAgainDoesNotBringItBack() throws {
        var note = CommitNote()
        let failure = try commits(#"{"failed": 1, "error": "no PIN"}"#)
        note.update(failure)
        note.close()
        #expect(note.shown(english) == nil)
        note.update(failure)
        note.update(failure)
        #expect(note.shown(english) == nil)
        #expect(english["commits_close"] == "Close")
    }

    @Test func aNewFailureAfterTheCrossIsSaidAgain() throws {
        var note = CommitNote()
        note.update(try commits(#"{"failed": 1, "error": "no PIN"}"#))
        note.close()
        note.update(try commits(#"{"failed": 2, "error": "no PIN"}"#))
        #expect(note.shown(english) != nil)
    }

    @Test func aLeftOverIndexLockComesWithHowToRemoveItByHand() throws {
        var note = CommitNote()
        note.update(try commits(#"{"failed": 1, "error": "no PIN"}"#))
        #expect(note.shown(english)?.lock == nil)
        note.update(try commits(#"{"failed": 1, "error": "stage cards/a.md: fatal: Unable to create '/Users/op/board/.git/index.lock': File exists.\n\nAnother git process seems to be running in this repository"}"#))
        let shown = try #require(note.shown(english))
        #expect(shown.lock == "/Users/op/board/.git/index.lock")
        #expect(shown.command == "rm '/Users/op/board/.git/index.lock'")
    }
}
