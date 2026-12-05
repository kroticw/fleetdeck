import Foundation
import Testing
@testable import FleetdeckCore

// The update control's state machine, ported from web/tests/update.test.js.
// The question about unsent text is not ported: the native panel has no text
// inputs (the operator's decision), so a press always starts the update.

private let t = Strings(language: "en")

private func report(_ step: String, reason: String = "", detail: String = "") -> UpdateReport {
    UpdateReport(step: step, reason: reason, detail: detail)
}

private func shown(_ s: UpdateState, _ now: Int = 0) -> UpdateShown { UpdateShown(s, now: now, strings: t) }

private func fill(_ key: String, _ values: [String: String] = [:]) -> String {
    var text = t[key]
    for (name, value) in values { text = text.replacingOccurrences(of: "{\(name)}", with: value) }
    return text
}

private var running: UpdateState { UpdateState().press(now: 0).state }

@Test func theFirstPressStartsTheUpdateAndChangesTheButtonAtOnce() {
    let (state, start) = UpdateState().press(now: 1000)
    #expect(start)
    #expect(state.phase == .running)
    let s = shown(state, 1000)
    #expect(s.button?.enabled == false, "a running update's button does not take a second press")
    #expect(s.text == fill("update_step_press"))
}

@Test func aPressWhileAnUpdateRunsStartsNothing() {
    let (state, start) = running.press(now: 10)
    #expect(!start)
    #expect(state.phase == .running)
}

@Test func aWaitIsShownWithItsTimeOncePastTwoSeconds() {
    #expect(UpdateState.waitShownAfter == 2000)
    let state = running.progress(report("build", detail: "abc1234def"), now: 10_000)
    #expect(!shown(state, 11_999).text.contains(fill("update_elapsed", ["n": "1"])))
    #expect(shown(state, 12_000).text.hasSuffix(fill("update_elapsed", ["n": "2"])))
    #expect(shown(state, 17_400).text.hasSuffix(fill("update_elapsed", ["n": "7"])))
    #expect(UpdateState.repaintEvery <= 250)
}

@Test func eachStepSaysWhatIsHappeningWithTheBuildShort() {
    var state = running.progress(report("build", detail: "abc1234def5678"), now: 1)
    #expect(shown(state, 1).text.contains("abc1234"))
    #expect(!shown(state, 1).text.contains("abc1234def"))
    state = state.progress(report("handover:swapped", detail: "/x/fleetdeck.app"), now: 2)
    #expect(state.phase == .running)
    #expect(shown(state, 2).text == fill("update_step_swapped"))
}

@Test func theEndsAreSaidAndPressableAgainOnlyWhereThereIsSomethingToDo() {
    let done = running.progress(report("done", detail: "abc1234def"), now: 1)
    #expect(done.phase == .done)
    #expect(shown(done).text == fill("update_done", ["rev": "abc1234"]))
    #expect(!done.press(now: 2).start)

    let current = running.progress(report("current", detail: "abc1234def"), now: 1)
    #expect(shown(current).text == fill("update_current", ["rev": "abc1234"]))
    #expect(shown(current).button == nil, "already up to date, and still a button")

    let busy = running.progress(report("busy"), now: 1)
    #expect(shown(busy).text == fill("update_busy"))

    let failed = running.progress(report("failed", detail: "the source tree has uncommitted edits (a.go)"), now: 1)
    #expect(shown(failed).text == fill("update_failed", ["detail": "the source tree has uncommitted edits (a.go)"]))
    #expect(failed.press(now: 2).start)
}

@Test func withNothingToUpdateToThereIsNothingAtAll() {
    #expect(shown(UpdateState()).isEmpty)
    #expect(UpdateState().progress(report("none"), now: 0) == UpdateState())
    let offered = UpdateState().progress(report("available", detail: "v0.8.0"), now: 0)
    #expect(shown(offered.progress(report("none"), now: 1)).isEmpty)
}

@Test func whatTheWindowFindsDoesNotInterruptAPress() {
    let done = running.progress(report("done", detail: "abc1234"), now: 1)
    for state in [running, done] {
        for r in [report("available", detail: "v0.9.0"), report("none"), report("checking"),
                  report("latest", detail: "v1.0.0"), report("check-failed", reason: "offline", detail: "x")] {
            #expect(state.progress(r, now: 2) == state, "\(r.step) knocked \(state.phase) out of the way")
        }
    }
}

@Test func whatTheWindowFindsDoesNotTakeAFailedPressesWordsAway() {
    let failed = running.progress(report("failed", reason: "offline", detail: "no route"), now: 1)
    let busy = running.progress(report("busy"), now: 1)
    for state in [failed, busy] {
        let words = shown(state, 2).text
        #expect(shown(state, 2).button?.enabled == true, "a failed or refused update keeps its button")
        let withdrawn = state.progress(report("none"), now: 2)
        #expect(shown(withdrawn, 2).text == words)
        #expect(shown(withdrawn, 2).button == nil)
        let offered = withdrawn.progress(report("available", detail: "v0.9.0"), now: 3)
        #expect(shown(offered, 3).text == words)
        #expect(shown(offered, 3).button != nil)
    }
}

@Test func aBuildThatCannotUpdateSaysWhyAndStartsNothing() {
    for reason in ["not-a-bundle", "built-here", "no-version", "no-revision", "staged", "dev"] {
        let state = UpdateState().progress(report("cannot", reason: reason), now: 0)
        #expect(shown(state).button == nil)
        #expect(shown(state).text == t[UpdateShown.reasonKey("update_cannot", reason)], "\(reason) has no sentence")
        #expect(!state.press(now: 0).start)
        #expect(state.press(now: 0).state.phase == .cannot)
    }
    #expect(shown(UpdateState().progress(report("cannot", reason: "nobody-foresaw"), now: 0)).text == t["update_cannot_other"])
}

@Test func aRefusalIsInTheReadersLanguageWithItsParticulars() {
    let state = UpdateState().progress(report("failed", reason: "seal:wrong-team",
                                              detail: "the downloaded app is signed by team ZZZZZZZZZZ"), now: 0)
    let s = shown(state)
    #expect(s.text.hasPrefix(t["update_reason_seal_wrong_team"]))
    #expect(s.text.contains("ZZZZZZZZZZ"))
    #expect(s.problem)
    for reason in ["offline", "no-releases", "no-room", "other", "seal:broken", "seal:not-developer-id", "seal:wrong-team",
                   "seal:no-hardened-runtime", "seal:no-timestamp", "seal:not-notarized"] {
        let key = UpdateShown.reasonKey("update_reason", reason)
        #expect(t[key] != key, "\(reason) has no sentence of its own")
    }
    let unknown = shown(UpdateState().progress(report("failed", detail: "something went wrong"), now: 0))
    #expect(unknown.text.contains("something went wrong"))
    #expect(unknown.problem)
}

@Test func downloadingAndCheckingAreSteps() {
    #expect(shown(UpdateState().progress(report("download", detail: "v0.4.0"), now: 0)).text == fill("update_step_download", ["version": "v0.4.0"]))
    #expect(shown(UpdateState().progress(report("verify", detail: "v0.4.0"), now: 0)).text == fill("update_step_verify"))
}

@Test func aVersionFoundIsShownWithAButtonThatInstallsIt() {
    let state = UpdateState().progress(report("available", detail: "v0.4.0"), now: 0)
    #expect(shown(state).text == fill("update_available", ["version": "v0.4.0"]))
    #expect(shown(state).button?.enabled == true)
    #expect(state.press(now: 1).start)
    #expect(state.press(now: 1).state.phase == .running)
}

@Test func checkingIsSaidAtOnceWithNoButtonAndItsWaitAfterTwoSeconds() {
    let state = UpdateState().progress(report("checking"), now: 1000)
    #expect(state.phase == .checking)
    #expect(shown(state, 1000).text == fill("update_checking"))
    #expect(shown(state, 1000).button == nil)
    #expect(shown(state, 3500).text.hasSuffix(fill("update_elapsed", ["n": "2"])))
}

@Test func nothingNewerGoesAfterTenSeconds() {
    #expect(UpdateState.checkShown == 10_000)
    let latest = UpdateState().progress(report("checking"), now: 0).progress(report("latest", detail: "v1.0.0"), now: 500)
    #expect(shown(latest, 500).text == fill("update_latest", ["version": "v1.0.0"]))
    #expect(latest.settle(now: 500 + UpdateState.checkShown - 1) == latest)
    #expect(latest.settle(now: 500 + UpdateState.checkShown).phase == .idle)
    let found = UpdateState().progress(report("checking"), now: 0).progress(report("available", detail: "v1.1.0"), now: 1)
    #expect(found.settle(now: 60 * UpdateState.checkShown) == found)
}

@Test func aCheckWithNoAnswerSaysWhyAndKeepsAnOffer() {
    let failed = UpdateState().progress(report("checking"), now: 0)
        .progress(report("check-failed", reason: "offline", detail: "dial tcp: no route to host"), now: 1)
    #expect(shown(failed, 1).text == fill("update_check_failed_because", ["why": t["update_check_reason_offline"], "detail": "dial tcp: no route to host"]))
    #expect(shown(failed, 1).problem)
    #expect(failed.settle(now: 1 + UpdateState.checkShown).phase == .idle)
    #expect(shown(UpdateState().progress(report("check-failed", reason: "other", detail: "odd"), now: 0)).text
        == fill("update_check_failed", ["detail": "odd"]))

    let kept = UpdateState().progress(report("available", detail: "v1.1.0"), now: 0)
        .progress(report("checking"), now: 1).progress(report("check-failed", reason: "offline", detail: "x"), now: 2)
    #expect(shown(kept, 2).button != nil)
    #expect(kept.press(now: 3).start)
    let after = kept.settle(now: 2 + UpdateState.checkShown)
    #expect(after.phase == .available && after.detail == "v1.1.0")
}

@Test func timePassingRepaintsOnlyAWaitOrAnAnswer() {
    #expect(!UpdateState().needsRepaint)
    #expect(!UpdateState().progress(report("available", detail: "v1"), now: 0).needsRepaint)
    #expect(running.needsRepaint)
    #expect(UpdateState().progress(report("checking"), now: 0).needsRepaint)
    #expect(UpdateState().progress(report("latest", detail: "v1"), now: 0).needsRepaint)
    #expect(UpdateState().progress(report("check-failed", reason: "offline", detail: "x"), now: 0).needsRepaint)
}

@Test func everyStandStateHasAReportAndOnlyThose() {
    #expect(UpdateReport.stand.keys.sorted() == ["check-available", "check-checking", "check-failed", "check-latest"])
    let phase = { (name: String) in UpdateState().progress(UpdateReport.stand[name]!, now: 0).phase }
    #expect(phase("check-checking") == .checking)
    #expect(phase("check-latest") == .latest)
    #expect(phase("check-failed") == .checkFailed)
    #expect(phase("check-available") == .available)
    #expect(UpdateReport.stand(opened: "session,check-latest") == UpdateReport.stand["check-latest"])
    #expect(UpdateReport.stand(opened: "session") == nil)
    #expect(shown(UpdateState().progress(UpdateReport.stand["check-failed"]!, now: 0)).text.contains("no such host"))
}

@Test func thePanelShowsOverATerminalWithRoomAndNotForAnOffer() {
    let checking = UpdateState().progress(report("checking"), now: 0)
    #expect(UpdateShown.panelShown(checking, shown: shown(checking), columnWidth: 313, terminalHeight: 500))
    #expect(!UpdateShown.panelShown(checking, shown: shown(checking), columnWidth: 48, terminalHeight: 500), "a folded column")
    #expect(!UpdateShown.panelShown(checking, shown: shown(checking), columnWidth: 313, terminalHeight: nil), "no terminal")
    #expect(!UpdateShown.panelShown(checking, shown: shown(checking), columnWidth: 313, terminalHeight: 0))
    let offered = UpdateState().progress(report("available", detail: "v1"), now: 0)
    #expect(!UpdateShown.panelShown(offered, shown: shown(offered), columnWidth: 313, terminalHeight: 500), "the bar offers it")
    #expect(!UpdateShown.panelShown(UpdateState(), shown: shown(UpdateState()), columnWidth: 313, terminalHeight: 500))
}

@Test func aReportReadsWhatTheWindowSends() throws {
    let r = try JSONDecoder().decode(UpdateReport.self, from: Data(#"{"step":"failed","reason":"offline"}"#.utf8))
    #expect(r == UpdateReport(step: "failed", reason: "offline", detail: ""))
}
