import FleetdeckCore
import SwiftUI

/// A console-style status line under the composer: context fill, folder and
/// branch, permission policy and MCP count. A press opens the session inspector.
struct SessionStatusLine: View {
    let meta: ChatControls.SessionMeta
    let strings: Strings
    let commands: [ChatCommand]
    let change: (String) -> Void
    let run: (String) -> Void
    @State private var open = false
    @Environment(\.accent) private var accent

    private var mcpCount: Int { meta.mcpServers?.count ?? 0 }
    private var mcpProblems: Int {
        meta.mcpServers?.filter { ["not_logged_in", "failed"].contains($0.status) }.count ?? 0
    }

    var body: some View {
        Button { open.toggle() } label: {
            HStack(spacing: 6) {
                if let pct = meta.contextPercent, let window = meta.contextWindow, window > 0 {
                    Text("ctx \(pct)%").foregroundStyle(pct >= 80 ? Design.danger : (pct >= 60 ? Design.attn : Design.ok))
                    Text("· \(ChatControls.SessionMeta.compactTokens(window))")
                }
                if let branch = meta.gitBranch, !branch.isEmpty {
                    dot
                    Label(branch, systemImage: "arrow.triangle.branch").labelStyle(.titleAndIcon).foregroundStyle(accent.strong)
                }
                if !meta.shortFolder.isEmpty {
                    dot
                    Text(meta.shortFolder).lineLimit(1).truncationMode(.middle)
                }
                if let perm = permissionText {
                    dot
                    Label(perm, systemImage: "lock.shield").labelStyle(.titleAndIcon)
                }
                dot
                Text("MCP \(mcpCount)").foregroundStyle(mcpProblems > 0 ? Design.attn : Design.textMuted)
                if let cost = meta.costUsd {
                    dot
                    Text(String(format: "$%.2f", cost))
                }
                Spacer(minLength: 0)
                Image(systemName: "info.circle").font(.system(size: 13))
            }
            .font(Design.mono(12))
            .foregroundStyle(Design.textMuted)
            .lineLimit(1)
            .padding(.vertical, 3)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(strings["chat_session_info"])
        .accessibilityLabel(strings["chat_session_info"])
        .popover(isPresented: $open, arrowEdge: .bottom) { inspector }
    }

    private var dot: some View { Text("·").foregroundStyle(Design.textFaint) }

    private var permissionText: String? {
        let parts = [meta.permissionMode, meta.sandbox].compactMap { $0 }.filter { !$0.isEmpty }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }

    private var inspector: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                Text(strings["chat_session_info"]).font(Design.ui(Design.fsMd, .bold))
                section(strings["chat_ctx_window"]) {
                    if let pct = meta.contextPercent, let tok = meta.contextTokens, let win = meta.contextWindow, win > 0 {
                        ProgressView(value: Double(min(pct, 100)), total: 100).tint(pct >= 80 ? Design.danger : accent.color)
                        HStack {
                            Text("\(ChatControls.SessionMeta.compactTokens(tok)) / \(ChatControls.SessionMeta.compactTokens(win)) · \(pct)%")
                                .font(Design.mono(Design.fsXs))
                            Spacer()
                            if commands.contains(where: { $0.name == "compact" }) {
                                Button(strings["chat_compact_now"]) { open = false; run("/compact") }.buttonStyle(ChipButtonStyle())
                            }
                        }
                    } else {
                        Text("—").foregroundStyle(Design.textMuted)
                    }
                }
                section(strings["chat_folder_branch"]) {
                    Text(meta.cwd ?? "—").font(Design.mono(Design.fsXs)).textSelection(.enabled)
                    if let branch = meta.gitBranch, !branch.isEmpty {
                        Label(branch, systemImage: "arrow.triangle.branch").font(Design.mono(Design.fsXs))
                    }
                    if let id = meta.nativeId, !id.isEmpty {
                        Text(id).font(Design.mono(Design.fs2xs)).foregroundStyle(Design.textFaint).textSelection(.enabled)
                    }
                }
                section(strings["chat_permissions"]) {
                    if let sandbox = meta.sandbox, !sandbox.isEmpty {
                        Text("sandbox: \(sandbox)").font(Design.mono(Design.fsXs))
                    }
                    let modes = meta.availablePermissions ?? []
                    if modes.isEmpty {
                        Text(meta.permissionMode ?? "—").font(Design.mono(Design.fsXs))
                    } else {
                        Flow(spacing: 6) {
                            ForEach(modes, id: \.self) { mode in
                                Button(mode) { change(mode) }
                                    .buttonStyle(CapsuleButtonStyle(height: 26, primary: meta.permissionMode == mode))
                            }
                        }
                    }
                }
                section("\(strings["chat_mcp_title"]) (\(mcpCount))") {
                    if let servers = meta.mcpServers, !servers.isEmpty {
                        ForEach(servers) { server in
                            HStack(spacing: 8) {
                                Circle().fill(color(server.status)).frame(width: 7, height: 7)
                                Text(server.name).font(Design.mono(Design.fsXs, .semibold))
                                Text(server.status).font(Design.ui(Design.fs2xs)).foregroundStyle(Design.textMuted)
                                Spacer()
                                if let tools = server.tools, tools > 0 {
                                    Text("\(tools) \(strings["chat_mcp_tools"])").font(Design.ui(Design.fs2xs)).foregroundStyle(Design.textMuted)
                                }
                            }
                        }
                    } else {
                        Text(strings["chat_mcp_empty"]).foregroundStyle(Design.textMuted)
                    }
                    Button("/mcp") { open = false; run("/mcp") }.buttonStyle(ChipButtonStyle())
                }
            }
            .padding(16)
        }
        .frame(width: 420)
        .frame(maxHeight: 520)
    }

    private func section<Content: View>(_ title: String, @ViewBuilder _ content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title.uppercased()).font(Design.ui(Design.fs2xs, .semibold)).tracking(0.8).foregroundStyle(Design.textFaint)
            content()
        }
    }

    private func color(_ status: String) -> Color {
        switch status {
        case "not_logged_in", "failed": Design.attn
        case "disabled": Design.textFaint
        default: Design.ok
        }
    }
}
