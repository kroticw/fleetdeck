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
