import FleetdeckCore
import SwiftUI

struct TransferSheet: View {
    let endpoints: PanelEndpoints
    let snapshot: Snapshot
    let card: Card?
    var selectedExecutor: String? = nil
    @Environment(\.dismiss) private var dismiss
    @State private var target = ""
    @State private var existing = ""
    @State private var result: TransferView?
    @State private var draft = ""
    @State private var busy = false
    @State private var issue = ""
    @State private var requests = RequestModel()
    @State private var interrupt = false
    @State private var needsStatus = false
    @State private var showingHistory = false
    private var t: Strings { Strings(language: snapshot.language) }
    private var source: String { result?.source ?? (card == nil ? snapshot.orchestratorSession ?? "" : card?.session ?? "") }
    private var fromCodex: Bool { source.hasPrefix("codex:") || card?.executor == "codex" }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(t[card == nil ? "switch_lead" : "switch_worker"]).font(.title2.bold())
            Text(card?.displayTitle ?? snapshot.fleet ?? "").font(.headline)
            if !source.isEmpty {
                HStack {
                    Text(source).font(.caption.monospaced()).textSelection(.enabled)
                    if let history = result?.history, !history.isEmpty {
                        Button(t["transfer_history"]) { showingHistory = true }
                            .popover(isPresented: $showingHistory) {
                                ScrollView {
                                    VStack(alignment: .leading, spacing: 12) {
                                        ForEach(Array(history.enumerated()), id: \.offset) { _, text in
                                            Text(verbatim: text).textSelection(.enabled)
                                            Button(t["transfer_append"]) {
                                                draft += "\n\n" + text
                                                showingHistory = false
                                            }
                                            Divider()
                                        }
                                    }.padding()
                                }.frame(width: 460, height: 330)
                            }
                    }
                }
            }
            if let row = result {
                Text(t["transfer_" + row.state]).font(.headline)
                if !row.target.isEmpty { Text(row.target).textSelection(.enabled) }
                if !row.warning.isEmpty { Text(row.warning).foregroundStyle(.orange) }
                if row.state == "preview" {
                    if !source.isEmpty {
                        Text(t["transfer_review"]).font(.callout)
                        if target == "claude" && draft.contains(where: { $0.isNewline }) {
                            Button(t["transfer_oneline"]) { draft = draft.components(separatedBy: .newlines).joined(separator: " | ") }
                        }
                        TextEditor(text: $draft).font(.body.monospaced()).frame(minHeight: 200)
                    }
                    Text("→ " + ((row.executor ?? target) == "codex" ? "Codex" : "Claude Code")).bold()
                } else if row.state == "waiting" {
                    RequestsView(model: requests)
                    if row.canInterrupt { Button(t["transfer_interrupt"]) { interrupt = true } }
                }
            } else {
                Picker(t["new_card_executor"], selection: $target) {
                    Text("Claude Code").tag("claude")
                    Text("Codex").tag("codex").disabled(!snapshot.codexEnabled)
                }.pickerStyle(.segmented).disabled(busy).onChange(of: target) { _, _ in existing = "" }
                if card == nil {
                    Picker(t["wizard_existing_title"], selection: $existing) {
                        Text(t["wizard_new_title"]).tag("")
                        ForEach(snapshot.sessions.filter { $0.short != source && $0.short.hasPrefix("codex:") == (target == "codex") &&
                            canAppoint($0, in: snapshot) }) { s in
                            Text(s.title).tag(s.short)
                        }
                    }.disabled(busy)
                }
            }
            if !issue.isEmpty { Text(issue).foregroundStyle(.red).textSelection(.enabled) }
            Spacer()
            HStack {
                if busy { ProgressView().controlSize(.small) }
                Spacer()
                Button(t["transfer_close"]) {
                    if !needsStatus, let row = result, ["preview", "waiting"].contains(row.state) {
                        Task { await run("cancel"); if result?.state == "cancelled" { dismiss() } }
                    } else { dismiss() }
                }
                if needsStatus {
                    Button(t["transfer_reconcile"]) { Task { await run("status") } }
                } else if result == nil {
                    Button(t["transfer_preview_button"]) { Task { await run("") } }.buttonStyle(.borderedProminent)
                        .disabled(target.isEmpty || (card != nil && target == (fromCodex ? "codex" : "claude")))
                } else if result?.state == "preview" {
                    Button(t["transfer_confirm"]) { Task { await run("confirm") } }.buttonStyle(.borderedProminent)
                        .disabled(!source.isEmpty && (draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || (target == "claude" && draft.contains(where: { $0.isNewline }))))
                } else if let state = result?.state, ["starting", "prepared", "stopping", "source_stopped", "binding", "unknown", "bound"].contains(state) {
                    if state == "unknown" || state == "bound" {
                        Button(t["transfer_checked"]) { Task { await run("reviewed") } }
                    }
                    Button(t["transfer_reconcile"]) { Task { await run("reconcile") } }
                }
            }.disabled(busy)
        }
        .padding(22).frame(width: 580, height: 480)
        .task {
            guard target.isEmpty else { return }
            target = selectedExecutor ?? (fromCodex || !snapshot.codexEnabled ? "claude" : "codex")
            if selectedExecutor != nil { await run("") }
        }
        .onDisappear { requests.reset() }
        .interactiveDismissDisabled(busy)
        .confirmationDialog(t["transfer_interrupt"], isPresented: $interrupt) {
            Button(t["transfer_interrupt"], role: .destructive) { Task { await run("interrupt") } }
        }
        .task(id: result?.state) {
            guard result?.state == "waiting" else { return }
            requests.bind(source, endpoints, t)
            while !Task.isCancelled && result?.state == "waiting" {
                do { try await Task.sleep(for: .seconds(3)) } catch { return }
                requests.pollRequests(snapshot)
                if !busy { await run("wait") }
            }
        }
    }

    private func run(_ action: String) async {
        guard !busy else { return }
        busy = true
        defer { busy = false }
        let body = result?.action(action, text: draft) ?? [
            "kind": card == nil ? "orchestrator" : "card", "card": card?.path ?? "",
            "expectedSession": source, "executor": target, "targetSession": existing, "lang": snapshot.language ?? "en"
        ]
        do {
            let client = PanelClient(endpoints: endpoints)
            let row: TransferView
            if action == "status", let id = result?.operationId {
                row = try await client.transferState(id)
            } else {
                row = try await client.transfer(body, id: result?.operationId)
            }
            needsStatus = false
            issue = action == "confirm" && row.state == "preview" ? t["transfer_changed"] : ""
            result = row
            draft = row.summary
        } catch {
            if action.isEmpty && !source.isEmpty && !fromCodex && snapshot.daemonError != nil && error.text.contains("daemon unavailable") {
                issue = t["worker_source_offline"]
            } else {
                issue = error.text
            }
            if action == "confirm" || action == "cancel" { needsStatus = true }
        }
    }
}

struct ExternalSessions: View {
    let endpoints: PanelEndpoints
    let t: Strings
    @Environment(\.dismiss) private var dismiss
    @State private var rows: [ExternalThread] = []
    @State private var selected: String?
    @State private var query = ""
    @State private var errorText = ""
    @State private var lines: [Conversation.Line] = []
    @State private var cursor = ""
    @State private var loading = false
    @State private var reload = 0

    var body: some View {
        VStack(alignment: .leading) {
            HStack {
                Text(t["external_title"]).font(.title2.bold())
                Spacer()
                Button(t["transfer_reconcile"]) { reload += 1 }
                Button(t["transfer_close"]) { dismiss() }
            }
            Text(t["external_readonly"]).foregroundStyle(.secondary)
            if !errorText.isEmpty { Text(errorText).foregroundStyle(.red) }
            HSplitView {
                VStack {
                    TextField(t["external_search"], text: $query)
                    List(rows.filter { query.isEmpty || ($0.name + " " + $0.cwd).localizedCaseInsensitiveContains(query) }, selection: $selected) { row in
                        VStack(alignment: .leading) {
                            Text(verbatim: row.title).lineLimit(2)
                            Text(row.status.type + " · " + row.cwd).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                        }.tag(row.id)
                    }
                }.frame(minWidth: 200, idealWidth: 260)
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 12) {
                        if loading { ProgressView() }
                        else if selected != nil && lines.isEmpty && errorText.isEmpty { Text(t["external_empty"]) }
                        if !cursor.isEmpty { Button(t["external_more"]) { Task { await history(cursor) } }.disabled(loading) }
                        ForEach(Array(lines.enumerated()), id: \.offset) { _, line in
                            Text(line.role).font(.caption.bold()).foregroundStyle(.secondary)
                            Text(verbatim: line.text).textSelection(.enabled)
                        }
                    }.frame(maxWidth: .infinity, alignment: .leading).padding()
                }.frame(minWidth: 360)
            }
        }.padding(20).frame(width: 780, height: 520)
        .task(id: reload) {
            errorText = ""
            do {
                rows = try await PanelClient(endpoints: endpoints).externalThreads()
                if let selected, rows.contains(where: { $0.id == selected }) {
                    lines = []; cursor = ""; await history("")
                } else { selected = nil }
            } catch { if !Task.isCancelled { errorText = (error as? Refusal)?.text ?? error.localizedDescription } }
        }
        .task(id: selected) { lines = []; cursor = ""; await history("") }
    }

    private func history(_ after: String) async {
        guard let id = selected else { loading = false; return }
        errorText = ""
        loading = true
        defer { if selected == id { loading = false } }
        do {
            let page = try await PanelClient(endpoints: endpoints).conversation(id, cursor: after)
            guard !Task.isCancelled, id == selected else { return }
            lines.insert(contentsOf: page.entries ?? [], at: 0)
            cursor = page.next ?? ""
        } catch { if !Task.isCancelled && selected == id { errorText = error.text } }
    }
}
