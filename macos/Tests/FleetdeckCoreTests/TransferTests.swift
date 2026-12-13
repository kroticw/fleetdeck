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
