import FleetdeckCore
import SwiftUI

@MainActor @Observable
final class RequestModel {
    @ObservationIgnored weak var chatDraft: ChatDraft?
    private var short = ""
    var terminalMode = false
    var terminalError = ""
    private var configured = false

    func configure(_ snapshot: Snapshot?) {
        guard !configured, let snapshot else { return }
        configured = true
        let launched = snapshot.sessions.first { $0.short == short }?.executorView
        terminalMode = (launched ?? snapshot.executorView) != "chat"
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
        selections = [:]
        configured = false
        terminalError = ""
        terminalMode = false
        requests = []
        readError = ""
        responseError = ""
        answering = false
    }

    func bind(_ id: String, _ api: PanelEndpoints, _ t: Strings) {
        strings = t
        guard short != id || endpoints != api else { return }
        reset()
        short = id
        endpoints = api
        if id.hasPrefix("codex:") || id.hasPrefix("antigravity:") { refreshRequests() }
    }

    func pollRequests(_ snapshot: Snapshot?, transfer: TransferView? = nil) {
        guard reading == nil, !answering, short.hasPrefix("codex:") || short.hasPrefix("antigravity:") else { return }
        let shown = !requests.isEmpty || !requestsSaid.isEmpty
        if RequestPoll.due(session: short, snapshot: snapshot, transfer: transfer, shown: shown, now: Date(), last: requestsAt) {
            refreshRequests()
        }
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
                readError = why.text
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
                if !inChat {
                    ForEach(details, id: \.self) { Text($0).font(.caption).foregroundStyle(.secondary) }
                } else if !details.isEmpty {
                    DisclosureGroup(t["chat_details"]) {
                        ForEach(details, id: \.self) { Text(verbatim: $0).font(.caption).foregroundStyle(.secondary) }
                    }
                }
                buttons {
                    ForEach(CodexRequest.decisions, id: \.self) { decision in
                        Button(t["request_\(decision)"]) { model.answer(RequestAnswer(token: request.token, decision: decision)) }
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
                    buttons {
                        ForEach(q.options, id: \.self) { option in
                            let chosen = drafts[q.id, in: request] == option
                            Button {
                                drafts[q.id, in: request] = option
                            } label: {
                                HStack(spacing: 6) {
                                    if inChat { Image(systemName: chosen ? "checkmark.circle.fill" : "circle") }
                                    Text(verbatim: option).fixedSize(horizontal: false, vertical: true)
                                }
                                .font(inChat ? Design.ui(14, .medium) : .body)
                                .padding(inChat ? 5 : 0)
                            }
                            .accessibilityAddTraits(chosen ? .isSelected : [])
                            .buttonStyle(chosen ? AnyButtonStyle(.borderedProminent) : AnyButtonStyle(.bordered))
                        }
                    }
                    .disabled(model.answering)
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
