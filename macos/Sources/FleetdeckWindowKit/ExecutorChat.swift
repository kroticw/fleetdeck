import AppKit
import FleetdeckCore
import SwiftUI

/// Unified native chat and live terminal surface shared by Orchestrator, Session Sheet,
/// Card Dock, and Review Dock across Claude Code, Codex, Junie, and Antigravity.
struct ExecutorChat: View {
    let short: String
    let endpoints: PanelEndpoints
    let strings: Strings
    let snapshot: Snapshot?
    @Bindable var pending: RequestModel
    // The sheet owns the terminal. SwiftUI can retain old view values
    // while an update or an asynchronous chat read is still pending.
    weak var terminal: LiveTerminal?
    let placed: (LiveTerminal) -> Void
    var onOpenCard: ((String) -> Void)? = nil
    var onOpenDoc: ((String) -> Void)? = nil
    var defaultTarget: String? = nil

    @State private var history = ChatHistory()
    @State private var older = ""
    @State private var olderError = ""
    @State var draft = ChatDraft()
    @State private var controls: ChatControls?
    @State private var queuedItems: [ChatControls.QueuedItem] = []
    @State private var queuePaused = false
    @State private var sentAt: Date?
    @State private var observedStart: Date?
    @State private var changing = false
    @State private var stopping = false
    @State private var revision = 0
    @State private var cursor = ChatCursor()
    @State private var posting = false
    @State private var error = ""
    @State private var readError = ""
    @State private var scroll = ChatScroll()
    @State private var scrolling = false
    @Environment(\.accent) private var accent

    private var showingTerminal: Bool { pending.terminalMode && terminal != nil }
    private var waiting: Bool { session?.isResumable != true && (!pending.requests.isEmpty || pending.answering) }
    private var session: Session? { snapshot?.sessions.first { $0.short == short } }
    private var state: SessionHead.State { SessionHead.of(snapshot, short: short).state }
    private var provider: String {
        if short.hasPrefix("antigravity:") { return "Antigravity" }
        if short.hasPrefix("codex:") { return "Codex" }
        if short.hasPrefix("junie:") { return snapshot?.junieChatLabel(short: short) ?? "Junie" }
        return "Claude Code"
    }

    private var agy: Bool { short.hasPrefix("antigravity:") }
    private var commands: [ChatCommand] { controls?.commands ?? [] }
    private var unifiedSuggestions: [ChatSuggestion] { draft.unifiedSuggestions }
    private var supported: Bool { commands.isEmpty || ChatCommand.supported(draft.text, commands) }
    @State private var disconnected = false
    private var busy: Bool {
        if disconnected || session?.isResumable == true { return false }
        if short.hasPrefix("codex:"), let controls, controls.historyWarning != "legacy" {
            return sentAt != nil || controls.working
        }
        return sentAt != nil || controls?.working == true || state == .working
    }
    private var active: Bool { !disconnected && (busy || waiting || pending.resumingChat) }
    private var turnStart: Date? {
        if let ms = controls?.started, ms > 0, controls?.working == true {
            return Date(timeIntervalSince1970: Double(ms) / 1000)
        }
        return observedStart ?? sentAt
    }

    private func chatFailure(_ failure: Refusal, sending: Bool = false) -> String {
        switch failure.text {
        case "legacy Codex runtime supports text only": return strings["chat_legacy"]
        case "executor unavailable" where short.hasPrefix("codex:"): return strings["chat_offline"]
        case "runtime protocol frame exceeds limit": return strings["chat_large"]
        case "use up to four PNG or JPEG images, 6 MiB total, 16 megapixels each": return strings["chat_image_limit"]
        default:
            if sending && (failure.status == 0 || failure.status >= 500) {
                return failure.text + " " + strings["chat_again"]
            }
            return failure.text
        }
    }
    private func lostConnection() {
        guard short.hasPrefix("codex:"), session?.isResumable != true else { return }
        disconnected = true
        sentAt = nil
        stopping = false
        readError = strings["chat_offline"]
    }
    private var sessionUsable: Bool { session?.isLive == true || session?.isResumable == true }
    private var hasDraftContent: Bool {
        !draft.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !draft.pictures.isEmpty
    }
    private var canSend: Bool {
        !posting && !pending.resumingTerminal && !changing && controls?.changing != true && !waiting && !draft.retryAvailable &&
        supported && sessionUsable && !busy && hasDraftContent
    }
    private var canSteer: Bool {
        !posting && !changing && !waiting && busy && hasDraftContent &&
        (controls?.canSteer != false)
    }
    private var canSendImmediate: Bool {
        busy ? canSteer : canSend
    }
    private var canInterrupt: Bool {
        busy && session != nil && !posting && !stopping && controls?.canInterrupt != false
    }
    private var canEnqueue: Bool {
        !posting && busy && hasDraftContent && sessionUsable
    }

    private struct Message: Encodable, Sendable {
        var text = ""
        var interrupt = false
        var model: String?
        var effort: String?
        var permission: String?
        var mode: String?
        var target: String?
        var mentions: [String]?
        var images: [ChatPicture.Payload]?
        var clientId: String?
    }

    private struct QueueMutation: Encodable, Sendable {
        var action: String
        var id: String?
        var text: String?
        var clientId: String?
        var target: String?
        var mentions: [String]?
        var images: [ChatPicture.Payload]?
    }

    private struct QueueResponse: Decodable, Sendable {
        let queue: [ChatControls.QueuedItem]?
        let queuePaused: Bool?
    }

    private func send(interrupt: Bool, mode: String? = nil) {
        if mode == "queue" {
            enqueueDraft()
            return
        }
        if mode == "steer" {
            guard canSteer else { return }
        } else {
            if !interrupt, draft.openPicker(for: draft.text) { return }
            guard !posting, interrupt || canSend else { return }
        }
        let waking = !interrupt && session?.isResumable == true
        let pictures = interrupt ? [] : draft.pictures
        let explicitTarget = interrupt ? nil : (draft.targetHandle ?? defaultTarget)
        let clientID: String? = !interrupt ? UUID().uuidString.lowercased() : nil
        let message = Message(
            text: interrupt ? "" : draft.text,
            interrupt: interrupt,
            mode: mode,
            target: explicitTarget,
            mentions: interrupt || draft.mentions.isEmpty ? nil : draft.mentions,
            images: pictures.isEmpty ? nil : pictures.map(\.payload),
            clientId: clientID
        )
        // Local console commands (/mcp, /status, …) never become user turns.
        let isCommand = message.text.trimmingCharacters(in: .whitespaces).hasPrefix("/")
        var optimisticID: String?
        if !interrupt, let clientID, !isCommand, explicitTarget == nil {
            // Show the message at once instead of after the POST and the next page read.
            let id = "chat:" + clientID
            optimisticID = id
            history.insertOptimistic(ChatEntry(id: id, role: "user", text: message.text,
                                               imageCount: pictures.isEmpty ? nil : pictures.count,
                                               delivery: "sending", mentions: message.mentions))
            if !pictures.isEmpty { draft.remember(pictures, clientID: clientID) }
            scroll = ChatScroll()
        }
        if !interrupt && !waking {
            draft.text = ""
            draft.targetHandle = nil
            draft.mentions = []
            draft.pictures.removeAll()
        }
        posting = true
        pending.resumingChat = waking
        stopping = interrupt
        if !interrupt { sentAt = Date() }
        error = ""
        draft.error = ""
        draft.showModels = false
        draft.showEfforts = false
        draft.showPermissions = false
        Task {
            let failure = await SessionSheetModel.post(endpoints.conversation(id: short), message, timeout: waking ? 180 : 30)
            posting = false
            pending.resumingChat = false
            revision += 1
            if let failure {
                sentAt = nil
                stopping = false
                if let optimisticID { history.settleOptimistic(id: optimisticID) }
                if !interrupt, !waking, draft.text.isEmpty, draft.pictures.isEmpty {
                    draft.text = message.text
                    draft.pictures = pictures
                }
                error = chatFailure(failure, sending: true)
                if failure.text == "executor unavailable" { lostConnection() }
            } else if !interrupt {
                if waking {
                    draft.text = ""
                    draft.targetHandle = nil
                    draft.mentions = []
                    draft.pictures.removeAll()
                }
                if let id = message.clientId { draft.submitted(id, text: message.text, pictures: pictures) }
                draft.focus += 1
                if isCommand { sentAt = nil }
                await fetchSnapshotPage(acknowledging: optimisticID)
            }
        }
    }

    private func enqueueDraft() {
        guard canEnqueue else { return }
        let pictures = draft.pictures
        let payload = QueueMutation(
            action: "enqueue",
            text: draft.text,
            clientId: UUID().uuidString.lowercased(),
            target: draft.targetHandle ?? defaultTarget,
            mentions: draft.mentions.isEmpty ? nil : draft.mentions,
            images: pictures.isEmpty ? nil : pictures.map(\.payload)
        )
        posting = true
        error = ""
        Task {
            let res = await mutateQueue(payload)
            posting = false
            if let res {
                queuedItems = res.queue ?? []
                queuePaused = res.queuePaused ?? false
                draft.text = ""
                draft.targetHandle = nil
                draft.mentions = []
                draft.pictures.removeAll()
                draft.focus += 1
            }
        }
    }

    private func mutateQueue(_ body: QueueMutation) async -> QueueResponse? {
        var req = URLRequest(url: endpoints.sessionQueue(id: short))
        req.httpMethod = "POST"
        req.timeoutInterval = 20
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.withoutEscapingSlashes]
        req.httpBody = try? encoder.encode(body)
        do {
            let (data, resp) = try await URLSession.shared.data(for: req)
            let code = (resp as? HTTPURLResponse)?.statusCode ?? 0
            if (200..<300).contains(code) {
                return try? JSONDecoder().decode(QueueResponse.self, from: data)
            }
            let said = (try? JSONSerialization.jsonObject(with: data) as? [String: Any])?["error"] as? String
            error = said ?? "HTTP \(code)"
        } catch {
            self.error = error.localizedDescription
        }
        return nil
    }

    private func changeModel(_ id: String) {
        draft.showModels = false
        guard !posting, !changing, !waiting, !busy, controls?.model != id else { return }
        changing = true
        error = ""
        Task {
            let failure = await SessionSheetModel.post(endpoints.conversation(id: short), Message(model: id))
            changing = false
            if let failure { error = failure.text }
            revision += 1
            await fetchSnapshotPage()
            draft.focus += 1
        }
    }

    private func changeEffort(_ effort: String) {
        draft.showEfforts = false
        guard !posting, !changing, !waiting, !busy, controls?.effort != effort else { return }
        changing = true
        error = ""
        Task {
            let failure = await SessionSheetModel.post(endpoints.conversation(id: short), Message(effort: effort))
            changing = false
            if let failure { error = failure.text }
            revision += 1
            await fetchSnapshotPage()
            draft.focus += 1
        }
    }

    private func changePermission(_ mode: String) {
        draft.showPermissions = false
        guard !posting, !changing, !waiting, controls?.session?.permissionMode != mode else { return }
        changing = true
        error = ""
        Task {
            let failure = await SessionSheetModel.post(endpoints.conversation(id: short), Message(permission: mode))
            changing = false
            if let failure { error = failure.text }
            revision += 1
            await fetchSnapshotPage()
            draft.focus += 1
        }
    }

    /// Runs a console command from the inspector as if typed.
    private func runCommand(_ text: String) {
        guard !posting, !waiting else { return }
        draft.text = text
        send(interrupt: false)
    }

    private var availableEfforts: [String] {
        if let modelID = controls?.model,
           let modelEfforts = controls?.models?.first(where: { $0.modelId == modelID })?.efforts,
           !modelEfforts.isEmpty {
            return modelEfforts
        }
        return controls?.efforts ?? []
    }

    var body: some View {
        VStack(spacing: Design.gap) {
            if showingTerminal, let terminal {
                TerminalHost(terminal: terminal, placed: placed)
                    .id(ObjectIdentifier(terminal))
                    .task { [weak terminal] in
                        await Task.yield()
                        guard !Task.isCancelled, showingTerminal, let terminal else { return }
                        terminal.window?.makeFirstResponder(terminal.terminal)
                    }
                if !agy && waiting { RequestsView(model: pending, inChat: false) }
            } else if snapshot != nil {
                if !pending.terminalError.isEmpty {
                    Text(pending.terminalError).font(.callout).foregroundStyle(Design.danger).textSelection(.enabled)
                }
                timeline
                composer.frame(maxWidth: 760).padding(.horizontal, Design.gap)
            }
        }
        .padding(.vertical, showingTerminal ? 0 : Design.gap)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .onChange(of: snapshot) { _, next in syncAutocompleteContext(next) }
        .onAppear { syncAutocompleteContext(snapshot) }
        .onChange(of: active, initial: true) { _, nowActive in
            observedStart = nowActive ? (sentAt ?? Date()) : nil
        }
        .onChange(of: draft.text) { _, next in
            if let trigger = ChatLinks.activeTrigger(in: next), trigger.prefix == "@" {
                querySessionFiles(trigger.query)
            }
        }
        .task(id: short) {
            while !Task.isCancelled {
                pending.pollRequests(nil)
                try? await Task.sleep(for: .seconds(2))
            }
        }
        // Keep receiving the same turn while the terminal is visible.
        .task(id: short) {
            guard !short.isEmpty else { return }
            await streamChatEvents()
        }
    }

    private func syncAutocompleteContext(_ snap: Snapshot?) {
        guard let snap else { return }
        draft.contextCards = snap.cards.compactMap { c in
            guard let id = c.id, !id.isEmpty else { return nil }
            return (id: id, title: c.title ?? "")
        }
        var handles: [(handle: String, subtitle: String)] = []
        if let card = snap.cards.first(where: { $0.session == short }) ?? snap.participation(of: short)?.card,
           let cid = card.id, let team = snap.teams[cid] {
            handles.append(("@team", strings["team_tab_all"]))
            handles.append(("@lead", "Lead · \(card.executor ?? "claude")"))
            for job in team.jobs ?? [] {
                handles.append((job.displayHandle, "\(job.effectiveRole) · \(job.provider)"))
            }
        }
        draft.contextHandles = handles
    }

    private func querySessionFiles(_ query: String) {
        let url = endpoints.sessionFiles(id: short, query: query)
        Task {
            struct Resp: Decodable, Sendable { let files: [String]? }
            if case .success(let r) = await SessionSheetModel.get(url) as Result<Resp, Refusal> {
                draft.contextFiles = r.files ?? []
            }
        }
    }

    private func applyPage(_ rows: ChatPage, acknowledging id: String? = nil) {
        let warning = rows.controls?.historyWarning
        disconnected = warning == "offline"
        readError = warning == "legacy" ? "" : (warning.map { strings["chat_" + $0] } ?? "")
        history.refresh(rows, acknowledging: id)
        if let ctrl = rows.controls {
            if controls != ctrl {
                controls = ctrl
                draft.updateCommands(commands)
            }
            queuedItems = ctrl.queue ?? []
            queuePaused = ctrl.queuePaused ?? false
        }
        if !posting {
            sentAt = nil
            if controls?.working != true {
                stopping = false
                draft.settle(history.entries)
            }
        }
    }

    private func fetchSnapshotPage(acknowledging id: String? = nil) async {
        let result: Result<ChatPage, Refusal> = await SessionSheetModel.get(pageURL(""))
        guard !Task.isCancelled else { return }
        switch result {
        case .success(let rows): applyPage(rows, acknowledging: id)
        case .failure(let failure):
            if let id { history.acknowledge(id) }
            lostConnection()
            readError = chatFailure(failure)
        }
    }

    private func streamChatEvents() async {
        while !Task.isCancelled {
            let wsURL = endpoints.chatWS(id: short, after: cursor.last)
            let task = URLSession.shared.webSocketTask(with: wsURL)
            task.maximumMessageSize = 16 << 20
            task.resume()
            var connectedOnce = false
            while !Task.isCancelled {
                do {
                    let msg = try await task.receive()
                    connectedOnce = true
                    let data: Data
                    switch msg {
                    case .data(let d): data = d
                    case .string(let s): data = Data(s.utf8)
                    @unknown default: continue
                    }
                    guard let ev = try? JSONDecoder().decode(ChatStreamEvent.self, from: data) else {
                        cursor.reset()
                        break
                    }
                    switch cursor.receive(ev) {
                    case .ignore: continue
                    case .reload: throw URLError(.cannotDecodeContentData)
                    case .apply: break
                    }
                    for update in ev.updates ?? [] where update.event.type == "TEXT_MESSAGE_CONTENT" {
                        guard let id = update.event.messageId, let delta = update.event.delta,
                              history.applyDelta(itemID: id, delta: delta, offset: update.offset) else {
                            cursor.reset()
                            throw URLError(.cannotDecodeContentData)
                        }
                    }
                    handleStreamEvent(ev)
                } catch {
                    break
                }
            }
            task.cancel(with: .goingAway, reason: nil)
            guard !Task.isCancelled else { return }
            if connectedOnce { lostConnection() }
            if !connectedOnce {
                // Fallback periodic refresh if WebSocket is unavailable in a test stand.
                await fetchSnapshotPage()
                try? await Task.sleep(for: .seconds(1))
            } else {
                try? await Task.sleep(for: .milliseconds(350))
            }
        }
    }

    private func handleStreamEvent(_ ev: ChatStreamEvent) {
        switch ev.kind {
        case "snapshot":
            applyPage(ChatPage(controls: ev.controls, entries: ev.entries, next: ev.next))
            if let reqs = ev.requests { pending.applyStreamRequests(reqs) }
            if let q = ev.queue { queuedItems = q }
            if let p = ev.queuePaused { queuePaused = p }
        case "text_delta":
            if let itemID = ev.itemId, let delta = ev.delta {
                history.applyDelta(itemID: itemID, delta: delta)
            }
        case "entry_upsert":
            if let entry = ev.entry {
                history.upsert(entry)
            }
        case "offline":
            lostConnection()
        case "live", "controls_updated":
            if ev.kind == "live" {
                if let warning = ev.controls?.historyWarning, warning != "legacy" {
                    readError = strings["chat_" + warning]
                } else if disconnected {
                    readError = ""
                }
                disconnected = false
                for entry in ev.entries ?? [] { history.upsert(entry) }
            }
            if let ctrl = ev.controls {
                controls = ctrl
                draft.updateCommands(commands)
                if !posting && !ctrl.working {
                    sentAt = nil
                    stopping = false
                }
            }
        case "requests_updated":
            if let reqs = ev.requests {
                pending.applyStreamRequests(reqs)
            }
        case "queue_updated":
            queuedItems = ev.queue ?? []
            queuePaused = ev.queuePaused ?? false
        case "view_changed":
            if let mode = ev.viewMode {
                pending.terminalMode = (mode == "terminal")
            }
        case "refresh":
            Task { await fetchSnapshotPage() }
        default:
            break
        }
    }

    private func pageURL(_ cursor: String) -> URL {
        var url = URLComponents(url: endpoints.conversation(id: short), resolvingAgainstBaseURL: false)!
        let items = (url.queryItems ?? []) + [URLQueryItem(name: "cursor", value: cursor)]
        url.queryItems = items
        url.percentEncodedQuery = url.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
        return url.url!
    }

    private func openWikiTarget(_ rawTarget: String) {
        let target = rawTarget.removingPercentEncoding ?? rawTarget
        if let snap = snapshot {
            if let card = snap.cards.first(where: { $0.id == target || ($0.path ?? "").hasSuffix("/\(target).md") }),
               let path = card.path {
                onOpenCard?(path)
                return
            }
        }
        onOpenDoc?(target)
    }

    private var timeline: some View {
        ScrollViewReader { reader in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 14) {
                    if !history.next.isEmpty {
                        Button(strings["chat_earlier"]) { older = history.next }
                            .disabled(!older.isEmpty)
                        if !olderError.isEmpty { Text(olderError).foregroundStyle(Design.danger) }
                    }
                    ForEach(history.groups) { group in
                        let activeGroup = history.isActive(group, working: active)
                        if group.tools.isEmpty {
                            ChatRow(entry: group.first, active: activeGroup, provider: provider, strings: strings,
                                    previews: draft.previews[group.first.id], onWikiLink: openWikiTarget)
                        } else {
                            ToolSummary(group: group, active: activeGroup, short: short, endpoints: endpoints, t: strings)
                        }
                    }
                    RequestsView(model: pending, inChat: true)
                    Color.clear.frame(height: 1).id("chat-bottom")
                }
                .padding(.top, 10)
                .frame(maxWidth: 760)
                .padding(.horizontal, 12)
                .frame(maxWidth: .infinity)
            }
            .defaultScrollAnchor(.bottom, for: .alignment)
            .defaultScrollAnchor(.bottom, for: .initialOffset)
            .simultaneousGesture(TapGesture().onEnded { _ = draft.dismissMenu() })
            .task(id: older) {
                let cursor = older
                guard !cursor.isEmpty else { return }
                let result: Result<ChatPage, Refusal> = await SessionSheetModel.get(pageURL(cursor))
                guard !Task.isCancelled, older == cursor else { return }
                older = ""
                guard history.next == cursor else { return }
                switch result {
                case .failure(let failure): olderError = chatFailure(failure)
                case .success(let page):
                    olderError = ""
                    let anchor = history.groups.first?.id
                    scroll.moved(distance: .infinity)
                    history.prepend(page)
                    if let anchor { reader.scrollTo(anchor, anchor: .top) }
                }
            }
            .onScrollPhaseChange { _, phase, context in
                if phase == .idle && scrolling {
                    let g = context.geometry
                    scroll.moved(distance: g.contentSize.height - g.visibleRect.maxY)
                }
                scrolling = phase == .interacting || phase == .decelerating
            }
            .onScrollGeometryChange(for: CGFloat.self) { $0.contentSize.height } action: { _, _ in
                if scroll.following && !scrolling { reader.scrollTo("chat-bottom", anchor: .bottom) }
            }
            .overlay(alignment: .bottomTrailing) {
                if !scroll.following {
                    Button {
                        scroll = ChatScroll()
                        reader.scrollTo("chat-bottom", anchor: .bottom)
                    } label: { Image(systemName: "arrow.down") }
                    .buttonStyle(.glass).help(strings["chat_latest"]).accessibilityLabel(strings["chat_latest"])
                    .padding(10)
                }
            }
        }
    }

    private var modelName: String {
        guard let controls, !controls.model.isEmpty else { return session?.model ?? provider }
        return controls.models?.first { $0.modelId == controls.model }?.name ?? controls.model
    }

    private var status: String {
        if pending.resumingChat || pending.resumingTerminal { return strings["dock_resuming"] }
        if disconnected { return strings["chat_offline"] }
        if waiting { return strings["dock_state_waiting"] }
        if stopping { return strings["chat_stopping"] }
        if changing || controls?.changing == true { return strings["chat_switching"] }
        if session?.isResumable == true { return strings["dock_state_stopped"] }
        if busy {
            guard sentAt == nil || controls?.working == true, let last = history.groups.last else { return strings["chat_wait"] }
            if last.first.role == "thinking" && last.first.streaming == true { return strings["chat_thinking_live"] }
            if last.first.role == "assistant" && last.first.streaming == true { return strings["chat_replying"] }
            if let tool = last.current { return tool.label(strings) }
            return strings["chat_wait"]
        }
        if state == .failed || history.entries.last?.role == "error" { return strings["chat_failed"] }
        if controls != nil || state == .idle { return strings["chat_ready"] }
        return strings[state.wordKey]
    }

    @ViewBuilder private var progress: some View {
        HStack(spacing: 7) {
            if busy && !waiting || changing {
                ProgressView().controlSize(.small)
            } else {
                Circle().fill(waiting || disconnected || state == .failed ? Design.attn : (session?.isResumable == true ? Design.textMuted : Design.ok))
                    .frame(width: 7, height: 7)
            }
            Text(status).lineLimit(2)
            if active, let start = turnStart {
                Text(start, style: .timer).monospacedDigit().fixedSize()
            }
        }.font(Design.ui(Design.fsSm, .medium)).foregroundStyle(Design.textMuted)
    }

    @ViewBuilder private var queueDrawer: some View {
        if !queuedItems.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                HStack {
                    Label(queuePaused ? strings["chat_queue_paused"] : "\(strings["chat_queue_title"]) (\(queuedItems.count))",
                          systemImage: queuePaused ? "pause.circle.fill" : "tray.full")
                        .font(Design.ui(Design.fsXs, .semibold))
                        .foregroundStyle(queuePaused ? Design.attn : Design.textMuted)
                    Spacer()
                    if queuePaused {
                        Button(strings["chat_queue_resume"]) {
                            Task {
                                if let res = await mutateQueue(QueueMutation(action: "resume")) {
                                    queuedItems = res.queue ?? []
                                    queuePaused = res.queuePaused ?? false
                                }
                            }
                        }
                        .buttonStyle(ChipButtonStyle())
                    }
                }
                ForEach(queuedItems) { item in
                    HStack(spacing: 8) {
                        if let target = item.target, !target.isEmpty {
                            Text(target).font(Design.mono(Design.fs2xs, .semibold)).foregroundStyle(accent.strong)
                        }
                        Text(item.text).font(Design.ui(Design.fsXs)).lineLimit(1).truncationMode(.tail)
                        Spacer(minLength: 4)
                        Button {
                            Task {
                                if let res = await mutateQueue(QueueMutation(action: "remove", id: item.id)) {
                                    queuedItems = res.queue ?? []
                                    queuePaused = res.queuePaused ?? false
                                }
                            }
                        } label: {
                            Image(systemName: "xmark").font(.caption2)
                        }
                        .buttonStyle(.plain)
                        .foregroundStyle(Design.textMuted)
                    }
                    .padding(.horizontal, 8)
                    .padding(.vertical, 5)
                    .background(Design.neutralSoft, in: RoundedRectangle(cornerRadius: 7))
                }
            }
            .padding(8)
            .background(Design.surface, in: RoundedRectangle(cornerRadius: 10))
        }
    }

    private var composer: some View {
        VStack(alignment: .leading, spacing: 8) {
            queueDrawer
            if !readError.isEmpty { Text(readError).foregroundStyle(Design.danger) }
            if !error.isEmpty { Text(error).foregroundStyle(Design.danger) }
            if !draft.error.isEmpty { Text(draft.error).foregroundStyle(Design.danger) }
            if draft.retryAvailable {
                HStack {
                    Button(strings["chat_restore"]) { draft.recover() }
                        .disabled(!draft.text.isEmpty || !draft.pictures.isEmpty)
                    Button(strings["chat_keep"]) { draft.keepCurrent() }
                }
            }
            if waiting {
                Label(strings["chat_paused"], systemImage: "pause.circle")
                    .font(.callout).foregroundStyle(Design.attn)
            } else {
                if !draft.pictures.isEmpty { thumbnails.disabled(pending.resumingChat) }
                if !unifiedSuggestions.isEmpty { suggestionList }
                else if !supported && draft.dismissed != draft.text {
                    Text(strings["chat_unavailable"]).font(.callout).foregroundStyle(Design.attn)
                } else if let command = commands.first(where: { draft.text == "/" + $0.name + " " }),
                          let hint = command.input?.hint {
                    Text("\(strings["chat_arguments"]) · \(hint)").font(.callout).foregroundStyle(Design.textMuted)
                }
                ChatInput(draft: draft, menu: unifiedSuggestions, blocked: !(canSendImmediate || canEnqueue),
                          send: {
                              if busy {
                                  send(interrupt: false, mode: "steer")
                              } else {
                                  send(interrupt: false)
                              }
                          },
                          enqueue: {
                              if busy {
                                  if canEnqueue { send(interrupt: false, mode: "queue") }
                              } else {
                                  send(interrupt: false)
                              }
                          },
                          interrupt: busy ? { if canInterrupt { send(interrupt: true) } } : nil,
                          paste: { draft.add($0, clipboard: true, strings: strings) })
                    .disabled(pending.resumingChat || pending.resumingTerminal)
                    .onAppear { pending.chatDraft = draft }
                    .task {
                        await Task.yield()
                        if !Task.isCancelled && !showingTerminal { draft.focus += 1 }
                    }
                    .onDisappear { if pending.chatDraft === draft { pending.chatDraft = nil } }
                    .frame(height: draft.height)
                    .overlay(alignment: .topLeading) {
                        if draft.text.isEmpty {
                            Text(strings["chat_message_hint"]).font(Design.ui(15)).padding(5).lineLimit(1)
                                .foregroundStyle(Design.textFaint).allowsHitTesting(false)
                        }
                    }
                    .accessibilityLabel(strings["chat_message"])
            }
            if session != nil { progress }
            if let meta = controls?.session {
                SessionStatusLine(meta: meta, strings: strings, commands: commands,
                                  change: changePermission, run: runCommand)
                    .popover(isPresented: $draft.showPermissions, arrowEdge: .top) {
                        permissionList(meta.availablePermissions ?? [])
                            .padding(14)
                            .frame(minWidth: 260)
                    }
            }
            HStack(spacing: 8) {
                if controls?.images != false {
                    icon("paperclip", strings["chat_attach"]) { draft.pick(strings) }
                        .disabled(waiting || posting || pending.resumingTerminal || draft.pictures.count >= 4)
                }
                if let controls, !(controls.models ?? []).isEmpty {
                    Button {
                        draft.showEfforts = false
                        draft.showPermissions = false
                        draft.showModels.toggle()
                    } label: {
                        HStack(spacing: 5) {
                            Text(modelName).lineLimit(1).truncationMode(.middle)
                            Image(systemName: "chevron.up.chevron.down").font(.caption)
                        }
                        .font(Design.ui(13.5, .medium))
                        .padding(.horizontal, 12)
                        .frame(minHeight: 36)
                        .background(Design.neutralSoft, in: Capsule())
                        .overlay(Capsule().strokeBorder(Design.border, lineWidth: 1))
                        .contentShape(Capsule())
                    }
                    .buttonStyle(.plain)
                    .help(strings["chat_models"])
                    .disabled(busy || waiting || changing || posting || controls.changing)
                    .popover(isPresented: $draft.showModels, arrowEdge: .top) {
                        modelList(controls)
                            .padding(14)
                            .frame(width: 300)
                    }
                } else {
                    Text(modelName).font(Design.ui(13.5, .medium)).lineLimit(1).truncationMode(.middle)
                }
                if !availableEfforts.isEmpty {
                    Button {
                        draft.showModels = false
                        draft.showPermissions = false
                        draft.showEfforts.toggle()
                    } label: {
                        HStack(spacing: 5) {
                            Text(controls?.effort ?? strings["chat_effort"]).lineLimit(1)
                            Image(systemName: "chevron.up.chevron.down").font(.caption)
                        }
                        .font(Design.ui(13.5, .medium))
                        .padding(.horizontal, 12)
                        .frame(minHeight: 36)
                        .background(Design.neutralSoft, in: Capsule())
                        .overlay(Capsule().strokeBorder(Design.border, lineWidth: 1))
                        .contentShape(Capsule())
                    }
                    .buttonStyle(.plain)
                    .help(strings["chat_effort"])
                    .disabled(busy || waiting || changing || posting || controls?.changing == true)
                    .popover(isPresented: $draft.showEfforts, arrowEdge: .top) {
                        effortList(availableEfforts)
                            .padding(14)
                            .frame(width: 220)
                    }
                }
                Spacer(minLength: 0)
                let actions = ChatComposerActions(busy: busy, hasDraft: hasDraftContent, canSteer: controls?.canSteer != false)
                if actions.queue {
                    Button(strings["chat_queue_add"]) { send(interrupt: false, mode: "queue") }
                        .buttonStyle(CapsuleButtonStyle(height: 36))
                        .help(strings["chat_queue_hint"])
                        .disabled(!canEnqueue)
                }
                if actions.primary == .stop {
                    icon("stop.fill", strings["agy_interrupt"], primary: true) { send(interrupt: true) }
                        .disabled(!canInterrupt)
                } else {
                    icon("arrow.up", strings[busy ? "chat_send_now_hint" : "request_send"], primary: true) {
                        send(interrupt: false, mode: busy ? "steer" : nil)
                    }
                    .disabled(!canSendImmediate)
                }
            }
            .font(Design.ui(13.5, .medium))
        }
        .padding(12)
        .background(Design.surfaceRaised, in: RoundedRectangle(cornerRadius: Design.radiusXl))
        .overlay {
            RoundedRectangle(cornerRadius: Design.radiusXl)
                .strokeBorder(draft.focused ? accent.strong : Design.textMuted.opacity(0.52),
                              lineWidth: draft.focused ? 2 : 1)
                .allowsHitTesting(false)
        }
    }

    private func icon(_ name: String, _ label: String, primary: Bool = false, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: name).font(.system(size: 17, weight: .semibold))
                .foregroundStyle(primary ? Color.white : Design.text)
                .frame(width: 38, height: 38)
                .background(primary ? accent.color : Design.neutralSoft, in: Circle())
                .contentShape(Circle())
        }.buttonStyle(.plain).fixedSize().help(label).accessibilityLabel(label)
    }

    private var thumbnails: some View {
        ScrollView(.horizontal) {
            HStack {
                ForEach(draft.pictures) { picture in
                    Image(nsImage: picture.preview).resizable().scaledToFit().frame(width: 76, height: 66)
                        .background(Design.neutralSoft, in: RoundedRectangle(cornerRadius: 8))
                        .overlay(alignment: .topTrailing) {
                            Button { draft.pictures.removeAll { $0.id == picture.id } } label: {
                                Image(systemName: "xmark.circle.fill").font(.title2).symbolRenderingMode(.palette)
                                    .foregroundStyle(.white, Color.black.opacity(0.72)).frame(width: 30, height: 30)
                            }.buttonStyle(.plain).help(strings["chat_remove"]).accessibilityLabel(strings["chat_remove"])
                        }
                }
            }
        }.fixedSize(horizontal: false, vertical: true)
    }

    private func modelList(_ controls: ChatControls) -> some View {
        VStack(alignment: .leading) {
            Text(strings["chat_models"]).font(.callout.bold())
            ScrollView {
                VStack(spacing: 3) {
                    ForEach(controls.models ?? []) { model in
                        Button { changeModel(model.id) } label: {
                            HStack {
                                Text(model.name)
                                Spacer()
                                if controls.model == model.id { Image(systemName: "checkmark").foregroundStyle(accent.color) }
                            }.padding(9).background(controls.model == model.id ? accent.soft : Color.clear, in: RoundedRectangle(cornerRadius: 8))
                                .contentShape(Rectangle())
                        }.buttonStyle(.plain)
                    }
                }
            }.frame(height: min(175, CGFloat(controls.models?.count ?? 0) * 39))
        }
    }

    private func effortList(_ efforts: [String]) -> some View {
        VStack(alignment: .leading) {
            Text(strings["chat_effort"]).font(.callout.bold())
            VStack(spacing: 3) {
                ForEach(efforts, id: \.self) { eff in
                    Button { changeEffort(eff) } label: {
                        HStack {
                            Text(eff)
                            Spacer()
                            if controls?.effort == eff { Image(systemName: "checkmark").foregroundStyle(accent.color) }
                        }.padding(8).background(controls?.effort == eff ? accent.soft : Color.clear, in: RoundedRectangle(cornerRadius: 8))
                            .contentShape(Rectangle())
                    }.buttonStyle(.plain)
                }
            }
        }
    }

    private func permissionList(_ modes: [String]) -> some View {
        VStack(alignment: .leading) {
            Text(strings["chat_permissions"]).font(.callout.bold())
            if modes.isEmpty {
                Text(controls?.session?.permissionMode ?? "—").foregroundStyle(Design.textMuted)
            }
            VStack(spacing: 3) {
                ForEach(modes, id: \.self) { mode in
                    let current = controls?.session?.permissionMode == mode
                    Button { changePermission(mode) } label: {
                        HStack {
                            Text(mode).font(.body.monospaced())
                            Spacer()
                            if current { Image(systemName: "checkmark").foregroundStyle(accent.color) }
                        }.padding(8).background(current ? accent.soft : Color.clear, in: RoundedRectangle(cornerRadius: 8))
                            .contentShape(Rectangle())
                    }.buttonStyle(.plain)
                }
            }
        }
    }

    private var suggestionList: some View {
        let items = unifiedSuggestions
        return VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text(items.first?.kind == .command ? strings["chat_commands"] : strings["chat_mentions"])
                    .font(Design.ui(13.5, .semibold))
                Spacer()
                if items.first?.kind == .command {
                    Text(strings["chat_slash_keys"]).font(Design.ui(11.5)).foregroundStyle(Design.textFaint)
                }
            }
            ScrollViewReader { proxy in
                ScrollView {
                    VStack(spacing: 3) {
                        ForEach(Array(items.enumerated()), id: \.offset) { offset, item in
                            Button { draft.applySuggestion(item) } label: {
                                HStack(alignment: .firstTextBaseline, spacing: 10) {
                                    Text(item.label).font(Design.mono(13.5, .semibold))
                                        .frame(minWidth: item.kind == .command ? 124 : 0, alignment: .leading)
                                    if !item.hint.isEmpty {
                                        Text(item.hint).font(Design.mono(12)).foregroundStyle(Design.textFaint)
                                    }
                                    if !item.subtitle.isEmpty {
                                        Text(item.subtitle).font(Design.ui(13)).foregroundStyle(Design.textMuted).lineLimit(1).truncationMode(.tail)
                                    }
                                    Spacer(minLength: 0)
                                }
                                .padding(.horizontal, 10)
                                .padding(.vertical, 7)
                                .background(draft.index == offset ? accent.soft : Color.clear, in: RoundedRectangle(cornerRadius: 8))
                                .contentShape(Rectangle())
                            }.buttonStyle(.plain).id(offset)
                        }
                    }
                }
                .onChange(of: draft.index) { _, value in proxy.scrollTo(value) }
                .frame(height: min(260, CGFloat(items.count) * 35))
            }
        }
        .padding(10)
        .background(Design.surfaceRaised, in: RoundedRectangle(cornerRadius: 12))
        .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(Design.borderStrong, lineWidth: 1))
        .shadow(color: Color.black.opacity(0.24), radius: 12, y: 4)
    }
}

private struct ChatRow: View {
    let entry: ChatEntry
    let active: Bool
    let provider: String
    let strings: Strings
    let previews: [NSImage]?
    var onWikiLink: ((String) -> Void)? = nil
    @Environment(\.accent) private var accent

    @ViewBuilder var body: some View {
        switch entry.role {
        case "assignment":
            DisclosureGroup(strings["chat_assignment"]) {
                Text(verbatim: entry.text).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
            }.font(.callout).foregroundStyle(Design.textMuted)
        case "thinking":
            ThinkingRow(entry: entry, active: active, strings: strings)
        case "user":
            VStack(alignment: .leading, spacing: 5) {
                if let previews {
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 76))]) {
                        ForEach(previews.indices, id: \.self) { i in
                            Image(nsImage: previews[i]).resizable().scaledToFit().frame(maxHeight: 92)
                                .accessibilityLabel(strings["chat_images"])
                        }
                    }.frame(maxWidth: min(330, CGFloat(previews.count) * 96))
                } else if let count = entry.imageCount, count > 0 {
                    Label("\(strings["chat_images"]) · \(count)", systemImage: "photo")
                }
                if !entry.text.isEmpty { Text(verbatim: entry.text).textSelection(.enabled).font(Design.ui(14)) }
                if entry.delivery == "sending" {
                    Text(strings["chat_sending"]).font(Design.ui(Design.fs2xs)).foregroundStyle(Design.textFaint)
                }
            }
                .padding(.horizontal, 14).padding(.vertical, 10)
                .background(accent.soft, in: RoundedRectangle(cornerRadius: Design.radiusLg))
                .opacity(entry.delivery == "sending" ? 0.7 : 1)
                .padding(.leading, 26).frame(maxWidth: .infinity, alignment: .trailing)
        case "system":
            VStack(alignment: .leading, spacing: 4) {
                Label("fleetdeck", systemImage: "terminal").font(Design.ui(Design.fs2xs, .semibold)).foregroundStyle(Design.textFaint)
                MarkdownFlow(text: MarkdownRenderer.render(Markdown.parse(entry.text), images: [:], style: .doc)) { _ in }
            }
            .padding(10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Design.neutralSoft, in: RoundedRectangle(cornerRadius: Design.radius))
        case "assistant":
            VStack(alignment: .leading, spacing: 6) {
                HStack {
                    Text(provider).font(Design.ui(Design.fsSm, .semibold))
                    if entry.delivery == "interrupted" {
                        Text(strings["chat_interrupted"]).font(Design.ui(Design.fsXs))
                    } else if entry.streaming == true {
                        ProgressView().controlSize(.mini)
                    }
                    Spacer()
                    Button {
                        NSPasteboard.general.clearContents()
                        NSPasteboard.general.setString(entry.text, forType: .string)
                    } label: { Image(systemName: "doc.on.doc") }
                    .buttonStyle(.plain).help(strings["chat_copy"]).accessibilityLabel(strings["chat_copy"])
                }.foregroundStyle(Design.textMuted)
                MarkdownFlow(text: MarkdownRenderer.render(Markdown.parse(ChatLinks.enrichMarkdown(entry.text)), images: [:], style: .doc)) { url in
                    if url.scheme?.lowercased() == "fleetdeck", url.host?.lowercased() == "wiki" {
                        let target = url.path.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
                        if !target.isEmpty { onWikiLink?(target) }
                        return
                    }
                    guard let scheme = url.scheme?.lowercased(), ["https", "http"].contains(scheme) else { return }
                    NSWorkspace.shared.open(url)
                }
            }
        case "team":
            HStack(spacing: 8) {
                Image(systemName: "person.2.fill").foregroundStyle(accent.strong)
                if let msg = entry.teamMessage {
                    Text("\(msg.from) → \(msg.to)").font(Design.mono(Design.fsXs, .semibold)).foregroundStyle(accent.strong)
                }
                Text(verbatim: entry.text).font(Design.ui(Design.fsSm)).textSelection(.enabled)
            }
            .padding(10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Design.neutralSoft, in: RoundedRectangle(cornerRadius: Design.radius))
        case "cancelled":
            Label(strings["chat_cancelled"], systemImage: "stop.circle").foregroundStyle(Design.textMuted)
        case "expiredPermission":
            Label(strings["agy_permission_expired"], systemImage: "lock").foregroundStyle(Design.attn)
        case "interruptedQuestion":
            VStack(alignment: .leading) {
                Label(strings["agy_question_interrupted"], systemImage: "questionmark.bubble").foregroundStyle(Design.attn)
                Text(verbatim: entry.text).textSelection(.enabled)
            }
        default:
            Text(verbatim: entry.text).textSelection(.enabled)
                .foregroundStyle(entry.role == "error" ? Design.danger : Design.textMuted)
        }
    }
}

/// A provider-published summary follows the same turn as its tools.
private struct ThinkingRow: View {
    let entry: ChatEntry
    let active: Bool
    let strings: Strings
    @State private var disclosure = ChatDisclosure()
    @Environment(\.accent) private var accent

    private var live: Bool { active && entry.streaming == true }
    private var expanded: Bool { disclosure.open(active: active) }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Button {
                disclosure.set(!expanded, active: active)
            } label: {
                HStack(spacing: 7) {
                    if live {
                        ProgressView().controlSize(.mini)
                    } else {
                        Image(systemName: "brain")
                            .font(.system(size: 12.5, weight: .semibold))
                            .foregroundStyle(accent.strong)
                    }
                    Text(strings[live ? "chat_thinking_live" : "chat_thinking_done"])
                        .font(Design.ui(13, .semibold))
                        .foregroundStyle(live ? accent.strong : Design.textMuted)
                    Image(systemName: expanded ? "chevron.down" : "chevron.right")
                        .font(.system(size: 10.5, weight: .semibold))
                        .foregroundStyle(Design.textFaint)
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, 10)
                .frame(minHeight: 28)
                .background(Design.neutralSoft, in: Capsule())
                .contentShape(Capsule())
            }
            .buttonStyle(.plain)
            .fixedSize()

            if expanded, !entry.text.isEmpty {
                Text(verbatim: entry.text)
                    .font(Design.ui(13))
                    .foregroundStyle(Design.textMuted)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.leading, 12)
                    .overlay(alignment: .leading) {
                        RoundedRectangle(cornerRadius: 1.5)
                            .fill(live ? accent.color.opacity(0.6) : Design.borderStrong)
                            .frame(width: 3)
                    }
            }
        }
    }
}

private struct ToolSummary: View {
    let group: ChatGroup
    let active: Bool
    @State private var disclosure = ChatDisclosure()
    let short: String
    let endpoints: PanelEndpoints
    let t: Strings

    var body: some View {
        DisclosureGroup(isExpanded: Binding(
            get: { disclosure.open(active: active) },
            set: { disclosure.set($0, active: active) }
        )) {
            VStack(alignment: .leading, spacing: 8) {
                ForEach(group.tools) { entry in
                    ToolDetailCard(entry: entry, short: short, endpoints: endpoints, t: t)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading).padding(.vertical, 6)
        } label: {
            HStack(spacing: 6) {
                Image(systemName: group.failed ? "exclamationmark.triangle" : "wrench.and.screwdriver")
                Text("\(t["chat_done"]) \(group.completed)/\(group.tools.count)")
                if group.totalAdditions > 0 || group.totalDeletions > 0 {
                    Text("+\(group.totalAdditions)").foregroundStyle(Design.ok).monospacedDigit()
                    Text("-\(group.totalDeletions)").foregroundStyle(Design.danger).monospacedDigit()
                }
                if group.failed { Text(t["chat_failed"]).bold() }
                if let current = group.current { Text(current.label(t)).foregroundStyle(Design.text) }
            }.foregroundStyle(group.failed ? Design.danger : Design.textMuted)
        }
        .font(Design.ui(13))
    }
}

private struct ToolDetailCard: View {
    let entry: ChatEntry
    let short: String
    let endpoints: PanelEndpoints
    let t: Strings
    @State private var expanded = false
    @State private var fullOutput: String?
    @State private var loadingOutput = false

    var body: some View {
        let tool = ChatTool(entry.text, detail: entry.tool)
        let detail = entry.tool
        VStack(alignment: .leading, spacing: 5) {
            if let detail, detail.expandable {
                Button { expanded.toggle() } label: {
                    header(tool, detail)
                }
                .buttonStyle(.plain)
                .accessibilityValue(Text(expanded ? t["chat_collapse"] : t["chat_expand"]))
                if expanded {
                    details(detail)
                        .task(id: detail) { await loadOutput(detail) }
                        .onDisappear { fullOutput = nil }
                }
            } else {
                header(tool, detail)
            }
        }
        .padding(.vertical, 3)
    }

    private func header(_ tool: ChatTool, _ detail: ChatToolDetail?) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            if detail?.expandable == true {
                Image(systemName: expanded ? "chevron.down" : "chevron.right")
                    .foregroundStyle(Design.textMuted)
            }
            if tool.failed {
                Image(systemName: "exclamationmark.circle.fill").foregroundStyle(Design.danger)
            }
            Text(detail?.name ?? t["chat_\(tool.action)"]).fontWeight(.semibold).lineLimit(expanded ? nil : 1)
            if !expanded, let target = detail?.displayTarget {
                Text(verbatim: target).font(Design.mono(Design.fs2xs)).lineLimit(1).truncationMode(.middle)
            }
            Spacer(minLength: 4)
            if let add = detail?.additions, let del = detail?.deletions, add > 0 || del > 0 {
                Text("+\(add)").foregroundStyle(Design.ok).monospacedDigit()
                Text("-\(del)").foregroundStyle(Design.danger).monospacedDigit()
            }
            if let dur = detail?.durationMs, dur > 0 {
                Text("\(dur)ms").font(Design.mono(Design.fs2xs)).foregroundStyle(Design.textFaint)
            }
            Text(t["chat_\(tool.status)"]).font(Design.ui(Design.fsXs)).foregroundStyle(Design.textMuted)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
    }

    private func details(_ detail: ChatToolDetail) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            if let target = detail.displayTarget { Text(verbatim: target) }
            if let tail = detail.errorTail, !tail.isEmpty {
                Text(verbatim: tail).foregroundStyle(Design.danger)
            }
            if let diff = detail.diff, !diff.isEmpty {
                ScrollView([.horizontal, .vertical]) {
                    VStack(alignment: .leading, spacing: 2) {
                        ForEach(Array(diff.components(separatedBy: "\n").enumerated()), id: \.offset) { _, line in
                            Text(verbatim: line).foregroundStyle(diffColor(line))
                        }
                    }
                }.frame(maxHeight: 220)
            }
            if loadingOutput {
                ProgressView().controlSize(.small)
            } else if let fullOutput {
                ScrollView {
                    Text(verbatim: fullOutput).frame(maxWidth: .infinity, alignment: .leading)
                }.frame(maxHeight: 220)
            }
        }
        .font(Design.mono(Design.fs2xs))
        .textSelection(.enabled)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(8)
        .background(Design.surface, in: RoundedRectangle(cornerRadius: 6))
    }

    private func diffColor(_ line: String) -> Color {
        if line.hasPrefix("+") && !line.hasPrefix("+++") { return Design.ok }
        if line.hasPrefix("-") && !line.hasPrefix("---") { return Design.danger }
        if line.hasPrefix("@@") { return Design.attn }
        return Design.textMuted
    }

    private func loadOutput(_ detail: ChatToolDetail) async {
        fullOutput = nil
        loadingOutput = detail.hasFullOutput == true
        guard loadingOutput else { return }
        struct Resp: Decodable, Sendable { let output: String? }
        let url = endpoints.toolOutput(id: short, itemID: entry.id)
        let response: Result<Resp, Refusal> = await SessionSheetModel.get(url)
        guard !Task.isCancelled else { return }
        loadingOutput = false
        if case .success(let result) = response, let text = result.output, !text.isEmpty {
            fullOutput = text
        } else {
            fullOutput = t["chat_output_unavailable"]
        }
    }
}
