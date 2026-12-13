import Foundation
import Testing
@testable import FleetdeckCore

@Test func transferConfirmationRequiresReviewedRevision() throws {
    let v = try JSONDecoder().decode(TransferView.self, from: Data(#"{"operationId":"one","revision":"rev","state":"preview","target":"","summary":"first","warning":"","canInterrupt":false}"#.utf8))
    #expect(v.action("confirm", text: "edited")["summary"] == "edited")
    #expect(v.action("confirm", text: "edited")["revision"] == "rev")
    #expect(v.action("cancel", text: "private")["summary"] == nil)
}

@Test func externalThreadHistoryIsOnlyLoadedOnDemand() throws {
    let row = try JSONDecoder().decode(ExternalThread.self, from: Data(#"{"id":"ref","name":"","cwd":"/repo","status":{"type":"idle"},"updatedAt":1}"#.utf8))
    #expect(row.title == "/repo")
}

@Test func cardExecutorChoiceRespectsStageAndSession() {
    var card = Card(path: "/c.md", id: "T-1", title: "Test", stage: "new")
    #expect(card.workerExecutor == "claude")
    #expect(card.executorChange(to: "codex", codexEnabled: true) == .assign)
    #expect(card.executorChange(to: "claude", codexEnabled: true) == nil)
    #expect(card.executorChange(to: "codex", codexEnabled: false) == nil)
    card.session = "abcd1234"
    #expect(card.executorChange(to: "codex", codexEnabled: true) == nil)
    for stage in ["active", "review", "blocked"] {
        card.stage = stage
        #expect(card.executorChange(to: "codex", codexEnabled: true) == .transfer)
    }
    card.executor = "codex"
    card.session = "codex:abc"
    #expect(card.executorChange(to: "claude", codexEnabled: true) == .transfer)
    card.stage = "done"
    #expect(card.executorChange(to: "claude", codexEnabled: true) == nil)
    card.session = ""
    card.stage = "active"
    #expect(card.executorChange(to: "claude", codexEnabled: true) == nil)
}

@Test func codexLibraryOpensTheFirstAvailableThreadAndFiltersWithinItsTab() throws {
    let data = Data(#"[{"id":"a","managed":true,"name":"Stand","cwd":"/work","status":{"type":"idle"},"updatedAt":3},{"id":"b","name":"","preview":"Plan tests","cwd":"/repo","status":{"type":"idle"},"updatedAt":1}]"#.utf8)
    let rows = try JSONDecoder().decode([ExternalThread].self, from: data)
    #expect(ExternalThread.initialTab(rows) == false)
    #expect(ExternalThread.initialTab([rows[0]]) == true)
    #expect(ExternalThread.filtered(rows, managed: false, query: "tests").first?.title == "Plan tests")
    #expect(ExternalThread.filtered(rows, managed: true, query: "tests").isEmpty)
}

@Test func manualTranscriptExcludesToolsSecretsAndHiddenMessages() throws {
    let source = #"""
    {"type":"assistant","message":{"content":[{"type":"thinking","thinking":"hidden"},{"type":"text","text":"Decision"}]}}
    {"type":"user","message":{"content":[{"type":"tool_result","content":"private"}]}}
    {"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Tested\npassword: secret"}]}}
    {"type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"hidden"}]}}
    """#
    let text = TranscriptExcerpt.read(source, jsonLines: true)
    #expect(text.contains("Decision") && text.contains("Tested"))
    #expect(!text.contains("hidden") && !text.contains("secret") && !text.contains("private"))
    #expect(TranscriptExcerpt.read("not JSON", jsonLines: true).isEmpty)
    #expect(TranscriptExcerpt.read("notes", jsonLines: false) == "notes")
}

@Test func shutdownConfirmationIsIndependentOfWorktreeVerification() throws {
    let v = try JSONDecoder().decode(TransferView.self, from: Data(#"{"operationId":"one","revision":"rev","state":"preview","source":"aaaa1234","recovery":"unknown","worktreeBlocked":true,"target":"","summary":"first","warning":"","canInterrupt":false}"#.utf8))
    #expect(v.requiresShutdownConfirmation)
    #expect(!v.canTransfer(stopped: true))
    #expect(!v.canTransfer(stopped: false))
    #expect(v.action("confirm", text: "review", stopped: true)["stoppedSession"] == "aaaa1234")
}

@Test func plainDirectoryRecoveryRequiresBothConfirmations() throws {
    let v = try JSONDecoder().decode(TransferView.self, from: Data(#"{"operationId":"one","revision":"rev","state":"preview","source":"aaaa1234","recovery":"unknown","directory":"/home/.codex","target":"","summary":"first","warning":"","canInterrupt":false}"#.utf8))
    #expect(!v.canTransfer(stopped: true))
    #expect(!v.canTransfer(stopped: false, directoryConfirmed: true))
    #expect(v.canTransfer(stopped: true, directoryConfirmed: true))
    #expect(v.action("confirm", text: "ok", stopped: true, directoryConfirmed: true)["confirmedDirectory"] == "/home/.codex")
    #expect(v.action("wait", text: "ok", stopped: true, directoryConfirmed: true)["confirmedDirectory"] == nil)
}
