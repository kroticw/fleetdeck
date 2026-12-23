import FleetdeckCore
import SwiftUI

@MainActor @Observable
final class RequestModel {
    private var short = ""
    private var endpoints: PanelEndpoints?
    var strings = Strings(language: nil)
    private var requestsAt: Date?
    @ObservationIgnored private var reading: Task<Void, Never>?
    @ObservationIgnored private var posting: Task<Void, Never>?
    private(set) var requests: [CodexRequest] = []
    /// What the last answer or reading of the requests came to, in the server's words.
    private(set) var requestsSaid = ""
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
        requests = []
        requestsSaid = ""
        answering = false
    }

    func bind(_ id: String, _ api: PanelEndpoints, _ t: Strings) {
        strings = t
        guard short != id else { return }
        reset()
        short = id
        endpoints = api
        if id.hasPrefix("codex:") || id.hasPrefix("antigravity:") { refreshRequests() }
    }

    func pollRequests(_ snapshot: Snapshot?) {
        guard reading == nil, !answering, short.hasPrefix("codex:") || short.hasPrefix("antigravity:") else { return }
        let waits = (snapshot == nil && short.hasPrefix("antigravity:")) || !(snapshot?.sessions.first { $0.short == short }?.needs ?? "").isEmpty
        let shown = !requests.isEmpty || !requestsSaid.isEmpty
        if RequestPoll.due(waits: waits, shown: shown, now: Date(), last: requestsAt) { refreshRequests() }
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
                if requests.isEmpty { requestsSaid = "" }
            case .failure(let why):
                requests = []
                if requestsSaid.isEmpty { requestsSaid = why.text }
            }
            disclosure.update(tokens: requests.map(\.token), failed: !requestsSaid.isEmpty)
        }
    }

    /// Every answer is an explicit press, sent once; whatever it came to, what
    /// is pending now is read again.
    func answer(_ body: RequestAnswer) {
        guard !answering, let url = endpoints?.respond(id: short) else { return }
        answering = true
        requestsSaid = ""
        posting = Task { [weak self] in
            let failure = await SessionSheetModel.post(url, body)
            guard !Task.isCancelled, let self else { return }
            answering = false
            if let failure { requestsSaid = failure.text }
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

    var body: some View {
        if !model.requests.isEmpty || !model.requestsSaid.isEmpty {
            VStack(alignment: .leading, spacing: 10) {
                if !model.requestsSaid.isEmpty {
                    Text(model.requestsSaid).font(.callout).foregroundStyle(.red).fixedSize(horizontal: false, vertical: true)
                }
                ForEach(model.requests, id: \.token) { request in
                    RequestRow(model: model, request: request)
                }
            }
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 10))
            .padding(8)
        }
    }
}

private struct RequestRow: View {
    let model: RequestModel
    let request: CodexRequest
    @State private var drafts = RequestChoices()

    private func buttons<Content: View>(@ViewBuilder _ content: () -> Content) -> some View {
        ViewThatFits(in: .horizontal) {
            HStack { content() }
            VStack(alignment: .leading) { content() }
        }
    }

    var body: some View {
        let t = model.strings
        VStack(alignment: .leading, spacing: 6) {
            switch request.shape(t) {
            case .approval(let title, let command, let details):
                Text(title).font(.callout.bold())
                if let command { Text(command).font(.callout.monospaced()).textSelection(.enabled) }
                ForEach(details, id: \.self) { Text($0).font(.caption).foregroundStyle(.secondary) }
                buttons {
                    ForEach(CodexRequest.decisions, id: \.self) { decision in
                        Button(t["request_\(decision)"]) { model.answer(RequestAnswer(token: request.token, decision: decision)) }
                    }
                }
                .disabled(model.answering)
            case .choose(let questions):
                ForEach(questions, id: \.id) { q in
                    Text(q.header.flatMap { $0.isEmpty ? nil : $0 } ?? t["request_question"]).font(.callout.bold())
                    if let asked = q.question { Text(asked).font(.callout) }
                    buttons {
                        if q.options.isEmpty || q.isOther {
                            TextField(t["request_question"], text: Binding(get: { drafts[q.id, in: request] }, set: { drafts[q.id, in: request] = $0 }))
                        }
                        ForEach(q.options, id: \.self) { option in
                            let chosen = drafts[q.id, in: request] == option
                            Button(option) { drafts[q.id, in: request] = option }
                                .buttonStyle(chosen ? AnyButtonStyle(.borderedProminent) : AnyButtonStyle(.bordered))
                        }
                    }
                    .disabled(model.answering)
                }
                Button(t["request_send"]) {
                    if let answer = drafts.answer(for: request) { model.answer(answer) }
                }.disabled(model.answering || drafts.answer(for: request) == nil)
            case .inTerminal(let lines):
                ForEach(lines, id: \.self) { Text($0).font(.callout).foregroundStyle(.secondary) }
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
