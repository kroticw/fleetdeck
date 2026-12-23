import FleetdeckCore
import SwiftUI

/// A view owns only the transcript poll. Switching sheets never starts a turn.
struct AntigravityChat: View {
    private struct Entry: Decodable, Identifiable, Equatable, Sendable {
        let id, role, text: String
    }
    private struct Message: Encodable, Sendable {
        let text: String
        let interrupt: Bool
    }

    let short: String
    let endpoints: PanelEndpoints
    let strings: Strings
    var showRequests = false
    @State private var pending = RequestModel()
    @State private var entries: [Entry] = []
    @State private var draft = ""
    @State private var posting = false
    @State private var error = ""
    @State private var readError = ""

    private func send(interrupt: Bool) {
        guard !posting else { return }
        let message = Message(text: interrupt ? "" : draft, interrupt: interrupt)
        posting = true
        error = ""
        Task {
            let failure = await SessionSheetModel.post(endpoints.conversation(id: short), message)
            posting = false
            if let failure { error = failure.text }
            else if !interrupt && draft == message.text { draft = "" }
        }
    }

    private func title(_ entry: Entry) -> String {
        switch entry.role {
        case "assistant": "Antigravity"
        case "user": strings["library_you"]
        case "interruptedQuestion": strings["agy_question_interrupted"]
        case "expiredPermission": strings["agy_permission_expired"]
        default: entry.role
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if showRequests { RequestsView(model: pending) }
            ScrollViewReader { reader in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 10) {
                        ForEach(entries) { entry in
                            VStack(alignment: .leading, spacing: 3) {
                                Text(title(entry))
                                    .font(.caption.bold()).foregroundStyle(.secondary)
                                if entry.role != "expiredPermission" {
                                    Text(verbatim: entry.text).textSelection(.enabled)
                                        .foregroundStyle(entry.role == "error" ? Design.danger : Design.text)
                                }
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .id(entry.id)
                        }
                    }
                }
                .onChange(of: entries.last) { _, entry in
                    if let entry { reader.scrollTo(entry.id, anchor: .bottom) }
                }
            }
            if !readError.isEmpty { Text(readError).foregroundStyle(Design.danger) }
            if !error.isEmpty { Text(error).foregroundStyle(Design.danger) }
            HStack {
                TextField(strings["agy_message"], text: $draft, axis: .vertical).lineLimit(1...6)
                Button(strings["request_send"]) { send(interrupt: false) }
                    .disabled(posting || draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                Button { send(interrupt: true) } label: { Image(systemName: "stop.circle") }
                    .help(strings["agy_interrupt"]).disabled(posting)
            }
        }
        .padding(10)
        .task(id: short) {
            if showRequests { pending.bind(short, endpoints, strings) }
            defer { pending.reset() }
            while !Task.isCancelled {
                let result: Result<[Entry]?, Refusal> = await SessionSheetModel.get(endpoints.conversation(id: short))
                guard !Task.isCancelled else { return }
                switch result {
                case .success(let rows):
                    readError = ""
                    if entries != rows ?? [] { entries = rows ?? [] }
                case .failure(let failure): readError = failure.text
                }
                if showRequests { pending.pollRequests(nil) }
                try? await Task.sleep(for: .seconds(1))
            }
        }
    }
}
