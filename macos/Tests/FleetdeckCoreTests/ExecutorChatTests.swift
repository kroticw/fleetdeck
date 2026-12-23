import Foundation
import Testing
@testable import FleetdeckCore

@Test func chatSessionCounts() {
    let ru = Strings(language: "ru")
    #expect(ru.countSessions(1, .live) == "1 живая")
    #expect(ru.countSessions(2, .live) == "2 живые")
    #expect(ru.countSessions(5, .live) == "5 живых")
    #expect(ru.countSessions(11, .waiting) == "11 ожидающих")
    #expect(ru.countSessions(21, .waiting) == "21 ожидающая")
    #expect(ru.countSessions(22, .stopped) == "22 остановленные")
    #expect(ru.countSessions(114, .stopped) == "114 остановленных")
}

@Test func chatFollowsTheReader() {
    var scroll = ChatScroll()
    #expect(scroll.following)
    scroll.moved(distance: 180)
    #expect(!scroll.following)
    scroll.moved(distance: 12)
    #expect(scroll.following)
}

@Test func chatToolsNeverDisplayArgumentsOrRawStates() {
    let t = Strings(language: "ru")
    #expect(ChatTool("read in_progress").label(t) == "Чтение · выполняется")
    #expect(ChatTool("other pending").label(t) == "Инструмент · в очереди")
    #expect(ChatTool("execute failed").failed)
    #expect(!ChatTool("secret /private/key").label(t).contains("secret"))
}

@Test func conversationUsesTheOpenFleet() {
    let endpoints = PanelEndpoints(page: "http://127.0.0.1:7777/?fleet=work")!
    #expect(endpoints.conversation(id: "abcdef12").query == "fleet=work")
}

@Test func consecutiveToolsSummarizeWorkAndKeepFailures() throws {
    let rows = try JSONDecoder().decode([ChatEntry].self, from: Data(#"[{"id":"a","role":"tool","text":"read completed"},{"id":"b","role":"tool","text":"execute failed"},{"id":"c","role":"tool","text":"edit in_progress"},{"id":"d","role":"assistant","text":"ok"},{"id":"e","role":"tool","text":"read completed"}]"#.utf8))
    let groups = ChatGroup.group(rows)
    #expect(groups.count == 3)
    #expect(groups[0].tools.count == 3)
    #expect(groups[0].failed)
    #expect(groups[0].completed == 1)
    #expect(groups[0].current?.action == "edit")
}

@Test func olderCodexTurnsSurviveRefresh() throws {
    func page(_ range: Range<Int>, next: String) throws -> ChatPage {
        let entries = range.map { ["id": String($0), "role": "assistant", "text": "answer"] }
        return try JSONDecoder().decode(ChatPage.self, from: JSONSerialization.data(withJSONObject: ["entries": entries, "next": next]))
    }
    var h = ChatHistory()
    h.refresh(try page(10..<60, next: "older"))
    #expect(h.next == "older")
    h.prepend(try page(0..<11, next: ""))
    h.refresh(try page(11..<61, next: "latest"))
    #expect(h.entries.map(\.id) == (0..<61).map(String.init))
    #expect(h.next.isEmpty)
}
