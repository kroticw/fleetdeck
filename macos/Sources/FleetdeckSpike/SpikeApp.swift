import AppKit
import SwiftUI

/// Phase 0 of the native rewrite: a bare client that starts its own panel and
/// shows the session list and one session's terminal in SwiftTerm.
@main
struct SpikeApp: App {
    @State private var model = SpikeModel()

    init() {
        // A SwiftPM executable is not a bundle: without this it gets no Dock
        // icon and no key window, so the terminal never sees a keystroke.
        NSApplication.shared.setActivationPolicy(.regular)
        NSApplication.shared.activate()
    }

    var body: some Scene {
        WindowGroup("fleetdeck spike") {
            ContentView(model: model)
                .frame(minWidth: 900, minHeight: 560)
                .task { await model.start() }
        }
    }
}

struct ContentView: View {
    let model: SpikeModel
    @State private var selection: String?

    var body: some View {
        NavigationSplitView {
            List(model.feed.sessions, selection: $selection) { session in
                VStack(alignment: .leading, spacing: 2) {
                    Text(session.title).lineLimit(1)
                    HStack(spacing: 6) {
                        Text(session.short).monospaced()
                        Text(session.state ?? "")
                    }
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    if let needs = session.needs, !needs.isEmpty {
                        Text(needs).font(.caption).foregroundStyle(.orange).lineLimit(2)
                    }
                }
                .opacity(session.dying ? 0.5 : 1)
            }
            .safeAreaInset(edge: .bottom) {
                Text(model.feed.statsLine)
                    .font(.caption.monospaced())
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(8)
            }
            .navigationSplitViewColumnWidth(min: 220, ideal: 280)
        } detail: {
            if let port = model.port, let short = selection {
                TerminalPane(port: port, short: short)
                    .id(short)
            } else {
                Text(model.status).foregroundStyle(.secondary)
            }
        }
    }
}
