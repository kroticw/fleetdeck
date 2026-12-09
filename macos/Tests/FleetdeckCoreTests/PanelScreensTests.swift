import Foundation
import Testing
@testable import FleetdeckCore

private func page(_ json: String) throws -> OwnPage { try JSONDecoder().decode(OwnPage.self, from: Data(json.utf8)) }
private func notice(_ json: String) throws -> PanelNotice { try JSONDecoder().decode(PanelNotice.self, from: Data(json.utf8)) }

@Test func aTemplateSplitsIntoPhrasesAroundItsValues() {
    let t = Strings(language: "en")
    let got = phrases(t, "own_failed_text", ["url": Phrase("http://x/", code: true), "why": Phrase("boom")])
    #expect(got == [Phrase("The window tried to start the panel at "), Phrase("http://x/", code: true), Phrase(": "), Phrase("boom")])
    // A brace the template does not fill is left as it is.
    #expect(phrases(t, "own_elapsed") == [Phrase("{n} s so far.")])
}

@Test func theStartingScreenCountsOnlyPastItsWait() throws {
    let s = PanelScreen(try page(#"{"state":"starting","url":"http://127.0.0.1:7777/","shownAfterMs":2000,"language":"en"}"#))
    #expect(s.text == "Starting the panel\nNothing answered at http://127.0.0.1:7777/, so the window started the panel itself. This usually takes a fraction of a second.")
    #expect(s.action == nil)
    #expect(s.elapsed(1.9) == nil)
    #expect(s.elapsed(3.4) == "3 s so far.")
    let ru = PanelScreen(try page(#"{"state":"takingOver","url":"u","shownAfterMs":2000,"language":"ru"}"#))
    #expect(ru.heading == [Phrase("Принимаю пульт")])
    #expect(ru.elapsed(2) == "Прошло 2 с.")
}

@Test func theFailedScreenSaysWhyWithTheLogAndOffersARetry() throws {
    let s = PanelScreen(try page(#"{"state":"failed","url":"u","detail":"the panel ended: exit status 1","logTail":"fleetdeck: bad config","logPath":"/tmp/fleetdeck.log","language":"en"}"#))
    #expect(s.heading == [Phrase("The panel did not start")])
    #expect(s.blocks.contains(.pre("fleetdeck: bad config")))
    #expect(s.text.contains("the panel ended: exit status 1"))
    #expect(s.text.contains("The whole log: /tmp/fleetdeck.log"))
    #expect(s.logPath == "/tmp/fleetdeck.log")
    #expect(s.action == .retry && s.actionTitle == "Start again" && s.busyTitle == "Starting…")
    #expect(ScreenAction.retry.message == #"{"action":"retry"}"#)

    let bare = PanelScreen(try page(#"{"state":"failed","url":"u","language":"ru"}"#))
    #expect(bare.text.contains("неизвестно") && bare.blocks.contains(.pre("(лог пуст)")))
    #expect(bare.logPath == nil && bare.actionTitle == "Запустить снова")
}

@Test func theReplacingScreenSaysWhoseOrThatItWasAsked() throws {
    let left = PanelScreen(try page(#"{"state":"replacing","url":"u","detail":"pid 7 of window 6","language":"en"}"#))
    #expect(left.text.contains("left by an earlier window: pid 7 of window 6"))
    let asked = PanelScreen(try page(#"{"state":"replacing","url":"u","detail":"x","asked":true,"language":"en"}"#))
    #expect(asked.text.contains("of another build") && !asked.text.contains("earlier window"))
}

@Test func theUnansweredScreenOffersToAskAgain() throws {
    let failed = PanelScreen(try page(#"{"state":"pageFailed","url":"http://p/?fleet=a","waitedMs":2856,"language":"en"}"#))
    #expect(failed.heading == [Phrase("The panel does not answer")])
    #expect(failed.text.contains("http://p/?fleet=a") && failed.text.contains("2.9 s"))
    #expect(failed.action == .reload && failed.actionTitle == "Ask again")
    // The web content process went with the web view: no such screen.
    let lost = PanelScreen(try page(#"{"state":"processLost","url":"u","language":"ru"}"#))
    #expect(lost.heading == [Phrase("u", code: true)] && lost.action == nil)
}

@Test func theStagedScreenNamesBothBundlesAndOffersNothing() throws {
    let missing = PanelScreen(try page(#"{"state":"staged","url":"/A/.fleetdeck-update/fleetdeck.app","installed":"/A/fleetdeck.app","language":"en"}"#))
    #expect(missing.heading == [Phrase("This is not the installed app")])
    #expect(missing.text.contains("/A/.fleetdeck-update/fleetdeck.app") && missing.text.contains("/A/fleetdeck.app is not found"))
    #expect(missing.action == nil)
    let failed = PanelScreen(try page(#"{"state":"staged","url":"s","installed":"i","detail":"open: exit 1","language":"ru"}"#))
    #expect(failed.text.contains("Открыть установленное приложение i не удалось: open: exit 1"))
}

@Test func theNoticeOffersAReplacementOnlyWithAPid() throws {
    let replaceable = PanelScreen(try notice(#"{"url":"http://127.0.0.1:7777/","panel":"v0.9.0","window":"v1.0.0","executable":"/tmp/fleetdeck","pid":4242,"language":"en"}"#))
    #expect(replaceable.text.contains("Panel: v0.9.0, started from /tmp/fleetdeck. App: v1.0.0."))
    #expect(replaceable.text.contains("or replace it now:"))
    #expect(replaceable.action == .replace(pid: 4242))
    #expect(ScreenAction.replace(pid: 4242).message == #"{"action":"replace","pid":4242}"#)

    let other = PanelScreen(try notice(#"{"url":"u","panel":"dev abc1234","window":"","otherWindow":99,"language":"en"}"#))
    #expect(other.action == nil && other.text.contains("(pid 99)") && other.text.contains("App: unknown."))

    let held = PanelScreen(try notice(#"{"url":"u","panel":"p","window":"w","agentLabel":"dev.fleetdeck.panel","agentHolds":true,"agentProgram":"/x","removeAgent":"launchctl bootout x\nrm '/a'","language":"ru"}"#))
    #expect(held.action == nil && held.blocks.contains(.pre("launchctl bootout x\nrm '/a'")))
    #expect(held.text.contains("Панель держит launch agent dev.fleetdeck.panel"))

    let also = PanelScreen(try notice(#"{"url":"u","panel":"p","window":"w","agentLabel":"dev.fleetdeck.panel","agentProgram":"/old/fleetdeck","removeAgent":"cmd","pid":5,"language":"en"}"#))
    #expect(also.text.contains("it starts /old/fleetdeck before the app") && also.action == .replace(pid: 5))

    let foreign = PanelScreen(try notice(#"{"notAPanel":true,"url":"u","language":"en"}"#))
    #expect(foreign.text == "What answers at u is not a fleetdeck panel.\nThe window does not stop other programs. Free the port, and the window will start its own panel.")
}
