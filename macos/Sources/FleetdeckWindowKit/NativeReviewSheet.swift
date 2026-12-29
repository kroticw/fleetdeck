import AppKit
import FleetdeckCore
import SwiftUI

// A card's review drawn natively over the board, in place of the board page's
// #review-panel (web/js/review.js), behind the C interface of
// cmd/fleetdeck-window/nativereview_darwin.h. Go calls every entry point on the
// main thread; the frame gives the sheet the session sheet's place and scrim
// (Frame.swift), and the window keeps one sheet open at a time. Calls to the
// window go out as a page's do, through fleetdeckSurfaceMessage: fleetdeckOpen
// for the way back to the card and the orchestrator, fleetdeckSheet "close"
// for ✕ and a press on the scrim.
//
// What the review decides -- the rows, where comments are traced, the picks,
// what a failed write leaves -- is FleetdeckCore/Review.swift (ReviewState,
// ReviewLayout); this file draws it and makes the requests. The card's session
// is docked beside the diff, always open, as the page's review did.

nonisolated(unsafe) private var liveReviewSheets: Int32 = 0

@MainActor @Observable
final class ReviewSheetModel {
    /// Where an open form is: under a line's row, or under a comment.
    enum FormKey: Hashable {
        case line(ReviewLineTarget)
        case edit(String)
        case reply(String)
    }

    struct Form: Equatable {
        /// The range a line's form comments on; nil for an edit or a reply.
        var range: ReviewRange?
        var text: String
        /// Opened by a drag: its range is marked while it is open.
        var picked = false
        /// Bumped to put the keys in it again.
        var focus = 0
    }

    let name: String
    /// The card reviewed, and the tab its way back opens on ("" the card's own).
    let card: String
    let backTab: String
    private(set) var state = ReviewState()
    private(set) var layout: ReviewLayout?
    private(set) var snapshot: Snapshot?
    private(set) var fontSize: Int
    var forms: [FormKey: Form] = [:]
    /// What failed writes and forms whose place went left, read-only.
    private(set) var unsent: [String] = []
    /// Gaps a read is in flight for, by path and first line.
    private(set) var expanding: Set<String> = []

    // The author's session, always open (carddock.js with expand).
    let dockRequests = RequestModel()
    private(set) var terminal: LiveTerminal?
    private(set) var resuming = false
    private(set) var resumeError = ""
    private(set) var requestingCrossReview = false
    private(set) var crossReviewError = ""

    @ObservationIgnored private(set) var endpoints: PanelEndpoints?
    @ObservationIgnored private var client: PanelClient?
    @ObservationIgnored private let feed = SnapshotFeed()
    @ObservationIgnored let caller: SurfaceCaller
    @ObservationIgnored private var fontWriter: TerminalFontWriter?
    @ObservationIgnored private var themeChoice: String
    @ObservationIgnored private let tasks = PanelTasks()
    @ObservationIgnored private var loadToken = 0
    @ObservationIgnored private var attachedShort = ""
    @ObservationIgnored private weak var opened: LiveTerminal?
    @ObservationIgnored private let defaults = UserDefaults.standard
    /// The form holding the keys, which takes Cmd+Enter and Esc.
    @ObservationIgnored var focusedForm: FormKey?
    /// Where each drawn line's row is in the list, for a drag over them.
    @ObservationIgnored var rowFrames: [ReviewLineTarget: CGRect] = [:]
    /// What is drawn now, for the tests: lines and comments on screen.
    @ObservationIgnored var drawnLines = Set<ReviewLineTarget>()
    @ObservationIgnored var drawnComments = Set<String>()

    init(name: String, card: String, backTab: String, theme: String) {
        self.name = name
        self.card = card
        self.backTab = backTab
        themeChoice = theme
        caller = SurfaceCaller(name: name)
        fontSize = ReviewFont.stored(UserDefaults.standard.object(forKey: ReviewFont.key))
        liveReviewSheets += 1
    }

    deinit { liveReviewSheets -= 1 }

    var strings: Strings { Strings(language: snapshot?.language) }
    var review: Review? { state.review }
    /// The card's session, docked beside the diff.
    var author: String? {
        guard let session = boardCard?.session, !session.isEmpty else { return nil }
        return session
    }
    var boardCard: Card? { snapshot?.cards.first { $0.path == card } }
    var authorState: AuthorState? { author.map { AuthorState.of($0, in: snapshot) } }

    func requestCrossReview(_ provider: String) {
        guard let client, let card = boardCard, !requestingCrossReview else { return }
        let snap = snapshot
        requestingCrossReview = true
        crossReviewError = ""
        tasks.run { [weak self] in
            defer { self?.requestingCrossReview = false }
            do throws(Refusal) {
                try await CrossReview.run(client: client, card: card, snapshot: snap, provider: provider)
            } catch {
                self?.crossReviewError = error.text
            }
        }
    }

    // --- reading ---------------------------------------------------------------------------

    func load(_ page: String) {
        stop()
        endpoints = PanelEndpoints(page: page)
        caller.origin = endpoints?.origin
        guard let endpoints else { return }
        client = PanelClient(endpoints: endpoints)
        fontWriter = TerminalFontWriter(endpoints: endpoints)
        feed.start(endpoints.snapshot, apply: { [weak self] in self?.apply($0) }, lost: {})
        reload()
    }

    func stop() {
        feed.stop()
        fontWriter?.cancel()
        tasks.cancelAll()
        stopTerminal()
    }

    func apply(_ snap: Snapshot) {
        let prevDone = completedReviewers(in: snapshot)
        if snap != snapshot { snapshot = snap }
        if completedReviewers(in: snap) > prevDone { reload() }
        if let terminal {
            terminal.strings = strings
            if terminal.cards != snap.cards { terminal.cards = snap.cards }
            terminal.configuredFontSize = snap.terminalFontSize
            recolour()
        }
        refreshDock()
    }

    /// Reads the review again: after every write, as the page did. Only the
    /// last read asked for is taken.
    func reload() {
        guard let client else { return }
        loadToken += 1
        let token = loadToken
        let card = self.card
        tasks.run { [weak self] in
            let result: Result<Review, Refusal>
            do throws(Refusal) { result = .success(try await client.review(card: card)) } catch { result = .failure(error) }
            guard let self, !Task.isCancelled, token == loadToken else { return }
            switch result {
            case .success(let review): loaded(review)
            case .failure(let refusal): state.loadFailed(refusal, strings: strings)
            }
        }
    }

    private func completedReviewers(in snap: Snapshot?) -> Int {
        guard let id = snap?.cards.first(where: { $0.path == card })?.id else { return 0 }
        return (snap?.teams[id]?.jobs ?? []).filter { $0.effectiveRole == "reviewer" && $0.state == "completed" }.count
    }

    func loaded(_ review: Review) {
        state.loaded(review)
        relayout()
    }

    /// The rows again, and every form put back where it belongs: one whose
    /// place is gone keeps its words on the page, as a failed write's do.
    private func relayout() {
        guard let next = state.layout() else { return }
        layout = next
        for (key, form) in forms where !Self.places(key, in: next) {
            forms[key] = nil
            if form.picked { state.unpick() }
            if !form.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { unsent.insert(form.text, at: 0) }
        }
        switch state.reopen(in: next) {
        case let .line(at, range, text)?: forms[.line(at)] = Form(range: range, text: text)
        case let .edit(id, text)?: forms[.edit(id)] = Form(text: text)
        case let .reply(id, text)?: forms[.reply(id)] = Form(text: text)
        case let .unsent(text)?: unsent.insert(text, at: 0)
        case nil: break
        }
    }

    private static func places(_ key: FormKey, in layout: ReviewLayout) -> Bool {
        switch key {
        case .line(let target): layout.shows(target)
        case .edit(let id), .reply(let id): layout.shows(comment: id)
        }
    }

    // --- the forms ---------------------------------------------------------------------------

    /// A form under key, or the one open there given the keys again.
    func openForm(_ key: FormKey, range: ReviewRange? = nil, text: String = "", picked: Bool = false) {
        if forms[key] != nil {
            forms[key]?.focus += 1
            if picked { state.unpick() }
            return
        }
        forms[key] = Form(range: range, text: text, picked: picked)
    }

    /// Cancel and Esc: the form goes, and writes nothing.
    func closeForm(_ key: FormKey) {
        guard let form = forms.removeValue(forKey: key) else { return }
        if form.picked { state.unpick() }
        if focusedForm == key { focusedForm = nil }
    }

    /// Add, save or reply: the form goes, and a failed write brings it back.
    func submit(_ key: FormKey) {
        guard let form = forms[key] else { return }
        let words = form.text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !words.isEmpty, let review else { return }
        closeForm(key)
        switch key {
        case .line:
            guard let range = form.range else { return }
            write(.line(range, text: words)) { (client, card, rev) throws(Refusal) in
                _ = try await client.addComment(card: card, rev: rev, range: range, body: words)
            }
        case .edit(let id):
            write(.edit(id: id, text: words)) { (client, card, rev) throws(Refusal) in
                _ = try await client.editComment(card: card, rev: rev, id: id, body: words)
            }
        case .reply(let id):
            guard let comment = review.comments.first(where: { $0.id == id }) else { return }
            write(.reply(id: id, text: words)) { (client, card, rev) throws(Refusal) in
                _ = try await client.addComment(card: card, rev: rev, range: comment.anchor.range, body: words, replyTo: id)
            }
        }
    }

    func delete(_ id: String) {
        write(nil) { (client, card, rev) throws(Refusal) in _ = try await client.deleteComment(card: card, id: id, rev: rev) }
    }

    func resolve(_ id: String, _ resolved: Bool) {
        write(nil) { (client, card, rev) throws(Refusal) in _ = try await client.resolve(card: card, rev: rev, id: id, resolved: resolved) }
    }

    /// One write at the revision on screen, then the review read again. A
    /// stale revision is refused like any write: what was typed comes back.
    private func write(_ keeping: ReviewUnsent?, _ call: @escaping (PanelClient, String, Int) async throws(Refusal) -> Void) {
        guard let client, let rev = review?.rev else { return }
        let card = self.card
        tasks.run { [weak self] in
            var failure: Refusal?
            do throws(Refusal) { try await call(client, card, rev) } catch { failure = error }
            guard let self, !Task.isCancelled else { return }
            if let failure { state.writeFailed(failure, keeping: keeping, strings: strings) } else { state.wrote() }
            reload()
        }
    }

    // --- picking lines -------------------------------------------------------------------------

    /// The "+" pressed: a drag may start here.
    func pressed(_ target: ReviewLineTarget) { state.pressed(target) }

    /// The pointer, in the list's space, while the "+" is held: the row under it.
    func dragged(to point: CGPoint, from target: ReviewLineTarget) {
        guard let over = rowFrames.first(where: { $0.key.sameFile(as: target) && $0.value.minY <= point.y && point.y < $0.value.maxY })?.key
        else { return }
        state.moved(over: over, buttonHeld: true)
    }

    /// The "+" let go: a drag over lines opens the range's form under its last
    /// line; a press and release on one line is a click, shift extending it.
    func released(_ target: ReviewLineTarget, shift: Bool) {
        if let range = state.released() {
            let last = ReviewLineTarget(commit: range.commit, path: range.path, side: range.side, n: range.end)
            openForm(.line(last), range: range, picked: true)
            return
        }
        openForm(.line(target), range: state.click(target, shift: shift))
    }

    func marked(_ target: ReviewLineTarget) -> Bool { state.marked(target) }

    // --- the rest of the head and the body -------------------------------------------------------

    func send() {
        guard let client, let rev = review?.rev, state.beginSend() else { return }
        let card = self.card
        tasks.run { [weak self] in
            let result: Result<ReviewRoundAnswer, Refusal>
            do throws(Refusal) { result = .success(try await client.send(card: card, rev: rev)) } catch { result = .failure(error) }
            guard let self, !Task.isCancelled else { return }
            state.sent(result, strings: strings)
            reload()
        }
    }

    func notify(_ n: Int, lang: String? = nil) {
        guard let client, let rev = review?.rev, state.beginNotify(n) else { return }
        let card = self.card
        tasks.run { [weak self] in
            let result: Result<ReviewRoundAnswer, Refusal>
            do throws(Refusal) { result = .success(try await client.notify(card: card, rev: rev, round: n, lang: lang)) } catch { result = .failure(error) }
            guard let self, !Task.isCancelled else { return }
            state.notified(n, result, strings: strings)
            reload()
        }
    }

    func expand(_ gap: ReviewGap, _ offer: ReviewExpandOffer) {
        guard let client, let head = review?.head else { return }
        let key = "\(gap.path):\(gap.from)"
        guard expanding.insert(key).inserted else { return }
        let card = self.card
        tasks.run { [weak self] in
            let result: Result<ReviewLines, Refusal>
            do throws(Refusal) {
                result = .success(try await client.reviewLines(card: card, commit: head, path: gap.path, from: offer.from, to: offer.to))
            } catch {
                result = .failure(error)
            }
            guard let self, !Task.isCancelled else { return }
            expanding.remove(key)
            switch result {
            case .success(let lines): state.expanded(path: gap.path, head: head, lines)
            case .failure(let refusal): state.expandFailed(refusal, strings: strings)
            }
            relayout()
        }
    }

    func isExpanding(_ gap: ReviewGap) -> Bool { expanding.contains("\(gap.path):\(gap.from)") }

    func stepFont(_ step: Int) {
        fontSize = ReviewFont.next(from: fontSize, step: step)
        if let size = ReviewFont.remembered(fontSize) {
            defaults.set(size, forKey: ReviewFont.key)
        } else {
            defaults.removeObject(forKey: ReviewFont.key)
        }
    }

    // --- the author's session -----------------------------------------------------------------

    /// A terminal while the author is live, attached again only when the author changes.
    func refreshDock() {
        guard let author, let state = authorState, CardDock.hasTerminal(state) else {
            stopTerminal()
            return
        }
        dockRequests.strings = strings
        guard attachedShort != author else { return }
        stopTerminal()
        guard let endpoints else { return }
        attachedShort = author
        dockRequests.bind(author, endpoints, strings)
        dockRequests.configure(snapshot)
        let made = LiveTerminal(endpoints: endpoints, short: author, reconnect: false, fontKey: dockFontKey,
                                strings: strings, palette: TerminalPalette(themeChoice: themeChoice, snapshot: snapshot))
        made.openCard = { [weak self] path in self?.call("fleetdeckOpen", ["kind": "card", "path": path]) }
        made.onFontStep = { [weak self] value in self?.fontWriter?.write(value) }
        if let snapshot {
            made.cards = snapshot.cards
            made.configuredFontSize = snapshot.terminalFontSize
        }
        dockRequests.observe(made)
        terminal = made
    }

    func placed(_ view: LiveTerminal) {
        guard view === terminal, opened !== view else { return }
        opened = view
        view.open()
    }

    private func stopTerminal() {
        dockRequests.reset()
        attachedShort = ""
        guard let terminal else { return }
        if let window = terminal.window, let responder = window.firstResponder as? NSView, responder.isDescendant(of: terminal) {
            window.makeFirstResponder(nil)
        }
        terminal.stop()
        terminal.removeFromSuperview()
        self.terminal = nil
    }

    func resume() {
        guard !resuming, let client, let short = author else { return }
        resuming = true
        resumeError = ""
        tasks.run { [weak self] in
            var failed = ""
            do throws(Refusal) { try await client.resume(short: short) } catch { failed = error.text }
            guard let self, !Task.isCancelled else { return }
            resuming = false
            resumeError = failed
        }
    }

    func setTheme(_ choice: String) {
        themeChoice = choice
        recolour()
    }

    private func recolour() {
        let next = TerminalPalette(themeChoice: themeChoice, snapshot: snapshot)
        if terminal?.palette != next { terminal?.palette = next }
    }

    // --- the window ---------------------------------------------------------------------------

    func call(_ binding: String, _ args: Any) { caller.call(binding, args) }
    func close() { call("fleetdeckSheet", "close") }
    func toOrchestrator() { call("fleetdeckOpen", ["kind": "orchestrator"]) }

    /// Back to the card, on the tab the review was opened from.
    func back() {
        var args: [String: Any] = ["kind": "card", "path": card]
        if !backTab.isEmpty { args["doc"] = backTab }
        call("fleetdeckOpen", args)
    }
}

extension ReviewLineTarget {
    /// The same file and side: a drag never leaves them.
    func sameFile(as other: ReviewLineTarget) -> Bool {
        commit == other.commit && path == other.path && side == other.side
    }
}

// --- drawing ------------------------------------------------------------------------------------
//
// In the page's design (web/app.css, .review-*), with the shared tokens of
// Design.swift.

/// The list's space: where rows are, for a drag over them.
private let listSpace = "review-list"

private extension Design {
    /// --col: a column's tint, under a file's name.
    static let col = pair(0x14161c, 0xffffff, alpha: (0.035, 0.035))
}

/// The width of n characters of the mono type at size: what the page's ch is.
private func ch(_ n: Double, _ size: Int) -> CGFloat { CGFloat(n * 0.6 * Double(size)) }

struct ReviewSheetRoot: View {
    let model: ReviewSheetModel

    var body: some View {
        let t = model.strings
        VStack(alignment: .leading, spacing: Design.gap) {
            ReviewHead(model: model)
            if !model.crossReviewError.isEmpty {
                Text(model.crossReviewError).font(Design.ui(Design.fsSm)).foregroundStyle(Design.danger)
            }
            if !model.state.notice.isEmpty {
                Text(model.state.notice).font(Design.ui(Design.fsSm)).foregroundStyle(Design.textMuted)
                    .textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            }
            GeometryReader { geo in
                let place = CardDock.effective(CardDock.read(UserDefaults.standard).place, width: Double(geo.size.width))
                let prefs = CardDock.read(UserDefaults.standard)
                if model.author == nil {
                    ReviewBody(model: model)
                } else if place == .right {
                    HStack(spacing: Design.gap) {
                        ReviewBody(model: model)
                        ReviewDock(model: model).frame(width: geo.size.width * CGFloat(prefs.width) / 100)
                    }
                } else {
                    VStack(spacing: Design.gap) {
                        ReviewBody(model: model)
                        ReviewDock(model: model).frame(height: geo.size.height * CGFloat(prefs.height) / 100)
                    }
                }
            }
        }
        .padding(Design.gapLg)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(Design.surfaceRaised)
        .foregroundStyle(Design.text)
        .environment(\.accent, Accent(preset: model.snapshot?.accent))
        .accessibilityLabel(t["review_title"])
    }
}

/// The head (.review-header): the way back, the title taking the room, the
/// code's size, the send and the close.
private struct ReviewHead: View {
    let model: ReviewSheetModel

    var body: some View {
        let t = model.strings
        let font = ReviewFont.controls(model.fontSize)
        let help = ReviewFont.help(t)
        HStack(spacing: Design.gap) {
            Button("← \(t["review_back"])") { model.back() }
                .buttonStyle(CapsuleButtonStyle(height: Design.button))
            Text(t["review_title"]).font(Design.ui(Design.fsMd, .bold)).lineLimit(1)
                .frame(maxWidth: .infinity, alignment: .leading)
            crossReviewControl(t)
            HStack(spacing: 2) {
                Button("A−") { model.stepFont(-1) }.disabled(!font.smaller).help(help.smaller).accessibilityLabel(help.smaller)
                Button(font.label) { model.stepFont(0) }.disabled(!font.reset).help(help.reset).accessibilityLabel(help.reset)
                Button("A+") { model.stepFont(1) }.disabled(!font.bigger).help(help.bigger).accessibilityLabel(help.bigger)
            }
            .buttonStyle(CapsuleButtonStyle())
            Button(t["review_send"]) { model.send() }
                .buttonStyle(CapsuleButtonStyle(height: Design.button, primary: true))
                .disabled(!model.state.canSend)
            HeadButton(glyph: "✕", words: t["review_close"]) { model.close() }
        }
    }

    @ViewBuilder private func crossReviewControl(_ t: Strings) -> some View {
        if let card = model.boardCard, let snap = model.snapshot, CrossReview.canRun(on: card, in: snap) {
            let jobs = (snap.teams[card.id ?? ""]?.jobs ?? []).filter { $0.effectiveRole == "reviewer" }
            if let running = jobs.last(where: { ["starting", "running"].contains($0.state) }) {
                HStack(spacing: 6) {
                    ProgressView().controlSize(.small)
                    Text("\(t["cross_review_running"]) \(running.displayHandle)").font(Design.ui(Design.fsXs, .medium))
                }
                .padding(.horizontal, 10).frame(height: 28)
                .background(Capsule().fill(Design.neutralSoft))
            } else {
                CrossReviewMenu(title: t["team_request_review"],
                                choices: CrossReview.choices(for: card, in: snap),
                                strings: t, busy: model.requestingCrossReview,
                                pick: { model.requestCrossReview($0) })
            }
        }
    }
}

/// The diff and everything above it, in one scroller whose rows are made only
/// as they come into sight: a long diff is tens of thousands of rows.
private struct ReviewBody: View {
    let model: ReviewSheetModel

    var body: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0, pinnedViews: [.sectionHeaders]) {
                if let review = model.review, let layout = model.layout {
                    Overview(model: model, review: review, layout: layout)
                    ForEach(layout.files.indices, id: \.self) { index in
                        FileSection(model: model, file: layout.files[index])
                    }
                }
            }
            .coordinateSpace(.named(listSpace))
            .padding(.trailing, Design.gap)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }
}

/// What the review says above the diff: words a failed write left, the base,
/// the rounds, the uncommitted files, an empty branch, comments with no line.
private struct Overview: View {
    let model: ReviewSheetModel
    let review: Review
    let layout: ReviewLayout

    var body: some View {
        let t = model.strings
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(model.unsent.enumerated()), id: \.offset) { _, text in
                VStack(alignment: .leading, spacing: 4) {
                    Text(t["review_unsent_text"]).font(Design.ui(Design.fsSm)).foregroundStyle(Design.textMuted)
                    Text(text).font(Design.ui(Design.fsSm)).textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(Design.gapSm)
                        .background(RoundedRectangle(cornerRadius: Design.radiusSm).fill(Design.surface))
                        .overlay(RoundedRectangle(cornerRadius: Design.radiusSm).strokeBorder(Design.borderStrong, lineWidth: 1))
                }
                .padding(.bottom, Design.gapLg)
            }
            Text(review.baseLine(t)).font(Design.mono(11.5)).foregroundStyle(Design.textFaint).textSelection(.enabled)
                .padding(.bottom, 10)
            let rounds = review.roundRows(notifying: model.state.notifying, strings: t)
            if !rounds.isEmpty {
                VStack(alignment: .leading, spacing: Design.gapSm) {
                    ForEach(rounds, id: \.n) { row in
                        VStack(alignment: .leading, spacing: Design.gapSm) {
                            Text(row.title)
                                .fixedSize(horizontal: false, vertical: true)
                            if let summary = row.summary {
                                Text(verbatim: summary)
                                    .fixedSize(horizontal: false, vertical: true)
                                    .textSelection(.enabled)
                            }
                            if let delivery = row.delivery { Text(delivery).foregroundStyle(Design.textMuted) }
                            if let unanswered = row.unanswered { Text(unanswered).foregroundStyle(Design.textMuted) }
                            if let label = row.forwardLabel {
                                Button(label) { model.notify(row.n, lang: t.russian ? "ru" : "en") }
                                    .buttonStyle(CapsuleButtonStyle(height: 32))
                                    .help(t["cross_review_forward_help"])
                                    .disabled(!row.notifyEnabled)
                            } else if row.offersNotify {
                                Button(t["review_notify_again"]) { model.notify(row.n) }
                                    .buttonStyle(CapsuleButtonStyle()).disabled(!row.notifyEnabled)
                            }
                        }
                    }
                }
                .font(Design.ui(Design.fsSm))
                .padding(.bottom, Design.gapLg)
            }
            if !review.uncommitted.isEmpty {
                VStack(alignment: .leading, spacing: 0) {
                    Text(t["review_commit_hint"]).foregroundStyle(Design.attn).padding(.bottom, Design.gapSm)
                        .fixedSize(horizontal: false, vertical: true)
                    Text(t["review_uncommitted"]).foregroundStyle(Design.textMuted).padding(.bottom, 4)
                    ForEach(review.uncommitted, id: \.self) { path in
                        Text(path).font(Design.mono(Design.fsSm)).textSelection(.enabled)
                    }
                }
                .font(Design.ui(Design.fsSm))
                .padding(.bottom, Design.gap)
            }
            if review.hasNoCommits {
                Text(t["review_no_commits"]).font(Design.ui(Design.fsSm)).foregroundStyle(Design.textMuted)
                    .padding(.bottom, Design.gap)
            }
            if !layout.detached.isEmpty {
                VStack(alignment: .leading, spacing: 0) {
                    Text(t["review_detached"]).font(Design.ui(Design.fsSm)).foregroundStyle(Design.textMuted).padding(.bottom, 4)
                    ForEach(layout.detached, id: \.id) { comment in
                        Text(comment.position.place).font(Design.mono(Design.fsSm)).textSelection(.enabled)
                            .padding(.top, Design.gapSm)
                        CommentThread(model: model, comment: comment)
                    }
                }
                .padding(.bottom, Design.gapLg)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// One file (.review-file): its name pinned over its rows while they scroll,
/// on the code's ground in a rounded box.
private struct FileSection: View {
    let model: ReviewSheetModel
    let file: ReviewFileView

    var body: some View {
        let t = model.strings
        Section {
            if file.file.binary { FileNote(text: t["review_binary"]) }
            if file.file.truncated { FileNote(text: t["review_truncated"]) }
            ForEach(file.items.indices, id: \.self) { index in
                ItemRows(model: model, item: file.items[index]).modifier(FileSides())
            }
            UnevenRoundedRectangle(bottomLeadingRadius: Design.radiusLg, bottomTrailingRadius: Design.radiusLg)
                .fill(Design.codeBg)
                .overlay(UnevenRoundedRectangle(bottomLeadingRadius: Design.radiusLg, bottomTrailingRadius: Design.radiusLg)
                    .strokeBorder(Design.border, lineWidth: 1).padding(.top, -1).clipped())
                .frame(height: Design.radiusLg)
                .padding(.bottom, Design.gapLg)
        } header: {
            let shape = UnevenRoundedRectangle(topLeadingRadius: Design.radiusLg, topTrailingRadius: Design.radiusLg)
            Text(file.name)
                .font(Design.mono(12, .semibold))
                .textSelection(.enabled)
                .padding(.horizontal, 12)
                .padding(.vertical, 8)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(shape.fill(Design.col))
                .background(shape.fill(Design.surfaceRaised))
                .overlay(shape.strokeBorder(Design.border, lineWidth: 1))
        }
    }
}

/// A file's sides: its ground and the rim's two edges, row by row.
private struct FileSides: ViewModifier {
    func body(content: Content) -> some View {
        content
            .background(Design.codeBg)
            .overlay(alignment: .leading) { Rectangle().fill(Design.border).frame(width: 1) }
            .overlay(alignment: .trailing) { Rectangle().fill(Design.border).frame(width: 1) }
    }
}

private struct FileNote: View {
    let text: String

    var body: some View {
        Text(text).font(Design.ui(Design.fsSm)).foregroundStyle(Design.textMuted)
            .padding(.horizontal, Design.gap).padding(.vertical, Design.gap)
            .frame(maxWidth: .infinity, alignment: .leading)
            .modifier(FileSides())
    }
}

/// One item of a file: a line with its form and its comments, or a gap's controls.
private struct ItemRows: View {
    let model: ReviewSheetModel
    let item: ReviewItem

    var body: some View {
        switch item {
        case let .line(line, target, comments):
            VStack(alignment: .leading, spacing: 0) {
                LineRow(model: model, line: line, target: target)
                if model.forms[.line(target)] != nil {
                    CommentForm(model: model, key: .line(target), ok: model.strings["review_add"])
                }
                if !comments.isEmpty {
                    VStack(alignment: .leading, spacing: 0) {
                        ForEach(comments, id: \.id) { CommentThread(model: model, comment: $0) }
                    }
                    .padding(.top, 6)
                    .padding(.bottom, 8)
                    .padding(.leading, ch(8, model.fontSize) + 16)
                    .padding(.trailing, 12)
                }
            }
        case let .expand(gap):
            ExpandRow(model: model, gap: gap)
        }
    }
}

/// A line (.review-line): the old and new numbers, the "+" that comments on
/// it, the code; tinted by its kind, under the pointer and while picked.
private struct LineRow: View {
    let model: ReviewSheetModel
    let line: ReviewLine
    let target: ReviewLineTarget
    @State private var hover = false
    @Environment(\.accent) private var accent

    var body: some View {
        let size = model.fontSize
        let marked = model.marked(target)
        let number = { (n: Int) in
            Text(n == 0 ? "" : String(n)).foregroundStyle(Design.textFaint)
                .frame(width: ch(4, size), alignment: .trailing).padding(.trailing, Design.gapSm)
        }
        HStack(alignment: .top, spacing: 0) {
            number(line.old)
            number(line.new)
            AddMark(model: model, target: target, shown: hover || marked)
                .frame(width: ch(2.4, size))
            Text(line.text)
                .lineSpacing(CGFloat(size) * 0.45)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.trailing, Design.gap)
                .textSelection(.enabled)
        }
        .font(Design.mono(CGFloat(size)))
        .padding(.vertical, CGFloat(size) * 0.3)
        .background(line.kind == "+" ? Design.okSoft : line.kind == "-" ? Design.dangerSoft : Color.clear)
        .background(marked ? accent.mix(0.22) : hover ? accent.mix(0.10) : Color.clear)
        .contentShape(Rectangle())
        .onHover { hover = $0 }
        .onGeometryChange(for: CGRect.self) { $0.frame(in: .named(listSpace)) } action: { model.rowFrames[target] = $0 }
        .onAppear { model.drawnLines.insert(target) }
        .onDisappear {
            model.drawnLines.remove(target)
            model.rowFrames[target] = nil
        }
    }
}

/// The "+" of a line: a click comments on the line (with shift, on the range
/// from the last one clicked), a drag over lines on the range it covers.
private struct AddMark: View {
    let model: ReviewSheetModel
    let target: ReviewLineTarget
    let shown: Bool
    @State private var hover = false
    @Environment(\.accent) private var accent

    var body: some View {
        Text("+")
            .fontWeight(.bold)
            .foregroundStyle(accent.color)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(RoundedRectangle(cornerRadius: Design.radiusSm).fill(hover ? Design.surfaceHover : .clear))
            .contentShape(Rectangle())
            .opacity(shown || hover ? 1 : 0)
            .onHover { hover = $0 }
            .gesture(DragGesture(minimumDistance: 0, coordinateSpace: .named(listSpace))
                .onChanged { drag in
                    if drag.translation == .zero { model.pressed(target) } else { model.dragged(to: drag.location, from: target) }
                }
                .onEnded { _ in model.released(target, shift: NSEvent.modifierFlags.contains(.shift)) })
            .accessibilityLabel(model.strings["review_comment_line"])
            .accessibilityAddTraits(.isButton)
            .accessibilityAction { model.released(target, shift: false) }
    }
}

/// A gap's controls (.review-expand): ↓ and ↑ a step, or all of it.
private struct ExpandRow: View {
    let model: ReviewSheetModel
    let gap: ReviewGap
    @Environment(\.accent) private var accent

    var body: some View {
        let busy = model.isExpanding(gap)
        HStack(spacing: 0) {
            ForEach(Array(gap.offers.enumerated()), id: \.offset) { _, offer in
                Button { model.expand(gap, offer) } label: {
                    Text(offer.label(model.strings)).foregroundStyle(accent.color)
                        .padding(.horizontal, Design.gap)
                        .padding(.vertical, CGFloat(model.fontSize) * 0.3)
                }
                .buttonStyle(HoverButtonStyle(radius: 0))
                .disabled(busy)
                .opacity(busy ? 0.5 : 1)
            }
            Spacer(minLength: 0)
        }
        .font(Design.mono(CGFloat(model.fontSize)))
        .overlay(alignment: .top) { Rectangle().fill(Design.border).frame(height: 1) }
        .overlay(alignment: .bottom) { Rectangle().fill(Design.border).frame(height: 1) }
    }
}

/// A comment and the form open under it.
private struct CommentThread: View {
    let model: ReviewSheetModel
    let comment: ReviewComment

    var body: some View {
        let t = model.strings
        VStack(alignment: .leading, spacing: 0) {
            CommentBox(model: model, comment: comment)
            if model.forms[.edit(comment.id)] != nil {
                CommentForm(model: model, key: .edit(comment.id), ok: t["review_save"])
            }
            if model.forms[.reply(comment.id)] != nil {
                CommentForm(model: model, key: .reply(comment.id), ok: t["review_add"])
            }
        }
    }
}

/// One comment (.review-comment): its id, round, what happened to its code
/// and whether it is resolved; the code it was left on when that moved; the
/// words; the agent's answers; what can be done with it.
private struct CommentBox: View {
    let model: ReviewSheetModel
    let comment: ReviewComment

    var body: some View {
        let t = model.strings
        let replies = model.review?.replies(for: comment.id) ?? []
        let view = ReviewCommentView(comment, replies: replies, strings: t)
        let rim = comment.position.state == .inPlace ? Design.borderStrong : Design.attnEdge
        VStack(alignment: .leading, spacing: Design.gapSm) {
            HStack(alignment: .firstTextBaseline, spacing: Design.gapSm) {
                Text(view.id).font(Design.mono(13))
                Text(view.round)
                if !comment.author.isEmpty {
                    let attribution = comment.authorHandle.isEmpty ? comment.author : "\(comment.author) (\(comment.authorHandle))"
                    Badge(text: attribution, fill: Design.neutralSoft, foreground: Design.text)
                }
                if view.resolved { Badge(text: t["review_resolved"], fill: Design.okSoft, foreground: Design.ok) }
            }
            .foregroundStyle(Design.textMuted)
            if let state = view.state {
                Text(state).font(Design.ui(Design.fsXs, .semibold)).foregroundStyle(Design.attn)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let original = view.original {
                Text(original).font(Design.mono(13)).textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(Design.gapSm)
                    .background(RoundedRectangle(cornerRadius: Design.radiusSm).fill(Design.surfaceHover))
            }
            Text(view.body).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            ForEach(Array(zip(replies, view.replies).enumerated()), id: \.offset) { _, pair in
                ReplyBox(reply: pair.0, view: pair.1, strings: t)
            }
            if !view.actions.isEmpty {
                HStack(spacing: Design.gapSm) {
                    ForEach(view.actions, id: \.self) { action in
                        Button(t[action.labelKey]) { run(action) }.buttonStyle(CapsuleButtonStyle())
                    }
                }
            }
        }
        .font(Design.ui(13))
        .lineSpacing(3)
        .padding(.horizontal, 12)
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 12).fill(Design.surfaceRaised))
        .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(rim, lineWidth: 1))
        .padding(.vertical, 4)
        .onAppear { model.drawnComments.insert(comment.id) }
        .onDisappear { model.drawnComments.remove(comment.id) }
    }

    private func run(_ action: ReviewAction) {
        switch action {
        case .edit: model.openForm(.edit(comment.id), text: comment.body)
        case .delete: model.delete(comment.id)
        case .resolve: model.resolve(comment.id, true)
        case .reopen: model.resolve(comment.id, false)
        case .reply: model.openForm(.reply(comment.id))
        }
    }
}

/// The agent's answer (.review-reply): its status, commit and words, or the
/// section as it is, tinted by how it went.
private struct ReplyBox: View {
    let reply: ReviewReply
    let view: ReviewReplyView
    let strings: Strings

    var body: some View {
        let quiet = !reply.parsed || reply.status == "declined" || reply.status == "question"
        VStack(alignment: .leading, spacing: 2) {
            switch view {
            case let .parsed(status, commit, text, partial):
                HStack(spacing: Design.gapSm) {
                    Text(status).font(Design.ui(11.5, .semibold)).foregroundStyle(quiet ? Design.textMuted : Design.ok)
                    if !commit.isEmpty { Text(commit).font(Design.mono(13)) }
                }
                Text(text).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                if partial { Text(strings["review_reply_partial"]).italic().foregroundStyle(Design.textFaint) }
            case let .raw(raw, partial):
                Text(raw).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                if partial { Text(strings["review_reply_partial"]).italic().foregroundStyle(Design.textFaint) }
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 9).fill(quiet ? Design.neutralSoft : Design.okSoft))
    }
}

/// A comment form (.review-form): the words, cancel and the action. Cmd+Enter
/// submits and Esc closes it alone (the sheet's key monitor, through
/// focusedForm).
private struct CommentForm: View {
    let model: ReviewSheetModel
    let key: ReviewSheetModel.FormKey
    let ok: String
    @FocusState private var focused: Bool

    var body: some View {
        let t = model.strings
        let text = Binding(get: { model.forms[key]?.text ?? "" }, set: { model.forms[key]?.text = $0 })
        VStack(alignment: .trailing, spacing: Design.gapSm) {
            TextEditor(text: text)
                .font(Design.ui(Design.fsSm))
                .scrollContentBackground(.hidden)
                .focused($focused)
                .frame(minHeight: 60)
                .padding(Design.gapSm)
                .background(RoundedRectangle(cornerRadius: Design.radiusSm).fill(Design.surface))
                .overlay(RoundedRectangle(cornerRadius: Design.radiusSm).strokeBorder(Design.borderStrong, lineWidth: 1))
            HStack(spacing: Design.gapSm) {
                Button(t["review_cancel"]) { model.closeForm(key) }.buttonStyle(CapsuleButtonStyle(height: Design.button))
                Button(ok) { model.submit(key) }.buttonStyle(CapsuleButtonStyle(height: Design.button, primary: true))
            }
        }
        .padding(.vertical, Design.gapSm)
        .padding(.horizontal, Design.gap)
        .onAppear { focused = true }
        .onChange(of: model.forms[key]?.focus) { _, _ in focused = true }
        .onChange(of: focused) { _, now in
            if now { model.focusedForm = key } else if model.focusedForm == key { model.focusedForm = nil }
        }
    }
}

// --- the author's session ----------------------------------------------------------------------

/// The card's session beside the diff (.card-dock, open): who and what on its
/// handle, the terminal or what can be done instead under it.
private struct ReviewDock: View {
    let model: ReviewSheetModel

    var body: some View {
        let t = model.strings
        let short = model.author ?? ""
        let state = model.authorState ?? .unknown
        let session = model.snapshot?.sessions.first { $0.short == short }
        let name = session?.label.flatMap { $0.isEmpty ? nil : $0 } ?? session?.name ?? ""
        let shape = RoundedRectangle(cornerRadius: Design.radiusLg)
        VStack(spacing: 0) {
            HStack(spacing: Design.gap) {
                StateDot(state: state)
                Text(short).font(Design.mono(Design.fsXs)).truncationMode(.middle).help(short)
                if !name.isEmpty { Text(name).fontWeight(.semibold).truncationMode(.tail) }
                Text(t["dock_state_\(state.rawValue)"]).fontWeight(.semibold)
                    .foregroundStyle(state == .waiting ? Design.attn : Design.text).fixedSize()
                if state == .waiting, let needs = session?.needs, !needs.isEmpty {
                    Text(needs).foregroundStyle(Design.textMuted).truncationMode(.tail)
                }
                Spacer(minLength: 0)
                if !short.isEmpty {
                    SessionViewToggle(model: model.dockRequests, strings: t)
                        .layoutPriority(1)
                }
            }
            .lineLimit(1)
            .font(Design.ui(Design.fsXs))
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Design.surfaceHover)
            Group {
                if (CardDock.hasTerminal(state) || (state == .stopped && !model.dockRequests.terminalMode)),
                   let short = model.author, let api = model.endpoints {
                    ExecutorChat(short: short, endpoints: api, strings: t, snapshot: model.snapshot,
                                 pending: model.dockRequests, terminal: model.terminal, placed: model.placed)
                        .id(short)
                        .padding(model.dockRequests.terminalMode ? 0 : Design.gapSm)
                } else {
                    VStack(alignment: .leading, spacing: Design.gap) {
                        switch state {
                        case .stopped:
                            Text(t["dock_stopped_note"]).foregroundStyle(Design.textMuted).fixedSize(horizontal: false, vertical: true)
                            Button(model.resuming ? t["dock_resuming"] : t["dock_resume"]) { model.resume() }
                                .buttonStyle(CapsuleButtonStyle(height: Design.button, primary: true)).disabled(model.resuming)
                            if !model.resumeError.isEmpty {
                                Text(model.resumeError).font(Design.ui(Design.fsXs)).foregroundStyle(Design.danger)
                            }
                        case .dead, .unknown:
                            Text(t["dock_gone"]).foregroundStyle(Design.textMuted)
                            Button(t["dock_write_orchestrator"]) { model.toOrchestrator() }
                                .buttonStyle(CapsuleButtonStyle(height: Design.button, primary: true))
                        case .orchestrator:
                            Button(t["dock_to_orchestrator"]) { model.toOrchestrator() }
                                .buttonStyle(CapsuleButtonStyle(height: Design.button, primary: true))
                        default:
                            EmptyView()
                        }
                        Spacer()
                    }
                    .font(Design.ui(Design.fsSm))
                    .padding(Design.gapLg)
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background(Design.surface)
        .clipShape(shape)
        .overlay(shape.strokeBorder(Design.border, lineWidth: 1))
    }
}

// --- the sheet ----------------------------------------------------------------------------------------

/// The hosting view the sheet's keys start from: it takes the first responder.
final class ReviewSheetHost: NSHostingView<ReviewSheetRoot> {
    override var acceptsFirstResponder: Bool { true }
}

@MainActor
private final class NativeReviewSheet {
    let model: ReviewSheetModel
    let host: ReviewSheetHost
    private weak var scrim: SheetScrim?
    private var monitor: Any?

    init(container: NSView, name: String, card: String, backTab: String, theme: String) {
        model = ReviewSheetModel(name: name, card: card, backTab: backTab, theme: theme)
        host = ReviewSheetHost(rootView: ReviewSheetRoot(model: model))
        host.sizingOptions = []
        host.frame = container.bounds
        host.autoresizingMask = [.width, .height]
        container.addSubview(host)
        // A press on the dimmed board closes the review, as one outside the page's did.
        scrim = container.superview?.subviews.lazy.compactMap { $0 as? SheetScrim }.first
        scrim?.onPress = { [weak model] in model?.close() }
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
            MainActor.assumeIsolated { self?.key(event) ?? false } ? nil : event
        }
    }

    /// Whether the keys are the sheet's: in its window, at the sheet or in it.
    private func ours(_ event: NSEvent) -> NSResponder? {
        guard let window = host.window, event.window === window, !host.isHidden, host.superview?.isHidden == false else { return nil }
        let responder = window.firstResponder
        if responder === window || responder === host { return host }
        guard let view = responder as? NSView, view.isDescendant(of: host) else { return nil }
        return view
    }

    /// Esc is the session's in its terminal, a form's in the form (it closes
    /// that form alone), and the way back to the card anywhere else; Cmd+Enter
    /// submits the form holding the keys.
    func key(_ event: NSEvent) -> Bool {
        guard let responder = ours(event) else { return false }
        if event.keyCode == 53 {
            if let input = responder as? ChatTextView {
                if input.hasMarkedText() { return false }
                if input.keyAction?(event) == true { return true }
            }
            if model.dockRequests.chatDraft?.dismissMenu() == true { return true }
        }
        if let terminal = model.terminal, (responder as? NSView)?.isDescendant(of: terminal) == true { return false }
        let flags = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
        if let form = model.focusedForm, responder is NSTextView, !(responder is ChatTextView) {
            if event.keyCode == 53 {
                model.closeForm(form)
                host.window?.makeFirstResponder(host)
                return true
            }
            if flags == .command, event.keyCode == 36 || event.keyCode == 76 {
                model.submit(form)
                host.window?.makeFirstResponder(host)
                return true
            }
            return false
        }
        guard event.keyCode == 53 else { return false }
        model.back()
        return true
    }

    /// One of the window's messages: theme.
    func receive(_ json: String) {
        guard let message = (try? JSONSerialization.jsonObject(with: Data(json.utf8))) as? [String: Any] else { return }
        if message["type"] as? String == "theme" { model.setTheme(message["choice"] as? String ?? "") }
    }

    func focus() { host.window?.makeFirstResponder(host) }

    func destroy() {
        if let monitor { NSEvent.removeMonitor(monitor) }
        monitor = nil
        scrim?.onPress = nil
        model.stop()
        if let window = host.window, let responder = window.firstResponder as? NSView, responder.isDescendant(of: host) {
            window.makeFirstResponder(nil)
        }
        host.removeFromSuperview()
    }

    /// The tests' view of the sheet: what the review holds, and what of it is drawn.
    func state() -> String {
        host.layoutSubtreeIfNeeded()
        let layout = model.layout
        var lines = 0
        for file in layout?.files ?? [] {
            for item in file.items { if case .line = item { lines += 1 } }
        }
        let forms = model.forms.map { key, form -> String in
            let range = form.range.map { "\($0.path):\($0.start)-\($0.end)" } ?? ""
            return switch key {
            case .line(let at): "line \(at.path):\(at.n) \(range) \(form.text)"
            case .edit(let id): "edit \(id) \(form.text)"
            case .reply(let id): "reply \(id) \(form.text)"
            }
        }
        let state: [String: Any] = [
            "files": layout?.files.map(\.name) ?? [], "lines": lines, "drawnLines": model.drawnLines.count,
            "drawnComments": model.drawnComments.sorted(), "detached": layout?.detached.map(\.id) ?? [],
            "forms": forms.sorted(), "unsent": model.unsent, "notice": model.state.notice, "canSend": model.state.canSend,
            "fontSize": model.fontSize, "author": model.author ?? "", "terminal": model.terminal != nil,
            "scrim": scrim?.onPress != nil,
        ]
        let data = (try? JSONSerialization.data(withJSONObject: state, options: [.sortedKeys])) ?? Data()
        return String(decoding: data, as: UTF8.self)
    }

    /// The tests' hands: a drag over new-side lines from...to of path, at the head.
    func drag(_ path: String, from: Int, to: Int) {
        guard let head = model.review?.head else { return }
        let at = { (n: Int) in ReviewLineTarget(commit: head, path: path, side: .new, n: n) }
        model.pressed(at(from))
        if let frame = model.rowFrames[at(to)] {
            model.dragged(to: CGPoint(x: frame.midX, y: frame.midY), from: at(from))
        }
        model.released(at(from), shift: false)
    }

    /// A failed add of words on a new-side line of path, as a write refused
    /// stale leaves it: the review read again puts the form back.
    func failAdd(_ path: String, line: Int, text: String) {
        guard let review = model.review else { return }
        let range = ReviewRange(commit: review.head, path: path, side: .new, start: line, end: line)
        model.writeFailedForTests(.line(range, text: text))
        model.loaded(review)
    }
}

extension ReviewSheetModel {
    /// A write refused stale, for the tests.
    func writeFailedForTests(_ unsent: ReviewUnsent) {
        state.writeFailed(Refusal("stale", status: 409), keeping: unsent, strings: strings)
    }
}

private func reviewSheet(_ pointer: UnsafeMutableRawPointer) -> NativeReviewSheet {
    Unmanaged<NativeReviewSheet>.fromOpaque(pointer).takeUnretainedValue()
}

@_cdecl("fd_native_review_create")
public func nativeReviewCreate(_ container: UnsafeMutableRawPointer, _ name: UnsafePointer<CChar>, _ path: UnsafePointer<CChar>,
                               _ doc: UnsafePointer<CChar>, _ theme: UnsafePointer<CChar>) -> UnsafeMutableRawPointer {
    let name = String(cString: name), path = String(cString: path), doc = String(cString: doc), theme = String(cString: theme)
    nonisolated(unsafe) let container = container
    let made = autoreleasepool {
        MainActor.assumeIsolated {
            NativeReviewSheet(container: Unmanaged<NSView>.fromOpaque(container).takeUnretainedValue(), name: name,
                              card: path, backTab: doc, theme: theme)
        }
    }
    return Unmanaged.passRetained(made).toOpaque()
}

@_cdecl("fd_native_review_load")
public func nativeReviewLoad(_ pointer: UnsafeMutableRawPointer, _ url: UnsafePointer<CChar>) {
    let url = String(cString: url)
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { reviewSheet(pointer).model.load(url) } }
}

@_cdecl("fd_native_review_receive")
public func nativeReviewReceive(_ pointer: UnsafeMutableRawPointer, _ json: UnsafePointer<CChar>) {
    let json = String(cString: json)
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { reviewSheet(pointer).receive(json) } }
}

@_cdecl("fd_native_review_focus")
public func nativeReviewFocus(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { reviewSheet(pointer).focus() } }
}

@_cdecl("fd_native_review_destroy")
public func nativeReviewDestroy(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool {
        MainActor.assumeIsolated { reviewSheet(pointer).destroy() }
        Unmanaged<NativeReviewSheet>.fromOpaque(pointer).release()
    }
}

@_cdecl("fd_native_review_live")
public func nativeReviewLive() -> Int32 { liveReviewSheets }

private let reviewStateText = ReturnedString()

/// Hands the sheet a review ("review:<json>") or a snapshot ("snapshot:<json>")
/// as the panel would, drags over lines ("drag:<path>:<from>:<to>"), fails an
/// add ("failadd:<path>:<line>:<text>"), steps the code's size ("font:<step>"),
/// presses Esc ("escape"), or nothing (""), and answers what it shows.
@_cdecl("fd_test_native_review_run")
public func testNativeReviewRun(_ pointer: UnsafeMutableRawPointer, _ command: UnsafePointer<CChar>) -> UnsafePointer<CChar> {
    let command = String(cString: command)
    nonisolated(unsafe) let pointer = pointer
    let text = autoreleasepool {
        MainActor.assumeIsolated {
            let made = reviewSheet(pointer)
            if command == "chat-escape" {
                return probeChatEscape(made.host, made.model.dockRequests, made.key)
            }
            let rest = { (prefix: String) in String(command.dropFirst(prefix.count)) }
            if command.hasPrefix("review:"), let review = try? JSONDecoder().decode(Review.self, from: Data(rest("review:").utf8)) {
                made.model.loaded(review)
            } else if command.hasPrefix("snapshot:"), let snap = try? Snapshot.decode(Data(rest("snapshot:").utf8)) {
                made.model.apply(snap)
            } else if command.hasPrefix("drag:") {
                let parts = rest("drag:").split(separator: ":").map(String.init)
                if parts.count == 3, let from = Int(parts[1]), let to = Int(parts[2]) { made.drag(parts[0], from: from, to: to) }
            } else if command.hasPrefix("failadd:") {
                let parts = rest("failadd:").split(separator: ":", maxSplits: 2).map(String.init)
                if parts.count == 3, let line = Int(parts[1]) { made.failAdd(parts[0], line: line, text: parts[2]) }
            } else if command.hasPrefix("font:"), let step = Int(rest("font:")) {
                made.model.stepFont(step)
            } else if command == "escape", let window = made.host.window,
                      let event = NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0,
                                                   windowNumber: window.windowNumber, context: nil, characters: "\u{1b}",
                                                   charactersIgnoringModifiers: "\u{1b}", isARepeat: false, keyCode: 53) {
                made.focus()
                return made.key(event) ? "{\"back\":true}" : "{\"back\":false}"
            }
            return made.state()
        }
    }
    return reviewStateText.hand(text)
}
