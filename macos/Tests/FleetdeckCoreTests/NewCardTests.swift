import Foundation
import Synchronization
import Testing
@testable import FleetdeckCore

// --- web/tests/newcard.test.js ---------------------------------------------------------

private let english = Strings(language: "en")
private let russian = Strings(language: "ru")

private func blankSnap(_ json: String = "{}") -> Snapshot { try! Snapshot.decode(Data(json.utf8)) }

private func opened(_ snap: Snapshot = blankSnap()) -> NewCardForm {
    var form = NewCardForm()
    form.open(snap)
    return form
}

@Suite struct NewCardTests {
    @Test func antigravityRemovedDuringSubmissionNeedsAVisibleChoice() throws {
        for current in [blankSnap(), blankSnap(#"{"codexEnabled":true,"defaultExecutor":"codex"}"#)] {
            var form = opened(blankSnap(#"{"antigravityEnabled":true}"#))
            form.title = "Keep this draft"
            form.executor = "antigravity"
            let first = form.submit(english)
            let sent = try #require(first)
            form.failed(sent, Refusal("refused"), snap: current, english)
            #expect(form.executorOffered)
            #expect(form.executor.isEmpty)
            #expect(!form.executors.contains("antigravity"))
            #expect(form.submit(english) == nil)
            #expect(form.title == "Keep this draft")
            form.executor = "claude"
            #expect(form.submit(english)?.executor == "claude")
        }
    }

    @Test func antigravityRequiresOptIn() {
        #expect(!opened().executors.contains("antigravity"))
        var form = opened(blankSnap(#"{"antigravityEnabled":true}"#))
        #expect(form.executors.contains("antigravity"))
        form.title = "Test"
        form.executor = "antigravity"
        #expect(form.submit(english)?.executor == "antigravity")
    }

    @Test func theFormIsClosedUntilOpened() {
        #expect(!NewCardForm().isOpen)
        #expect(opened().isOpen)
    }

    @Test func theFormOffersExactlyTheBoardsFourZonesInWords() {
        #expect(newCardZones == ["urgent", "unplanned", "planned", "niceToHave"])
        for zone in newCardZones {
            #expect(english["zone_\(zone)"] != "zone_\(zone)" && english["zone_\(zone)"] != zone)
        }
        #expect(russian["new_card_zone"] == "Срочность")
    }

    @Test func choosingAZoneSendsItsIdentifier() {
        var form = opened()
        form.zone = "niceToHave"
        form.title = "Later"
        #expect(form.submit(english)?.zone == "niceToHave")
    }

    @Test func createSendsTheTrimmedTitleAndTheChosenZoneThenCloses() throws {
        var form = opened()
        form.title = "  Fix the header  "
        form.zone = "urgent"
        let submitted = form.submit(english); let sent = try #require(submitted)
        #expect(sent.title == "Fix the header" && sent.zone == "urgent" && sent.repo == "" && sent.description == "")
        #expect(!form.isOpen)
        #expect(form.title == "", "the next card starts from an empty title")
        form.created(CreatedCard(path: "/b/cards/x.md", committed: true), english)
        #expect(form.note == nil, "a committed card has nothing missing to report")
    }

    @Test func theRepoIsSentTrimmedAndKeptForTheNextCard() {
        var form = opened()
        form.title = "With a repo"
        form.repo = "  src/fleetdeck "
        #expect(form.submit(english)?.repo == "src/fleetdeck")
        form.open(blankSnap())
        #expect(form.repo == "src/fleetdeck")
    }

    @Test func anEmptyTitleSendsNothingAndSaysWhy() {
        var form = opened()
        form.title = "   "
        #expect(form.submit(english) == nil)
        #expect(form.isOpen)
        #expect(form.error == english["new_card_title_required"])
    }

    @Test func aRefusalKeepsTheFormOpenWithTheTitleAndTheServersWords() throws {
        var form = opened()
        form.title = "Kept"
        let submitted = form.submit(english); let sent = try #require(submitted)
        form.failed(sent, Refusal(#"invalid card: unknown zone "someday""#), snap: blankSnap(), english)
        #expect(form.isOpen)
        #expect(form.title == "Kept")
        #expect(form.error.contains("unknown zone"))
    }

    @Test func theDescriptionIsTheTaskAndNeverTheRepo() {
        var form = opened()
        form.title = "анализ дискового пространства"
        form.description = "диск забит под завязку, нужно провести анализ, чем"
        let sent = form.submit(english)
        #expect(sent?.description == "диск забит под завязку, нужно провести анализ, чем")
        #expect(sent?.repo == "")
    }

    @Test func aRepoThatIsNoFolderIsRefusedInThePagesWordsAndWhatWasTypedStays() throws {
        var form = opened()
        form.title = "анализ дискового пространства"
        form.repo = "диск забит под завязку, нужно провести анализ, чем"
        let submitted = form.submit(russian); let sent = try #require(submitted)
        form.failed(sent, Refusal("repo /Users/x/диск забит: stat: no such file or directory", code: "repo_not_a_directory"),
                    snap: blankSnap(), russian)
        #expect(form.isOpen)
        #expect(form.error == "repo: \(russian["card_refused_repo_not_a_directory"])")
        #expect(form.repo == "диск забит под завязку, нужно провести анализ, чем")
        #expect(form.title == "анализ дискового пространства")
    }

    @Test func aCardCreatedWithoutItsCommitSaysTheCommitIsMissing() {
        var form = opened()
        form.title = "Uncommitted"
        _ = form.submit(english)
        form.created(CreatedCard(path: "/b/cards/x.md", committed: false, reason: "the commit timed out"), english)
        #expect(!form.isOpen)
        #expect(form.note == "\(english["new_card_not_committed"]): the commit timed out")
        form.dismissNote()
        #expect(form.note == nil, "the note goes when the operator has read it")
    }

    @Test func aSecondPressAfterTheFirstSendsNothing() {
        var form = opened()
        form.title = "Once"
        #expect(form.submit(english) != nil)
        #expect(form.submit(english) == nil, "the form is empty and closed after the first")
    }

    @Test func closingTheFormSendsNothing() {
        var form = opened()
        form.title = "x"
        form.close()
        #expect(!form.isOpen)
    }

    @Test func theCapsulesSecondPressClosesTheForm() {
        var form = NewCardForm()
        form.toggle(blankSnap())
        #expect(form.isOpen)
        form.toggle(blankSnap())
        #expect(!form.isOpen)
    }

    @Test func theDescriptionIsSentTrimmedAndClearedWithTheTitle() {
        var form = opened()
        form.title = "With a description"
        form.description = "  what to do\nand why  "
        #expect(form.submit(english)?.description == "what to do\nand why")
        form.open(blankSnap())
        #expect(form.description == "")
    }

    @Test func theRepoFieldSuggestsTheBoardsRepositoriesLatestFirst() {
        let snap = blankSnap(#"{"cards": [{"repo": "src/old", "created": "2026-09-01"}, {"repo": "src/fleetdeck", "created": "2026-09-30"}, {"repo": "", "created": "2026-09-29"}, {"repo": "src/old", "created": "2026-09-20"}, {"repo": "src/mid", "created": "2026-09-10"}]}"#)
        var form = opened(snap)
        #expect(form.repos == ["src/fleetdeck", "src/old", "src/mid"])
        form.toggle(snap)
        form.open(blankSnap(#"{"cards": [{"repo": "src/new", "created": "2026-09-30"}]}"#))
        #expect(form.repos == ["src/new"])
    }

    @Test func chooseFillsTheRepoWithTheFoldersPathAndCreatesNothing() {
        var form = opened()
        form.pickStarted()
        #expect(form.picking, "one dialog at a time")
        form.picked("src/picked")
        #expect(form.repo == "src/picked")
        #expect(!form.picking)
        #expect(form.isOpen)
        #expect(english["new_card_pick_prompt"] == "Choose the card's repository")
    }

    @Test func aCancelledDialogKeepsTheRepoThatWasThere() {
        var form = opened()
        form.repo = "src/kept"
        form.pickStarted()
        form.picked("")
        #expect(form.repo == "src/kept")
        #expect(form.error == "")
        #expect(!form.showsTrustHint)
    }

    @Test func aChosenFolderComesWithTheHintToStartAnAgentThereFirst() {
        var form = opened()
        #expect(!form.showsTrustHint)
        form.picked("src/picked")
        #expect(form.showsTrustHint)
        form.toggle(blankSnap())
        form.toggle(blankSnap())
        #expect(!form.showsTrustHint, "the next opening starts without it")
    }

    @Test func attachedFilesAreSentAndTheNextCardStartsWithoutThem() {
        var form = opened()
        form.title = "With a screenshot"
        form.attach([CardAttachment(name: "image.png", data: Data("png".utf8))])
        #expect(form.submit(english)?.attachments == [CardAttachment(name: "image.png", data: Data("png".utf8))])
        form.open(blankSnap())
        #expect(form.attachments.isEmpty)
    }

    @Test func aChipsCrossTakesOneFileOff() {
        var form = opened()
        form.attach([CardAttachment(name: "spec.pdf", data: Data("pdf".utf8))])
        form.attach([CardAttachment(name: "notes.txt", data: Data("txt".utf8))])
        form.detach(at: 0)
        form.detach(at: 7)
        #expect(form.attachments.map(\.name) == ["notes.txt"])
    }

    @Test func aRefusedDialogSaysWhyInTheForm() {
        var form = opened()
        form.pickStarted()
        form.pickFailed(Refusal("this panel is not wired to a folder dialog: it is macOS only"))
        #expect(form.error.contains("macOS only"))
        #expect(!form.picking)
    }

    @Test func theNextCardCanBeStartedWhileOneIsOnItsWay() {
        var form = opened()
        form.title = "First"
        _ = form.submit(english)
        form.open(blankSnap())
        #expect(form.title == "", "the card on its way is still in the form")
    }

    @Test func aRefusedCardComesBackAsItWas() throws {
        var form = opened()
        form.title = "Kept"
        form.description = "the task"
        form.attach([CardAttachment(name: "a.png", data: Data())])
        let submitted = form.submit(english); let sent = try #require(submitted)
        form.failed(sent, Refusal(#"invalid card: unknown zone "someday""#), snap: blankSnap(), english)
        #expect(form.isOpen)
        #expect(form.title == "Kept" && form.description == "the task" && form.attachments.map(\.name) == ["a.png"])
        #expect(form.error.contains("unknown zone"))
    }

    @Test func aCardWithItsCommitQueuedSaysNothingAboutAMissingCommit() {
        var form = opened()
        form.created(CreatedCard(path: "/b/cards/x.md", committed: false, queued: true), english)
        #expect(form.note == nil)
    }

    @Test func participantResultsSurviveSnapshotReload() {
        let snap = blankSnap(#"{"teams":{"card":{"allowed":["junie"],"jobs":[{"id":"j","owner":"a","provider":"junie","task":"review","state":"completed","result":"checked","worktree":"/tree","session":"s","base":"base"}]}}}"#)
        #expect(snap.teams["card"]?.allowed == ["junie"])
        #expect(snap.teams["card"]?.jobs?.first?.result == "checked")
    }

    @Test func failedLaunchAndFailedRunningSessionHaveDifferentActions() throws {
        let raw = #"{"teams":{"card":{"jobs":[{"id":"a","owner":"o","provider":"junie","task":"a","state":"failed","result":"a Git checkout is required for helpers","worktree":"","session":"","base":""},{"id":"b","owner":"o","provider":"junie","task":"b","state":"failed","result":"oops","worktree":"path","session":"s","base":""}]}}}"#
        let jobs = try #require(blankSnap(raw).teams["card"]?.jobs)
        #expect(jobs[0].canRetry && !jobs[0].hasTerminal)
        #expect(jobs[1].hasTerminal && !jobs[1].canRetry)
    }

    @Test func junieLiteIsAnIndependentWorkerChoice() {
        var form = opened(blankSnap(#"{"junieEnabled":true}"#))
        #expect(form.executorOffered)
        #expect(form.executors == ["claude", "junie"])
        form.executor = "junie"
        form.title = "Task"
        #expect(form.submit(english)?.executor == "junie")
    }

    @Test func withoutCodexThereIsNoExecutorChoiceAndNoneIsSent() {
        var form = opened()
        #expect(!form.executorOffered)
        form.title = "Task"
        #expect(form.submit(english)?.executor == "")
    }

    @Test func withCodexTheExecutorDefaultsFromTheConfigurationAndSurvivesARefusal() throws {
        let snap = blankSnap(#"{"codexEnabled": true, "defaultExecutor": "codex"}"#)
        var form = opened(snap)
        #expect(form.executorOffered)
        #expect(form.executor == "codex")
        #expect(newCardExecutors == ["claude", "codex"])
        form.title = "Task"
        let submitted = form.submit(english); let sent = try #require(submitted)
        #expect(sent.executor == "codex")
        form.failed(sent, Refusal("refused"), snap: snap, english)
        #expect(form.executor == "codex")
        form.executor = "claude"
        #expect(form.submit(english)?.executor == "claude")
    }

    @Test func aDefaultOfCodexWithoutCodexIsClaude() {
        #expect(opened(blankSnap(#"{"defaultExecutor": "codex"}"#)).executor == "claude")
    }

    // "a card created while one is on its way is sent once that one has answered"
    @Test func cardsAreSentOneAtATime() async {
        let log = Mutex<[String]>([])
        let queue = CardQueue()
        let (first, release) = AsyncStream<Void>.makeStream()
        await queue.enqueue {
            log.withLock { $0.append("first begins") }
            for await _ in first {}
            log.withLock { $0.append("first answered") }
        }
        await queue.enqueue { log.withLock { $0.append("second begins") } }
        try? await Task.sleep(for: .milliseconds(50))
        #expect(log.withLock { $0 } == ["first begins"], "two commits on the board at once")
        release.finish()
        for _ in 0..<100 where log.withLock({ $0.count }) < 3 { try? await Task.sleep(for: .milliseconds(10)) }
        #expect(log.withLock { $0 } == ["first begins", "first answered", "second begins"])
    }
}
