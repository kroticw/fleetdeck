import AppKit
import FleetdeckCore
import SwiftUI

// The native sessions panel's drawing: a port of what web/js/sessions.js
// renders, in system controls over the window's glass. The rules it draws by
// live in FleetdeckCore (SessionList.swift), where they are tested.

/// The panel folds to its strip when the window says so, or when it is too
/// narrow to list anything.
private let foldedBelow: CGFloat = 100

struct SessionsRoot: View {
    let model: SessionsModel

    var body: some View {
        GeometryReader { geo in
            Group {
                if model.folded || geo.size.width < foldedBelow {
                    FoldedStrip(model: model)
                } else {
                    SessionList(model: model)
                }
            }
            .frame(width: geo.size.width, height: geo.size.height, alignment: .top)
        }
        // No ground of its own: opaque, the panel's PanelGround paints it.
    }
}

// --- the open list -----------------------------------------------------------------------

private struct SessionList: View {
    let model: SessionsModel

    var body: some View {
        let t = model.strings
        ScrollView {
            VStack(alignment: .leading, spacing: 6) {
                if let snap = model.snapshot, model.connected {
                    if snap.daemonError != nil {
                        Head(model: model, live: nil)
                        Empty(text: t["daemon_down"], error: true)
                    } else {
                        ListContent(model: model, snap: snap)
                    }
                } else {
                    Head(model: model, live: nil)
                    Empty(text: t["connecting"], error: false)
                }
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 8)
            .background(OverlayScrollers())
        }
        .scrollContentBackground(.hidden)
    }
}

private struct ListContent: View {
    let model: SessionsModel
    let snap: Snapshot

    var body: some View {
        let t = model.strings
        let pinned = snap.orchestratorSession ?? ""
        let split = FleetSplit(snap)
        let sessions = split.own.filter { pinned.isEmpty || $0.short != pinned }
        let running = sessions.filter(\.isLive)
        let gone = (sessions + split.unclaimed).filter { !$0.isLive }
        let starts = startingRows(snap, now: Date())
        let empty = running.isEmpty && gone.isEmpty && starts.isEmpty
        let nothing = sessions.isEmpty && split.unclaimed.isEmpty && split.others.isEmpty

        Head(model: model, live: nothing ? nil : running.count + split.unclaimed.filter(\.isLive).count)
        if !model.labelError.isEmpty {
            Text(model.labelError).font(.caption).foregroundStyle(.red)
        }
        if empty {
            Empty(text: split.own.isEmpty ? t["no_sessions"] : t["only_orchestrator"], error: false)
        }
        ForEach(starts, id: \.card) { StartingRowView(row: $0, strings: t) }
        if !nothing {
            Groups(model: model, snap: snap, sessions: sessions, domains: snap.domains)
            if !split.unclaimed.isEmpty {
                Text(t["fleet_none"]).font(.caption.weight(.semibold)).foregroundStyle(.secondary).padding(.top, 6)
                Groups(model: model, snap: snap, sessions: split.unclaimed, domains: [])
            }
            if let jobsError = snap.jobsError {
                Text(t["stopped_unknown"]).font(.caption).foregroundStyle(.orange).help(jobsError)
            }
            ForEach(split.others, id: \.name) { other in
                FleetLine(model: model, name: other.name, sessions: other.sessions)
            }
        }
    }
}

private struct Head: View {
    let model: SessionsModel
    /// How many are live; nil before the panel knows, or with nothing to count.
    let live: Int?

    var body: some View {
        let t = model.strings
        HStack(spacing: 6) {
            Text(t["sessions_title"]).font(.headline)
            if let live {
                Text("\(live) \(t["sessions_live"])").font(.callout).foregroundStyle(.secondary)
            }
            Spacer(minLength: 4)
            if live != nil {
                Button { model.openDomain("") } label: { Image(systemName: "folder.badge.plus") }
                    .buttonStyle(.borderless)
                    .help(t["domain_new_hint"])
                    .accessibilityLabel(t["domain_new_title"])
            }
            Button { model.fold(true) } label: { Image(systemName: "chevron.right.2") }
                .buttonStyle(.borderless)
                .help(t["column_fold"])
                .accessibilityLabel(t["column_fold"])
        }
        .padding(.bottom, 2)
    }
}

private struct Empty: View {
    let text: String
    let error: Bool

    var body: some View {
        Text(text)
            .font(.callout)
            .foregroundStyle(error ? AnyShapeStyle(.red) : AnyShapeStyle(.secondary))
            .padding(.vertical, 8)
    }
}

// --- groups ------------------------------------------------------------------------------

private struct Groups: View {
    let model: SessionsModel
    let snap: Snapshot
    let sessions: [Session]
    let domains: [Domain]

    var body: some View {
        let groups = orderedGroups(sessions, domains: domains, order: model.order)
        let topKeys = groups.map(\.key)
        ForEach(groups, id: \.key) { g in
            let drag = DragKey(kind: "group", scope: "top", key: g.key)
            let open = model.isOpen(g.key)
            HStack(spacing: 4) {
                GroupHead(model: model, open: open, sessions: g.sessions) {
                    if g.kind == .domain {
                        Text(g.domain?.name ?? "").font(.subheadline.weight(.semibold)).lineLimit(1)
                    } else {
                        RepoName(repo: g.repo, strings: model.strings)
                    }
                } toggle: { model.toggle(g.key) }
                if g.kind == .domain, let name = g.domain?.name {
                    Button { model.openDomain(name) } label: { Image(systemName: "plus") }
                        .buttonStyle(.borderless)
                        .help(model.strings["domain_add"])
                        .accessibilityLabel(model.strings["domain_add"])
                }
            }
            .padding(.top, 6)
            .reorderable(drag, siblings: topKeys, model: model)
            if open {
                if g.kind == .domain {
                    if !g.own.isEmpty {
                        SubHead(model: model, repo: g.repo, sessions: g.own)
                        Rows(model: model, snap: snap, list: g.own, key: g.key)
                    }
                    let subKeys = g.subs.map(\.repo)
                    ForEach(g.subs, id: \.repo) { sub in
                        SubHead(model: model, repo: sub.repo, sessions: sub.sessions)
                            .reorderable(DragKey(kind: "sub", scope: g.key, key: sub.repo), siblings: subKeys, model: model)
                        Rows(model: model, snap: snap, list: sub.sessions, key: "\(g.key)/\(sub.repo)")
                    }
                } else {
                    Rows(model: model, snap: snap, list: g.sessions, key: g.key)
                }
            }
        }
    }
}

private struct GroupHead<Name: View>: View {
    let model: SessionsModel
    let open: Bool
    let sessions: [Session]
    @ViewBuilder let name: () -> Name
    let toggle: () -> Void

    var body: some View {
        Button(action: toggle) {
            HStack(spacing: 4) {
                Image(systemName: open ? "chevron.down" : "chevron.right").font(.caption2).frame(width: 10)
                name()
                Spacer(minLength: 4)
                Counts(sessions: sessions, strings: model.strings)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(.isButton)
        .accessibilityValue(open ? "expanded" : "collapsed")
    }
}

private struct SubHead: View {
    let model: SessionsModel
    let repo: String
    let sessions: [Session]

    var body: some View {
        HStack(spacing: 4) {
            RepoName(repo: repo, strings: model.strings)
            Spacer(minLength: 4)
            Counts(sessions: sessions, strings: model.strings)
        }
        .padding(.leading, 14)
        .padding(.top, 2)
        .help("~/\(repo)")
    }
}

/// A repository as its head says it: the folder in bold, the path to it quiet.
private struct RepoName: View {
    let repo: String
    let strings: Strings

    var body: some View {
        Group {
            if repo.isEmpty {
                Text(strings["repo_none"]).font(.subheadline.weight(.semibold))
            } else {
                let cut = repo.lastIndex(of: "/").map { repo.index(after: $0) } ?? repo.startIndex
                let dir = Text(String(repo[..<cut])).foregroundStyle(.secondary)
                let base = Text(String(repo[cut...])).fontWeight(.semibold)
                Text("\(dir)\(base)").font(.subheadline)
            }
        }
        .lineLimit(1)
        .truncationMode(.head)
        .help(repo.isEmpty ? strings["repo_none"] : "~/\(repo)")
    }
}

/// How many run, how many of those wait (even folded), how many stopped.
private struct Counts: View {
    let sessions: [Session]
    let strings: Strings

    var body: some View {
        let live = sessions.filter(\.isLive)
        let waiting = live.filter(\.isWaiting).count
        let stopped = sessions.count - live.count
        HStack(spacing: 6) {
            if !live.isEmpty { Text("\(live.count)").monospacedDigit() }
            if waiting > 0 { Text("\(strings["waiting"]) \(waiting)").foregroundStyle(Color.red) }
            if stopped > 0 { Text("\(stopped) \(strings["repo_stopped"])").foregroundStyle(.tertiary) }
        }
        .font(.caption)
        .foregroundStyle(.secondary)
    }
}

/// A group's rows: the running ones, then the stopped ones under a head of
/// their own that folds them alone.
private struct Rows: View {
    let model: SessionsModel
    let snap: Snapshot
    let list: [Session]
    let key: String

    var body: some View {
        let running = sessionOrder(list, key: key, order: model.order)
        let keys = running.map(\.short)
        let slow = Dictionary(snap.starting.map { ($0.card, startIsSlow($0, now: Date())) }, uniquingKeysWith: { a, _ in a })
        ForEach(running) { s in
            SessionRow(model: model, session: s, starting: s.cardPath.flatMap { slow[$0] })
                .reorderable(DragKey(kind: "session", scope: key, key: s.short), siblings: keys, model: model)
        }
        let stopped = list.filter { !$0.isLive }
        if !stopped.isEmpty {
            let fold = "stopped:\(key)"
            let open = model.isOpen(fold)
            Button { model.toggle(fold) } label: {
                HStack(spacing: 4) {
                    Image(systemName: open ? "chevron.down" : "chevron.right").font(.caption2).frame(width: 10)
                    Text("\(stopped.count) \(model.strings["repo_stopped"])")
                    Spacer()
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .font(.caption)
            .foregroundStyle(.secondary)
            .padding(.leading, 4)
            if open {
                ForEach(stopped) { GoneRow(model: model, session: $0) }
            }
        }
    }
}

private struct FleetLine: View {
    let model: SessionsModel
    let name: String
    let sessions: [Session]

    var body: some View {
        let t = model.strings
        let running = sessions.filter(\.isLive)
        let waiting = running.filter(\.isWaiting).count
        Button { model.switchFleet(name) } label: {
            HStack(spacing: 8) {
                Text(name).fontWeight(.semibold)
                Text("\(t["fleet_sessions"]): \(running.count)").foregroundStyle(.secondary)
                if waiting > 0 { Text("\(t["fleet_waiting"]): \(waiting)").foregroundStyle(Color.red) }
                Spacer()
            }
            .font(.callout)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .padding(.top, 6)
    }
}

// --- rows --------------------------------------------------------------------------------

private struct RowBox: ViewModifier {
    var tint: Color?

    func body(content: Content) -> some View {
        content
            .padding(8)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: 8).fill(tint?.opacity(0.16) ?? Color.primary.opacity(0.05)))
            .contentShape(RoundedRectangle(cornerRadius: 8))
    }
}

private struct BadgeView: View {
    let text: String
    let color: Color
    var help = ""

    var body: some View {
        Text(text)
            .font(.caption2.weight(.semibold))
            .padding(.horizontal, 5)
            .padding(.vertical, 1)
            .background(Capsule().fill(color.opacity(0.18)))
            .foregroundStyle(color)
            .lineLimit(1)
            .fixedSize()
            .help(help)
    }
}

private struct StartingBadge: View {
    let strings: Strings

    var body: some View {
        HStack(spacing: 3) {
            ProgressView().controlSize(.mini)
            BadgeView(text: strings["session_starting"], color: .secondary)
        }
    }
}

private struct StartingRowView: View {
    let row: StartingRow
    let strings: Strings

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 6) {
                Text(row.name).lineLimit(1).truncationMode(.tail)
                Spacer(minLength: 4)
                StartingBadge(strings: strings)
            }
            if row.slow { Text(strings["session_starting_slow"]).font(.caption).foregroundStyle(.secondary) }
        }
        .modifier(RowBox())
    }
}

private struct CardChip: View {
    let model: SessionsModel
    let session: Session

    var body: some View {
        if let path = session.cardPath {
            let t = model.strings
            Button { model.openCard(path) } label: {
                HStack(spacing: 2) {
                    Text(session.cardId.flatMap { $0.isEmpty ? nil : $0 } ?? t["card_no_number"]).monospacedDigit()
                    Image(systemName: "arrow.up.right").font(.caption2)
                }
                .font(.caption)
            }
            .buttonStyle(.bordered)
            .controlSize(.mini)
            .help("\(t["open_card_hint"]): \(path)")
            .accessibilityLabel("\(t["open_card"]) \(session.cardId ?? "")")
        }
    }
}

private struct SessionRow: View {
    let model: SessionsModel
    let session: Session
    /// Whether a start for this session's card is under way, and slow.
    let starting: Bool?

    @State private var draft = ""
    @FocusState private var editing: Bool

    var body: some View {
        let t = model.strings
        let s = session
        let state = rowState(s, starting: starting != nil)
        let why = reason(s, strings: t)
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 6) {
                name
                Spacer(minLength: 4)
                badgeView(t)
                CardChip(model: model, session: s)
                if let cost = costLabel(s) { Text(cost).font(.caption).foregroundStyle(.secondary).monospacedDigit() }
            }
            HStack(spacing: 8) {
                Text(t[state.wordKey])
                Text(silentLabel(s.silentFor, strings: t)).monospacedDigit()
                ContextBar(reading: contextReading(s.context), strings: t)
            }
            .font(.caption)
            .foregroundStyle(.secondary)
            if starting == true { Text(t["session_starting_slow"]).font(.caption).foregroundStyle(.secondary) }
            if !why.text.isEmpty {
                Text(why.text).font(.caption).lineLimit(3).help(why.raw)
            }
            if !why.incoming.isEmpty {
                Text(why.incoming).font(.caption).italic().foregroundStyle(.secondary).lineLimit(3).help(s.detail ?? "")
            }
        }
        .modifier(RowBox(tint: s.isWaiting ? .red : s.stalled ? .orange : nil))
        .onTapGesture { model.open(s.short) }
    }

    @ViewBuilder private var name: some View {
        let s = session
        if model.editing == s.short {
            TextField(s.name.flatMap { $0.isEmpty ? nil : $0 } ?? s.short, text: $draft)
                .textFieldStyle(.roundedBorder)
                .focused($editing)
                .onSubmit { finish(save: true) }
                .onExitCommand { finish(save: false) }
                .onChange(of: editing) { _, now in if !now { finish(save: true) } }
                .onAppear {
                    draft = s.label ?? ""
                    editing = true
                }
        } else {
            let label = Text(s.title).fontWeight(.medium).lineLimit(1).truncationMode(.tail)
            if s.sessionId != nil {
                label
                    .help("\(s.title) — \(model.strings["rename_hint"])")
                    .gesture(TapGesture(count: 2).onEnded { model.editing = s.short }
                        .exclusively(before: TapGesture().onEnded { model.open(s.short) }))
                    .focusable()
                    .onKeyPress(.return) {
                        model.editing = s.short
                        return .handled
                    }
            } else {
                label.help(s.title)
            }
        }
    }

    /// Enter and losing focus save, Esc discards; only the first of them counts.
    private func finish(save: Bool) {
        guard model.editing == session.short else { return }
        if save { model.rename(session, to: draft) } else { model.editing = nil }
    }

    @ViewBuilder private func badgeView(_ t: Strings) -> some View {
        switch FleetdeckCore.badge(session, starting: starting != nil) {
        case .waiting: BadgeView(text: t["waiting"], color: .red)
        case .starting: StartingBadge(strings: t)
        case .unanswered(let tool):
            BadgeView(text: tool.map { "\(t["waiting_in_call"]) \($0)" } ?? t["waiting_unanswered"], color: .secondary,
                      help: t["waiting_unanswered_hint"])
        case .stalled: BadgeView(text: t["stalled"], color: .orange)
        case .notReported: BadgeView(text: t["waiting_unknown"], color: .secondary, help: t["waiting_unknown_hint"])
        case nil: EmptyView()
        }
    }
}

private struct ContextBar: View {
    let reading: ContextReading?
    let strings: Strings

    var body: some View {
        if let reading {
            let color: Color = switch reading.level {
            case .cool: .secondary
            case .warm: .orange
            case .hot: .red
            }
            HStack(spacing: 4) {
                Text(strings["context"])
                ZStack(alignment: .leading) {
                    Capsule().fill(Color.primary.opacity(0.12))
                    Capsule().fill(color).frame(width: 36 * CGFloat(reading.fill) / 100)
                }
                .frame(width: 36, height: 4)
                Text(reading.label).monospacedDigit().help(reading.estimated ? strings["estimated"] : "")
            }
        } else {
            Text("\(strings["context"]): \(strings["context_unknown"])").lineLimit(1)
        }
    }
}

private struct GoneRow: View {
    let model: SessionsModel
    let session: Session

    var body: some View {
        let t = model.strings
        let s = session
        let busy = model.resuming.contains(s.short)
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 6) {
                Text(s.title).lineLimit(1).truncationMode(.tail).help(s.title)
                Spacer(minLength: 4)
                BadgeView(text: s.isResumable ? t["stopped_badge"] : t["gone_badge"], color: .secondary)
                CardChip(model: model, session: s)
            }
            if let last = s.lastState, !last.isEmpty {
                Text("\(t["last_state"]): \(last)").font(.caption).foregroundStyle(.secondary)
            }
            if !s.isResumable, let cwd = s.cwd, !cwd.isEmpty {
                Text("\(t["gone_no_cwd"]): \(cwd)").font(.caption).foregroundStyle(.secondary).lineLimit(2).help(cwd)
            }
            if s.isResumable {
                Button { model.resume(s.short) } label: {
                    Label(busy ? t["resume_working"] : t["resume"], systemImage: "play.fill")
                }
                .controlSize(.small)
                .disabled(busy)
                .help(busy ? t["resume_working"] : t["resume_hint"])
            }
            if let error = model.resumeErrors[s.short] {
                Text("\(t["resume_failed"]): \(error)").font(.caption).foregroundStyle(.red).lineLimit(3).help(error)
            }
        }
        .modifier(RowBox())
        .opacity(0.85)
    }
}

// --- drag to reorder ---------------------------------------------------------------------

private extension View {
    /// reorderable lets the view be dragged among its siblings, and dropped onto.
    func reorderable(_ drag: DragKey, siblings: [String], model: SessionsModel) -> some View {
        self
            .draggable(drag.text)
            .dropDestination(for: String.self) { items, _ in
                guard let text = items.first, let dropped = DragKey(text),
                      dropped.kind == drag.kind, dropped.scope == drag.scope else { return false }
                model.move(dropped, onto: drag.key, siblings: siblings)
                return true
            }
    }
}

// --- the folded strip --------------------------------------------------------------------

private struct FoldedStrip: View {
    let model: SessionsModel

    var body: some View {
        let t = model.strings
        let groups = liveGroups()
        VStack(spacing: 6) {
            // The only way back to the list keeps a round target 36 pt across,
            // as the page's unfold button did (scripts/standcheck minUnfoldTarget).
            Button { model.fold(false) } label: {
                Image(systemName: "chevron.left.2").frame(width: 36, height: 36).contentShape(Circle())
            }
                .buttonStyle(.borderless)
                .help(t["column_unfold"])
                .accessibilityLabel(t["column_unfold"])
            if let groups {
                let running = groups.flatMap { $0 }
                let marks = sessionMarks(running)
                Text("\(running.count)").font(.headline).monospacedDigit().help(t["folded_running"])
                ScrollView {
                    VStack(spacing: 4) {
                        ForEach(Array(groups.enumerated()), id: \.offset) { i, list in
                            if i > 0 { Divider().frame(width: 24) }
                            ForEach(list) { s in
                                Mark(model: model, session: s, mark: marks[s.short] ?? "")
                            }
                        }
                    }
                }
                .scrollIndicators(.never)
            } else {
                Text("—").font(.headline).help(t["folded_unknown"])
            }
            Spacer(minLength: 0)
        }
        .padding(.vertical, 8)
        .frame(width: 48)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
    }

    /// The live sessions in the open list's order, one list per group; nil
    /// while the panel does not know.
    private func liveGroups() -> [[Session]]? {
        guard let snap = model.snapshot, model.connected, snap.daemonError == nil else { return nil }
        let pinned = snap.orchestratorSession ?? ""
        let split = FleetSplit(snap)
        let listed = (split.own + split.unclaimed).filter { $0.isLive && (pinned.isEmpty || $0.short != pinned) }
        return orderedGroups(listed, domains: snap.domains, order: model.order).map { g in
            g.kind == .domain
                ? sessionOrder(g.own, key: g.key, order: model.order)
                    + g.subs.flatMap { sessionOrder($0.sessions, key: "\(g.key)/\($0.repo)", order: model.order) }
                : sessionOrder(g.sessions, key: g.key, order: model.order)
        }.filter { !$0.isEmpty }
    }
}

private struct Mark: View {
    let model: SessionsModel
    let session: Session
    let mark: String

    var body: some View {
        let t = model.strings
        let s = session
        let color: Color = s.isWaiting ? .red : s.stalled ? .orange : .secondary
        let state = s.isWaiting ? " — \(t["waiting"])" : s.stalled ? " — \(t["stalled"])" : ""
        Button { model.open(s.short) } label: {
            Text(mark)
                .font(.caption.weight(.semibold))
                .frame(width: 30, height: 24)
                .background(RoundedRectangle(cornerRadius: 6).fill(color.opacity(0.2)))
                .foregroundStyle(s.isWaiting || s.stalled ? color : .primary)
        }
        .buttonStyle(.plain)
        .help(s.title + state)
        .accessibilityLabel(s.title + state)
    }
}
