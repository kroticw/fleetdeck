import AppKit
import FleetdeckCore
import SwiftUI
import UniformTypeIdentifiers

// The native board's views (NativeBoard.swift has the model and the layer):
// the board's island between the panels, its head -- the tabs, "Find card"
// and "+ Card" -- and under it the columns or the documents, drawn with the
// web design's tokens as web/app.css draws them in the window (the E layout:
// .col-center::before, #tabs, #board, .kcol, .kcard, .docs-island).

/// The window CSS's numbers, in points from the layer's top left. The layer
/// starts at the orchestrator panel's edge and ends at the sessions panel's.
enum BoardLayout {
    /// The island: 12 pt left of the board's inset (18 past the panel), 10
    /// short of the sessions panel and the window's bottom.
    static let islandLeading: CGFloat = 6
    static let islandTrailing: CGFloat = 10
    static let islandBottom: CGFloat = 10
    /// The head row: 10 down, at the board's inset, 16 short of the sessions panel.
    static let headTop: CGFloat = 10
    static let headLeading: CGFloat = 18
    static let headTrailing: CGFloat = 16
    static let headHeight: CGFloat = 32
    /// --board-head: where the columns and the documents begin.
    static let boardHead: CGFloat = 52
    /// The board's box begins 16 before the board's inset, and pads its columns by as much.
    static let boardLeading: CGFloat = 2
    static let boardPadding: CGFloat = 16
    static let boardBottom: CGFloat = 12
    static let columnGap: CGFloat = 16
    static let foldedWidth: CGFloat = 44
}

/// The form's material: frosted on glass, solid with none (web/app.css
/// .newcard and its fields under :root[data-glass]).
struct FormMaterial {
    let opaque: Bool
    static let controlHeight: CGFloat = 30
    /// A choice in the urgency's and the executor's capsule (.newcard-seg-option),
    /// held 3 pt in: the capsule is 32 tall.
    static let optionHeight: CGFloat = 26
    static let segmentHeight: CGFloat = optionHeight + 6
    /// The form's cross: a .btn-icon a step past the scale's largest (.newcard-close).
    static let closeSize: CGFloat = 40

    var panel: NSColor { opaque ? Design.Ink.surfaceRaised : Design.Ink.surfaceOnGlass }
    var field: NSColor { opaque ? Design.Ink.surfaceRaised : Design.Ink.glassControl }
}

private let columnGround = Design.pair(0xf7f7f8, 0x191a1e)
private let islandShadow = Design.pair(0x14161c, 0x000000, alpha: (0.08, 0.30))
private let scrim = Design.pair(0x14161c, 0x050608, alpha: (0.16, 0.42))

private func stageDot(_ stage: String, _ accent: Accent) -> Color {
    switch stage {
    case "active": accent.color
    case "review": Design.attn
    case "blocked": Design.danger
    case "done": Design.ok
    default: Design.textFaint
    }
}

private func zoneDot(_ zone: String, _ accent: Accent) -> Color {
    switch zone {
    case "urgent": Design.danger
    case "unplanned": Design.attn
    case "planned": accent.color
    case "niceToHave": Design.textFaint
    default: Design.borderStrong
    }
}

// --- the root ------------------------------------------------------------------------------------

struct BoardRoot: View {
    let model: BoardModel

    var body: some View {
        GeometryReader { geo in
            ZStack(alignment: .topLeading) {
                RoundedRectangle(cornerRadius: Design.radiusXl)
                    .fill(Design.surface)
                    .shadow(color: islandShadow, radius: 15, y: 10)
                    .padding(EdgeInsets(top: 0, leading: BoardLayout.islandLeading, bottom: BoardLayout.islandBottom,
                                        trailing: BoardLayout.islandTrailing))
                VStack(alignment: .leading, spacing: 0) {
                    TabRow(model: model)
                        .frame(height: BoardLayout.headHeight)
                        .padding(EdgeInsets(top: BoardLayout.headTop, leading: BoardLayout.headLeading, bottom: 0,
                                            trailing: BoardLayout.headTrailing))
                        .frame(height: BoardLayout.boardHead, alignment: .top)
                    switch model.section {
                    case .docs: DocsView(model: model)
                    default: BoardContent(model: model)
                    }
                }
                if model.form.isOpen {
                    // Centred in the room the panels leave, from the board's inset on.
                    let room = CGSize(width: geo.size.width - BoardLayout.headLeading, height: geo.size.height)
                    NewCardPanel(model: model, room: room)
                        .frame(width: room.width, height: room.height)
                        .padding(.leading, BoardLayout.headLeading)
                } else if let note = model.form.note {
                    Button { model.form.dismissNote() } label: {
                        Text(note).font(Design.ui(Design.fsXs)).foregroundStyle(Design.attn).multilineTextAlignment(.trailing)
                    }
                    .buttonStyle(.plain)
                    .frame(maxWidth: 360, alignment: .trailing)
                    .frame(maxWidth: .infinity, alignment: .trailing)
                    .padding(.top, BoardLayout.headTop + BoardLayout.headHeight + 4)
                    .padding(.trailing, BoardLayout.headTrailing)
                }
                if model.domainOpen {
                    DomainDialog(model: model)
                }
                if model.asking != nil || model.told != nil {
                    MoveDialog(model: model)
                }
            }
        }
        .onGeometryChange(for: CGFloat.self) { $0.frame(in: .global).minY } action: { model.drawnTop = $0 }
        .environment(\.accent, Accent(preset: model.snapshot?.accent))
        .foregroundStyle(Design.text)
    }
}

// --- the head row --------------------------------------------------------------------------------

private struct TabRow: View {
    @Bindable var model: BoardModel
    @FocusState private var finding: Bool

    var body: some View {
        let t = model.strings
        HStack(spacing: Design.gap) {
            HStack(spacing: 2) {
                ForEach(BoardSection.allCases, id: \.self) { section in
                    Button(t[section.labelKey]) { model.choose(section) }
                        .buttonStyle(TabStyle(on: section == model.section))
                }
            }
            Spacer(minLength: Design.gap)
            TextField(t["board_find"], text: $model.query)
                .textFieldStyle(.plain)
                .font(Design.ui(Design.fsSm))
                .focused($finding)
                .padding(.horizontal, 12)
                .frame(maxWidth: 260)
                .frame(height: 30)
                .background(Capsule().fill(Design.bg))
                .overlay(Capsule().strokeBorder(Design.border, lineWidth: 1))
                .accessibilityLabel(t["board_find"])
            Button(t["new_card"]) { model.toggleForm() }
                .buttonStyle(CapsuleButtonStyle(height: 30, primary: true))
        }
        .onChange(of: model.findFocus) { _, _ in finding = true }
    }
}

/// A section's tab (#tabs .tab in the window): a capsule of words, the shown
/// one raised on the island.
private struct TabStyle: ButtonStyle {
    let on: Bool

    func makeBody(configuration: Configuration) -> some View {
        Hovered(radius: 15) {
            configuration.label
                .font(Design.ui(Design.fsSm, on ? .semibold : .regular))
                .foregroundStyle(on ? Design.text : Design.textMuted)
                .padding(.horizontal, 12)
                .frame(height: 30)
                .background(Capsule().fill(on ? Design.surfaceRaised : .clear)
                    .shadow(color: on ? Design.shadow.opacity(0.4) : .clear, radius: 1, y: 1))
                .overlay(Capsule().strokeBorder(on ? Design.border : .clear, lineWidth: 0.5))
        }
        .opacity(configuration.isPressed ? 0.8 : 1)
    }
}

// --- the board -----------------------------------------------------------------------------------

private struct ColumnFrames: PreferenceKey {
    static let defaultValue: [String: CGRect] = [:]
    static func reduce(value: inout [String: CGRect], nextValue: () -> [String: CGRect]) {
        value.merge(nextValue()) { $1 }
    }
}

private struct BoardContent: View {
    let model: BoardModel

    var body: some View {
        let t = model.strings
        VStack(alignment: .leading, spacing: 0) {
            if let shown = model.note.shown(t) {
                CommitNoteRow(model: model, shown: shown)
                    .padding(.leading, BoardLayout.headLeading)
                    .padding(.trailing, BoardLayout.headTrailing)
                    .padding(.bottom, Design.gapLg)
            }
            switch model.view {
            case .error(let error):
                Text(error)
                    .font(Design.ui(Design.fsSm))
                    .foregroundStyle(Design.danger)
                    .textSelection(.enabled)
                    .padding(Design.gap)
                    .padding(.leading, BoardLayout.headLeading - Design.gap)
                Spacer()
            case .columns(let columns):
                Columns(model: model, columns: columns)
            }
        }
    }
}

private struct Columns: View {
    let model: BoardModel
    let columns: [BoardColumn]
    @State private var frames: [String: CGRect] = [:]
    @Namespace private var flip

    var body: some View {
        GeometryReader { geo in
            ScrollView(.horizontal) {
                HStack(alignment: .top, spacing: BoardLayout.columnGap) {
                    ForEach(columns) { column in
                        ColumnView(model: model, column: column, flip: flip, stageAt: stage)
                            .background(GeometryReader { proxy in
                                Color.clear.preference(key: ColumnFrames.self, value: [column.stage: proxy.frame(in: .named("boardContent"))])
                            })
                    }
                }
                .padding(.horizontal, BoardLayout.boardPadding)
                .padding(.bottom, BoardLayout.boardBottom + BoardLayout.islandBottom)
                .frame(height: geo.size.height, alignment: .top)
                .coordinateSpace(.named("boardContent"))
                .overlay(alignment: .topLeading) {
                    if let tile = model.dragged {
                        TileView(tile: tile, column: tile.stage, strings: model.strings)
                            .frame(width: model.widths.width(tile.stage, empty: false) - 16)
                            .opacity(0.92)
                            .shadow(color: Design.shadow, radius: 12, y: 6)
                            .position(model.dragAt)
                            .allowsHitTesting(false)
                    }
                }
                .background(ScrollViewFinder(name: "board") { name, view in model.scrollViews[name] = WeakScrollView(view: view) })
            }
            .scrollIndicators(.automatic)
            .onPreferenceChange(ColumnFrames.self) { frames = $0 }
        }
        .padding(.leading, BoardLayout.boardLeading)
    }

    private func stage(at point: CGPoint) -> String? {
        frames.first { $0.value.contains(point) }?.key
    }
}

/// The column's trailing padding is outside its cards and scrollbar.
struct ColumnGrip: NSViewRepresentable {
    let model: BoardModel
    let column: BoardColumn

    func makeNSView(context: Context) -> Handle { Handle() }

    func updateNSView(_ view: Handle, context: Context) {
        view.width = model.widths.width(column.stage, empty: column.empty)
        view.toolTip = "\(model.strings["column_resize"]) · \(column.stage)"
        view.resize = { width, done in model.resizeColumn(column.stage, to: width, done: done) }
    }

    final class Handle: NSView {
        var width: CGFloat = 0
        var resize: ((CGFloat, Bool) -> Void)?
        private var start: (x: CGFloat, width: CGFloat)?

        override func resetCursorRects() { addCursorRect(bounds, cursor: .resizeLeftRight) }
        override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }

        override func mouseDown(with event: NSEvent) {
            start = (event.locationInWindow.x, width)
        }

        override func mouseDragged(with event: NSEvent) { move(event, done: false) }

        override func mouseUp(with event: NSEvent) {
            move(event, done: true)
            start = nil
        }

        private func move(_ event: NSEvent, done: Bool) {
            guard let start else { return }
            let delta = event.locationInWindow.x - start.x
            if delta == 0 && width == start.width { return }
            // Like the side panels, stop at 60% of the window. Preserve a
            // wider saved size when dragging back after the window shrank.
            let limit = (window?.contentView?.bounds.width ?? .infinity) * 0.6
            resize?(min(start.width + delta, max(start.width, limit)), done)
        }
    }
}

private struct ColumnView: View {
    let model: BoardModel
    let column: BoardColumn
    let flip: Namespace.ID
    let stageAt: (CGPoint) -> String?
    @Environment(\.accent) private var accent

    var body: some View {
        let t = model.strings
        let verdict = model.verdict(column.stage)
        let over = model.dragOver == column.stage && verdict != nil
        Group {
            if column.folded {
                Button { model.toggleFold(column.stage) } label: {
                    VStack(spacing: 10) {
                        Circle().fill(stageDot(column.stage, accent)).frame(width: 7, height: 7)
                        Text(column.stage)
                            .font(Design.ui(Design.fsSm, .semibold))
                            .fixedSize()
                            .rotationEffect(.degrees(90))
                            .frame(width: 18, height: CGFloat(column.stage.count) * 8 + 8)
                        Text("\(column.count)")
                            .font(Design.mono(Design.fs2xs))
                            .foregroundStyle(Design.textFaint)
                            .fixedSize()
                            .rotationEffect(.degrees(90))
                        Spacer(minLength: 0)
                    }
                    .padding(.vertical, 12)
                    .frame(width: BoardLayout.foldedWidth)
                    .frame(maxHeight: .infinity)
                    .contentShape(Rectangle())
                }
                .buttonStyle(HoverButtonStyle(radius: Design.radiusLg))
                .help("\(t["column_unfold"]) \(column.stage)")
                .accessibilityLabel("\(t["column_unfold"]) \(column.stage)")
            } else {
                VStack(alignment: .leading, spacing: Design.gap) {
                    HStack(spacing: Design.gap) {
                        Circle().fill(stageDot(column.stage, accent)).frame(width: 7, height: 7)
                        Text(column.stage).font(Design.ui(Design.fsSm, .semibold))
                        Text("\(column.count)").font(Design.mono(Design.fs2xs)).foregroundStyle(Design.textFaint)
                        Spacer(minLength: 0)
                        if column.foldable {
                            Button { model.toggleFold(column.stage) } label: {
                                Text("›").font(.system(size: 15)).foregroundStyle(Design.textFaint).frame(width: 22, height: 22)
                            }
                            .buttonStyle(HoverButtonStyle(radius: 11))
                            .help("\(t["column_fold"]) \(column.stage)")
                            .accessibilityLabel("\(t["column_fold"]) \(column.stage)")
                        }
                    }
                    .padding(.horizontal, 4)
                    .frame(height: 22)
                    if column.carriesAdd {
                        Button { model.toggleForm() } label: {
                            Text(t["new_card"]).foregroundStyle(Design.textMuted).frame(maxWidth: .infinity)
                        }
                        .buttonStyle(CapsuleButtonStyle())
                        .accessibilityLabel(t["new_card"])
                    }
                    ScrollView(.vertical) {
                        VStack(spacing: Design.gap) {
                            ForEach(column.ghosts) { GhostView(ghost: $0, strings: t) }
                            if column.stage == "done", !column.recent.isEmpty {
                                SectionLabel(text: "\(t["done_recent"]) · \(column.recent.count)")
                                    .frame(maxWidth: .infinity, alignment: .leading)
                            }
                            tiles(column.recent)
                            if !column.older.isEmpty {
                                let searching = !model.query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                                Button { model.toggleOlder() } label: {
                                    HStack(spacing: 5) {
                                        Image(systemName: column.olderExpanded ? "chevron.down" : "chevron.right")
                                        Text(t["done_older"])
                                        Spacer(minLength: 0)
                                        Text("\(column.older.count)").monospacedDigit()
                                    }
                                    .font(Design.ui(Design.fsXs, .semibold))
                                    .padding(6)
                                    .contentShape(Rectangle())
                                }
                                .buttonStyle(HoverButtonStyle(radius: Design.radiusSm))
                                .disabled(searching)
                                if column.olderExpanded { tiles(column.older) }
                            }
                        }
                        .background(ScrollViewFinder(name: "column:\(column.stage)") { name, view in
                            model.scrollViews[name] = WeakScrollView(view: view)
                        })
                    }
                    .scrollIndicators(.automatic)
                }
                .padding(EdgeInsets(top: 10, leading: 8, bottom: 8, trailing: 8))
                .frame(width: model.widths.width(column.stage, empty: column.empty))
                .frame(maxHeight: .infinity, alignment: .top)
            }
        }
        .background(RoundedRectangle(cornerRadius: Design.radiusLg).fill(ground(verdict, over)))
        .overlay(RoundedRectangle(cornerRadius: Design.radiusLg).strokeBorder(outline(verdict, over), lineWidth: 2))
        .overlay(alignment: .trailing) {
            if !column.folded {
                ColumnGrip(model: model, column: column)
                    .frame(width: 8)
                    .frame(maxHeight: .infinity)
            }
        }
        .opacity(verdict == .refused ? 0.45 : 1)
        .animation(model.reduceMotion ? nil : .easeOut(duration: 0.12), value: verdict)
        .animation(model.reduceMotion ? nil : .easeOut(duration: 0.12), value: over)
    }

    private func tiles(_ group: ArraySlice<BoardTile>) -> some View {
        let t = model.strings
        return ForEach(group) { tile in
            TileView(tile: tile, column: column.stage, strings: t)
                .opacity(model.dragged?.path == tile.path ? 0.4 : 1)
                .matchedGeometryEffect(id: tile.path, in: flip)
                .contentShape(RoundedRectangle(cornerRadius: 12))
                .onTapGesture { model.open(tile) }
                .gesture(DragGesture(minimumDistance: 4, coordinateSpace: .named("boardContent"))
                    .onChanged { drag in
                        if model.dragged == nil { model.dragStarted(tile) }
                        model.dragMoved(to: drag.location, over: stageAt(drag.location))
                    }
                    .onEnded { _ in model.dragEnded() })
        }
    }

    /// Where a dragged card can go: open columns under the controls' glass,
    /// the one under the pointer lit (#board > .kcol-drop-*).
    private func ground(_ verdict: DropVerdict?, _ over: Bool) -> Color {
        switch verdict {
        case .open?: over ? Design.glassControlHover : Design.glassControl
        case .refused? where over: .clear
        default: columnGround
        }
    }

    private func outline(_ verdict: DropVerdict?, _ over: Bool) -> Color {
        switch verdict {
        case .open?: over ? accent.color : Design.glassControlEdge
        case .refused? where over: Design.danger
        default: .clear
        }
    }
}

/// A card as the board draws it (.kcard): its title, a row of identifiers
/// led by the zone's dot, what the board waits on, the session's state with
/// the progress beside it, and a thin bar.
struct TileView: View {
    let tile: BoardTile
    let column: String
    let strings: Strings
    @Environment(\.accent) private var accent

    var body: some View {
        let t = strings
        let shape = RoundedRectangle(cornerRadius: 12)
        VStack(alignment: .leading, spacing: Design.gap) {
            Text(tile.title)
                .font(Design.ui(Design.fsSm, .medium))
                .lineLimit(3)
                .lineSpacing(2)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
            if let broken = tile.broken {
                Text("\(t["card_broken"]): \(broken)").font(Design.ui(Design.fs2xs)).italic().foregroundStyle(Design.textMuted)
            } else {
                HStack(spacing: 6) {
                    RoundedRectangle(cornerRadius: 2).fill(zoneDot(tile.zone, accent)).frame(width: 6, height: 6)
                    NumberChip(id: tile.number, none: t["card_no_number"])
                    if let session = tile.session {
                        Text(session)
                            .font(Design.mono(Design.fs2xs, tile.stopped ? .semibold : .regular))
                            .foregroundStyle(tile.stopped ? Design.textMuted : Design.textFaint)
                            .lineLimit(1).truncationMode(.middle).help(session)
                    }
                }
                if !tile.blockedBy.isEmpty {
                    HStack(spacing: 4) {
                        Image(systemName: "lock.fill").font(.system(size: 9))
                        Text("\(t["card_blocked_by"]) \(tile.blockedBy.joined(separator: ", "))")
                            .font(Design.mono(Design.fs2xs, .medium))
                            .lineLimit(1)
                    }
                    .foregroundStyle(Design.attn)
                    .padding(.horizontal, 6)
                    .padding(.vertical, 2)
                    .background(Design.attnSoft, in: Capsule())
                }
                if let status = tile.status {
                    Text(t[status.wordKey])
                        .font(Design.ui(Design.fs2xs, status == .failed ? .semibold : .regular))
                        .foregroundStyle(status == .failed ? Design.danger : status == .slow ? Design.attn : Design.textMuted)
                }
                if let badge = tile.badge {
                    let (ink, fill) = badgeColours(badge)
                    let progress = Text("\(tile.progress)%").font(Design.mono(Design.fs2xs)).foregroundStyle(Design.textFaint)
                    ViewThatFits(in: .horizontal) {
                        HStack {
                            Badge(text: t[badge.wordKey], fill: fill, foreground: ink, dot: true)
                                .frame(height: 20)
                            Spacer(minLength: 6)
                            progress
                        }
                        VStack(alignment: .leading, spacing: 2) {
                            Text(t[badge.wordKey]).font(Design.ui(Design.fs2xs, .semibold))
                                .foregroundStyle(ink).fixedSize(horizontal: false, vertical: true)
                            progress
                        }
                    }
                }
                if tile.showsBar {
                    GeometryReader { geo in
                        ZStack(alignment: .leading) {
                            Capsule().fill(Design.track)
                            Capsule().fill(bar).frame(width: geo.size.width * CGFloat(tile.progress) / 100)
                        }
                    }
                    .frame(height: 3)
                }
            }
        }
        .padding(EdgeInsets(top: 10, leading: 11, bottom: 11, trailing: 11))
        .background(shape.fill(ground))
        .overlay(shape.strokeBorder(edge, style: StrokeStyle(lineWidth: 1, dash: dashed ? [4, 3] : [])))
        .overlay(alignment: .bottom) { if pending { PendingBar().padding(.horizontal, 8).padding(.bottom, 2) } }
        .shadow(color: Design.pair(0x14161c, 0x000000, alpha: (0.05, 0.2)), radius: 1, y: 1)
        .accessibilityElement(children: .combine)
    }

    private var pending: Bool { tile.status != nil && tile.status != .failed }
    private var dashed: Bool { pending || tile.broken != nil }

    private var ground: Color {
        if tile.broken != nil { return Design.pair(0xfcf0f0, 0x2a1b1f) }
        if tile.status == .failed { return Design.pair(0xfaeded, 0x261a1e) }
        return Design.card
    }

    private var edge: Color {
        if tile.broken != nil || tile.status == .failed { return Design.dangerEdge }
        if tile.orphan && column != "done" { return Design.dangerEdge }
        return Design.cardEdge
    }

    private func badgeColours(_ badge: CardBadge) -> (Color, Color) {
        switch badge {
        case .live(.working): (accent.color, accent.soft)
        case .live(.waiting): (Design.attn, Design.attnSoft)
        case .dead where column != "done": (Design.danger, Design.dangerSoft)
        default: (Design.textMuted, Design.neutralSoft)
        }
    }

    private var bar: Color {
        if column == "done" { return Design.ok }
        switch tile.badge {
        case .live(.working)?: return accent.color
        case .live(.waiting)?: return Design.attn
        case .dead?: return Design.danger
        case .stopped?: return Design.textFaint
        default: return Design.textMuted
        }
    }
}

/// The bar along a waiting card's foot (.kcard-pending::after): running, or
/// standing still at half the accent when motion is reduced.
private struct PendingBar: View {
    @Environment(\.accent) private var accent
    @Environment(\.accessibilityReduceMotion) private var reduce
    @State private var run = false

    var body: some View {
        GeometryReader { geo in
            if reduce {
                Capsule().fill(accent.mix(0.5))
            } else {
                Capsule()
                    .fill(LinearGradient(colors: [.clear, accent.color, .clear], startPoint: .leading, endPoint: .trailing))
                    .frame(width: geo.size.width * 0.4)
                    .offset(x: run ? geo.size.width : -geo.size.width * 0.4)
                    .onAppear { withAnimation(.linear(duration: 1.2).repeatForever(autoreverses: false)) { run = true } }
            }
        }
        .frame(height: 2)
        .clipped()
    }
}

private struct GhostView: View {
    let ghost: BoardGhost
    let strings: Strings
    @Environment(\.accent) private var accent

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: 12)
        VStack(alignment: .leading, spacing: Design.gap) {
            Text(ghost.title).font(Design.ui(Design.fsSm, .medium)).foregroundStyle(Design.textMuted).lineLimit(3)
                .frame(maxWidth: .infinity, alignment: .leading)
            Text(strings[ghost.wordKey]).font(Design.ui(Design.fs2xs)).foregroundStyle(ghost.slow ? Design.attn : Design.textMuted)
        }
        .padding(EdgeInsets(top: 10, leading: 11, bottom: 11, trailing: 11))
        .background(shape.fill(Design.card))
        .overlay(shape.strokeBorder(Design.cardEdge, style: StrokeStyle(lineWidth: 1, dash: [4, 3])))
        .overlay(alignment: .bottom) { PendingBar().padding(.horizontal, 8).padding(.bottom, 2) }
    }
}

/// The failed commits (.commit-note): how many and why, Retry and close.
private struct CommitNoteRow: View {
    let model: BoardModel
    let shown: CommitNoteShown

    var body: some View {
        let t = model.strings
        HStack(alignment: .top, spacing: Design.gap) {
            VStack(alignment: .leading, spacing: 4) {
                Text(shown.text).foregroundStyle(Design.attn)
                if let command = shown.command {
                    Text(t["commits_lock_hint"]).foregroundStyle(Design.text)
                    Text(command).font(Design.mono(Design.fs2xs)).textSelection(.enabled)
                }
            }
            .font(Design.ui(Design.fsXs))
            .padding(.top, 3)
            .frame(maxWidth: .infinity, alignment: .leading)
            Button(t["commits_retry"]) { model.retryCommits() }
                .buttonStyle(CapsuleButtonStyle())
                .disabled(model.note.retrying)
            Button { model.closeNote() } label: { Text("✕") }
                .buttonStyle(CapsuleButtonStyle())
                .help(t["commits_close"])
                .accessibilityLabel(t["commits_close"])
        }
        .padding(EdgeInsets(top: 4, leading: 10, bottom: 4, trailing: 6))
        .background(RoundedRectangle(cornerRadius: Design.radiusSm).fill(Design.attnSoft))
        .overlay(RoundedRectangle(cornerRadius: Design.radiusSm).strokeBorder(Design.attnEdge, lineWidth: 1))
    }
}

// --- the move's questions ------------------------------------------------------------------------

/// The board's dialogs (web/js/boardmove.js through dialog.js): a question
/// before a move, or what a move came to. Over the island, the board dimmed.
private struct MoveDialog: View {
    let model: BoardModel

    var body: some View {
        let t = model.strings
        ZStack {
            Rectangle().fill(scrim).contentShape(Rectangle()).onTapGesture { dismiss() }
            VStack(alignment: .leading, spacing: 14) {
                if let q = model.asking {
                    Text(q.title(t)).font(Design.ui(Design.fsMd, .semibold))
                    Text(q.text(t)).font(Design.ui(Design.fsSm)).foregroundStyle(Design.textMuted)
                        .fixedSize(horizontal: false, vertical: true)
                    HStack(spacing: Design.gap) {
                        Spacer()
                        Button(q.cancel(t)) { model.answered(false) }.buttonStyle(CapsuleButtonStyle(height: Design.button))
                        if q.goEnabled {
                            Button(q.go(t)) { model.answered(true) }
                                .buttonStyle(CapsuleButtonStyle(height: Design.button, primary: true))
                                .keyboardShortcut(.defaultAction)
                        }
                    }
                } else if let told = model.told {
                    Text(told.title).font(Design.ui(Design.fsMd, .semibold))
                    Text(told.text).font(Design.ui(Design.fsSm)).foregroundStyle(Design.textMuted).textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                    HStack {
                        Spacer()
                        Button(t["move_close"]) { model.told = nil }
                            .buttonStyle(CapsuleButtonStyle(height: Design.button, primary: true))
                            .keyboardShortcut(.defaultAction)
                    }
                }
            }
            .padding(18)
            .frame(width: 440)
            .background(RoundedRectangle(cornerRadius: Design.radiusLg).fill(Design.surfaceRaised))
            .overlay(RoundedRectangle(cornerRadius: Design.radiusLg).strokeBorder(Design.border, lineWidth: 0.5))
            .shadow(color: Design.shadow, radius: 24, y: 10)
        }
        .padding(EdgeInsets(top: 0, leading: BoardLayout.islandLeading, bottom: BoardLayout.islandBottom, trailing: BoardLayout.islandTrailing))
        .clipShape(RoundedRectangle(cornerRadius: Design.radiusXl))
    }

    private func dismiss() {
        if model.asking != nil { model.answered(false) } else { model.told = nil }
    }
}

// --- the new card form ---------------------------------------------------------------------------

/// The new card form (web/js/newcard.js, .newcard in the window), opened from
/// "+ Card": centred in the room between the panels, 60% of it each way,
/// frosted over the board on glass, solid with none. It reads top to bottom
/// as the web draws it: the heading, the title, the description taking what
/// height is left, the files, the repository, the urgency and the executor
/// side by side, then the footnote and the two actions.
private struct NewCardPanel: View {
    @Bindable var model: BoardModel
    let room: CGSize
    @FocusState private var focused: Field?
    @State private var dropping = false
    @Environment(\.accent) private var accent

    private enum Field { case title, description, repo }

    var body: some View {
        let t = model.strings
        let m = FormMaterial(opaque: model.glass == "opaque")
        // min(max(20rem, 60%), room less a margin each side), each way.
        let width = min(max(320, room.width * 0.6), room.width - 2 * Design.gapLg)
        let height = min(max(288, room.height * 0.6), room.height - 2 * Design.gapLg)
        let shape = RoundedRectangle(cornerRadius: Design.radiusXl)
        VStack(alignment: .leading, spacing: Design.gap) {
            HStack(spacing: Design.gap) {
                Text(t["new_card_heading"]).font(Design.ui(Design.fsMd, .bold))
                Spacer()
                Button { model.form.close() } label: { Text("×").font(Design.ui(26)) }
                    .buttonStyle(RoundIconButtonStyle(size: FormMaterial.closeSize, foreground: Design.text))
                    .help(t["new_card_cancel"])
                    .accessibilityLabel(t["new_card_cancel"])
            }
            field(t["new_card_title_caption"]) {
                TextField(t["new_card_title"], text: $model.form.title)
                    .focused($focused, equals: .title)
                    .onSubmit { model.submitCard() }
                    .modifier(FieldCapsule(material: m))
                    .overlay(ring(.title, Capsule()))
            }
            field(t["new_card_desc_caption"]) {
                let box = RoundedRectangle(cornerRadius: Design.radiusLg)
                ZStack(alignment: .topLeading) {
                    if model.form.description.isEmpty {
                        Text(t["new_card_desc"]).foregroundStyle(Design.textMuted).padding(.horizontal, 5).allowsHitTesting(false)
                    }
                    TextEditor(text: $model.form.description)
                        .scrollContentBackground(.hidden)
                        .font(Design.ui(Design.fsSm))
                        .focused($focused, equals: .description)
                }
                .font(Design.ui(Design.fsSm))
                .padding(EdgeInsets(top: 8, leading: 9, bottom: 8, trailing: 9))
                .frame(maxHeight: .infinity)
                .background(box.fill(Color(nsColor: m.field)))
                .overlay(box.strokeBorder(m.opaque ? Design.borderStrong : Design.glassControlEdge, lineWidth: m.opaque ? 1 : 0.5))
                .overlay(ring(.description, box))
            }
            .frame(maxHeight: .infinity)
            HStack(spacing: Design.gap) {
                Button(t["new_card_attach"]) { model.chooseFiles(in: NSApplication.shared.keyWindow) }
                    .buttonStyle(CapsuleButtonStyle(height: Design.buttonLg))
                ForEach(Array(model.form.attachments.enumerated()), id: \.offset) { index, file in
                    HStack(spacing: Design.gapSm) {
                        Text(file.name).font(Design.ui(Design.fsXs)).lineLimit(1)
                        Button { model.form.detach(at: index) } label: { Text("×") }
                            .buttonStyle(.plain)
                            .foregroundStyle(Design.textMuted)
                            .help(t["new_card_detach"])
                            .accessibilityLabel("\(t["new_card_detach"]) \(file.name)")
                    }
                    .padding(EdgeInsets(top: 2, leading: 8, bottom: 2, trailing: 4))
                    .overlay(RoundedRectangle(cornerRadius: Design.radiusSm).strokeBorder(Design.border, lineWidth: 1))
                }
            }
            field(t["new_card_repo_caption"]) {
                HStack(spacing: Design.gap) {
                    HStack(spacing: 6) {
                        Text("~/").font(Design.mono(Design.fsXs)).foregroundStyle(Design.textFaint)
                        TextField(t["new_card_repo"], text: $model.form.repo)
                            .font(Design.mono(Design.fsXs))
                            .focused($focused, equals: .repo)
                            .onSubmit { model.submitCard() }
                        if !model.form.repos.isEmpty {
                            Menu {
                                ForEach(model.form.repos, id: \.self) { repo in Button(repo) { model.form.repo = repo } }
                            } label: { Text("▾") }
                                .menuStyle(.borderlessButton)
                                .menuIndicator(.hidden)
                                .fixedSize()
                        }
                    }
                    .modifier(FieldCapsule(material: m))
                    .overlay(ring(.repo, Capsule()))
                    Button(t["new_card_pick"]) { model.pickRepo(in: NSApplication.shared.keyWindow) }
                        .buttonStyle(CapsuleButtonStyle(height: Design.buttonLg))
                        .disabled(model.form.picking)
                }
            }
            if model.form.showsTrustHint {
                Text(t["new_card_pick_trust"]).font(Design.ui(Design.fsXs)).foregroundStyle(Design.textMuted)
                    .fixedSize(horizontal: false, vertical: true)
            }
            // Side by side, or one under the other where the form is too narrow
            // (.newcard-choices wraps).
            let zone = field(t["new_card_zone"]) {
                Segments(values: newCardZones, chosen: $model.form.zone, material: m, label: { t["zone_\($0)"] }, dot: { $0 })
            }
            let executor = field(t["new_card_executor"]) {
                Segments(values: model.form.executors, chosen: $model.form.executor, material: m, label: { $0 == "junie" ? (model.snapshot?.junieLabel(helper: false) ?? "Junie") : t["executor_\($0)"] },
                         dot: { _ in nil })
            }
            ViewThatFits(in: .horizontal) {
                HStack(alignment: .top, spacing: 14) {
                    zone
                    if model.form.executorOffered { executor }
                }
                VStack(alignment: .leading, spacing: Design.gap) {
                    zone
                    if model.form.executorOffered { executor }
                }
            }
            HStack(spacing: Design.gap) {
                if !model.form.error.isEmpty {
                    Text(model.form.error).font(Design.ui(Design.fsXs)).foregroundStyle(Design.danger).lineLimit(3)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                Text(t["new_card_footnote"]).font(Design.ui(Design.fsXs)).foregroundStyle(Design.textFaint).lineLimit(2)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Button(t["new_card_cancel"]) { model.form.close() }.buttonStyle(CapsuleButtonStyle(height: Design.buttonLg))
                Button(t["new_card_create"]) { model.submitCard() }
                    .buttonStyle(CapsuleButtonStyle(height: Design.buttonLg, primary: true))
            }
        }
        .padding(14)
        .frame(width: max(width, 0), height: max(height, 0), alignment: .topLeading)
        .background {
            if m.opaque {
                shape.fill(Color(nsColor: m.panel))
            } else {
                shape.fill(.ultraThinMaterial).overlay(shape.fill(Color(nsColor: m.panel)))
            }
        }
        .overlay(shape.strokeBorder(dropping ? model.accentColor : (m.opaque ? Design.borderStrong : Design.glassControlEdge),
                                    lineWidth: dropping ? 2 : (m.opaque ? 1 : 0.5)))
        .shadow(color: islandShadow, radius: 15, y: 10)
        .background(GeometryReader { geo in Color.clear.onAppear { model.formHeight = geo.size.height }
                .onChange(of: geo.size.height) { _, h in model.formHeight = h } })
        .onDrop(of: [.fileURL], isTargeted: $dropping) { providers in
            for provider in providers {
                _ = provider.loadObject(ofClass: URL.self) { url, _ in
                    guard let url else { return }
                    DispatchQueue.main.async { model.attach([url]) }
                }
            }
            return true
        }
        .onAppear { focused = .title }
    }

    /// A caption over the control it names (.newcard-field, .newcard-caption).
    private func field(_ caption: String, @ViewBuilder _ control: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(caption.uppercased())
                .font(Design.ui(Design.fs2xs, .semibold))
                .tracking(Design.fs2xs * 0.07)
                .foregroundStyle(Design.textFaint)
                .fixedSize()
            control()
        }
    }

    /// The keys' ring round a field (:focus-visible): 2 pt of the strong
    /// accent, 2 pt clear of the field.
    private func ring(_ field: Field, _ shape: some InsettableShape) -> some View {
        shape.inset(by: -3).stroke(accent.strong, lineWidth: 2).opacity(focused == field ? 1 : 0).allowsHitTesting(false)
    }
}

extension BoardModel {
    var accentColor: Color { Accent(preset: snapshot?.accent).color }
}

/// A field as one of the form's capsules (.newcard-title in the window).
private struct FieldCapsule: ViewModifier {
    let material: FormMaterial
    var plain = true

    func body(content: Content) -> some View {
        content
            .textFieldStyle(.plain)
            .font(Design.ui(Design.fsSm))
            .padding(.horizontal, 14)
            .frame(height: FormMaterial.controlHeight)
            .background(Capsule().fill(Color(nsColor: material.field)))
            .overlay(Capsule().strokeBorder(material.opaque ? Design.borderStrong : Design.glassControlEdge,
                                            lineWidth: material.opaque ? 1 : 0.5))
    }
}

/// A capsule holding its choices, the chosen one lit (.newcard-seg).
private struct Segments: View {
    let values: [String]
    @Binding var chosen: String
    let material: FormMaterial
    let label: (String) -> String
    let dot: (String) -> String?
    @Environment(\.accent) private var accent

    var body: some View {
        HStack(spacing: 2) {
            ForEach(values, id: \.self) { value in
                Button { chosen = value } label: {
                    HStack(spacing: 6) {
                        if let zone = dot(value) {
                            RoundedRectangle(cornerRadius: 2).fill(zoneDot(zone, accent)).frame(width: 6, height: 6)
                        }
                        Text(label(value)).font(Design.ui(Design.fsSm, value == chosen ? .semibold : .regular)).fixedSize()
                            .foregroundStyle(value == chosen ? Design.text : Design.textMuted)
                    }
                    .padding(.horizontal, 11)
                    .frame(height: FormMaterial.optionHeight)
                    .background(Capsule().fill(value == chosen ? Design.glassControlHover : .clear)
                        .shadow(color: value == chosen ? Design.shadow : .clear, radius: 1, y: 1))
                    .contentShape(Capsule())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(value == chosen ? .isSelected : [])
            }
        }
        .padding(3)
        .background(Capsule().fill(Color(nsColor: material.field)))
        .overlay(Capsule().strokeBorder(material.opaque ? Design.borderStrong : Design.glassControlEdge, lineWidth: material.opaque ? 1 : 0.5))
    }
}

// --- the docs tab --------------------------------------------------------------------------------

private struct DocsView: View {
    @Bindable var model: BoardModel

    var body: some View {
        HStack(alignment: .top, spacing: Design.gapLg) {
            DocsList(model: model)
                .frame(width: 280)
                .frame(maxHeight: .infinity, alignment: .top)
                .modifier(DocsIsland())
            DocsReader(model: model)
                .padding(Design.gapLg)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                .modifier(DocsIsland())
        }
        .padding(EdgeInsets(top: 0, leading: BoardLayout.headLeading, bottom: BoardLayout.islandBottom + Design.gapLg,
                            trailing: BoardLayout.headTrailing))
    }
}

private struct DocsIsland: ViewModifier {
    func body(content: Content) -> some View {
        content
            .background(RoundedRectangle(cornerRadius: Design.radiusLg).fill(Design.surface).shadow(color: islandShadow, radius: 6, y: 3))
            .overlay(RoundedRectangle(cornerRadius: Design.radiusLg).strokeBorder(Design.border, lineWidth: 0.5))
    }
}

private struct DocsList: View {
    @Bindable var model: BoardModel
    @Environment(\.accent) private var accent

    var body: some View {
        let t = model.strings
        let sort = model.docsSort
        VStack(alignment: .leading, spacing: Design.gap) {
            TextField(t["docs_filter"], text: $model.docsFilter)
                .textFieldStyle(.plain)
                .font(Design.ui(Design.fsSm))
                .padding(.horizontal, 12)
                .frame(height: 28)
                .background(Capsule().fill(Design.bg))
                .overlay(Capsule().strokeBorder(Design.border, lineWidth: 1))
                .accessibilityLabel(t["docs_filter"])
            HStack(spacing: Design.gap) {
                HStack(spacing: 2) {
                    ForEach([DocsSort.By.task, .date], id: \.self) { by in
                        Button(t[by == .task ? "docs_by_task" : "docs_by_date"]) { model.setSort(DocsSort(by: by, newestFirst: sort.newestFirst)) }
                            .buttonStyle(TabStyle(on: sort.by == by))
                    }
                }
                .accessibilityLabel(t["docs_sort"])
                Spacer(minLength: 0)
                Button(t[sort.newestFirst ? "docs_newest" : "docs_oldest"]) {
                    model.setSort(DocsSort(by: sort.by, newestFirst: !sort.newestFirst))
                }
                .buttonStyle(CapsuleButtonStyle())
                .help(t[sort.newestFirst ? "docs_newest_hint" : "docs_oldest_hint"])
            }
            ScrollView {
                VStack(alignment: .leading, spacing: 2) {
                    if !model.docsError.isEmpty {
                        Text(model.docsError).font(Design.ui(Design.fsXs)).foregroundStyle(Design.danger).textSelection(.enabled)
                    } else if model.docs == nil {
                        Text(t["doc_opening"]).font(Design.ui(Design.fsXs)).foregroundStyle(Design.textMuted)
                    } else if model.docs?.isEmpty == true {
                        Text(t["docs_empty"]).font(Design.ui(Design.fsXs)).foregroundStyle(Design.textMuted)
                    } else {
                        let groups = model.docGroupsShown
                        let headed = sort.by == .task && groups.contains { $0.card != nil }
                        ForEach(Array(groups.enumerated()), id: \.offset) { _, group in
                            if headed {
                                HStack(spacing: 6) {
                                    if let card = group.card {
                                        NumberChip(id: card.id, none: "")
                                        Text(card.displayTitle).lineLimit(1)
                                    } else {
                                        Text(t["docs_no_task"])
                                    }
                                    Spacer(minLength: 4)
                                    Text("\(group.items.count)").font(Design.mono(Design.fs2xs)).foregroundStyle(Design.textFaint)
                                }
                                .font(Design.ui(Design.fs2xs, .semibold))
                                .foregroundStyle(Design.textMuted)
                                .padding(.horizontal, 6)
                                .padding(.top, Design.gap)
                            }
                            ForEach(group.items, id: \.path) { doc in
                                let on = doc.path == model.selectedDoc
                                Button { model.openDoc(doc.path) } label: {
                                    HStack(spacing: 6) {
                                        Text(doc.displayTitle).lineLimit(1).truncationMode(.middle)
                                        Spacer(minLength: 4)
                                        Text(shortDate(doc.created)).font(Design.mono(Design.fs2xs)).foregroundStyle(Design.textFaint)
                                    }
                                    .font(Design.ui(Design.fsSm, on ? .semibold : .regular))
                                    .foregroundStyle(on ? accent.color : Design.text)
                                    .padding(.horizontal, 6)
                                    .frame(height: 26)
                                    .contentShape(Rectangle())
                                }
                                .buttonStyle(HoverButtonStyle(fill: on ? accent.soft : .clear))
                            }
                        }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(OverlayScrollers())
            }
        }
        .padding(Design.gap)
    }
}

private struct DocsReader: View {
    @Bindable var model: BoardModel

    var body: some View {
        let t = model.strings
        if let path = model.selectedDoc {
            let doc = model.selectedDocEntry
            VStack(alignment: .leading, spacing: Design.gap) {
                let linking = cardsLinkingTo(doc, cards: model.cards, docs: model.docs)
                if !linking.isEmpty {
                    Flow(spacing: 6) {
                        SectionLabel(text: t["doc_cards"]).padding(.trailing, 4)
                        ForEach(linking, id: \.path) { card in
                            Button { model.openCard(card.path ?? "") } label: {
                                HStack(spacing: 6) {
                                    if let id = card.id { Text(id).font(Design.mono(Design.fs2xs)).foregroundStyle(Design.textMuted) }
                                    Text(card.displayTitle)
                                }
                            }
                            .buttonStyle(ChipButtonStyle())
                        }
                    }
                }
                HStack(spacing: Design.gap) {
                    Text(path).font(Design.mono(Design.fs2xs)).foregroundStyle(Design.textFaint).lineLimit(1).truncationMode(.middle)
                        .textSelection(.enabled)
                    Button(t["docs_reveal"]) { revealInFinder(path) }.buttonStyle(CapsuleButtonStyle())
                }
                switch model.docBody {
                case .text(let text)?:
                    ZStack(alignment: .topTrailing) {
                        MarkdownScroll(text: model.renderedDoc(text), find: model.find, maxWidth: 700,
                                       onLink: { NSWorkspace.shared.open($0) }, found: { model.found($0) })
                            .padding(.top, model.find.open ? 46 : 0)
                        if model.find.open { DocsFindBar(model: model) }
                    }
                case .failed(let why)?:
                    Text("\(t["doc_open_failed"]): \(why)").font(Design.ui(Design.fsSm)).foregroundStyle(Design.danger)
                    Spacer()
                default:
                    Text(t["doc_opening"]).font(Design.ui(Design.fsXs)).foregroundStyle(Design.textMuted)
                    Spacer()
                }
            }
        } else {
            Text(t["pick_doc"]).font(Design.ui(Design.fsSm)).foregroundStyle(Design.textMuted)
        }
    }
}

/// The find bar over a document (.find-bar): a frosted pill at its top right.
private struct DocsFindBar: View {
    @Bindable var model: BoardModel
    @FocusState private var focused: Bool

    var body: some View {
        let t = model.strings
        let shape = RoundedRectangle(cornerRadius: 12)
        HStack(spacing: 6) {
            TextField(t["find_placeholder"], text: Binding(get: { model.find.query }, set: {
                model.find.query = $0
                model.find.current = 0
            }))
            .textFieldStyle(.plain)
            .font(Design.ui(Design.fsSm))
            .frame(width: 140)
            .focused($focused)
            .onSubmit { model.stepFind(1) }
            .accessibilityLabel(t["find_label"])
            Text(FindMatches.count(total: model.findTotal, current: model.find.current, query: model.find.query, t))
                .font(Design.mono(11.5)).foregroundStyle(Design.textMuted).frame(minWidth: 34)
            Group {
                Button { model.stepFind(-1) } label: { Text("↑") }.help(t["find_prev"])
                Button { model.stepFind(1) } label: { Text("↓") }.help(t["find_next"])
                Button { model.find.open = false } label: { Text("×") }.help(t["find_close"])
            }
            .buttonStyle(RoundIconButtonStyle())
        }
        .padding(.leading, 12)
        .padding(.trailing, 6)
        .frame(height: 38)
        .background(.ultraThinMaterial, in: shape)
        .background(Design.surfaceOnGlass, in: shape)
        .overlay(shape.strokeBorder(Design.glassControlEdge, lineWidth: 0.5))
        .onAppear { focused = true }
    }
}
