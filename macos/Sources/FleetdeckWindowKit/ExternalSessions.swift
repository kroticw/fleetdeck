import FleetdeckCore
import SwiftUI

struct ExternalSessions: View {
    let endpoints: PanelEndpoints
    let t: Strings
    @Environment(\.dismiss) private var dismiss
    @Environment(\.accent) private var accent
    @State private var rows: [ExternalThread] = []
    @State private var selected: String?
    @State private var managed = false
    @State private var query = ""
    @State private var errorText = ""
    @State private var lines: [Conversation.Line] = []
    @State private var cursor = ""
    @State private var loading = false
    @State private var fetching = true
    @State private var reload = 0

    private var visible: [ExternalThread] {
        ExternalThread.filtered(rows, managed: managed, query: query)
    }

    private var current: ExternalThread? {
        visible.first { $0.id == selected } ?? visible.first
    }

    var body: some View {
        DialogPanel(title: t["external_title"], opaque: false, close: t["transfer_close"], onClose: { dismiss() }) {
            HStack(spacing: 6) {
                tab(false, t["library_external"])
                tab(true, "Fleetdeck")
                Spacer()
                Label(t["library_read"], systemImage: "lock").foregroundStyle(Design.textMuted).help(t["external_readonly"])
                Button(t["transfer_reconcile"]) { reload += 1 }
                    .buttonStyle(CapsuleButtonStyle(height: Design.button)).disabled(fetching)
            }.padding(.bottom, 6)
            if !errorText.isEmpty { Text(errorText).foregroundStyle(Design.attn).lineLimit(2).textSelection(.enabled) }
            HStack(alignment: .top, spacing: 14) {
                VStack(spacing: 10) {
                    HStack {
                        Image(systemName: "magnifyingglass").foregroundStyle(Design.textMuted)
                        TextField(t["external_search"], text: $query).textFieldStyle(.plain)
                    }
                    .padding(10).background(Design.field, in: RoundedRectangle(cornerRadius: Design.radius))
                    ScrollView {
                        LazyVStack(spacing: 6) {
                            ForEach(visible) { row in
                                Button { selected = row.id } label: {
                                    rowLabel(row, active: current?.id == row.id)
                                }.buttonStyle(.plain)
                            }
                        }
                    }
                }.frame(width: 266)
                Group {
                    if fetching { ProgressView() }
                    else if let row = current { conversation(row).id(row.id) }
                    else { empty }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(Design.surface, in: RoundedRectangle(cornerRadius: Design.radiusLg))
            }.frame(height: 415)
        }
        .frame(width: 820)
        .presentationBackground(.clear)
        .task(id: reload) {
            fetching = true
            errorText = ""
            defer { if !Task.isCancelled { fetching = false } }
            do {
                let fresh = try await PanelClient(endpoints: endpoints).externalThreads()
                guard !Task.isCancelled else { return }
                if rows.isEmpty { managed = ExternalThread.initialTab(fresh) }
                rows = fresh
            } catch {
                if !Task.isCancelled {
                    rows = []
                    errorText = (error as? Refusal)?.text ?? error.localizedDescription
                }
            }
        }
        .task(id: fetching ? nil : current?.id) {
            lines = []
            cursor = ""
            guard !fetching, let id = current?.id else { return }
            await history(id, after: "")
        }
    }

    private func tab(_ owned: Bool, _ title: String) -> some View {
        let count = rows.filter { ($0.managed == true) == owned }.count
        return Button("\(title)  \(count)") {
            managed = owned
            query = ""
            selected = nil
            if !rows.isEmpty { errorText = "" }
        }.buttonStyle(CapsuleButtonStyle(height: Design.button, primary: managed == owned))
    }

    private func rowLabel(_ row: ExternalThread, active: Bool) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(verbatim: row.title).font(Design.ui(13, .semibold)).lineLimit(2)
            if let preview = row.preview, preview != row.title, !preview.isEmpty {
                Text(verbatim: preview).lineLimit(2).foregroundStyle(Design.textMuted)
            }
            Text(verbatim: row.cwd).font(Design.mono(11)).lineLimit(1).truncationMode(.middle).foregroundStyle(Design.textMuted)
            HStack(spacing: 6) {
                if row.desktopProfile == true {
                    Label("Desktop / CLI", systemImage: "desktopcomputer").foregroundStyle(accent.strong)
                }
                Text(Date(timeIntervalSince1970: Double(row.updatedAt)), format: .dateTime.day().month().hour().minute())
                    .foregroundStyle(active ? accent.strong : Design.textFaint)
            }.font(Design.ui(11))
        }
        .font(Design.ui(12)).padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(active ? accent.soft : Design.field, in: RoundedRectangle(cornerRadius: Design.radiusLg))
        .overlay(RoundedRectangle(cornerRadius: Design.radiusLg).strokeBorder(active ? accent.mix(0.55) : Design.border))
        .contentShape(Rectangle())
    }

    private var empty: some View {
        VStack(spacing: 10) {
            Image(systemName: "text.bubble").font(.title).foregroundStyle(accent.color)
            if !errorText.isEmpty { Text(t["transfer_reconcile"]).foregroundStyle(Design.textMuted) }
            else if !query.isEmpty { Text(t["library_filtered"]) }
            else if managed { Text(t["library_managed_none"]) }
            else {
                Text(t["library_none"]).font(Design.ui(15, .semibold))
                Text(t["library_scope"]).foregroundStyle(Design.textMuted)
            }
        }.multilineTextAlignment(.center).padding(36)
    }

    private func conversation(_ row: ExternalThread) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(verbatim: row.title).font(Design.ui(15, .semibold)).lineLimit(2)
            Text(verbatim: row.cwd).font(Design.mono(11)).foregroundStyle(Design.textMuted).lineLimit(1).truncationMode(.middle)
            Divider()
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 14) {
                    if loading { ProgressView().controlSize(.small) }
                    else if !cursor.isEmpty {
                        Button(t["external_more"]) { Task { await history(row.id, after: cursor) } }
                            .buttonStyle(CapsuleButtonStyle())
                    } else if lines.isEmpty && errorText.isEmpty { Text(t["external_empty"]) }
                    ForEach(Array(lines.enumerated()), id: \.offset) { _, line in
                        VStack(alignment: .leading, spacing: 6) {
                            Text(line.role == "user" ? t["library_you"] : "Codex")
                                .font(Design.ui(12, .bold)).foregroundStyle(line.role == "user" ? accent.strong : Design.ok)
                            Text(verbatim: line.text).textSelection(.enabled).lineSpacing(3)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(12)
                        .background(line.role == "user" ? accent.soft : Design.field, in: RoundedRectangle(cornerRadius: Design.radius))
                    }
                }.padding(.vertical, 4)
            }.defaultScrollAnchor(.bottom, for: .initialOffset)
        }.padding(16)
    }

    private func history(_ id: String, after: String) async {
        let generation = reload
        errorText = ""
        loading = true
        defer { if current?.id == id && generation == reload { loading = false } }
        do {
            let page = try await PanelClient(endpoints: endpoints).conversation(id, cursor: after)
            guard !Task.isCancelled, id == current?.id, generation == reload else { return }
            lines.insert(contentsOf: page.entries ?? [], at: 0)
            cursor = page.next ?? ""
        } catch {
            if !Task.isCancelled && current?.id == id && generation == reload { errorText = error.text }
        }
    }
}
