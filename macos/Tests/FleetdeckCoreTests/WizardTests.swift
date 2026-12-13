import Foundation
import Testing
@testable import FleetdeckCore

private func wizardSnap(_ json: String) throws -> Snapshot { try Snapshot.decode(Data(json.utf8)) }

@Suite struct WizardTests {
    // The fleet "work": its orchestrator is a, one session of another fleet's,
    // one unclaimed and waiting, one going away.
    let snap = #"""
    {"fleet":"work","fleets":["work","home"],"orchestratorSession":"a","sessions":[
      {"short":"a","label":"lead","fleets":["work"],"cwd":"/w","state":"working","context":{"tokens":50000,"window":200000},"detail":"reading cards"},
      {"short":"b","name":"other","fleets":["home"],"state":"idle"},
      {"short":"c","cwd":"/c","state":"waiting","needs":"Proceed?"},
      {"short":"d","fleets":["work"],"dying":true}
    ]}
    """#

    @Test func theFormAsksForAFolderAndAChosenOneGetsTheWorkspaceInside() {
        #expect(SetupForm(path: "  ").refusal == "setup_path_required")
        #expect(SetupForm(path: " ~/w ").refusal == nil)
        #expect(SetupForm(path: " ~/w ").body == ["path": "~/w"])
        var form = SetupForm(path: "typed")
        form.chose("/Users/me/Projects/")
        #expect(form.path == "/Users/me/Projects/fleetdeck")
        form.chose("")
        #expect(form.path == "/Users/me/Projects/fleetdeck")
    }

    @Test func theHandoverAsksUntilThePanelAnswersAndGivesUpAfterItsTries() async {
        var asked = 0, paused = 0
        let took = await Handover.wait(tries: 5, answers: { asked += 1; return asked == 3 }, pause: { paused += 1 })
        #expect(took && asked == 3 && paused == 2)
        asked = 0
        paused = 0
        let never = await Handover.wait(tries: 4, answers: { asked += 1; return false }, pause: { paused += 1 })
        #expect(!never && asked == 4 && paused == 4)
        #expect(Handover.tries == 50 && Handover.pause == .milliseconds(200))
    }

    @Test func theListIsTheFleetsLivingSessionsWithTheirState() throws {
        let t = Strings(language: "en")
        let rows = wizardRows(try wizardSnap(snap), fleet: "work", t)
        #expect(rows.map(\.short) == ["a", "c"])
        #expect(rows[0] == WizardSession(short: "a", name: "lead", current: true, meta: "/w · working · context 25% full",
                                         doing: "reading cards", waiting: false))
        #expect(rows[1].doing == "waiting for your answer: Proceed?" && rows[1].waiting && !rows[1].current)
        #expect(rows[1].name == "c" && rows[1].meta == "/c · waiting")
        // Another fleet's wizard sees its own and the unclaimed.
        #expect(wizardRows(try wizardSnap(snap), fleet: "home", t).map(\.short) == ["b", "c"])
    }

    @Test func theNoteOverTheListSaysWhyItIsEmpty() throws {
        let t = Strings(language: "en")
        #expect(wizardListNote(try wizardSnap(snap), fleet: "work", t) == "")
        #expect(wizardListNote(try wizardSnap(#"{"sessions":[]}"#), fleet: "", t) == "No sessions are running.")
        #expect(wizardListNote(nil, fleet: "", t) == "No sessions are running.")
        #expect(wizardListNote(try wizardSnap(#"{"daemonError":"no socket"}"#), fleet: "", Strings(language: "ru"))
            == "Список сессий недоступен: no socket")
    }

    @Test func theWarningComesWithAChosenSessionAndNamesTheOrchestratorItReplaces() throws {
        let t = Strings(language: "en")
        let s = try wizardSnap(snap)
        #expect(wizardWarning(s, fleet: "work", chosen: "", t) == nil)
        #expect(wizardWarning(s, fleet: "work", chosen: "b", t) == nil)
        let replaces = try #require(wizardWarning(s, fleet: "work", chosen: "c", t))
        #expect(replaces.lead.hasPrefix("«c» has a history") && replaces.lead.contains("right now: waiting for your answer: Proceed?"))
        // No context reported: no line for it.
        #expect(replaces.items.count == 4)
        #expect(replaces.note.hasPrefix("«lead» is the orchestrator now."))
        #expect(replaces.button == "Add the message to «c»")
        let again = try #require(wizardWarning(s, fleet: "work", chosen: "a", t))
        #expect(again.items.contains("its context is 25% full now;"))
        #expect(again.note.hasPrefix("This session is the orchestrator already."))
        let none = try #require(wizardWarning(try wizardSnap(#"{"sessions":[{"short":"x"}]}"#), fleet: "", chosen: "x", t))
        #expect(none.note.isEmpty && none.lead.contains("right now: the daemon does not say what it is doing"))
    }

    @Test func thePreviewFillsTheNewSessionSentence() throws {
        let p = try JSONDecoder().decode(OrchestratorPreview.self, from: Data(#"{"message":"m","path":"/b/o.md","brief":"b","name":"orc","workspace":"/w","canStart":true}"#.utf8))
        #expect(p == OrchestratorPreview(message: "m", path: "/b/o.md", brief: "b", name: "orc", workspace: "/w", canStart: true))
        #expect(p.newText(Strings(language: "en")).hasPrefix("fleetdeck starts a background session named «orc» in /w."))
        // A field the panel leaves out is empty, and no start offered.
        #expect(try JSONDecoder().decode(OrchestratorPreview.self, from: Data("{}".utf8)) == OrchestratorPreview())
    }

    @Test func theAppointmentsBodiesAndVerdicts() throws {
        let new = try JSONSerialization.data(withJSONObject: Appointment.new.body(lang: "ru"), options: [.sortedKeys])
        #expect(String(decoding: new, as: UTF8.self) == #"{"lang":"ru","new":true}"#)
        #expect(Appointment.session("a").body(lang: "en") as? [String: String] == ["session": "a", "lang": "en"])
        #expect(appointedKey(true) == "wizard_done" && appointedKey(false) == "wizard_failed")
        #expect(langCode(Strings(language: "ru")) == "ru" && langCode(Strings(language: "en")) == "en")
    }

    @Test func thePageNamesItsFleetsEndpoints() {
        #expect(WizardPage(url: "http://127.0.0.1:7777/setup.html?fleet=a%20b", fleet: "a b").endpoints
            == PanelEndpoints(page: "http://127.0.0.1:7777/?fleet=a%20b"))
        #expect(WizardPage(url: "http://127.0.0.1:7777/").endpoints?.fleet == nil)
        #expect(WizardPage(url: "not an address").endpoints == nil)
    }

    @Test func everyKeyTheWizardSaysHasWordsInBothLanguages() {
        let keys = ["setup_title", "setup_intro", "setup_board", "setup_docs", "setup_outside", "setup_path", "setup_choose",
                    "setup_choose_message", "setup_create", "setup_path_required", "setup_skipped", "setup_opening",
                    "setup_failed", "setup_no_handover", "wizard_setup_done", "wizard_title", "wizard_intro", "wizard_message",
                    "wizard_brief", "wizard_brief_show", "wizard_new_title", "wizard_new_button", "wizard_new_unavailable",
                    "wizard_existing_title", "wizard_existing_text", "wizard_current", "wizard_skip", "wizard_rerun_hint",
                    "wizard_working", "wizard_starting", "wizard_done", "wizard_failed", "wizard_open"]
        for key in keys {
            #expect(Strings(language: "en")[key] != key, "\(key) has no English")
            #expect(Strings(language: "ru")[key] != Strings(language: "en")[key], "\(key) has no Russian")
        }
    }
}

// The routes share the API suite's one stub, so they take turns with it.
extension PanelAPITests {
    @Test func theSetupStateIsTheFolderTheSetupSurfaceProposesOrAPanelSetUp() async {
        answer(200, #"{"default":"/Users/me/fleetdeck"}"#)
        #expect(await client.setupState() == .folder(proposed: "/Users/me/fleetdeck"))
        #expect(seen.last?.url == "http://127.0.0.1:7777/api/setup" && seen.last?.method == "GET")
        answer(404, #"{"error":"not found"}"#)
        #expect(await client.setupState() == .configured)
        StubProtocol.state.withLock { $0.failure = .cannotConnectToHost }
        #expect(await client.setupState() == .folder(proposed: ""))
    }

    @Test func theSetupIsAPostOfThePathAnsweredWithItsSteps() async throws {
        answer(200, #"{"ok":true,"steps":[{"name":"board","note":"made"},{"name":"statusline","error":"yours kept"}]}"#)
        let made = try await client.runSetup(SetupForm(path: " /w "))
        #expect(made.ok && made.steps.map(\.name) == ["board", "statusline"] && made.steps[1].refused)
        #expect(seen.last?.method == "POST" && seen.last?.url == "http://127.0.0.1:7777/api/setup")
        #expect(seen.last?.body == ["path": "/w"] && seen.last?.contentType == "application/json")
        answer(400, #"{"error":"the folder is not empty"}"#)
        await #expect(throws: Refusal("the folder is not empty", status: 400)) { try await client.runSetup(SetupForm(path: "/w")) }
    }

    @Test func thePanelAnswersOnlyWithASnapshot() async {
        answer(503, #"{"error":"this panel is not set up yet"}"#)
        #expect(await client.panelAnswers() == false)
        answer(200, "{}")
        #expect(await client.panelAnswers())
        #expect(seen.last?.url == "http://127.0.0.1:7777/api/snapshot")
    }

    @Test func thePreviewAndTheAppointmentAreTheFleets() async throws {
        answer(200, #"{"message":"read it","canStart":false}"#)
        let p = try await client.orchestratorPreview(lang: "ru")
        #expect(p.message == "read it" && !p.canStart)
        #expect(seen.last?.url == "http://127.0.0.1:7777/api/orchestrator?lang=ru&fleet=work%20one")
        answer(200, #"{"ok":false,"steps":[{"name":"send","error":"busy"}]}"#)
        let made = try await client.appoint(.session("a"), lang: "en")
        #expect(!made.ok && made.steps == [FleetStep(name: "send", error: "busy")])
        #expect(seen.last?.method == "POST" && seen.last?.url == "http://127.0.0.1:7777/api/orchestrator?fleet=work%20one")
        #expect(seen.last?.body == ["session": "a", "lang": "en"])
        answer(409, #"{"error":"an appointment is under way"}"#)
        await #expect(throws: Refusal("an appointment is under way", status: 409)) { try await client.appoint(.new, lang: "en") }
    }
}

@Test func codexWizardRoutesNewSession() {
    #expect(Appointment.codex.body(lang: "en")["executor"] as? String == "codex")
}

@Test func transferOffersOnlyFreeIdleCandidates() throws {
    let snap = try wizardSnap(#"{"sessions":[{"short":"a","state":"working"},{"short":"b","state":"idle","needs":"Approve?"},{"short":"c","state":"idle"},{"short":"d","state":"idle","cardPath":"/task"}]}"#)
    #expect(snap.sessions.filter { canAppoint($0, in: snap) }.map(\.short) == ["c"])
}

@Test func claudeOutageLeavesCodexChoicesUsable() throws {
    let snap = try wizardSnap(#"{"daemonError":"lstat /private/stand.sock","codexEnabled":true,"sessions":[{"short":"codex:abc","state":"idle","lifecycle":"live"}]}"#)
    let t = Strings(language: "ru")
    let note = wizardListNote(snap, fleet: "obsidian", t)
    #expect(note.contains("Claude Code") && !note.contains("lstat"))
    let row = try #require(wizardRows(snap, fleet: "obsidian", t).first)
    #expect(row.meta.contains("Codex"))
    #expect(canAppoint(snap.sessions[0], in: snap))
    let empty = try wizardSnap(#"{"daemonError":"lstat /private/stand.sock","codexEnabled":true,"sessions":[]}"#)
    let emptyNote = wizardListNote(empty, fleet: "obsidian", t)
    #expect(emptyNote.contains("Claude Code") && emptyNote.contains("Codex") && !emptyNote.contains("lstat"))
}
