import FleetdeckCore
import SwiftUI

@MainActor @Observable
final class RequestModel {
    @ObservationIgnored weak var chatDraft: ChatDraft?
    private var short = ""
    var terminalMode = false
    var resumingChat = false
    var resumingTerminal = false
    var terminalError = ""
    var switchingView = false
    var confirmSwitchMode: String?
    var defaultOrchestratorTerminal = false
    private var configured = false

    func configure(_ snapshot: Snapshot?) {
        guard let snapshot else { return }
        let launched = snapshot.sessions.first { $0.short == short }?.executorView
        if let launched, !launched.isEmpty {
            terminalMode = launched != "chat"
            configured = true
            return
        }
        guard !configured else { return }
        configured = true
        if defaultOrchestratorTerminal {
            terminalMode = true
        } else {
            terminalMode = snapshot.executorView != "chat"
        }
    }

    func switchView(to mode: String, interrupt: Bool = false) {
        guard !switchingView, let url = endpoints?.sessionView(id: short) else { return }
        switchingView = true
        terminalError = ""
        confirmSwitchMode = nil
        struct Body: Encodable, Sendable {
            let mode: String
            let interrupt: Bool
        }
        Task { [weak self] in
            var req = URLRequest(url: url)
            req.httpMethod = "POST"
            req.timeoutInterval = 25
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            req.httpBody = try? JSONEncoder().encode(Body(mode: mode, interrupt: interrupt))
            var status = 0
            var errMsg = ""
            if let (data, resp) = try? await URLSession.shared.data(for: req) {
                status = (resp as? HTTPURLResponse)?.statusCode ?? 0
                if !(200..<300).contains(status) {
                    errMsg = (try? JSONSerialization.jsonObject(with: data) as? [String: Any])?["error"] as? String ?? "HTTP \(status)"
                }
            } else {
                errMsg = "Failed to contact panel"
            }
            guard let self else { return }
            self.switchingView = false
            if (200..<300).contains(status) {
                self.configured = true
                self.terminalMode = (mode == "terminal")
            } else if status == 409 && !interrupt {
                self.confirmSwitchMode = mode
            } else {
                self.terminalError = errMsg
            }
        }
    }

    func observe(_ terminal: LiveTerminal) {
        guard isAntigravity else { return }
        terminal.onEnd = { [weak self, id = short] reason, wasAttached in
            guard let self, self.short == id else { return }
            self.terminalError = wasAttached ? self.strings["chat_terminal_ended"] : reason
            self.terminalMode = false
        }
    }

    var selections: [String: RequestChoices] = [:]
    var isAntigravity: Bool { short.hasPrefix("antigravity:") }
    private var endpoints: PanelEndpoints?
    var strings = Strings(language: nil)
    private var requestsAt: Date?
    @ObservationIgnored private var reading: Task<Void, Never>?
    @ObservationIgnored private var posting: Task<Void, Never>?
    private(set) var requests: [CodexRequest] = []
    /// What the last answer or reading of the requests came to, in the server's words.
    private var readError = ""
    private var responseError = ""
    var requestsSaid: String { responseError.isEmpty ? readError : responseError }
    private(set) var answering = false
    private(set) var disclosure = RequestDisclosure()

    func toggle() { disclosure.toggle() }

    func reset() {
        reading?.cancel()
        posting?.cancel()
        reading = nil
        disclosure = RequestDisclosure()
        requestsAt = nil
        short = ""
        resumingChat = false
        resumingTerminal = false
        selections = [:]
        configured = false
        terminalError = ""
        terminalMode = false
        switchingView = false
        confirmSwitchMode = nil
        requests = []
        readError = ""
        responseError = ""
        answering = false
    }

    func bind(_ id: String, _ api: PanelEndpoints, _ t: Strings) {
        strings = t
        guard short != id || endpoints != api else { return }
        let keepOrchDefault = defaultOrchestratorTerminal
        reset()
        defaultOrchestratorTerminal = keepOrchDefault
        short = id
        endpoints = api
        if !id.isEmpty { refreshRequests() }
    }

    func pollRequests(_ snapshot: Snapshot?, transfer: TransferView? = nil) {
        guard reading == nil, !answering, !short.isEmpty else { return }
        let shown = !requests.isEmpty || !requestsSaid.isEmpty
        if RequestPoll.due(session: short, snapshot: snapshot, transfer: transfer, shown: shown, now: Date(), last: requestsAt) {
            refreshRequests()
        }
    }

    func applyStreamRequests(_ next: [CodexRequest]) {
        requests = next
        selections = selections.filter { key, _ in requests.contains { $0.token == key } }
        readError = ""
        disclosure.update(tokens: requests.map(\.token), failed: !requestsSaid.isEmpty)
    }

    private func refreshRequests() {
        requestsAt = Date()
        guard let url = endpoints?.requests(id: short) else { return }
        reading?.cancel()
        reading = Task { [weak self] in
            let got: Result<[CodexRequest]?, Refusal> = await SessionSheetModel.get(url)
            guard !Task.isCancelled, let self else { return }
            reading = nil
            switch got {
            case .success(let list):
                requests = list ?? []
                selections = selections.filter { key, _ in requests.contains { $0.token == key } }
                readError = ""
            case .failure(let why):
                requests = []
                // PTY-mode sessions return 404 unsupported; keep quiet rather than surfacing an error.
                if why.text.contains("no requests to answer") || why.text.contains("HTTP 404") {
                    readError = ""
                } else {
                    readError = why.text
                }
            }
            disclosure.update(tokens: requests.map(\.token), failed: !requestsSaid.isEmpty)
        }
    }

    /// Every answer is an explicit press, sent once; whatever it came to, what
    /// is pending now is read again.
    func answer(_ body: RequestAnswer) {
        guard !answering, requests.contains(where: { $0.token == body.token }), let url = endpoints?.respond(id: short) else { return }
        reading?.cancel()
        reading = nil
        answering = true
        responseError = ""
        posting = Task { [weak self] in
            let failure = await SessionSheetModel.post(url, body)
            guard !Task.isCancelled, let self else { return }
            answering = false
            requests.removeAll { $0.token == body.token }
            if let failure { responseError = failure.text }
            else { selections[body.token] = nil }
            refreshRequests()
        }
    }
}

struct RequestButton: View {
    let model: RequestModel

    var body: some View {
        if model.disclosure.available {
            Button { model.toggle() } label: {
                Image(systemName: model.disclosure.expanded ? "chevron.up" : "questionmark.bubble")
            }
            .buttonStyle(RoundIconButtonStyle(foreground: Design.attn))
            .help(model.strings["request_toggle"])
            .accessibilityLabel(model.strings["request_toggle"])
        }
    }
}

/// Compact Chat <-> Terminal segmented toggle shared across all four session surfaces.
struct SessionViewToggle: View {
    @Bindable var model: RequestModel
    let strings: Strings
    @Environment(\.accent) private var accent

    var body: some View {
        HStack(spacing: 3) {
            modeButton("chat", icon: "bubble.left.and.bubble.right", active: !model.terminalMode)
            modeButton("terminal", icon: "terminal", active: model.terminalMode)
        }
        .padding(3)
        .background(Design.neutralSoft, in: Capsule())
        .overlay(Capsule().strokeBorder(Design.border, lineWidth: 1))
        .disabled(model.switchingView)
        .popover(isPresented: Binding(
            get: { model.confirmSwitchMode != nil },
            set: { if !$0 { model.confirmSwitchMode = nil } }
        )) {
            VStack(alignment: .leading, spacing: 10) {
                Text(strings["chat_switch_busy"]).font(Design.ui(Design.fsSm, .medium))
                HStack {
                    Button(strings["cancel"]) { model.confirmSwitchMode = nil }
                        .buttonStyle(CapsuleButtonStyle())
                    Button(strings["agy_interrupt"]) {
                        if let target = model.confirmSwitchMode {
                            model.switchView(to: target, interrupt: true)
                        }
                    }
                    .buttonStyle(CapsuleButtonStyle(danger: true))
                }
            }
            .padding(12)
            .frame(width: 280)
        }
    }

    private func modeButton(_ mode: String, icon: String, active: Bool) -> some View {
        let label = strings["chat_view_\(mode)"]
        return Button {
            guard !active else { return }
            model.switchView(to: mode)
        } label: {
            HStack(spacing: 5) {
                Image(systemName: icon).font(.system(size: 12, weight: .semibold))
                Text(label).font(Design.ui(12.5, active ? .semibold : .medium))
            }
            .foregroundStyle(active ? accent.strong : Design.textMuted)
            .padding(.horizontal, 11)
            .frame(height: 27)
            .background(active ? Design.surfaceRaised : Color.clear, in: Capsule())
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .help(label)
    }
}

/// Only a deliberate press in the header makes room above the terminal.
/// Keep the terminal mounted and leave its prompt visible for long requests.
struct RequestPanel: View {
    let model: RequestModel

    var body: some View {
        if model.disclosure.expanded {
            ScrollView {
                RequestsView(model: model)
            }
            .frame(maxHeight: 180)
            .scrollBounceBehavior(.basedOnSize)
        }
    }
}

/// Shared with the transfer preview, which has no terminal of its own.
struct RequestsView: View {
    let model: RequestModel
    var inChat = false

    var body: some View {
        if !model.requests.isEmpty || !model.requestsSaid.isEmpty {
            VStack(alignment: .leading, spacing: 10) {
                if !model.requestsSaid.isEmpty {
                    Text(model.requestsSaid).font(.callout).foregroundStyle(.red).fixedSize(horizontal: false, vertical: true)
                }
                ForEach(model.requests, id: \.token) { request in
                    RequestRow(model: model, request: request, inChat: inChat)
                }
            }
            .padding(inChat ? 16 : 12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(.regularMaterial, in: RoundedRectangle(cornerRadius: Design.radiusLg))
            .overlay {
                if inChat {
                    RoundedRectangle(cornerRadius: Design.radiusLg).strokeBorder(Design.attn.opacity(0.45))
                }
            }
            .padding(inChat ? 0 : 8)
        }
    }
}

private struct RequestRow: View {
    let model: RequestModel
    let request: CodexRequest
    let inChat: Bool
    private var drafts: RequestChoices {
        get { model.selections[request.token] ?? RequestChoices() }
        nonmutating set { model.selections[request.token] = newValue }
    }

    private func buttons<Content: View>(@ViewBuilder _ content: () -> Content) -> some View {
        ViewThatFits(in: .horizontal) {
            HStack { content() }
            VStack(alignment: .leading) { content() }
        }
    }

    var body: some View {
        let t = model.strings
        let questionTitle = t[model.isAntigravity ? "chat_question" : "request_question"]
        VStack(alignment: .leading, spacing: 6) {
            switch request.shape(t) {
            case .approval(let title, let command, let details):
                Text(model.isAntigravity ? t["chat_permission"] : title).font(.callout.bold())
                if let command { Text(command).font(.callout.monospaced()).textSelection(.enabled) }
                if !inChat || request.kind == "projectTrust" {
                    ForEach(details, id: \.self) { Text($0).font(.caption).foregroundStyle(.secondary) }
                } else if !details.isEmpty {
                    DisclosureGroup(t["chat_details"]) {
                        ForEach(details, id: \.self) { Text(verbatim: $0).font(.caption).foregroundStyle(.secondary) }
                    }
                }
                buttons {
                    if request.kind == "projectTrust" {
                        Button(t["request_no_trust"]) { model.answer(RequestAnswer(token: request.token, decision: "decline")) }
                        Button(t["request_trust"]) { model.answer(RequestAnswer(token: request.token, decision: "accept")) }
                    } else {
                        ForEach(CodexRequest.decisions, id: \.self) { decision in
                            Button(t["request_\(decision)"]) { model.answer(RequestAnswer(token: request.token, decision: decision)) }
                        }
                    }
                }
                .disabled(model.answering)
            case .choose(let questions):
                if inChat {
                    Label(t["chat_awaiting"], systemImage: "questionmark.bubble.fill")
                        .font(Design.ui(Design.fsSm, .semibold)).foregroundStyle(Design.attn)
                        .padding(.bottom, 4)
                }
                ForEach(questions, id: \.id) { q in
                    if let header = q.header, !header.isEmpty, header != q.question {
                        Text(verbatim: header).font(.callout.bold()).foregroundStyle(Design.textMuted)
                    }
                    Text(verbatim: q.question ?? questionTitle)
                        .font(inChat ? Design.ui(16, .semibold) : .callout)
                        .fixedSize(horizontal: false, vertical: true)
                    if inChat {
                        VStack(alignment: .leading, spacing: 8) {
                            ForEach(Array(q.options.enumerated()), id: \.offset) { idx, option in
                                let chosen = drafts[q.id, in: request] == option
                                let desc = q.description(at: idx)
                                Button {
                                    drafts[q.id, in: request] = option
                                } label: {
                                    HStack(alignment: .top, spacing: 10) {
                                        Image(systemName: chosen ? "checkmark.circle.fill" : "circle")
                                            .font(.system(size: 16, weight: .semibold))
                                            .foregroundStyle(chosen ? Color.accentColor : Design.textMuted)
                                            .padding(.top, 1)
                                        VStack(alignment: .leading, spacing: 3) {
                                            Text(verbatim: option)
                                                .font(Design.ui(14, .semibold))
                                                .foregroundStyle(Design.text)
                                                .fixedSize(horizontal: false, vertical: true)
                                            if let desc {
                                                Text(verbatim: desc)
                                                    .font(Design.ui(13))
                                                    .foregroundStyle(Design.textMuted)
                                                    .fixedSize(horizontal: false, vertical: true)
                                            }
                                        }
                                        Spacer(minLength: 0)
                                    }
                                    .padding(.horizontal, 12)
                                    .padding(.vertical, 10)
                                    .background(RoundedRectangle(cornerRadius: 10).fill(chosen ? Color.accentColor.opacity(0.14) : Design.surface))
                                    .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(chosen ? Color.accentColor : Design.borderStrong, lineWidth: chosen ? 1.5 : 1))
                                    .contentShape(RoundedRectangle(cornerRadius: 10))
                                }
                                .buttonStyle(.plain)
                                .accessibilityAddTraits(chosen ? .isSelected : [])
                            }
                        }
                        .disabled(model.answering)
                    } else {
                        buttons {
                            ForEach(Array(q.options.enumerated()), id: \.offset) { idx, option in
                                let chosen = drafts[q.id, in: request] == option
                                Button {
                                    drafts[q.id, in: request] = option
                                } label: {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(verbatim: option).fixedSize(horizontal: false, vertical: true)
                                        if let desc = q.description(at: idx) {
                                            Text(verbatim: desc).font(.caption).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                                        }
                                    }
                                }
                                .accessibilityAddTraits(chosen ? .isSelected : [])
                                .buttonStyle(chosen ? AnyButtonStyle(.borderedProminent) : AnyButtonStyle(.bordered))
                            }
                        }
                        .disabled(model.answering)
                    }
                    if q.options.isEmpty || q.isOther {
                        TextField(questionTitle, text: Binding(get: { drafts[q.id, in: request] }, set: { drafts[q.id, in: request] = $0 }))
                            .disabled(model.answering)
                    }
                }
                Button(t[inChat ? "chat_answer" : "request_send"]) {
                    if let answer = drafts.answer(for: request) { model.answer(answer) }
                }
                .buttonStyle(inChat ? AnyButtonStyle(.borderedProminent) : AnyButtonStyle(.automatic))
                .controlSize(inChat ? .large : .regular)
                .disabled(model.answering || drafts.answer(for: request) == nil)
                .frame(maxWidth: .infinity, alignment: inChat ? .trailing : .leading)
            case .inTerminal(let lines):
                if model.isAntigravity { Text(t["chat_unknown"]) }
                else { ForEach(lines, id: \.self) { Text($0).font(.callout).foregroundStyle(.secondary) } }
            }
        }
    }
}

/// A button style chosen at run time.
private struct AnyButtonStyle: PrimitiveButtonStyle {
    private let make: (Configuration) -> AnyView

    init<S: PrimitiveButtonStyle>(_ style: S) { make = { AnyView(style.makeBody(configuration: $0)) } }

    func makeBody(configuration: Configuration) -> some View { make(configuration) }
}
