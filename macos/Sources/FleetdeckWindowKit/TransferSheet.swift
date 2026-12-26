import AppKit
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

    @State private var stopped = false
    @State private var directoryConfirmed = false
    @State private var importing = false
    @Environment(\.accent) private var accent

    private var multiline: Bool { target == "claude" && draft.contains(where: { $0.isNewline }) }
    private var oversized: Bool { draft.utf8.count > 48000 }
    private var targets: [String] {
        var ids = ["claude", "codex"]
        if snapshot.junieEnabled { ids.append("junie") }
        if snapshot.antigravityEnabled { ids.append("antigravity") }
        return ids
    }
    private var recipient: String {
        let id = result?.executor ?? target
        return id == "junie" ? snapshot.junieLabel(helper: false) : t["executor_\(id)"]
    }

    private func sessionMatchesExecutor(_ short: String, _ execID: String) -> Bool {
        switch execID {
        case "codex": return short.hasPrefix("codex:")
        case "junie": return short.hasPrefix("junie:")
        case "antigravity": return short.hasPrefix("antigravity:")
        default: return !short.contains(":")
        }
    }

    var body: some View {
        DialogPanel(title: t[card == nil ? "switch_lead" : "switch_worker"], opaque: false, close: t["transfer_close"], onClose: close) {
            VStack(alignment: .leading, spacing: 12) {
                HStack(spacing: 12) {
                    Image(systemName: card == nil ? "person.2" : "rectangle.stack")
                        .foregroundStyle(accent.strong).frame(width: 34, height: 34).background(accent.soft, in: Circle())
                    VStack(alignment: .leading, spacing: 3) {
                        Text(card?.displayTitle ?? snapshot.fleet ?? "").font(Design.ui(14, .semibold)).lineLimit(1)
                        if !source.isEmpty {
                            Text(verbatim: source).font(Design.mono(11)).foregroundStyle(Design.textMuted).textSelection(.enabled)
                        }
                    }
                    Spacer()
                    if result != nil {
                        Image(systemName: "arrow.right").foregroundStyle(Design.textMuted)
                        Text(recipient).font(Design.ui(13, .semibold)).foregroundStyle(accent.strong)
                            .padding(.horizontal, 12).padding(.vertical, 7).background(accent.soft, in: Capsule())
                    }
                }
                .padding(12).background(Design.field, in: RoundedRectangle(cornerRadius: Design.radiusLg))
                if let row = result {
                    if row.state != "preview" { Text(t["transfer_" + row.state]).font(Design.ui(14, .semibold)) }
                    if !row.target.isEmpty { Text(row.target).font(Design.mono(12)).textSelection(.enabled) }
                    if !row.warning.isEmpty { Text(row.warning).foregroundStyle(Design.attn).lineLimit(3) }
                    if row.state == "preview" && !source.isEmpty { preview(row) }
                    if row.state == "waiting" {
                        RequestsView(model: requests)
                        if row.canInterrupt && issue.isEmpty {
                            Button(t["transfer_interrupt"]) { interrupt = true }.buttonStyle(CapsuleButtonStyle(danger: true))
                        }
                    }
                } else {
                    HStack {
                        Text(t["new_card_executor"]).font(Design.ui(13, .semibold))
                        Spacer()
                        ForEach(targets, id: \.self) { value in
                            Button(value == "junie" ? snapshot.junieLabel(helper: false) : t["executor_\(value)"]) { target = value; existing = ""; issue = "" }
                                .buttonStyle(CapsuleButtonStyle(height: Design.button, primary: target == value))
                                .disabled(busy || (value == "codex" && !snapshot.codexEnabled))
                        }
                    }
                    if card == nil {
                        Picker(t["wizard_existing_title"], selection: $existing) {
                            Text(t["wizard_new_title"]).tag("")
                            ForEach(snapshot.sessions.filter {
                                $0.short != source && sessionMatchesExecutor($0.short, target) && canAppoint($0, in: snapshot)
                            }) { s in
                                Text(s.title).tag(s.short)
                            }
                        }.disabled(busy)
                    }
                }
                if !issue.isEmpty { Text(issue).foregroundStyle(Design.danger).lineLimit(3).textSelection(.enabled) }
                if result?.state != "preview" { Spacer(minLength: 0) }
                Divider()
                actions
            }
            .frame(height: result?.state == "preview" && !source.isEmpty ? 472 : nil)
            .frame(minHeight: 180)
            .disabled(importing)
        }
        .frame(width: 680)
        .presentationBackground(.clear)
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
                requests.pollRequests(snapshot, transfer: result)
                if !busy { await run("wait") }
            }
        }
    }

    @ViewBuilder
    private func preview(_ row: TransferView) -> some View {
        if row.recovery != nil {
            VStack(alignment: .leading, spacing: 6) {
                Text(t[row.history?.isEmpty == false ? "recovery_found" : "recovery_missing"])
                if row.requiresShutdownConfirmation {
                    Text(t["recovery_unknown"]).foregroundStyle(Design.attn)
                    Toggle(t["recovery_ack"], isOn: $stopped).toggleStyle(.checkbox).disabled(busy)
                }
                if let path = row.directory {
                    Toggle(isOn: $directoryConfirmed) {
                        VStack(alignment: .leading, spacing: 3) {
                            Text(t["recovery_directory"])
                            Text(verbatim: path).font(Design.mono(12)).foregroundStyle(accent.strong)
                        }
                    }.toggleStyle(.checkbox).disabled(busy)
                }
                if row.worktreeBlocked == true { Text(t["recovery_checkout"]).foregroundStyle(Design.attn) }
            }
            .font(Design.ui(12.5)).fixedSize(horizontal: false, vertical: true)
        }
        HStack {
            Text(t["transfer_review"]).font(Design.ui(12)).foregroundStyle(Design.textMuted)
            Spacer()
            if let history = row.history, !history.isEmpty {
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
            if card != nil { Button(t["recovery_file"]) { chooseTranscript() } }
        }.buttonStyle(CapsuleButtonStyle()).disabled(busy)
        TextEditor(text: $draft).font(Design.ui(13.5)).lineSpacing(3)
            .scrollContentBackground(.hidden).padding(10)
            .background(Design.surface, in: RoundedRectangle(cornerRadius: Design.radius))
            .overlay(RoundedRectangle(cornerRadius: Design.radius).strokeBorder(Design.borderStrong))
            .disabled(busy)
        if oversized { Text(t["transfer_too_long"]).foregroundStyle(Design.attn) }
        if multiline {
            Button(t["transfer_oneline"]) { draft = draft.components(separatedBy: .newlines).joined(separator: " | ") }
                .buttonStyle(CapsuleButtonStyle()).disabled(busy)
        }
    }

    private var actions: some View {
        HStack {
            if busy { ProgressView().controlSize(.small) }
            Spacer()
            Button(t["transfer_close"], action: close)
            if needsStatus {
                Button(t["transfer_reconcile"]) { Task { await run("status") } }
            } else if result == nil {
                Button(t["transfer_preview_button"]) { Task { await run("") } }
                    .buttonStyle(CapsuleButtonStyle(height: Design.button, primary: true))
                    .disabled(target.isEmpty || (card != nil && (card?.session ?? "").isEmpty && target == card?.workerExecutor))
            } else if let row = result, row.state == "preview" {
                if row.worktreeBlocked == true { Button(t["transfer_reconcile"]) { Task { await run("wait") } } }
                Button(t["transfer_confirm"]) { Task { await run("confirm") } }
                    .buttonStyle(CapsuleButtonStyle(height: Design.button, primary: true))
                    .disabled(!row.canTransfer(stopped: stopped, directoryConfirmed: directoryConfirmed) ||
                        (!source.isEmpty && (draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || multiline || oversized)))
            } else if let state = result?.state, ["starting", "prepared", "stopping", "source_stopped", "binding", "unknown", "bound"].contains(state) {
                if state == "unknown" || state == "bound" {
                    Button(t["transfer_checked"]) { Task { await run("reviewed") } }
                }
                Button(t["transfer_reconcile"]) { Task { await run("reconcile") } }
            }
        }.buttonStyle(CapsuleButtonStyle(height: Design.button)).disabled(busy)
    }

    private func close() {
        guard !busy, !importing else { return }
        if !needsStatus, let row = result, ["preview", "waiting"].contains(row.state) {
            Task { await run("cancel"); if result?.state == "cancelled" { dismiss() } }
        } else { dismiss() }
    }

    private func chooseTranscript() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = false
        panel.allowsMultipleSelection = false
        panel.message = t["recovery_invalid"]
        guard panel.runModal() == .OK, let url = panel.url else { return }
        importing = true
        let excerpt = Task.detached(priority: .userInitiated) { () -> String in
            let ext = url.pathExtension.lowercased()
            guard ["jsonl", "md", "txt"].contains(ext),
                  (try? url.resourceValues(forKeys: [.isRegularFileKey]).isRegularFile) == true,
                  let file = try? FileHandle(forReadingFrom: url) else { return "" }
            defer { try? file.close() }
            guard let size = try? file.seekToEnd() else { return "" }
            let start = size > 4_194_304 ? size - 4_194_304 : 0
            guard (try? file.seek(toOffset: start)) != nil, let bytes = try? file.read(upToCount: 4_194_304) else { return "" }
            return TranscriptExcerpt.read(String(decoding: bytes, as: UTF8.self), jsonLines: ext == "jsonl")
        }
        Task {
            let text = await excerpt.value
            importing = false
            guard !text.isEmpty else { issue = t["recovery_invalid"]; return }
            issue = ""
            draft += "\n\n" + t["recovery_attached"] + " · " + url.lastPathComponent + "\n" + text
        }
    }

    private func run(_ action: String) async {
        guard !busy else { return }
        busy = true
        defer { busy = false }
        let body = result?.action(action, text: draft, stopped: stopped, directoryConfirmed: directoryConfirmed) ?? [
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
            stopped = false
            directoryConfirmed = false
            if row.revision != result?.revision || row.state != "preview" { draft = row.summary }
            result = row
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
