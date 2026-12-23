import AppKit
import FleetdeckCore
import SwiftUI

/// The owning sheet keeps the terminal and pending requests. Switching modes
/// changes only the visible surface, never the executor or delivery state.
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
    @FocusState private var composing: Bool
    @State private var draft = ""
    @State private var posting = false
    @State private var error = ""
    @State private var readError = ""
    @State private var scroll = ChatScroll()
    @State private var scrolling = false
    @Environment(\.accent) private var accent

    private var showingTerminal: Bool { pending.terminalMode && terminal != nil }
    private var waiting: Bool { !pending.requests.isEmpty || pending.answering }
    private var session: Session? { snapshot?.sessions.first { $0.short == short } }
    private var state: SessionHead.State { SessionHead.of(snapshot, short: short).state }
    private var provider: String {
        if short.hasPrefix("antigravity:") { return "Antigravity" }
        if short.hasPrefix("codex:") { return "Codex" }
        if short.hasPrefix("junie:") { return snapshot?.junieLabel(helper: false) ?? "Junie" }
        return "Claude Code"
    }

    private struct Message: Encodable, Sendable {
        let text: String
        let interrupt: Bool
    }

    private func send(interrupt: Bool) {
        guard !posting else { return }
        let message = Message(text: interrupt ? "" : draft, interrupt: interrupt)
        posting = true
        error = ""
        Task {
            let failure = await SessionSheetModel.post(endpoints.conversation(id: short), message)
            posting = false
            if let failure { error = failure.text + " " + strings["chat_again"] }
            else if !interrupt && draft == message.text { draft = "" }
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
                if pending.terminalMode {
                    TerminalHost(terminal: terminal, placed: placed)
                        .id(ObjectIdentifier(terminal))
                        .task {
                            await Task.yield()
                            guard showingTerminal, !Task.isCancelled else { return }
                            terminal.window?.makeFirstResponder(terminal.terminal)
                        }
                }
            }
            if !showingTerminal {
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
            if !shown && !waiting { composing = true }
        }
        .task(id: showingTerminal) {
            guard !showingTerminal else { return }
            let url = pageURL("")
            while !Task.isCancelled {
                let result: Result<ChatPage, Refusal> = await SessionSheetModel.get(url)
                guard !Task.isCancelled else { return }
                switch result {
                case .success(let rows):
                    readError = ""
                    history.refresh(rows)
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
                            ChatRow(entry: group.first, provider: provider, strings: strings)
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
                .padding(.vertical, 10)
                .frame(maxWidth: 760)
                .padding(.horizontal, 12)
                .frame(maxWidth: .infinity)
            }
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

    private var composer: some View {
        VStack(alignment: .leading, spacing: 8) {
            if !readError.isEmpty { Text(readError).foregroundStyle(Design.danger) }
            if !error.isEmpty { Text(error).foregroundStyle(Design.danger) }
            if waiting {
                Label(strings["chat_paused"], systemImage: "pause.circle")
                    .font(.callout).foregroundStyle(Design.attn)
            } else {
                TextField(strings["chat_message"], text: $draft, axis: .vertical)
                    .textFieldStyle(.plain).lineLimit(1...6).font(Design.ui(14)).focused($composing)
            }
            HStack(spacing: 6) {
                Text(session?.model ?? provider).fontWeight(.medium).lineLimit(1).truncationMode(.middle)
                if session != nil {
                    Text("·")
                    Text(strings[pending.requests.isEmpty ? state.wordKey : "dock_state_waiting"]).lineLimit(1)
                }
                Spacer(minLength: 0)
                if short.hasPrefix("antigravity:") || short.hasPrefix("codex:") {
                    Button { send(interrupt: true) } label: { Image(systemName: "stop.circle") }
                        .buttonStyle(.plain).help(strings["agy_interrupt"]).accessibilityLabel(strings["agy_interrupt"])
                        .disabled(posting || state == .idle || session == nil)
                }
                Button { send(interrupt: false) } label: {
                    Image(systemName: "arrow.up").font(.body.bold()).frame(width: 18, height: 20)
                }
                .buttonStyle(.borderedProminent).buttonBorderShape(.circle).tint(accent.color)
                .help(strings["request_send"]).accessibilityLabel(strings["request_send"])
                .disabled(posting || session?.isLive != true || waiting ||
                          draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
            .font(Design.ui(Design.fsXs)).foregroundStyle(Design.textMuted)
        }
        .padding(12)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: Design.radiusLg))
        .overlay(RoundedRectangle(cornerRadius: Design.radiusLg).strokeBorder(Design.borderStrong))
    }
}

private struct ChatRow: View {
    let entry: ChatEntry
    let provider: String
    let strings: Strings
    @Environment(\.accent) private var accent

    @ViewBuilder var body: some View {
        switch entry.role {
        case "assignment":
            DisclosureGroup(strings["chat_assignment"]) {
                Text(verbatim: entry.text).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
            }.font(.callout).foregroundStyle(Design.textMuted)
        case "user":
            Text(verbatim: entry.text).textSelection(.enabled).font(Design.ui(14))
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
