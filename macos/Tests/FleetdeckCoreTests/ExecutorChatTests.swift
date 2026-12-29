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

@Test func composerKeysAndLiveCommands() throws {
    let commands = try JSONDecoder().decode([ChatCommand].self, from: Data(#"[{"name":"help","description":"Help"},{"name":"find","description":"Find","input":{"hint":"query"}}]"#.utf8))
    #expect(ChatCommand.matches("/fi", commands).map(\.name) == ["find"])
    #expect(ChatCommand.matches("/find test", commands).isEmpty)
    #expect(!ChatCommand.supported("/find test", []))
    #expect(ChatCommand.supported("/find test", commands))
    #expect(ChatCommand.supported("plain", []))
    #expect(ChatKey.enter(marked: true, shift: false, menu: true, blocked: false) == .compose)
    #expect(ChatKey.enter(marked: false, shift: true, menu: false, blocked: false) == .newline)
    #expect(ChatKey.enter(marked: false, shift: false, menu: true, blocked: false) == .select)
    #expect(ChatKey.enter(marked: false, shift: false, menu: false, blocked: true) == .ignore)
    #expect(ChatKey.enter(marked: false, shift: false, menu: false, blocked: false) == .send)
}

@Test func commandRefreshTracksNamesInsteadOfIndexes() throws {
    let original = try JSONDecoder().decode([ChatCommand].self, from: Data(#"[{"name":"help"},{"name":"usage"},{"name":"find"}]"#.utf8))
    #expect(ChatCommand.refreshedIndex(1, from: original, to: [original[1], original[0]]) == 0)
    #expect(ChatCommand.refreshedIndex(1, from: original, to: [original[0], original[2]]) == nil)
    #expect(ChatCommand.refreshedIndex(9, from: original, to: []) == nil)
}

@Test func idleAndUnreportedTerminalActivityAreNotGeneration() throws {
    for state in ["idle", "unknown"] {
        let json = #"{"sessions":[{"short":"antigravity:test","state":"\#(state)"}]}"#
        let snap = try Snapshot.decode(Data(json.utf8))
        #expect(SessionHead.of(snap, short: "antigravity:test").state.rawValue != "working")
        #expect(AuthorState.of("antigravity:test", in: snap).rawValue != "working")
        #expect(LiveState.of("antigravity:test", in: snap)?.rawValue != "working")
    }
}

@Test func streamingDeltasRichToolsAndWikiLinks() throws {
    var h = ChatHistory()
    h.applyDelta(itemID: "m1", delta: "Hel")
    h.applyDelta(itemID: "m1", delta: "lo [[T-042]]")
    #expect(h.entries.count == 1)
    #expect(h.entries[0].text == "Hello [[T-042]]")
    #expect(h.entries[0].streaming == true)

    h.upsert(ChatEntry(id: "t1", role: "tool", text: "edit completed",
                       tool: ChatToolDetail(category: "edit", name: "Edit", target: "main.go", status: "completed", additions: 5, deletions: 2)))
    #expect(h.groups.count == 2)
    #expect(h.groups[1].totalAdditions == 5)
    #expect(h.groups[1].totalDeletions == 2)

    let enriched = ChatLinks.enrichMarkdown("See [[T-042]] and `[[literal]]`")
    #expect(enriched.contains("fleetdeck://wiki/T-042"))
    #expect(enriched.contains("`[[literal]]`"))

    let atTrigger = ChatLinks.activeTrigger(in: "ask @impl")
    #expect(atTrigger?.prefix == "@")
    #expect(atTrigger?.query == "impl")

    let cardTrigger = ChatLinks.activeTrigger(in: "link [[T-01")
    #expect(cardTrigger?.prefix == "[[")
    #expect(cardTrigger?.query == "T-01")
}

@Test func cardDependenciesTeamHandlesAndFourEngineOrchestrator() throws {
    let json = """
    {
      "junieEnabled": true,
      "antigravityEnabled": true,
      "sessions": [
        {"short": "junie:01a1a6d4-90a4-70f3-9130-a59ec873d0ba", "state": "idle", "lifecycle": "live"},
        {"short": "antigravity:01a1a6d4-90a4-70f3-9130-a59ec873d0ba", "state": "idle", "lifecycle": "live"}
      ],
      "cards": [
        {"id": "T-010", "path": "/b/cards/T-010.md", "title": "UI", "stage": "new", "zone": "planned", "dependsOn": ["T-009"], "blockedBy": ["T-009"]}
      ],
      "teams": {
        "T-010": {
          "allowed": ["codex", "antigravity"],
          "paused": true,
          "autonomousHops": 6,
          "jobs": [
            {"id": "j1", "handle": "rev-1", "role": "reviewer", "owner": "abc", "provider": "antigravity", "task": "audit", "state": "running", "session": "s1", "worktree": "/w", "base": "b", "result": ""}
          ]
        }
      }
    }
    """
    let snap = try Snapshot.decode(Data(json.utf8))
    #expect(canAppoint(snap.sessions[0], in: snap))
    #expect(canAppoint(snap.sessions[1], in: snap))
    #expect(snap.cards[0].blockedBy == ["T-009"])
    #expect(snap.teams["T-010"]?.paused == true)
    #expect(snap.teams["T-010"]?.jobs?[0].displayHandle == "@rev-1")
    #expect(snap.teams["T-010"]?.jobs?[0].isReadOnly == true)
}

@Test func stoppedSessionIsNotWorkingAndOptimisticSendReconciles() throws {
    let json = #"{"sessions":[{"short":"antigravity:ed55c282-fc35-4d12-b8b5-148c361e97b2","state":"stopped","lifecycle":"stopped"}]}"#
    let snap = try Snapshot.decode(Data(json.utf8))
    #expect(SessionHead.of(snap, short: "antigravity:ed55c282-fc35-4d12-b8b5-148c361e97b2").state == .stopped)

    var h = ChatHistory()
    h.insertOptimistic(ChatEntry(id: "chat:c1", role: "user", text: "hi", delivery: "sending"))
    #expect(h.entries.count == 1)
    // Snapshot arriving before the server records the turn must keep the bubble.
    h.refresh(ChatPage(entries: [ChatEntry(id: "e0", role: "assistant", text: "ready")]))
    #expect(h.entries.map(\.id) == ["e0", "chat:c1"])
    // Once the engine echoes the message, the optimistic bubble disappears without duplicating.
    h.refresh(ChatPage(entries: [ChatEntry(id: "e0", role: "assistant", text: "ready"),
                                 ChatEntry(id: "chat:c1", role: "user", text: "hi")]))
    #expect(h.entries.map(\.id) == ["e0", "chat:c1"])
    #expect(h.entries.last?.delivery == nil)

    let ctrlJSON = """
    {"model":"gpt-6.3","commands":[{"name":"mcp","description":"MCP","local":"exec"}],
     "session":{"cwd":"/Users/alice/opensource/fleetdeck","gitBranch":"master","contextTokens":33000,"contextWindow":828000,"contextPercent":4,"permissionMode":"never","sandbox":"workspace-write","mcpServers":[{"name":"hansard","status":"bearer","tools":18}]}}
    """
    let ctrl = try JSONDecoder().decode(ChatControls.self, from: Data(ctrlJSON.utf8))
    #expect(ctrl.commands?.first?.local == "exec")
    #expect(ctrl.session?.shortFolder == "~/opensource/fleetdeck")
    #expect(ctrl.session?.gitBranch == "master")
    #expect(ChatControls.SessionMeta.compactTokens(828_000) == "828K")
    #expect(ctrl.session?.mcpServers?.first?.tools == 18)

    let reqJSON = """
    {"token":"t1","kind":"userInput","questions":[{"id":"q1","header":"Test","question":"Pick?","options":["README без коммита","README с коммитом"],"optionDescriptions":["Добавлю строку без коммита.","Добавлю строку и сделаю коммит."]}]}
    """
    let req = try JSONDecoder().decode(CodexRequest.self, from: Data(reqJSON.utf8))
    #expect(req.questions.first?.description(at: 0) == "Добавлю строку без коммита.")
    #expect(req.questions.first?.description(at: 1) == "Добавлю строку и сделаю коммит.")
    #expect(req.questions.first?.description(at: 5) == nil)
}

@Test func repeatedTextDoesNotAcknowledgeAnotherMessage() {
    var history = ChatHistory()
    let previous = ChatEntry(id: "chat:old", role: "user", text: "continue")
    history.refresh(ChatPage(entries: [previous]))
    history.insertOptimistic(ChatEntry(id: "chat:new", role: "user", text: "continue", delivery: "sending"))
    history.refresh(ChatPage(entries: [previous]))
    #expect(history.entries.map(\.id) == ["chat:old", "chat:new"])
}

@Test func transientThinkingCollapsesWhenTheAnswerStarts() {
    var history = ChatHistory()
    let prompt = ChatEntry(id: "u", role: "user", text: "go")
    let live = ChatEntry(id: "thought:turn", role: "thinking", text: "summary", streaming: true)
    history.refresh(ChatPage(entries: [prompt, live]))
    let reply = ChatEntry(id: "a", role: "assistant", text: "answer")
    history.refresh(ChatPage(entries: [prompt, reply]))
    history.refresh(ChatPage(entries: [prompt, reply]))
    #expect(history.entries.map(\.id) == ["u", "thought:turn", "a"])
    #expect(history.entries.first(where: { $0.role == "thinking" })?.streaming == false)
}

@Test func junieChatUsesTheSelectedSessionsModelInsteadOfTheConfiguredDefault() throws {
    let json = #"{"sessions":[{"short":"junie:a","model":"GPT-6.1 Terra"},{"short":"junie:b","model":"Junie Lite"},{"short":"junie:c"}],"junieModel":"junie-lite"}"#
    let snapshot = try Snapshot.decode(Data(json.utf8))
    #expect(snapshot.junieChatLabel(short: "junie:a") == "Junie · GPT-6.1 Terra")
    #expect(snapshot.junieChatLabel(short: "junie:b") == "Junie Lite")
    #expect(snapshot.junieChatLabel(short: "junie:c") == "Junie")
    #expect(snapshot.junieChatLabel(short: "junie:unknown") == "Junie")
    #expect(snapshot.junieLabel(helper: false) == "Junie Lite")
}

@Test func codexHistoryWarningRetainsComposerAndCursor() throws {
    let data = Data(#"{"kind":"live","controls":{"historyWarning":"local","images":true},"entries":[{"id":"two","role":"assistant","text":"reply"}]}"#.utf8)
    let event = try JSONDecoder().decode(ChatStreamEvent.self, from: data)
    #expect(event.controls?.historyWarning == "local")
    #expect(event.controls?.images == true)
    var history = ChatHistory()
    history.refresh(ChatPage(entries: [ChatEntry(id: "one", role: "user", text: "hi")], next: "old"))
    for row in event.entries ?? [] { history.upsert(row) }
    #expect(history.entries.map(\.id) == ["one", "two"])
    #expect(history.next == "old")
}

@Test func confirmedSendRemovesOnlyItsTemporaryRowWhenLocalHistoryHasDifferentIDs() {
    var history = ChatHistory()
    history.insertOptimistic(ChatEntry(id: "chat:one", role: "user", text: "hi", delivery: "sending"))
    history.insertOptimistic(ChatEntry(id: "chat:two", role: "user", text: "hi", delivery: "sending"))
    let page = ChatPage(entries: [ChatEntry(id: "row-0", role: "user", text: "hi"),
                                  ChatEntry(id: "row-1", role: "assistant", text: "hello")])
    history.refresh(page)
    #expect(history.entries.count == 4)
    history.refresh(page, acknowledging: "chat:one")
    #expect(history.entries.map(\.id) == ["row-0", "row-1", "chat:two"])
}

@Test func acceptedChatSurvivesLagAndRepeatedText() {
    var h = ChatHistory()
    let old = ChatEntry(id: "old", role: "user", text: "hello")
    h.refresh(ChatPage(entries: [old]))
    h.insertOptimistic(ChatEntry(id: "chat:fresh", role: "user", text: "hello", delivery: "sending"))
    h.refresh(ChatPage(entries: [old]), acknowledging: "chat:fresh")
    #expect(h.entries.map(\.id) == ["old", "chat:fresh"])
    #expect(h.entries.last?.delivery == "accepted")
    h.refresh(ChatPage(entries: []))
    #expect(h.entries.last?.id == "chat:fresh")
    let echo = ChatEntry(id: "chat:fresh", role: "user", text: "hello")
    h.refresh(ChatPage(entries: [old, echo]))
    #expect(h.entries == [old, echo])
}

@Test func liveRowsOutlastLaggingPageUntilFinalEcho() {
    var h = ChatHistory()
    let user = ChatEntry(id: "u", role: "user", text: "run")
    h.refresh(ChatPage(entries: [user]))
    h.upsert(ChatEntry(id: "tool", role: "tool", text: "execute completed"))
    h.applyDelta(itemID: "a", delta: "Привет")
    h.refresh(ChatPage(entries: [user, ChatEntry(id: "a", role: "assistant", text: "При")]))
    #expect(h.entries.map(\.id) == ["u", "tool", "a"])
    #expect(h.entries.last?.text == "Привет")
    h.refresh(ChatPage(entries: [user, ChatEntry(id: "a", role: "assistant", text: "Привет!")]))
    #expect(h.entries.last?.text == "Привет!")
    #expect(h.groups.last?.first.text == "Привет!")
}

@Test func replayDoesNotAppendTextTwiceOrSkipGaps() throws {
    var cursor = ChatCursor()
    func frame(_ seq: Int, _ kind: String) throws -> ChatStreamEvent {
        try JSONDecoder().decode(ChatStreamEvent.self, from: Data(#"{"kind":"\#(kind)","seq":\#(seq)}"#.utf8))
    }
    #expect(try cursor.receive(frame(4, "snapshot")) == .apply)
    #expect(try cursor.receive(frame(5, "live")) == .apply)
    #expect(try cursor.receive(frame(5, "live")) == .ignore)
    #expect(try cursor.receive(frame(7, "live")) == .reload)
    #expect(cursor.last == 0)
    var history = ChatHistory()
    history.applyDelta(itemID: "a", delta: "Привет")
    let overlap = history.applyDelta(itemID: "a", delta: "Привет!", offset: 0)
    let duplicate = history.applyDelta(itemID: "a", delta: "Привет", offset: 0)
    let gap = history.applyDelta(itemID: "a", delta: "gap", offset: 100)
    #expect(overlap && duplicate && !gap)
    #expect(history.entries.first?.text == "Привет!")
}

@Test func failedExecutorTurnDoesNotDisplayWaitingForAnAnswer() throws {
    let snapshot = try Snapshot.decode(Data(#"{"sessions":[{"short":"cc11ee22","state":"error","lifecycle":"live"}]}"#.utf8))
    let state = SessionHead.of(snapshot, short: "cc11ee22").state
    #expect(state.wordKey == "chat_failed")
    let blocked = try Snapshot.decode(Data(#"{"sessions":[{"short":"cc11ee22","state":"blocked","waiting":"no","lifecycle":"live"}]}"#.utf8))
    #expect(SessionHead.of(blocked, short: "cc11ee22").state.wordKey == "chat_failed")
}

@Test func lateLocalEchoKeepsTwoDistinctSubmissionsAndTheirOrder() {
    var history = ChatHistory()
    let earlier = ChatEntry(id: "row-codex-1", role: "user", text: "hi")
    history.refresh(ChatPage(entries: [earlier]))
    for id in ["chat:a", "chat:b"] {
        history.insertOptimistic(ChatEntry(id: id, role: "user", text: "hi", delivery: "sending"))
        history.refresh(ChatPage(entries: [earlier]), acknowledging: id)
    }
    #expect(history.entries.map(\.id) == ["row-codex-1", "chat:a", "chat:b"])
    let echo = ChatEntry(id: "row-codex-100", role: "user", text: "hi")
    history.refresh(ChatPage(entries: [earlier, echo]))
    history.refresh(ChatPage(entries: [earlier, echo]))
    #expect(history.entries.map(\.id) == ["row-codex-1", "row-codex-100", "chat:b"])
}

@Test func staleSnapshotKeepsAlreadyEchoedUserAndFinalReply() {
    var h = ChatHistory()
    h.insertOptimistic(ChatEntry(id: "chat:1", role: "user", text: "hi", delivery: "sending"))
    h.upsert(ChatEntry(id: "chat:1", role: "user", text: "hi"))
    h.upsert(ChatEntry(id: "a", role: "assistant", text: "answer"))
    h.refresh(ChatPage(entries: []), acknowledging: "chat:1")
    #expect(h.entries.map(\.id) == ["chat:1", "a"])
}

@Test func onlyTheCurrentTurnExpandsIncludingCompletedTools() {
    var history = ChatHistory()
    history.refresh(ChatPage(entries: [
        ChatEntry(id:"u1", role:"user", text:"one"),
        ChatEntry(id:"t1", role:"tool", text:"read completed"),
        ChatEntry(id:"a1", role:"assistant", text:"ready"),
        ChatEntry(id:"u2", role:"user", text:"two"),
        ChatEntry(id:"s2", role:"thinking", text:"Checking the file"),
        ChatEntry(id:"t2", role:"tool", text:"read completed")
    ]))
    history.applyDelta(itemID: "a2", delta: "first")
    #expect(history.groups.filter { history.isActive($0, working: true) }.map(\.id) == ["s2","t2"])
    #expect(history.groups.allSatisfy { !history.isActive($0, working: false) })
    history.insertOptimistic(ChatEntry(id: "u3", role:"user", text:"three", delivery:"sending"))
    #expect(history.groups.allSatisfy { !history.isActive($0, working: true) })
}

@Test func activityDisclosureClosesAtFinishAndAllowsManualReopening() {
    var disclosure = ChatDisclosure()
    #expect(disclosure.open(active: true))
    disclosure.set(false, active: true)
    #expect(!disclosure.open(active: true))
    disclosure.set(true, active: true)
    #expect(!disclosure.open(active: false))
    disclosure.set(true, active: false)
    #expect(disclosure.open(active: false))
}

@Test func receivedTextIsVisibleWithoutSyntheticTyping() {
    var history = ChatHistory()
    history.applyDelta(itemID:"reply", delta:"привет")
    #expect(history.groups.last?.first.text == "привет")
    history.applyDelta(itemID:"reply", delta:" 👋")
    #expect(history.groups.last?.first.text == "привет 👋")
    history.upsert(ChatEntry(id:"reply", role:"assistant", text:"привет 👋 весь ответ"))
    #expect(history.groups.last?.first.text == "привет 👋 весь ответ")
}

@Test func interruptedSnapshotSettlesTheLiveBubble() {
    var history = ChatHistory()
    history.applyDelta(itemID: "a", delta: "Незаконченный ответ")
    history.refresh(ChatPage(entries: [ChatEntry(id: "a", role: "assistant", text: "Незаконченный", delivery: "interrupted")]))
    #expect(history.entries.count == 1)
    #expect(history.entries.first?.delivery == "interrupted")
    #expect(history.entries.first?.streaming != true)
    #expect(history.entries.first?.text == "Незаконченный ответ")
}

@Test func composerShowsExactlyOnePrimaryActionAndOnlyQueuesDrafts() {
    let idle = ChatComposerActions(busy: false, hasDraft: false, canSteer: true)
    #expect(idle.primary == .send && !idle.queue)
    let waiting = ChatComposerActions(busy: true, hasDraft: false, canSteer: true)
    #expect(waiting.primary == .stop && !waiting.queue)
    let typing = ChatComposerActions(busy: true, hasDraft: true, canSteer: true)
    #expect(typing.primary == .steer && typing.queue)
    let queueOnly = ChatComposerActions(busy: true, hasDraft: true, canSteer: false)
    #expect(queueOnly.primary == .stop && queueOnly.queue)
    #expect(ChatComposerActions(busy: false, hasDraft: true, canSteer: true).primary == .send)
}

@Test func toolRowsOfferOnlyRealDetailsAndNeverRepeatTheName() {
    let empty = ChatToolDetail(category: "tool", name: "notes/list", target: "notes/list", status: "completed")
    #expect(!empty.expandable && empty.displayTarget == nil)
    let command = ChatToolDetail(category: "execute", name: "Command", target: "echo hello", status: "completed")
    #expect(command.expandable && command.displayTarget == "echo hello")
    #expect(ChatToolDetail(category: "tool", status: "completed", hasFullOutput: true).expandable)
    #expect(ChatToolDetail(category: "edit", status: "completed", diff: "+new").expandable)
    #expect(ChatToolDetail(category: "tool", status: "failed", errorTail: "failed").expandable)
    #expect(!ChatToolDetail(category: "tool", status: "pending", diff: "", errorTail: "").expandable)
}
