import AppKit
import FleetdeckCore
import SwiftUI

/// The owning sheet keeps the terminal and pending requests. Switching modes
/// never replays a prompt. Antigravity hands off only between turns.
struct ExecutorChat: View {
    let short: String
    let endpoints: PanelEndpoints
    let strings: Strings
    let snapshot: Snapshot?
    @Bindable var pending: RequestModel
    let terminal: LiveTerminal?
    let placed: (LiveTerminal) -> Void
    @State private var history = ChatHistory()
    @State private var older = ""
    @State private var olderError = ""
    @State var draft = ChatDraft()
    @State private var controls: ChatControls?
    @State private var sentAt: Date?
    @State private var changing = false
    @State private var stopping = false
    @State private var revision = 0
    @State private var posting = false
    @State private var error = ""
    @State private var readError = ""
    @State private var scroll = ChatScroll()
    @State private var scrolling = false
    @Environment(\.accent) private var accent

    private var showingTerminal: Bool {
        guard pending.terminalMode, terminal != nil else { return false }
        return !agy || controls?.terminal == true ||
            (controls?.canOpenTerminal == true && !posting && !busy && !waiting && !changing)
    }
    private var waiting: Bool { !pending.requests.isEmpty || pending.answering }
    private var session: Session? { snapshot?.sessions.first { $0.short == short } }
    private var state: SessionHead.State { SessionHead.of(snapshot, short: short).state }
    private var provider: String {
        if short.hasPrefix("antigravity:") { return "Antigravity" }
        if short.hasPrefix("codex:") { return "Codex" }
        if short.hasPrefix("junie:") { return snapshot?.junieLabel(helper: false) ?? "Junie" }
        return "Claude Code"
    }

    private var agy: Bool { short.hasPrefix("antigravity:") }
    private var commands: [ChatCommand] { controls?.commands ?? [] }
    private var suggestions: [ChatCommand] { draft.suggestions }
    private var supported: Bool { !agy || ChatCommand.supported(draft.text, commands) }
    private var busy: Bool { sentAt != nil || controls?.working == true }
    private var canSend: Bool {
        !posting && !changing && controls?.changing != true && !waiting && !draft.retryAvailable && supported &&
        session?.isLive == true && (!agy || (!busy && controls != nil)) &&
        (!draft.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !draft.pictures.isEmpty)
    }

    private struct Message: Encodable, Sendable {
        var text = ""
        var interrupt = false
        var model: String?
        var images: [ChatPicture.Payload]?
        var clientId: String?
    }

    private func send(interrupt: Bool) {
        guard !posting, interrupt || canSend else { return }
        let pictures = interrupt ? [] : draft.pictures
        let message = Message(text: interrupt ? "" : draft.text, interrupt: interrupt,
                              images: pictures.isEmpty ? nil : pictures.map(\.payload),
                              clientId: agy && !interrupt ? UUID().uuidString.lowercased() : nil)
        posting = true
        stopping = interrupt
        if agy && !interrupt { sentAt = Date() }
        error = ""
        draft.error = ""
        draft.showModels = false
        Task {
            let failure = await SessionSheetModel.post(endpoints.conversation(id: short), message)
            posting = false
            revision += 1
            if let failure {
                sentAt = nil
                stopping = false
                error = failure.text + " " + strings["chat_again"]
            } else if !interrupt {
                if draft.text == message.text { draft.text = "" }
                if let id = message.clientId { draft.submitted(id, text: message.text, pictures: pictures) }
                let ids = Set(pictures.map(\.id))
                draft.pictures.removeAll { ids.contains($0.id) }
                draft.focus += 1
            }
        }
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
            draft.focus += 1
        }
    }

    var body: some View {
        VStack(spacing: Design.gap) {
            if let terminal {
                Picker(strings["chat_title"], selection: $pending.terminalMode) {
                    Text(strings["chat_title"]).tag(false)
                    Text(strings["team_terminal"]).tag(true)
                }
                .pickerStyle(.segmented).labelsHidden().fixedSize()
                if agy && (showingTerminal || controls?.terminal == true) {
                    Text(strings["chat_exit_terminal"]).font(.callout).foregroundStyle(Design.textMuted)
                } else if agy && pending.terminalMode {
                    Text(strings["chat_wait_terminal"]).font(.callout).foregroundStyle(Design.textMuted)
                }
                if showingTerminal {
                    TerminalHost(terminal: terminal) { view in
                        if agy && pending.terminalMode && !view.streamError.isEmpty { view.open() }
                        else { placed(view) }
                    }
                        .id(ObjectIdentifier(terminal))
                        .onDisappear {
                            if let responder = terminal.window?.firstResponder as? NSView, responder.isDescendant(of: terminal) {
                                terminal.window?.makeFirstResponder(nil)
                            }
                        }
                        .task {
                            await Task.yield()
                            guard showingTerminal, !Task.isCancelled else { return }
                            terminal.window?.makeFirstResponder(terminal.terminal)
                        }
                }
            }
            if !showingTerminal {
                if !pending.terminalError.isEmpty {
                    Text(pending.terminalError).font(.callout).foregroundStyle(Design.danger).textSelection(.enabled)
                }
                timeline
                composer.frame(maxWidth: 760).padding(.horizontal, Design.gap)
            }
        }
        .padding(.vertical, Design.gap)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .task(id: short) {
            while !Task.isCancelled {
                pending.pollRequests(nil)
                try? await Task.sleep(for: .seconds(1))
            }
        }
        .onChange(of: showingTerminal) { _, shown in
            if shown {
                pending.terminalError = ""
                draft.showModels = false
            } else if !waiting {
                draft.focus += 1
            }
        }
        .task(id: showingTerminal ? -1 : revision) {
            guard !showingTerminal else { return }
            let url = pageURL("")
            while !Task.isCancelled {
                let result: Result<ChatPage, Refusal> = await SessionSheetModel.get(url)
                guard !Task.isCancelled else { return }
                switch result {
                case .success(let rows):
                    readError = ""
                    history.refresh(rows)
                    if controls != rows.controls {
                        controls = rows.controls
                        draft.updateCommands(commands)
                    }
                    if !posting {
                        sentAt = nil
                        if controls?.working != true {
                            stopping = false
                            if agy { draft.settle(history.entries) }
                        }
                    }
                case .failure(let failure): readError = failure.text
                }
                try? await Task.sleep(for: .seconds(1))
            }
        }
    }

    private func pageURL(_ cursor: String) -> URL {
        var url = URLComponents(url: endpoints.conversation(id: short), resolvingAgainstBaseURL: false)!
        let items = (url.queryItems ?? []) + [URLQueryItem(name: "cursor", value: cursor)]
        url.queryItems = items
        url.percentEncodedQuery = url.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
        return url.url!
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
                        if group.tools.isEmpty {
                            ChatRow(entry: group.first, provider: provider, strings: strings, previews: draft.previews[group.first.id])
                        } else {
                            ToolSummary(group: group, t: strings)
                        }
                    }
                    RequestsView(model: pending, inChat: true)
                    if terminal != nil && needsTerminal {
                        Button(strings["chat_terminal"]) { pending.terminalMode = true }
                            .buttonStyle(CapsuleButtonStyle())
                    }
                    Color.clear.frame(height: 1).id("chat-bottom")
                }
                .padding(.top, 10)
                .frame(maxWidth: 760)
                .padding(.horizontal, 12)
                .frame(maxWidth: .infinity)
            }
            .defaultScrollAnchor(.bottom, for: .alignment)
            .defaultScrollAnchor(.bottom, for: .initialOffset)
            .task(id: older) {
                let cursor = older
                guard !cursor.isEmpty else { return }
                let result: Result<ChatPage, Refusal> = await SessionSheetModel.get(pageURL(cursor))
                guard !Task.isCancelled, older == cursor else { return }
                older = ""
                guard history.next == cursor else { return }
                switch result {
                case .failure(let failure): olderError = failure.text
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

    private var needsTerminal: Bool {
        if state == .waiting && pending.requests.isEmpty { return true }
        return pending.requests.contains {
            if case .inTerminal = $0.shape(strings) { return true }
            return false
        }
    }

    private var modelName: String {
        guard let controls else { return session?.model ?? provider }
        return controls.models?.first { $0.modelId == controls.model }?.name ?? controls.model
    }

    private var status: String {
        if waiting { return strings["dock_state_waiting"] }
        if stopping { return strings["chat_stopping"] }
        if changing || controls?.changing == true { return strings["chat_switching"] }
        if busy {
            guard sentAt == nil || controls?.working == true, let last = history.groups.last else { return strings["chat_wait"] }
            if last.first.role == "assistant" { return strings["chat_replying"] }
            if let tool = last.current { return tool.label(strings) }
            return strings["chat_wait"]
        }
        if agy && controls != nil || state == .idle { return strings["chat_ready"] }
        return strings[state.wordKey]
    }

    @ViewBuilder private var progress: some View {
        HStack(spacing: 7) {
            if busy && !waiting || changing {
                ProgressView().controlSize(.small)
            } else {
                Circle().fill(waiting ? Design.attn : Design.ok).frame(width: 7, height: 7)
            }
            Text(status).lineLimit(2)
            if busy, !waiting, let start = sentAt ?? controls?.started.map({ Date(timeIntervalSince1970: Double($0) / 1000) }) {
                Text(start, style: .timer).monospacedDigit().fixedSize()
            }
        }.font(Design.ui(Design.fsSm, .medium)).foregroundStyle(Design.textMuted)
    }

    private var composer: some View {
        VStack(alignment: .leading, spacing: 8) {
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
                if !draft.pictures.isEmpty { thumbnails }
                if draft.showModels, let controls { modelList(controls) }
                else if !suggestions.isEmpty { commandList }
                else if !supported && draft.dismissed != draft.text {
                    Text(strings["chat_unavailable"]).font(.callout).foregroundStyle(Design.attn)
                } else if let command = commands.first(where: { draft.text == "/" + $0.name + " " }),
                          let hint = command.input?.hint {
                    Text("\(strings["chat_arguments"]) · \(hint)").font(.callout).foregroundStyle(Design.textMuted)
                }
                ChatInput(draft: draft, menu: suggestions, blocked: !canSend,
                          send: { send(interrupt: false) },
                          paste: controls?.images == true ? { draft.add($0, clipboard: true, strings: strings) } : nil)
                    .onAppear { pending.chatDraft = draft }
                    .task {
                        await Task.yield()
                        if !Task.isCancelled && !showingTerminal { draft.focus += 1 }
                    }
                    .onDisappear { if pending.chatDraft === draft { pending.chatDraft = nil } }
                    .frame(height: draft.height)
                    .overlay(alignment: .topLeading) {
                        if draft.text.isEmpty {
                            Text(strings["chat_message"]).font(Design.ui(15)).padding(5)
                                .foregroundStyle(Design.textFaint).allowsHitTesting(false)
                        }
                    }
                    .accessibilityLabel(strings["chat_message"])
            }
            if session != nil { progress }
            HStack(spacing: 6) {
                if controls?.images == true {
                    icon("paperclip", strings["chat_attach"]) { draft.pick(strings) }
                        .disabled(waiting || posting || draft.pictures.count >= 4)
                }
                if let controls, !(controls.models ?? []).isEmpty {
                    Button { draft.showModels.toggle() } label: {
                        HStack(spacing: 4) {
                            Text(modelName).lineLimit(1).truncationMode(.middle)
                            Image(systemName: "chevron.up.chevron.down").font(.caption)
                        }.padding(.horizontal, 8).frame(minHeight: 36)
                            .background(Design.neutralSoft, in: Capsule()).contentShape(Capsule())
                    }
                    .buttonStyle(.plain).help(strings["chat_models"])
                    .disabled(busy || waiting || changing || posting || controls.changing)
                } else {
                    Text(modelName).lineLimit(1).truncationMode(.middle)
                }
                Spacer(minLength: 0)
                if agy || short.hasPrefix("codex:") {
                    icon("stop.fill", strings["agy_interrupt"]) { send(interrupt: true) }
                        .disabled(controls?.terminal == true || posting || stopping || session == nil || (agy ? !busy : state == .idle))
                }
                icon("arrow.up", strings["request_send"], primary: true) { send(interrupt: false) }
                    .disabled(!canSend)
            }
            .font(Design.ui(Design.fsSm, .medium))
        }
        .padding(12)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: Design.radiusXl))
    }

    private func icon(_ name: String, _ label: String, primary: Bool = false, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: name).font(.system(size: 17, weight: .semibold))
                .foregroundStyle(primary ? Color.white : Design.text)
                .frame(width: 40, height: 40)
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

    private var commandList: some View {
        let items = suggestions
        return VStack(alignment: .leading) {
            Text(strings["chat_commands"]).font(.callout.bold())
            ScrollViewReader { proxy in
                ScrollView {
                    VStack(spacing: 3) {
                        ForEach(Array(items.enumerated()), id: \.offset) { offset, command in
                            Button { draft.choose(command) } label: {
                                HStack {
                                    Text("/" + command.name).font(.body.monospaced().bold())
                                    Text(command.description ?? "").foregroundStyle(Design.textMuted).lineLimit(2)
                                    Spacer()
                                }.padding(9).background(draft.index == offset ? accent.soft : Color.clear, in: RoundedRectangle(cornerRadius: 8))
                                    .contentShape(Rectangle())
                            }.buttonStyle(.plain).id(offset)
                        }
                    }
                }
                .onChange(of: draft.index) { _, value in proxy.scrollTo(value) }
                .frame(height: min(175, CGFloat(items.count) * 46))
            }
        }
    }
}

private struct ChatRow: View {
    let entry: ChatEntry
    let provider: String
    let strings: Strings
    let previews: [NSImage]?
    @Environment(\.accent) private var accent

    @ViewBuilder var body: some View {
        switch entry.role {
        case "assignment":
            DisclosureGroup(strings["chat_assignment"]) {
                Text(verbatim: entry.text).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
            }.font(.callout).foregroundStyle(Design.textMuted)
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
            }
                .padding(.horizontal, 14).padding(.vertical, 10)
                .background(accent.soft, in: RoundedRectangle(cornerRadius: Design.radiusLg))
                .padding(.leading, 26).frame(maxWidth: .infinity, alignment: .trailing)
        case "assistant":
            VStack(alignment: .leading, spacing: 6) {
                HStack {
                    Text(provider).font(Design.ui(Design.fsSm, .semibold))
                    Spacer()
                    Button {
                        NSPasteboard.general.clearContents()
                        NSPasteboard.general.setString(entry.text, forType: .string)
                    } label: { Image(systemName: "doc.on.doc") }
                    .buttonStyle(.plain).help(strings["chat_copy"]).accessibilityLabel(strings["chat_copy"])
                }.foregroundStyle(Design.textMuted)
                MarkdownFlow(text: MarkdownRenderer.render(Markdown.parse(entry.text), images: [:], style: .doc)) { url in
                    guard let scheme = url.scheme?.lowercased(), ["https", "http"].contains(scheme) else { return }
                    NSWorkspace.shared.open(url)
                }
            }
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

private struct ToolSummary: View {
    let group: ChatGroup
    let t: Strings

    var body: some View {
        DisclosureGroup {
            VStack(alignment: .leading, spacing: Design.gap) {
                ForEach(group.tools) { entry in
                    let tool = ChatTool(entry.text)
                    let steps = (entry.toolSteps ?? [tool.status]).map { t["chat_\(ChatTool("tool " + $0).status)"] }
                    HStack(alignment: .firstTextBaseline) {
                        Image(systemName: tool.failed ? "exclamationmark.circle" : "chevron.right")
                        Text(t["chat_\(tool.action)"]).fontWeight(.medium)
                        Text(steps.joined(separator: " → "))
                    }
                    .foregroundStyle(tool.failed ? Design.danger : Design.textMuted)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading).padding(.vertical, 6)
        } label: {
            HStack(spacing: 6) {
                Image(systemName: group.failed ? "exclamationmark.triangle" : "wrench.and.screwdriver")
                Text("\(t["chat_done"]) \(group.completed)/\(group.tools.count)")
                if group.failed { Text(t["chat_failed"]).bold() }
                if let current = group.current { Text(current.label(t)).foregroundStyle(Design.text) }
            }.foregroundStyle(group.failed ? Design.danger : Design.textMuted)
        }
        .font(Design.ui(Design.fsXs))
    }
}
