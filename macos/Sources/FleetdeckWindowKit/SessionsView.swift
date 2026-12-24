import AppKit
import FleetdeckCore
import SwiftUI

// The native sessions panel's drawing: a port of what web/js/sessions.js
// renders, drawn as web/app.css draws it (.col-sessions, .domain-group,
// .repo-group-head, .srow, .sgone, the folded strip's .sfold) in the tokens of
// Design.swift, over the window's glass. The rules it draws by live in
// FleetdeckCore (SessionList.swift), where they are tested. Everything here is
// drawn by SwiftUI itself: the only AppKit views are the hosting view, the
// scroll view and the strip's unfold button, which the stand's grounds gate
// measures (StandProbe.swift).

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
        .font(Design.ui(Design.fsSm))
        .foregroundStyle(Design.text)
        .environment(\.accent, Accent(preset: model.snapshot?.accent))
        // No ground of its own: opaque, the panel's PanelGround paints it.
    }
}

// --- the open list -----------------------------------------------------------------------

private struct SessionList: View {
    let model: SessionsModel

    var body: some View {
        let t = model.strings
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                if let snap = model.snapshot, model.connected {
                    if snap.daemonError != nil && !snap.codexEnabled && snap.sessions.isEmpty {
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
            .padding(.bottom, Design.gap)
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
        let empty = running.isEmpty && gone.isEmpty && starts.isEmpty && split.unclaimed.isEmpty && split.others.isEmpty
        let nothing = sessions.isEmpty && split.unclaimed.isEmpty && split.others.isEmpty

        Head(model: model, live: nothing ? nil : running.count + split.unclaimed.filter(\.isLive).count)
        if !model.labelError.isEmpty {
            Text(model.labelError).font(Design.ui(Design.fsXs)).foregroundStyle(Design.danger).padding(.horizontal, Design.gap)
        }
        if snap.codexEnabled && snap.daemonError != nil {
            Text(t[empty && pinned.isEmpty ? "claude_down_no_codex_sessions" : "claude_sessions_unavailable"])
                .font(Design.ui(Design.fsXs)).foregroundStyle(Design.attn).padding(.horizontal, Design.gap)
        }
        if empty && !(snap.codexEnabled && snap.daemonError != nil && pinned.isEmpty) {
            Empty(text: split.own.isEmpty ? t["no_sessions"] : t["only_orchestrator"], error: false)
        }
        ForEach(starts, id: \.card) { StartingRowView(row: $0, strings: t) }
        if !nothing {
            Groups(model: model, snap: snap, sessions: sessions, domains: snap.domains)
            if !split.unclaimed.isEmpty {
                FleetGroupHead(text: t["fleet_none"])
                Groups(model: model, snap: snap, sessions: split.unclaimed, domains: [])
            }
            if let jobsError = snap.jobsError {
                FleetGroupHead(text: t["stopped_unknown"], colour: Design.attn).help(jobsError)
            }
            ForEach(split.others, id: \.name) { other in
                FleetLine(model: model, name: other.name, sessions: other.sessions)
            }
        }
    }
}

/// .slist-head: the title, how many are live, and the round controls.
private struct Head: View {
    @State private var external = false
    let model: SessionsModel
    /// How many are live; nil before the panel knows, or with nothing to count.
    let live: Int?

    var body: some View {
        let t = model.strings
        HStack(spacing: Design.gapSm) {
            Text(t["sessions_title"]).font(Design.ui(16, .semibold))
            if let live {
                Text(t.countSessions(live, .live)).font(Design.mono(Design.fs2xs)).foregroundStyle(Design.textFaint)
                    .padding(.leading, 6)
            }
            Spacer(minLength: Design.gapSm)
            if model.snapshot?.codexEnabled == true, let endpoints = model.endpoints {
                Button { external = true } label: { Image(systemName: "text.bubble") }
                    .buttonStyle(RoundIconButtonStyle())
                    .help(t["external_title"]).accessibilityLabel(t["external_title"])
                    .sheet(isPresented: $external) { ExternalSessions(endpoints: endpoints, t: t) }
            }
            if model.connected {
                Button { model.openDomain("") } label: { Image(systemName: "folder.badge.plus").font(.system(size: 12)) }
                    .buttonStyle(RoundIconButtonStyle())
                    .help(t["domain_new_hint"])
                    .accessibilityLabel(t["domain_new_title"])
            }
            Button { model.fold(true) } label: { Text("»") }
                .buttonStyle(RoundIconButtonStyle())
                .help(t["column_fold"])
                .accessibilityLabel(t["column_fold"])
        }
        .padding(Design.gap)
    }
}

private struct Empty: View {
    let text: String
    let error: Bool

    var body: some View {
        Text(text)
            .font(Design.ui(Design.fsSm, error ? .semibold : .regular))
            .foregroundStyle(error ? Design.danger : Design.textMuted)
            .multilineTextAlignment(.center)
            .frame(maxWidth: .infinity)
            .padding(.vertical, Design.gapLg)
            .padding(.horizontal, Design.gap)
    }
}

/// .fleet-group-head: a quiet heading over a rule.
private struct FleetGroupHead: View {
    let text: String
    var colour = Design.textMuted

    var body: some View {
        Text(text)
            .font(Design.ui(Design.fsXs, .semibold))
            .foregroundStyle(colour)
            .padding(.horizontal, Design.gap)
            .padding(.top, Design.gap)
            .padding(.bottom, Design.gapSm)
            .frame(maxWidth: .infinity, alignment: .leading)
            .overlay(alignment: .top) { Rectangle().fill(Design.border).frame(height: 1) }
            .padding(.top, Design.gap)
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
            if g.kind == .domain {
                DomainIsland(model: model, snap: snap, group: g, open: open)
                    .reorderable(drag, siblings: topKeys, model: model)
            } else {
                GroupHead(model: model, open: open, sessions: g.sessions) {
                    RepoName(repo: g.repo, strings: model.strings)
                } toggle: { model.toggle(g.key) }
                    .reorderable(drag, siblings: topKeys, model: model)
                if open {
                    Rows(model: model, snap: snap, list: g.sessions, key: g.key)
                }
            }
        }
    }
}

/// .domain-group: a domain's repositories in one box tinted with the accent,
/// its head with a round + that adds a repository.
private struct DomainIsland: View {
    let model: SessionsModel
    let snap: Snapshot
    let group: SessionGroup
    let open: Bool

    var body: some View {
        let g = group
        let name = g.domain?.name ?? ""
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: Design.gapSm) {
                Button { model.toggle(g.key) } label: {
                    HStack(spacing: Design.gap) {
                        Chevron(open: open)
                        Text(name).font(Design.ui(15, .bold)).lineLimit(1).truncationMode(.tail)
                        Counts(sessions: g.sessions, strings: model.strings)
                        Spacer(minLength: 0)
                    }
                    .padding(.horizontal, Design.gap)
                    .padding(.vertical, Design.gapSm)
                    .frame(minHeight: 38)
                }
                .buttonStyle(HoverButtonStyle())
                .accessibilityValue(open ? "expanded" : "collapsed")
                Button { model.openDomain(name) } label: { Text("+") }
                    .buttonStyle(RoundIconButtonStyle())
                    .help(model.strings["domain_add"])
                    .accessibilityLabel(model.strings["domain_add"])
            }
            .padding(.trailing, Design.gapSm)
            if open {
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
            }
        }
        .padding(.bottom, Design.gapSm)
        .modifier(Island())
        .padding(.horizontal, Design.gapSm)
        .padding(.top, Design.gap)
    }
}

/// .repo-group-head: a repository standing alone, under a rule, folding its rows.
private struct GroupHead<Name: View>: View {
    let model: SessionsModel
    let open: Bool
    let sessions: [Session]
    @ViewBuilder let name: () -> Name
    let toggle: () -> Void

    var body: some View {
        Button(action: toggle) {
            HStack(spacing: Design.gap) {
                Chevron(open: open)
                name()
                Counts(sessions: sessions, strings: model.strings)
                Spacer(minLength: 0)
            }
            .padding(.horizontal, Design.gap)
            .padding(.vertical, Design.gapSm)
            .frame(minHeight: 34)
        }
        .buttonStyle(HoverButtonStyle(radius: 0))
        .overlay(alignment: .top) { Rectangle().fill(Design.border).frame(height: 1) }
        .padding(.horizontal, Design.gapSm)
        .padding(.top, Design.gap)
        .accessibilityValue(open ? "expanded" : "collapsed")
    }
}

/// .domain-repo-head: a repository inside a domain, under a rule of the accent.
private struct SubHead: View {
    let model: SessionsModel
    let repo: String
    let sessions: [Session]
    @Environment(\.accent) private var accent

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Design.gap) {
            RepoName(repo: repo, strings: model.strings)
            Counts(sessions: sessions, strings: model.strings)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Design.gap)
        .padding(.top, Design.gapSm)
        .overlay(alignment: .top) { Rectangle().fill(accent.mix(0.22)).frame(height: 1) }
        .padding(.horizontal, Design.gap)
        .padding(.top, Design.gap)
        .contentShape(Rectangle())
        .help("~/\(repo)")
    }
}

/// A repository as its head says it (.repo-group-name): monospaced, the path
/// to it quiet and the folder in bold.
private struct RepoName: View {
    let repo: String
    let strings: Strings

    var body: some View {
        Group {
            if repo.isEmpty {
                Text(strings["repo_none"]).font(Design.ui(Design.fsSm, .bold))
            } else {
                let cut = repo.lastIndex(of: "/").map { repo.index(after: $0) } ?? repo.startIndex
                let dir = Text(String(repo[..<cut])).fontWeight(.medium).foregroundStyle(Design.textMuted)
                let base = Text(String(repo[cut...])).fontWeight(.bold).foregroundStyle(Design.text)
                Text("\(dir)\(base)").font(Design.mono(Design.fsSm))
            }
        }
        .lineLimit(1)
        .truncationMode(.tail)
        .help(repo.isEmpty ? strings["repo_none"] : "~/\(repo)")
    }
}

/// .group-counts: how many run, how many of those wait (even folded), how many stopped.
private struct Counts: View {
    let sessions: [Session]
    let strings: Strings

    var body: some View {
        let live = sessions.filter(\.isLive)
        let waiting = live.filter(\.isWaiting).count
        let stopped = sessions.count - live.count
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            if !live.isEmpty { Text("\(live.count)").font(Design.mono(Design.fs2xs)).foregroundStyle(Design.textFaint) }
            if waiting > 0 {
                Text(strings.countSessions(waiting, .waiting)).font(Design.ui(Design.fsXs, .semibold)).foregroundStyle(Design.attn)
            }
            if stopped > 0 {
                Text(strings.countSessions(stopped, .stopped)).font(Design.ui(Design.fsXs)).foregroundStyle(Design.textMuted)
            }
        }
        .lineLimit(1)
        .fixedSize()
    }
}

/// A group's rows: the running ones, then the stopped ones under a head of
/// their own that folds them alone, folded until opened.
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
            // .stopped-head
            Button { model.toggle(fold) } label: {
                HStack(spacing: Design.gapSm) {
                    Chevron(open: open)
                    Text(model.strings.countSessions(stopped.count, .stopped))
                    Spacer(minLength: 0)
                }
                .font(Design.ui(Design.fsXs))
                .foregroundStyle(Design.textMuted)
                .padding(.horizontal, Design.gap)
                .frame(minHeight: 26)
            }
            .buttonStyle(HoverButtonStyle())
            .padding(.horizontal, Design.gap)
            .padding(.top, 2)
            .accessibilityValue(open ? "expanded" : "collapsed")
            if open {
                ForEach(stopped) { GoneRow(model: model, session: $0) }
            }
        }
    }
}

/// .fleet-other: another fleet, one line that switches to it.
private struct FleetLine: View {
    let model: SessionsModel
    let name: String
    let sessions: [Session]

    var body: some View {
        let t = model.strings
        let running = sessions.filter(\.isLive)
        let waiting = running.filter(\.isWaiting).count
        Button { model.switchFleet(name) } label: {
            HStack(spacing: Design.gap) {
                Text(name).fontWeight(.semibold).foregroundStyle(Design.text)
                Text("\(t["fleet_sessions"]): \(running.count)").foregroundStyle(Design.textMuted)
                if waiting > 0 { Text(t.countSessions(waiting, .waiting)).foregroundStyle(Design.attn) }
                Spacer(minLength: 0)
            }
            .padding(.vertical, Design.gapSm)
        }
        .buttonStyle(HoverButtonStyle())
        .padding(.horizontal, Design.gap)
        .padding(.vertical, Design.gapSm)
    }
}

// --- rows --------------------------------------------------------------------------------

/// The dot a row starts with: filled in the row's colour with a halo of its
/// tint (.srow-head::before), or hollow for a stopped one (.sgone).
private struct RowDot: View {
    var fill: Color?
    var halo: Color = .clear

    var body: some View {
        Group {
            if let fill {
                Circle().fill(fill).frame(width: 7, height: 7)
                    .background(Circle().fill(halo).frame(width: 13, height: 13))
            } else {
                Circle().strokeBorder(Design.textFaint, lineWidth: 1.5).frame(width: 7, height: 7)
            }
        }
        .frame(width: 7, height: 7)
        .accessibilityHidden(true)
    }
}

/// .sbadge-starting: a turning ring and the word, on the accent.
private struct StartingBadge: View {
    let strings: Strings
    @Environment(\.accent) private var accent

    var body: some View {
        HStack(spacing: 5) {
            ProgressView().controlSize(.mini).scaleEffect(0.7).frame(width: 9, height: 9)
            Text(strings["session_starting"])
        }
        .font(Design.ui(Design.fs2xs, .semibold))
        .foregroundStyle(accent.strong)
        .padding(.horizontal, 8)
        .padding(.vertical, 2)
        .background(Capsule().fill(accent.mix(0.16)))
        .fixedSize()
    }
}

private struct StartingRowView: View {
    let row: StartingRow
    let strings: Strings
    @Environment(\.accent) private var accent

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: Design.gap) {
                RowDot(fill: accent.color, halo: accent.soft)
                Text(row.name).font(Design.ui(Design.fsSm, .semibold)).lineLimit(1).truncationMode(.tail)
                Spacer(minLength: Design.gapSm)
                StartingBadge(strings: strings)
            }
            if row.slow {
                Text(strings["session_starting_slow"]).font(Design.ui(Design.fs2xs)).foregroundStyle(Design.attn).padding(.leading, 15)
            }
        }
        .padding(.vertical, 6)
        .padding(.horizontal, 8)
        .padding(.horizontal, Design.gap)
        .padding(.top, 2)
    }
}

/// .scard: the session's card number in its chip and an arrow, which opens the card.
private struct CardChip: View {
    let model: SessionsModel
    let session: Session

    var body: some View {
        if let path = session.cardPath {
            let t = model.strings
            Button { model.openCard(path) } label: {
                HStack(spacing: 5) {
                    NumberChip(id: session.cardId, none: t["card_no_number"], ground: Design.surface)
                    Text("↗")
                }
                .font(Design.ui(Design.fs2xs))
                .foregroundStyle(Design.textMuted)
                .padding(.horizontal, 6)
                .padding(.vertical, 1)
            }
            .buttonStyle(HoverButtonStyle(radius: 999, fill: Design.neutralSoft))
            .fixedSize()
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
    @State private var hover = false
    @FocusState private var editing: Bool
    @Environment(\.accent) private var accent

    var body: some View {
        let t = model.strings
        let s = session
        let state = rowState(s, starting: starting != nil)
        let why = reason(s, strings: t)
        let (dot, halo): (Color, Color) = switch state {
        case .waiting: (Design.attn, Design.attnSoft)
        case .stalled, .idle, .unreported: (Design.textFaint, Design.neutralSoft)
        case .starting, .working: (accent.color, accent.soft)
        }
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: Design.gap) {
                RowDot(fill: dot, halo: halo)
                name.frame(maxWidth: .infinity, alignment: .leading)
                badgeView(t)
                CardChip(model: model, session: s)
                if let cost = costLabel(s) {
                    Text(cost).font(Design.mono(Design.fs2xs)).foregroundStyle(Design.textFaint).fixedSize()
                }
            }
            HStack(spacing: 6) {
                Text(t[state.wordKey]).fontWeight(.semibold).foregroundStyle(dot).fixedSize()
                Text(silentLabel(s.silentFor, strings: t)).monospacedDigit().fixedSize()
                ContextMeter(reading: contextReading(s.context), strings: t).padding(.leading, Design.gapSm)
            }
            .font(Design.ui(Design.fsXs))
            .foregroundStyle(Design.textFaint)
            .lineLimit(1)
            .padding(.leading, 15)
            .padding(.top, 2)
            if starting == true {
                Text(t["session_starting_slow"]).font(Design.ui(Design.fs2xs)).foregroundStyle(Design.attn).padding(.leading, 15)
            }
            if !why.text.isEmpty {
                Text(why.text).font(Design.ui(Design.fsXs)).lineSpacing(2).lineLimit(3).help(why.raw)
                    .padding(.leading, 15).padding(.top, 6)
            }
            if !why.incoming.isEmpty {
                Text(why.incoming).font(Design.ui(Design.fs2xs)).italic().foregroundStyle(Design.textMuted).lineLimit(2)
                    .help(s.detail ?? "").padding(.top, Design.gapSm)
            }
        }
        .padding(.vertical, 6)
        .padding(.horizontal, 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 10).fill(s.isWaiting ? Design.attnSoft : hover ? Design.neutralSoft : .clear))
        .overlay {
            if s.isWaiting {
                RoundedRectangle(cornerRadius: 10).strokeBorder(Design.attnEdge, lineWidth: 1)
            } else if s.stalled {
                RoundedRectangle(cornerRadius: 10).strokeBorder(Design.borderStrong, style: StrokeStyle(lineWidth: 1, dash: [4, 3]))
            }
        }
        .contentShape(RoundedRectangle(cornerRadius: 10))
        .onHover { hover = $0 }
        .onTapGesture { model.open(s.short) }
        .padding(.horizontal, Design.gap)
        .padding(.top, 2)
    }

    @ViewBuilder private var name: some View {
        let s = session
        if model.editing == s.short {
            TextField(s.name.flatMap { $0.isEmpty ? nil : $0 } ?? s.short, text: $draft)
                .textFieldStyle(.plain)
                .font(Design.ui(Design.fsSm, .semibold))
                .padding(.horizontal, 4)
                .padding(.vertical, 1)
                .background(RoundedRectangle(cornerRadius: Design.radiusSm).fill(Design.surface))
                .overlay(RoundedRectangle(cornerRadius: Design.radiusSm).strokeBorder(accent.color, lineWidth: 1))
                .focused($editing)
                .onSubmit { finish(save: true) }
                .onExitCommand { finish(save: false) }
                .onChange(of: editing) { _, now in if !now { finish(save: true) } }
                .onAppear {
                    draft = s.label ?? ""
                    editing = true
                }
        } else {
            let label = Text(s.title).font(Design.ui(Design.fsSm, .semibold)).lineLimit(1).truncationMode(.tail)
            if s.sessionId != nil {
                label
                    .help("\(s.title) — \(model.strings["rename_hint"])")
                    .gesture(TapGesture(count: 2).onEnded { model.editing = s.short }
                        .exclusively(before: TapGesture().onEnded { model.open(s.short) }))
                    .focusable()
                    .focusEffectDisabled()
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

    /// At most one badge, as rowHtml picks it; a waiting row says so by its
    /// tint and its word, not a badge (.sbadge-waiting is not shown).
    @ViewBuilder private func badgeView(_ t: Strings) -> some View {
        switch FleetdeckCore.badge(session, starting: starting != nil) {
        case .waiting: EmptyView()
        case .starting: StartingBadge(strings: t)
        case .unanswered(let tool):
            Badge(text: tool.map { "\(t["waiting_in_call"]) \($0)" } ?? t["waiting_unanswered"], dashed: true,
                  help: t["waiting_unanswered_hint"])
        case .stalled: Badge(text: t["stalled"])
        case .notReported: Badge(text: t["waiting_unknown"], dashed: true, help: t["waiting_unknown_hint"])
        case nil: EmptyView()
        }
    }
}

/// .sgone: a session no longer running, its name over its last state, and the
/// round button that brings it back at the row's end.
private struct GoneRow: View {
    let model: SessionsModel
    let session: Session

    var body: some View {
        let t = model.strings
        let s = session
        let busy = model.resuming.contains(s.short)
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: Design.gap) {
                RowDot()
                Text(s.title).font(Design.ui(Design.fsSm, .medium)).lineLimit(1).truncationMode(.tail).help(s.title)
                    .frame(maxWidth: .infinity, alignment: .leading)
                // .sbadge-stopped is not shown: the group's head already says "stopped".
                if !s.isResumable { Badge(text: t["gone_badge"], dashed: true) }
                CardChip(model: model, session: s)
            }
            if let last = s.lastState, !last.isEmpty {
                Text("\(t["last_state"]): \(last)").font(Design.ui(Design.fsXs)).foregroundStyle(Design.textFaint)
                    .lineLimit(1).padding(.leading, 15).padding(.top, 1)
            }
            if !s.isResumable, let cwd = s.cwd, !cwd.isEmpty {
                Text("\(t["gone_no_cwd"]): \(cwd)").font(Design.ui(Design.fsXs)).lineLimit(3).help(cwd)
                    .padding(.leading, 15).padding(.top, 6)
            }
            if let error = model.resumeErrors[s.short] {
                Text("\(t["resume_failed"]): \(error)").font(Design.ui(Design.fs2xs)).foregroundStyle(Design.attn)
                    .lineLimit(3).help(error).padding(.top, Design.gapSm)
            }
        }
        .padding(.vertical, 4)
        .padding(.leading, 8)
        .padding(.trailing, s.isResumable ? 40 : 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overlay(alignment: .trailing) {
            if s.isResumable {
                Button { model.resume(s.short) } label: {
                    Image(systemName: "play.fill").font(.system(size: 9)).opacity(busy ? 0.4 : 1)
                }
                .buttonStyle(RoundIconButtonStyle())
                .disabled(busy)
                .help(busy ? t["resume_working"] : t["resume_hint"])
                .accessibilityLabel(busy ? t["resume_working"] : t["resume"])
                .padding(.trailing, 10)
            }
        }
        .opacity(s.isResumable ? 1 : 0.75)
        .padding(.horizontal, Design.gap)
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

/// .sfold: the unfold control, how many run, and a mark per running session.
private struct FoldedStrip: View {
    let model: SessionsModel
    @Environment(\.accent) private var accent

    var body: some View {
        let t = model.strings
        let groups = liveGroups()
        VStack(spacing: 5) {
            // The only way back to the list keeps a round target 36 pt across,
            // as the page's unfold button did (scripts/standcheck minUnfoldTarget).
            // Borderless, so the stand finds it as the strip's AppKit button;
            // its circle is drawn behind it.
            Button { model.fold(false) } label: {
                Text("«").font(Design.ui(Design.fsMd, .semibold)).foregroundStyle(accent.strong)
                    .frame(width: 36, height: 36).contentShape(Circle())
            }
            .buttonStyle(.borderless)
            .background(Circle().fill(Design.surfaceRaised).overlay(Circle().strokeBorder(Design.borderStrong, lineWidth: 1)))
            .help(t["column_unfold"])
            .accessibilityLabel(t["column_unfold"])
            if let groups {
                let running = groups.flatMap { $0 }
                let marks = sessionMarks(running)
                Text("\(running.count)").font(Design.ui(Design.fs2xs, .semibold)).foregroundStyle(Design.textMuted)
                    .monospacedDigit().padding(.bottom, 2).help(t["folded_running"])
                ScrollView {
                    VStack(spacing: 5) {
                        ForEach(Array(groups.enumerated()), id: \.offset) { i, list in
                            if i > 0 { Rectangle().fill(Design.borderStrong).frame(width: 18, height: 1).padding(.vertical, 2) }
                            ForEach(list) { s in
                                Mark(model: model, session: s, mark: marks[s.short] ?? "")
                            }
                        }
                    }
                }
                .scrollIndicators(.never)
            } else {
                Text("—").font(Design.ui(Design.fs2xs, .semibold)).foregroundStyle(Design.textMuted).opacity(0.7)
                    .help(t["folded_unknown"])
            }
            Spacer(minLength: 0)
        }
        .padding(.top, Design.gapSm)
        .padding(.bottom, Design.gap)
        .frame(width: 48)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
    }

    /// The live sessions in the open list's order, one list per group; nil
    /// while the panel does not know.
    private func liveGroups() -> [[Session]]? {
        guard let snap = model.snapshot, model.connected, snap.daemonError == nil || snap.codexEnabled else { return nil }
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

/// .sfold-mark: a session's initials in a small bordered box; red when it
/// waits, dashed when it has stalled.
private struct Mark: View {
    let model: SessionsModel
    let session: Session
    let mark: String
    @State private var hover = false
    @Environment(\.accent) private var accent

    var body: some View {
        let t = model.strings
        let s = session
        let state = s.isWaiting ? " — \(t["waiting"])" : s.stalled ? " — \(t["stalled"])" : ""
        let box = RoundedRectangle(cornerRadius: Design.radiusSm)
        let fill = s.isWaiting ? Design.danger : s.stalled ? Design.surface : hover ? Design.surfaceHover : Design.surfaceRaised
        let edge = s.isWaiting ? Design.danger : hover ? accent.strong : Design.borderStrong
        Button { model.open(s.short) } label: {
            Text(mark)
                .font(Design.ui(Design.fs2xs, .bold))
                .tracking(0.33)
                .foregroundStyle(s.isWaiting ? Color.white : s.stalled ? Design.textMuted : Design.text)
                .frame(width: 34, height: 30)
                .background(box.fill(fill))
                .overlay(box.strokeBorder(edge, style: StrokeStyle(lineWidth: 1, dash: s.stalled ? [3, 2] : [])))
                .contentShape(box)
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .help(s.title + state)
        .accessibilityLabel(s.title + state)
    }
}
