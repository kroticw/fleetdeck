import AppKit
import FleetdeckCore
import SwiftUI
import UniformTypeIdentifiers

// The board drawn natively in the window, in place of the board page's
// #center (web/js/board.js, boardhead.js, sections.js, boardmove.js,
// newcard.js, commitnote.js, docs.js) and the domain windows (domains.js,
// DomainViews.swift), behind the C interface of
// cmd/fleetdeck-window/nativeboard_darwin.h. Go calls every entry point on
// the main thread. The frame gives it a layer of its own over the board's web
// view and under the scrim and the sheets (Frame.swift). The window does not
// load the board's page: it shows a wall of its own under the frame.
//
// Calls to the window go out as a page's do, through fleetdeckSurfaceMessage:
// fleetdeckOpen for a card (and, on a stand, the session or the card it is to
// open), fleetdeckCapsules with the bar's model -- the panel's theme and glass
// with it -- on every snapshot, fleetdeckTopBand with the room above it,
// fleetdeckUpdateKnown once, and on a stand fleetdeckStandReport with what the
// board page reported. The bar's theme segments are saved here as ui.theme.

nonisolated(unsafe) private var liveBoards: Int32 = 0

/// What the board says in a window over itself: a refused move, or the steps
/// that failed around one that happened.
struct BoardTold: Equatable {
    var title: String
    var text: String
}

@MainActor @Observable
final class BoardModel {
    let name: String
    let onStand: Bool
    let standOpen: [String]
    var glass: String
    private(set) var snapshot: Snapshot?
    /// The columns as drawn: the snapshot with what the board waits on on top.
    private(set) var view: BoardView = .columns([])
    private(set) var folded: Set<String>
    private(set) var widths: BoardWidths
    /// "Find card".
    var query = "" {
        didSet {
            guard query != oldValue else { return }
            state.query = query
            redraw()
        }
    }
    private(set) var section: BoardSection = .board {
        didSet { if section != oldValue { shownChanged?() } }
    }
    /// Called when the section shown changes: the band follows.
    @ObservationIgnored var shownChanged: (() -> Void)?

    var form = NewCardForm()
    /// The domain windows (DomainViews.swift): "New domain", or a domain's
    /// repositories; one at a time.
    var newDomain: NewDomainForm?
    var domainRepos: DomainRepos?
    var domainOpen: Bool { newDomain != nil || domainRepos != nil }
    private(set) var note = CommitNote()
    private(set) var asking: MoveQuestion?
    var told: BoardTold?

    // A drag across the columns: the card, where the pointer is in the
    // board's content, and the column under it.
    private(set) var dragged: BoardTile?
    private(set) var dragAt: CGPoint = .zero
    private(set) var dragOver: String?

    // The docs tab.
    private(set) var docs: [Doc]?
    private(set) var docsError = ""
    var docsFilter = ""
    private(set) var docsSort: DocsSort
    private(set) var selectedDoc: String?
    private(set) var docBody: BodyState?
    var find = FindRequest()
    private(set) var findTotal = 0

    /// Bumped to put the keys in "Find card".
    private(set) var findFocus = 0
    private(set) var update = UpdateState()

    @ObservationIgnored private var state = BoardState()
    @ObservationIgnored private(set) var endpoints: PanelEndpoints?
    @ObservationIgnored private var client: PanelClient?
    @ObservationIgnored private let feed = SnapshotFeed()
    @ObservationIgnored let caller: SurfaceCaller
    @ObservationIgnored private(set) var defaults: UserDefaults
    @ObservationIgnored private let queue = CardQueue()
    @ObservationIgnored private var answer: CheckedContinuation<Bool, Never>?
    @ObservationIgnored private var redrawTimer: Timer?
    @ObservationIgnored private let tasks = PanelTasks()
    @ObservationIgnored private var knownCall = 0
    @ObservationIgnored private var capsulesSent = Data()
    @ObservationIgnored private var docsRevision: String?
    @ObservationIgnored private var listing = false
    @ObservationIgnored private var docToken = 0
    @ObservationIgnored private var memo: (key: String, body: NSAttributedString)?
    @ObservationIgnored private var opened = false
    /// What of standOpen has been asked of the window already.
    @ObservationIgnored private var standOpened: Set<String> = []
    @ObservationIgnored var probe = ColumnScrollProbe()
    /// The scroll views SwiftUI made for the board and its columns, by name.
    @ObservationIgnored var scrollViews: [String: WeakScrollView] = [:]
    /// Called when a stand has something new to say: a column scrolled and
    /// counted across snapshots.
    @ObservationIgnored var columnScrolled: ((StandColumnScroll) -> Void)?
    @ObservationIgnored var reduceMotion = NSWorkspace.shared.accessibilityDisplayShouldReduceMotion
    /// The form's height as last laid out, for a stand.
    @ObservationIgnored var formHeight: CGFloat = 0
    /// Where the board's island begins in the window, as SwiftUI laid it out:
    /// the layer's top, or the page's tab row shows through above it (the tests' state).
    @ObservationIgnored var drawnTop: CGFloat = 0

    init(name: String, glass: String, onStand: Bool, standOpen: String, defaults: UserDefaults = .standard) {
        self.name = name
        self.glass = glass
        self.onStand = onStand
        self.standOpen = onStand ? standOpen.split(separator: ",").map(String.init) : []
        self.defaults = defaults
        caller = SurfaceCaller(name: name)
        folded = BoardFolds.folded(defaults)
        widths = BoardWidths(defaults)
        docsSort = DocsSort.read(defaults)
        liveBoards += 1
    }

    deinit { liveBoards -= 1 }

    var strings: Strings { Strings(language: snapshot?.language) }
    var cards: [Card] { snapshot?.cards ?? [] }
    var columns: [BoardColumn] {
        if case .columns(let c) = view { return c }
        return []
    }

    // --- the stream ------------------------------------------------------------------------

    func load(_ page: String) {
        stop()
        endpoints = PanelEndpoints(page: page)
        caller.origin = endpoints?.origin
        guard let endpoints else { return }
        client = PanelClient(endpoints: endpoints)
        feed.start(endpoints.snapshot, apply: { [weak self] in self?.apply($0) }, lost: {})
        if let report = standOpen.lazy.compactMap({ UpdateReport.stand(opened: $0) }).first {
            took(report)
        } else {
            // The board misses every report sent before it was there.
            knownCall = caller.call("fleetdeckUpdateKnown", NSNull())
        }
    }

    func stop() {
        feed.stop()
        endpoints = nil
        client = nil
        redrawTimer?.invalidate()
        redrawTimer = nil
        tasks.cancelAll()
        listing = false
        asking = nil
        answer?.resume(returning: false)
        answer = nil
    }

    func apply(_ snap: Snapshot) {
        let updateColumns = state.needsColumnUpdate(from: snapshot, to: snap)
        if snap != snapshot { snapshot = snap }
        note.update(snap)
        if updateColumns { redraw() }
        publishCapsules()
        if let revision = snap.docsRevision, revision != docsRevision {
            let moved = docsRevision != nil
            docsRevision = revision
            if moved, docs != nil { listDocs() }
        }
        if !opened {
            opened = true
            // A stand's frame with the form open (FLEETDECK_STAND_OPEN=newcard).
            if standOpen.contains("newcard") { form.open(snap) }
        }
        openOnStand(snap)
        if probe.snapshot() {
            columnScrolled?(StandColumnScroll(renders: probe.renders, scrollTop: scrollTop(ColumnScrollProbe.stage)))
        }
    }

    /// The columns again, from the snapshot and what the board waits on, and
    /// a redraw booked for the next moment a mark changes. A card that changed
    /// columns moves there over a moment, unless motion is reduced.
    func redraw(now: Date = Date()) {
        let before = Dictionary(columns.flatMap { c in c.tiles.map { ($0.path, c.stage) } }, uniquingKeysWith: { a, _ in a })
        let next = state.view(snapshot, folded: folded, now: now)
        var moved = false
        if case .columns(let cols) = next {
            moved = cols.contains { c in c.tiles.contains { before[$0.path].map { $0 != c.stage } ?? false } }
        }
        if next != view {
            if moved && !reduceMotion {
                withAnimation(.easeInOut(duration: 0.22)) { view = next }
            } else {
                view = next
            }
        }
        redrawTimer?.invalidate()
        redrawTimer = nil
        if let at = state.nextRedraw(after: now) {
            redrawTimer = Timer.scheduledTimer(withTimeInterval: max(0.05, at.timeIntervalSince(now)), repeats: false) { [weak self] _ in
                MainActor.assumeIsolated { self?.redraw() }
            }
        }
    }

    // --- the window's bar ------------------------------------------------------------------

    /// The capsule row's model, handed to the window whenever it changes.
    func publishCapsules() {
        let model = capsuleModel(snapshot, update: update.offered,
                                 systemDark: NSApplication.shared.effectiveAppearance.isDark, strings: strings)
        let data = model.json()
        guard data != capsulesSent, let value = try? JSONSerialization.jsonObject(with: data) else { return }
        capsulesSent = data
        caller.call("fleetdeckCapsules", value)
    }

    func took(_ report: UpdateReport) {
        update = update.progress(report, now: Int(Date().timeIntervalSince1970 * 1000))
        publishCapsules()
    }

    /// A reply to one of the board's calls: the version the window already knows of.
    func replied(id: Int, ok: Bool, value: Any?) {
        guard id == knownCall, ok, let value = value as? [String: Any],
              let data = try? JSONSerialization.data(withJSONObject: value),
              let report = try? JSONDecoder().decode(UpdateReport.self, from: data), report.step == "available" else { return }
        took(report)
    }

    // --- the tab row -------------------------------------------------------------------------

    /// A tab pressed here.
    func choose(_ next: BoardSection) {
        guard next != section else { return }
        section = next
        if next == .docs { showDocs() }
    }

    /// The bar's theme segments: saved as ui.theme ("" the system's). The
    /// snapshot that follows the write brings it back to the bar's model, and
    /// the window takes it from there.
    func setTheme(_ choice: String) {
        guard let endpoints, ["light", "dark", ""].contains(choice) else { return }
        let url = endpoints.settings
        tasks.run {
            if let failure = await SessionsModel.send(url, method: "PATCH", body: ["ui.theme": choice], timeout: 30) {
                NSLog("fleetdeck: saving the theme failed: %@", failure)
            }
        }
    }

    /// What a stand asked to have open (StandOpen), asked of the window once
    /// each; a card sheet takes the place asked itself (NativeCardSheet.swift).
    func openOnStand(_ snap: Snapshot) {
        if standOpen.contains("session"), !standOpened.contains("session"), let short = StandOpen.session(snap) {
            standOpened.insert("session")
            caller.call("fleetdeckOpen", ["kind": "session", "short": short])
        }
        if standOpen.contains(where: { $0.hasPrefix("carddoc-") }), !standOpened.contains("carddoc"),
           let card = StandOpen.cardDoc(snap) {
            standOpened.insert("carddoc")
            caller.call("fleetdeckOpen", ["kind": "card", "path": card.path, "doc": card.doc])
        }
    }

    func focusFind() {
        if section != .board { choose(.board) }
        findFocus += 1
    }

    /// The folds and the docs' order kept apart from the operator's, for a test.
    func isolate() {
        defaults = UserDefaults(suiteName: "fleetdeck-board-probe-\(UUID().uuidString)") ?? defaults
        folded = BoardFolds.folded(defaults)
        widths = BoardWidths(defaults)
        docsSort = DocsSort.read(defaults)
        redraw()
    }

    func resizeColumn(_ stage: String, to width: Double, done: Bool) {
        widths.resize(stage, to: width)
        if done { widths.save(stage, defaults) }
    }

    func toggleOlder() {
        state.showOlder.toggle()
        redraw()
    }

    func toggleFold(_ stage: String) {
        folded = BoardFolds.toggle(stage, defaults)
        redraw()
    }

    func open(_ tile: BoardTile) {
        guard !tile.path.isEmpty else { return }
        caller.call("fleetdeckOpen", ["kind": "card", "path": tile.path])
    }

    func openCard(_ path: String) { caller.call("fleetdeckOpen", ["kind": "card", "path": path]) }

    // --- moves ----------------------------------------------------------------------------

    func dragStarted(_ tile: BoardTile) {
        guard tile.draggable else { return }
        dragged = tile
        dragOver = nil
    }

    func dragMoved(to point: CGPoint, over stage: String?) {
        guard dragged != nil else { return }
        dragAt = point
        if stage != dragOver { dragOver = stage }
    }

    func dragEnded() {
        guard let tile = dragged else { return }
        let target = dragOver
        dragged = nil
        dragOver = nil
        if let target { drop(tile, on: target) }
    }

    /// Where a drop of the card being dragged lands, as the board can tell.
    func verdict(_ stage: String) -> DropVerdict? {
        guard let tile = dragged else { return nil }
        return dropVerdict(from: tile.stage, session: tile.session ?? "", to: stage)
    }

    /// The board's onMove: asks what has to be asked, draws the card moved
    /// the moment nothing is left to ask, and writes.
    func drop(_ tile: BoardTile, on stage: String) {
        guard tile.draggable, dropVerdict(from: tile.stage, session: tile.session ?? "", to: stage) != .source,
              let client else { return }
        let m = MoveRequest(tile, to: stage)
        let t = strings
        let lang = snapshot?.language ?? (t.russian ? "ru" : "en")
        let calls = MoveCalls(client: client, lang: lang)
        let canStart = snapshot?.canStartWork ?? false
        let ask: @Sendable (MoveQuestion) async -> Bool = { [weak self] q in await self?.ask(q) ?? false }
        let generation = tasks.generation
        let begin: @Sendable (MoveKind) -> Void = { [weak self] kind in
            Task { @MainActor in
                guard let self, self.tasks.generation == generation else { return }
                self.began(m, kind)
            }
        }
        tasks.run { [weak self] in
            let outcome = await moveCard(m, canStartWork: canStart, strings: t, calls: calls, ask: ask, begin: begin)
            guard let self, !Task.isCancelled else { return }
            state.finish(m, outcome)
            redraw()
            if let refused = outcome.refused {
                told = BoardTold(title: t["move_refused_title"], text: refused)
            } else if let report = outcome.report {
                told = BoardTold(title: t["move_after_title"], text: report)
            }
        }
    }

    /// Nothing is left to ask: the card is drawn in its new column.
    func began(_ m: MoveRequest, _ kind: MoveKind, now: Date = Date()) {
        state.begin(path: m.path, to: m.to, kind: kind, now: now)
        redraw(now: now)
    }

    func ask(_ question: MoveQuestion) async -> Bool {
        guard !Task.isCancelled else { return false }
        return await withCheckedContinuation { c in
            answer?.resume(returning: false)
            answer = c
            asking = question
        }
    }

    func answered(_ go: Bool) {
        asking = nil
        let c = answer
        answer = nil
        c?.resume(returning: go)
    }

    // --- the failed commits ------------------------------------------------------------------

    func retryCommits() {
        guard let client, !note.retrying else { return }
        note.retryStarted()
        tasks.run { [weak self] in
            var refused: Refusal?
            do throws(Refusal) { try await client.retryCommits() } catch { refused = error }
            guard let self, !Task.isCancelled else { return }
            note.retryAnswered(refused)
        }
    }

    func closeNote() { note.close() }

    // --- the new card form -------------------------------------------------------------------

    func toggleForm() {
        form.toggle(snapshot)
    }

    func submitCard() {
        guard let client else { return }
        submit { sent in
            do throws(Refusal) { return .success(try await client.createCard(sent)) }
            catch { return .failure(error) }
        }
    }

    func submit(_ write: @escaping @Sendable (NewCardSubmission) async -> Result<CreatedCard, Refusal>) {
        let t = strings
        guard let sent = form.submit(t) else { return }
        let ghost = state.creating(title: sent.title, zone: sent.zone)
        redraw()
        // Submission has already cleared the form. Reloading the same
        // board must not cancel the write or discard its eventual reply.
        let queue = self.queue
        let target = endpoints
        Task {
            await queue.enqueue { [weak self] in
                let result = await write(sent)
                await self?.cardAnswered(ghost, sent, result, t, target: target)
            }
        }
    }

    func cardAnswered(_ ghost: Int, _ sent: NewCardSubmission, _ result: Result<CreatedCard, Refusal>, _ t: Strings,
                      target: PanelEndpoints?) {
        guard let target, target == endpoints else { return }
        switch result {
        case .success(let made):
            state.created(ghost, path: made.path)
            form.created(made, t)
        case .failure(let refusal):
            state.createFailed(ghost)
            form.failed(sent, refusal, snap: snapshot, t)
        }
        redraw()
    }

    /// The folder dialog, the window's own: restricted to the home directory,
    /// as the panel's folder dialog is.
    func pickRepo(in window: NSWindow?) {
        guard !form.picking else { return }
        form.pickStarted()
        chooseHomeFolder(strings["new_card_pick_prompt"], in: window) { [weak self] picked in
            switch picked {
            case nil: self?.form.picked("")
            case .success(let repo): self?.form.picked(repo)
            case .failure(let refusal): self?.form.pickFailed(refusal)
            }
        }
    }

    /// A folder inside home, as a path from it (the panel's folder dialog,
    /// /api/pick-directory); nil when nothing was chosen.
    private func chooseHomeFolder(_ prompt: String, in window: NSWindow?, _ done: @escaping (Result<String, Refusal>?) -> Void) {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.allowsMultipleSelection = false
        panel.message = prompt
        let home = NSHomeDirectory()
        panel.directoryURL = URL(fileURLWithPath: home)
        let finish: (NSApplication.ModalResponse) -> Void = { [weak panel] response in
            guard response == .OK, let url = panel?.url else { return done(nil) }
            do throws(RepoPickRefusal) {
                done(.success(try repoFromFolder(url.path, home: home)))
            } catch {
                done(.failure(Refusal(error.text)))
            }
        }
        if let window { panel.beginSheetModal(for: window, completionHandler: finish) } else { panel.begin(completionHandler: finish) }
    }

    // --- the domain windows ------------------------------------------------------------------

    /// A domain's window from the sessions list: "" a new domain, otherwise
    /// the named domain's repositories, or nothing for a domain gone.
    func openDomain(_ name: String, known: DomainSubmission? = nil) {
        newDomain = nil
        domainRepos = nil
        form.close()
        if name.isEmpty {
            newDomain = NewDomainForm()
            return
        }
        guard let d = DomainRepos(name, in: snapshot?.domains ?? [], known: known) else { return }
        domainRepos = d
        guard !d.dir.isEmpty, let client else { return }
        let dir = d.dir
        tasks.run { [weak self] in
            let result: Result<[String], Refusal>
            do throws(Refusal) { result = .success(try await client.repos(in: dir)) } catch { result = .failure(error) }
            guard let self, !Task.isCancelled, domainRepos?.name == name else { return }
            switch result {
            case .success(let repos): domainRepos?.inDir = repos
            case .failure(let refusal): domainRepos?.error = refusal.text
            }
        }
    }

    func closeDomain() {
        newDomain = nil
        domainRepos = nil
    }

    /// "Choose…" in "New domain": the folder, its repositories listed.
    func pickDomainDir(in window: NSWindow?) {
        newDomain?.error = ""
        chooseHomeFolder(strings["domain_pick_prompt"], in: window) { [weak self] picked in
            switch picked {
            case nil: break
            case .failure(let refusal): self?.newDomain?.error = refusal.text
            case .success(let dir): self?.domainDirPicked(dir)
            }
        }
    }

    func domainDirPicked(_ dir: String) {
        guard let client else { return }
        tasks.run { [weak self] in
            let result: Result<[String], Refusal>
            do throws(Refusal) { result = .success(try await client.repos(in: dir)) } catch { result = .failure(error) }
            guard let self, !Task.isCancelled, newDomain != nil else { return }
            switch result {
            case .success(let found): newDomain?.picked(dir: dir, found: found, domains: snapshot?.domains ?? [])
            case .failure(let refusal): newDomain?.error = refusal.text
            }
        }
    }

    func createDomain() {
        guard let client, let made = newDomain, !made.creating else { return }
        newDomain?.creating = true
        newDomain?.error = ""
        let sent = made.submission
        tasks.run { [weak self] in
            var refused: Refusal?
            do throws(Refusal) { try await client.createDomain(sent) } catch { refused = error }
            guard let self, !Task.isCancelled, newDomain != nil else { return }
            newDomain?.creating = false
            if let refused {
                newDomain?.error = refused.text
                return
            }
            newDomain = nil
            // A domain made with nothing in it goes on to having something put in.
            if sent.repos.isEmpty { openDomain(sent.name, known: sent) }
        }
    }

    /// One write of the repositories window: the error cleared, then said if
    /// the panel refuses; kept, the window's copy becomes what then makes of
    /// it (nil closes the window).
    private func domainWrite(_ call: @escaping @Sendable (PanelClient, String) async throws(Refusal) -> Void,
                             then: @escaping (DomainRepos) -> DomainRepos?) {
        guard let client, let name = domainRepos?.name else { return }
        domainRepos?.error = ""
        tasks.run { [weak self] in
            var refused: Refusal?
            do throws(Refusal) { try await call(client, name) } catch { refused = error }
            guard let self, !Task.isCancelled, let now = domainRepos, now.name == name else { return }
            if let refused { domainRepos?.error = refused.text } else { domainRepos = then(now) }
        }
    }

    func addDomainRepo(_ repo: String) {
        domainWrite({ c, name throws(Refusal) in try await c.addDomainRepo(name, repo: repo) }) { d in
            var d = d
            d.added(repo)
            return d
        }
    }

    func removeDomainRepo(_ repo: String) {
        domainWrite({ c, name throws(Refusal) in try await c.removeDomainRepo(name, repo: repo) }) { d in
            var d = d
            d.removed(repo)
            return d
        }
    }

    func renameDomain() {
        guard let d = domainRepos else { return }
        let to = d.rename.trimmingCharacters(in: .whitespaces)
        guard !to.isEmpty, to != d.name else { return }
        domainWrite({ c, name throws(Refusal) in try await c.renameDomain(name, to: to) }) { d in
            var d = d
            d.name = to
            return d
        }
    }

    /// Deleting asks twice, in the button itself: the domain's grouping is
    /// gone after it, though no repository or session is touched.
    func deleteDomain() {
        guard let d = domainRepos else { return }
        guard d.confirming else {
            domainRepos?.confirming = true
            return
        }
        domainWrite({ c, name throws(Refusal) in try await c.deleteDomain(name) }) { _ in nil }
    }

    /// "Choose a folder…" in a domain's window: that repository added.
    func pickDomainRepo(in window: NSWindow?) {
        domainRepos?.error = ""
        chooseHomeFolder(strings["domain_pick_repo_prompt"], in: window) { [weak self] picked in
            switch picked {
            case nil: break
            case .failure(let refusal): self?.domainRepos?.error = refusal.text
            case .success(let repo): self?.addDomainRepo(repo)
            }
        }
    }

    func chooseFiles(in window: NSWindow?) {
        let panel = NSOpenPanel()
        panel.canChooseFiles = true
        panel.canChooseDirectories = false
        panel.allowsMultipleSelection = true
        let finish: (NSApplication.ModalResponse) -> Void = { [weak self, weak panel] response in
            guard response == .OK, let urls = panel?.urls else { return }
            self?.attach(urls)
        }
        if let window { panel.beginSheetModal(for: window, completionHandler: finish) } else { panel.begin(completionHandler: finish) }
    }

    func attach(_ urls: [URL]) {
        form.attach(urls.compactMap { url in (try? Data(contentsOf: url)).map { CardAttachment(name: url.lastPathComponent, data: $0) } })
    }

    /// A paste that carries files or an image attaches them; one that carries
    /// only text is the field's.
    func paste(_ board: NSPasteboard) -> Bool {
        if let urls = board.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL], !urls.isEmpty {
            attach(urls)
            return true
        }
        if let png = board.data(forType: .png) ?? NSImage(pasteboard: board)?.pngData() {
            form.attach([CardAttachment(name: "pasted-\(form.attachments.count + 1).png", data: png)])
            return true
        }
        return false
    }

    // --- the docs tab -------------------------------------------------------------------------

    func showDocs() {
        if docs == nil, !listing { listDocs() }
    }

    func listDocs() {
        guard let client else { return }
        listing = true
        let t = strings
        tasks.run { [weak self] in
            var list: [Doc] = []
            var said = ""
            do throws(Refusal) { list = try await client.listDocs() } catch { said = "\(t["docs_list_failed"]): \(error.text)" }
            guard let self, !Task.isCancelled else { return }
            setDocs(list, error: said)
        }
    }

    func setDocs(_ list: [Doc], error: String = "") {
        listing = false
        docs = list
        docsError = error
    }

    func setSort(_ next: DocsSort) {
        docsSort = next
        next.write(defaults)
    }

    var docGroupsShown: [DocGroup] {
        let index = cardsByDocument(cards: cards, docs: docs)
        return docGroups(filterDocs(docs ?? [], docsFilter), cardOf: { index[$0.path] }, sort: docsSort)
    }

    var selectedDocEntry: Doc? { docs?.first { $0.path == selectedDoc } }

    func openDoc(_ path: String) {
        guard let client else { return }
        selectedDoc = path
        docBody = .loading
        find.open = false
        docToken += 1
        let mine = docToken
        tasks.run { [weak self] in
            let state: BodyState
            do throws(Refusal) { state = .text(try await client.document(path: path)) } catch { state = .failed(error.text) }
            guard let self, !Task.isCancelled, docToken == mine else { return }
            docBody = state
        }
    }

    /// The open document drawn, in the reading type. The documentation tab has
    /// no cards to resolve wiki links against (docs.js NO_CARDS).
    func renderedDoc(_ text: String) -> NSAttributedString {
        let key = text + (strings.russian ? "ru" : "en")
        if let memo, memo.key == key { return memo.body }
        let made = MarkdownRenderer.render(Markdown.parse(documentBody(text)), images: [:], style: .doc)
        memo = (key, made)
        return made
    }


    func openFind() {
        guard section == .docs, selectedDoc != nil else { return }
        find.open = true
    }

    func found(_ total: Int) {
        findTotal = total
        if find.current >= max(total, 1) { find.current = 0 }
    }

    func stepFind(_ by: Int) {
        guard findTotal > 0 else { return }
        find.current = (find.current + by + findTotal) % findTotal
    }

    // --- scrolling ----------------------------------------------------------------------------

    func scrollView(_ name: String) -> NSScrollView? { scrollViews[name]?.view }

    /// How far down a column is scrolled, nil for one not drawn.
    func scrollTop(_ stage: String) -> CGFloat? {
        guard let s = scrollView("column:\(stage)") else { return nil }
        let clip = s.contentView.bounds
        if s.documentView?.isFlipped ?? true { return clip.minY }
        return max(0, (s.documentView?.frame.height ?? 0) - clip.maxY)
    }

    func setScrollTop(_ stage: String, _ top: CGFloat) {
        guard let s = scrollView("column:\(stage)"), let document = s.documentView else { return }
        let y = document.isFlipped ? top : max(0, document.frame.height - s.contentView.bounds.height - top)
        s.contentView.scroll(to: NSPoint(x: s.contentView.bounds.minX, y: y))
        s.reflectScrolledClipView(s.contentView)
    }

    /// Whether a column's cards are taller than its room.
    func taller(_ stage: String) -> Bool {
        guard let s = scrollView("column:\(stage)"), let document = s.documentView else { return false }
        return document.frame.height > s.contentView.bounds.height + 1
    }
}

/// A scroll view SwiftUI made, held weakly by name.
struct WeakScrollView {
    weak var view: NSScrollView?
}

/// Put behind a ScrollView's content: the scroll view that encloses it gets
/// overlay scrollers whatever the pointing device (OverlayScrollers), and is
/// handed to found under name.
struct ScrollViewFinder: NSViewRepresentable {
    let name: String
    let found: (String, NSScrollView) -> Void

    func makeNSView(context: Context) -> FinderView {
        let view = FinderView()
        view.name = name
        view.found = found
        return view
    }

    func updateNSView(_ view: FinderView, context: Context) {
        view.name = name
        view.found = found
    }

    final class FinderView: OverlayScrollersView {
        var name = ""
        var found: ((String, NSScrollView) -> Void)?

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            if let scroll = enclosingScrollView { found?(name, scroll) }
        }
    }
}

extension NSImage {
    func pngData() -> Data? {
        guard let tiff = tiffRepresentation, let rep = NSBitmapImageRep(data: tiff) else { return nil }
        return rep.representation(using: .png, properties: [:])
    }
}

// --- the layer ---------------------------------------------------------------------------------

final class BoardHost: NSHostingView<BoardRoot> {
    override var acceptsFirstResponder: Bool { true }
}

@MainActor
final class NativeBoard {
    let model: BoardModel
    let host: BoardHost
    private weak var container: NSView?
    private var monitor: Any?
    private var standTimer: Timer?
    private var standSaid: [String: String] = [:]
    private var bandSaid: Double = -1
    private var frameObserver: NSObjectProtocol?

    init(container: NSView, name: String, glass: String, onStand: Bool, standOpen: String, defaults: UserDefaults = .standard) {
        model = BoardModel(name: name, glass: glass, onStand: onStand, standOpen: standOpen, defaults: defaults)
        host = BoardHost(rootView: BoardRoot(model: model))
        host.sizingOptions = []
        // The layer's top runs under the toolbar's band, whose safe area would
        // push the island down past the page's and let its tab row show through.
        host.safeAreaRegions = []
        host.frame = container.bounds
        host.autoresizingMask = [.width, .height]
        self.container = container
        container.addSubview(host)
        model.scrollViews = [:]
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
            MainActor.assumeIsolated { self?.key(event) ?? false } ? nil : event
        }
        container.postsFrameChangedNotifications = true
        frameObserver = NotificationCenter.default.addObserver(forName: NSView.frameDidChangeNotification, object: container,
                                                               queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.sayBand() }
        }
        model.columnScrolled = { [weak self] report in self?.say("columnScroll", report) }
        model.shownChanged = { [weak self] in self?.sync() }
        if onStand {
            standTimer = Timer.scheduledTimer(withTimeInterval: 0.5, repeats: true) { [weak self] _ in
                MainActor.assumeIsolated { self?.reportOnStand() }
            }
        }
    }

    func load(_ url: String) {
        model.load(url)
        bandSaid = -1
        sayBand()
        sync()
    }

    /// The section shown changed: the band is said again.
    func sync() { sayBand() }

    /// The room above the board the window is dragged by: everything above
    /// the layer, which the board draws nothing in.
    private func sayBand() {
        guard model.endpoints != nil, let container else { return }
        let top = Double(container.frame.minY)
        guard top != bandSaid else { return }
        bandSaid = top
        model.caller.call("fleetdeckTopBand", top)
    }

    /// Whether the keys are the board's: in its window, the layer shown and no
    /// sheet over it.
    private var sheetOver: Bool {
        guard let root = container?.superview else { return false }
        return root.subviews.contains { $0 is SheetScrim && !$0.isHidden }
    }

    /// "/" puts the keys in "Find card" when no field or terminal has them;
    /// Esc closes the question, the window, the form or the find bar, and
    /// clears "Find card"; Cmd+F opens the find bar over a document; Cmd+Return
    /// in the form creates; a paste of files into the form attaches them.
    private func key(_ event: NSEvent) -> Bool {
        guard let window = host.window, event.window === window, !sheetOver else { return false }
        let responder = window.firstResponder
        let mine = responder === window || responder === host || (responder as? NSView)?.isDescendant(of: host) == true
        let inField = responder is NSTextView
        let flags = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
        if event.keyCode == 53 {
            return mine && escape()
        }
        if model.form.isOpen, mine {
            if flags == .command, event.keyCode == 36 {
                model.submitCard()
                return true
            }
            if flags == .command, event.charactersIgnoringModifiers == "v", model.paste(.general) { return true }
        }
        if flags == .command, event.charactersIgnoringModifiers?.lowercased() == "f", mine, model.section == .docs, model.selectedDoc != nil {
            model.openFind()
            return true
        }
        if event.charactersIgnoringModifiers == "/", flags.subtracting(.shift).isEmpty, !inField,
           responder === window || responder === host || responder === container?.superview?.subviews.first {
            model.focusFind()
            return true
        }
        return false
    }

    /// Esc in the board: the topmost of what it shows goes, false when nothing did.
    func escape() -> Bool {
        if model.asking != nil {
            model.answered(false)
        } else if model.told != nil {
            model.told = nil
        } else if model.domainOpen {
            model.closeDomain()
        } else if model.form.isOpen {
            model.form.close()
        } else if model.find.open {
            model.find.open = false
        } else if !model.query.isEmpty {
            model.query = ""
            host.window?.makeFirstResponder(host)
        } else {
            return false
        }
        return true
    }

    // --- the stand -------------------------------------------------------------------------

    private func say(_ kind: String, _ report: some Encodable) {
        guard model.onStand, let value = standObject(report) else { return }
        guard JSONSerialization.isValidJSONObject(value) else { return }
        let text = (try? JSONSerialization.data(withJSONObject: value, options: [.sortedKeys])).map { String(decoding: $0, as: UTF8.self) } ?? ""
        guard text != standSaid[kind] else { return }
        standSaid[kind] = text
        model.caller.call("fleetdeckStandReport", value)
    }

    func reportOnStand() {
        guard model.endpoints != nil, model.snapshot != nil else { return }
        host.layoutSubtreeIfNeeded()
        let stage = ColumnScrollProbe.stage
        switch model.probe.drawn(folded: model.folded.contains(stage), taller: model.taller(stage)) {
        case .unfold: model.toggleFold(stage)
        case .scroll: model.setScrollTop(stage, ColumnScrollProbe.top)
        case .none: break
        }
        if let scroll = scrollReport() { say("scrolling", scroll) }
        say("topband", bandReport())
        say("controls", controlsReport())
    }

    func bandReport() -> StandTopBand {
        StandTopBand(width: host.window?.contentView?.bounds.width ?? 0, max: 52, top: container?.frame.minY ?? 0)
    }

    /// The board's scrolling as boardScrollReport said it, in the window's
    /// points from its left: the board's box is the board's scroll view.
    func scrollReport() -> StandBoardScroll? {
        guard let board = model.scrollView("board"), let container, board.window != nil else { return nil }
        let box = board.convert(board.bounds, to: container.superview)
        let clip = board.contentView.bounds
        let document = board.documentView?.frame.width ?? clip.width
        var columnBar: CGFloat = 0
        var taller = false
        for stage in boardStages + [otherStage] {
            guard let s = model.scrollView("column:\(stage)"), s.window != nil else { continue }
            columnBar = max(columnBar, s.frame.width - s.contentView.frame.width)
            taller = taller || model.taller(stage)
        }
        let last = model.columns.isEmpty ? nil : document - BoardLayout.boardPadding
        return StandBoardScroll(documentWidth: document, clientWidth: clip.width, height: board.frame.height,
                                barHeight: board.frame.height - board.contentView.frame.height, boardLeft: box.minX,
                                boardRight: box.maxX, sessionsLeft: container.frame.maxX, lastColumnRight: last,
                                columnBarWidth: columnBar, columnsTaller: taller)
    }

    /// The new card form's controls as controlsReport said them: the material
    /// they are drawn in (BoardViews.swift FormMaterial) and the contrast of
    /// their words over the theme's lightest and darkest ground.
    func controlsReport() -> StandControls {
        guard model.form.isOpen else { return StandControls(glass: model.glass, controls: []) }
        let appearance = host.effectiveAppearance
        let ink = { (color: NSColor) -> StandRGBA in
            var out = StandRGBA(0, 0, 0)
            appearance.performAsCurrentDrawingAppearance {
                let c = color.usingColorSpace(.sRGB) ?? .black
                out = StandRGBA(Double(c.redComponent) * 255, Double(c.greenComponent) * 255, Double(c.blueComponent) * 255,
                                Double(c.alphaComponent))
            }
            return out
        }
        let m = FormMaterial(opaque: model.glass == "opaque")
        let grounds = [Design.Ink.bg, Design.Ink.surface, Design.Ink.surfaceRaised, Design.Ink.surfaceHover].map(ink)
        let panel = ink(m.panel), island = ink(Design.Ink.surface)
        let field = ink(m.field), text = ink(Design.Ink.text), muted = ink(Design.Ink.textMuted)
        let accent = ink(Accent(preset: model.snapshot?.accent).ns), onAccent = ink(Design.Ink.surface)
        let backdrop = m.opaque ? "none" : "blur(24px) saturate(160%)"
        let on = { (own: StandRGBA, words: StandRGBA) in
            worstContrast(text: words, own: own, under: [panel, island], opacity: 1, grounds: grounds)
        }
        let h = FormMaterial.controlHeight
        return StandControls(glass: model.glass, controls: [
            StandControl(name: "newCard", height: model.formHeight, radius: Design.radiusXl, fillAlpha: panel.a,
                         backdrop: backdrop, contrast: worstContrast(text: text, own: panel, under: [island], opacity: 1, grounds: grounds)),
            StandControl(name: "newCardTitle", height: h, radius: h / 2, fillAlpha: field.a, contrast: on(field, text),
                         placeholderContrast: model.form.title.isEmpty ? on(field, muted) : nil),
            StandControl(name: "newCardZone", height: FormMaterial.segmentHeight, radius: FormMaterial.segmentHeight / 2,
                         fillAlpha: field.a, contrast: on(field, text)),
            StandControl(name: "newCardCreate", height: Design.buttonLg, radius: Design.buttonLg / 2, fillAlpha: accent.a,
                         contrast: on(accent, onAccent)),
            StandControl(name: "newCardClose", height: FormMaterial.closeSize, radius: FormMaterial.closeSize / 2, fillAlpha: field.a,
                         contrast: on(field, text)),
        ])
    }

    // --- the window's messages ----------------------------------------------------------------

    /// theme, setTheme, glass, domain, updateProgress, reply.
    func receive(_ json: String) {
        guard let message = (try? JSONSerialization.jsonObject(with: Data(json.utf8))) as? [String: Any] else { return }
        switch message["type"] as? String {
        case "theme":
            // The window gives the whole app the theme's appearance: the bar's
            // colours follow it.
            DispatchQueue.main.async { [weak self] in self?.model.publishCapsules() }
        case "setTheme":
            model.setTheme(message["choice"] as? String ?? "-")
        case "glass":
            if let glass = message["glass"] as? String { model.glass = glass }
        case "domain":
            // From the sessions list: "" a new domain, or a domain's repositories.
            model.openDomain(message["name"] as? String ?? "")
        case "updateProgress":
            model.took(UpdateReport(step: message["step"] as? String ?? "", reason: message["reason"] as? String ?? "",
                                    detail: message["detail"] as? String ?? ""))
        case "reply":
            model.replied(id: message["id"] as? Int ?? 0, ok: message["ok"] as? Bool == true, value: message["value"])
        default:
            break
        }
    }

    /// Takes the keys; false with no window to take them in.
    func focus() -> Bool {
        guard let window = host.window else { return false }
        window.makeFirstResponder(host)
        return true
    }

    func destroy() {
        standTimer?.invalidate()
        standTimer = nil
        if let monitor { NSEvent.removeMonitor(monitor) }
        monitor = nil
        if let frameObserver { NotificationCenter.default.removeObserver(frameObserver) }
        frameObserver = nil
        model.columnScrolled = nil
        model.shownChanged = nil
        model.stop()
        if let window = host.window, let responder = window.firstResponder as? NSView, responder.isDescendant(of: host) {
            window.makeFirstResponder(nil)
        }
        host.removeFromSuperview()
    }

    /// The tests' view of the board.
    func state() -> String {
        host.layoutSubtreeIfNeeded()
        let columns: [[String: Any]] = model.columns.map { c in
            var column: [String: Any] = [
                "width": model.widths.width(c.stage, empty: c.empty),
                "recentCount": c.recent.count, "olderExpanded": c.olderExpanded,
                "stage": c.stage, "count": c.count, "folded": c.folded, "empty": c.empty,
                "tiles": c.tiles.map { t -> [String: Any] in
                    ["path": t.path, "status": t.status?.wordKey ?? "", "badge": t.badge?.wordKey ?? "",
                     "orphan": t.orphan, "stopped": t.stopped, "broken": t.broken != nil, "progress": t.progress]
                },
                "ghosts": c.ghosts.map(\.title),
            ]
            if let v = model.verdict(c.stage) {
                column["verdict"] = switch v {
                case .source: "source"
                case .refused: "refused"
                case .open: "open"
                }
            }
            return column
        }
        var error = ""
        if case .error(let e) = model.view { error = e }
        // The layer's top in the window from its top, as SwiftUI's global space has it.
        let hostTop = (host.window?.contentView?.bounds.height ?? 0) - host.convert(host.bounds, to: nil).maxY
        let state: [String: Any] = [
            "section": model.section.rawValue, "query": model.query, "columns": columns,
            "error": error, "asking": model.asking.map { $0.title(model.strings) } ?? "",
            "note": model.note.shown(model.strings)?.text ?? "",
            "form": ["open": model.form.isOpen, "executorOffered": model.form.executorOffered, "repos": model.form.repos,
                     "error": model.form.error, "executor": model.form.executor, "title": model.form.title],
            "docs": model.docGroupsShown.map { g in ["card": g.card?.id ?? "", "items": g.items.map(\.path)] as [String: Any] },
            "docsError": model.docsError, "layerHidden": host.isHidden,
            "drawnTop": Double(model.drawnTop - hostTop),
            "domain": domainState(),
        ]
        let data = (try? JSONSerialization.data(withJSONObject: state, options: [.sortedKeys])) ?? Data()
        return String(decoding: data, as: UTF8.self)
    }

    /// The domain window open, as the tests read it: which, its name, the rows
    /// it lists ("repo|note"), its offers by section, and its error.
    private func domainState() -> [String: Any] {
        let t = model.strings
        let rows = { (r: [RepoRow]) in r.map { "\($0.repo)|\($0.note)" } }
        if let f = model.newDomain {
            return ["kind": "new", "name": f.name, "dir": f.dir, "rows": rows(f.rows(model.snapshot, t)),
                    "checked": f.found.filter { f.checked.contains($0) }, "error": f.error, "creating": f.creating]
        }
        if let d = model.domainRepos {
            return ["kind": "repos", "name": d.name, "rows": d.repos, "error": d.error, "confirming": d.confirming,
                    "offered": d.offered(model.snapshot, t).map { ["title": $0.title, "rows": rows($0.rows)] as [String: Any] }]
        }
        return ["kind": ""]
    }
}

private func nativeBoard(_ pointer: UnsafeMutableRawPointer) -> NativeBoard {
    Unmanaged<NativeBoard>.fromOpaque(pointer).takeUnretainedValue()
}

@_cdecl("fd_native_board_create")
public func nativeBoardCreate(_ container: UnsafeMutableRawPointer, _ name: UnsafePointer<CChar>, _ glass: UnsafePointer<CChar>,
                              _ onStand: Int32, _ standOpen: UnsafePointer<CChar>) -> UnsafeMutableRawPointer {
    let name = String(cString: name), glass = String(cString: glass), standOpen = String(cString: standOpen)
    nonisolated(unsafe) let container = container
    let made = autoreleasepool {
        MainActor.assumeIsolated {
            NativeBoard(container: Unmanaged<NSView>.fromOpaque(container).takeUnretainedValue(), name: name, glass: glass,
                        onStand: onStand != 0, standOpen: standOpen)
        }
    }
    return Unmanaged.passRetained(made).toOpaque()
}

@_cdecl("fd_native_board_load")
public func nativeBoardLoad(_ pointer: UnsafeMutableRawPointer, _ url: UnsafePointer<CChar>) {
    let url = String(cString: url)
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { nativeBoard(pointer).load(url) } }
}

@_cdecl("fd_native_board_receive")
public func nativeBoardReceive(_ pointer: UnsafeMutableRawPointer, _ json: UnsafePointer<CChar>) {
    let json = String(cString: json)
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { nativeBoard(pointer).receive(json) } }
}

@_cdecl("fd_native_board_focus")
public func nativeBoardFocus(_ pointer: UnsafeMutableRawPointer) -> Int32 {
    nonisolated(unsafe) let pointer = pointer
    return autoreleasepool { MainActor.assumeIsolated { nativeBoard(pointer).focus() ? 1 : 0 } }
}

@_cdecl("fd_native_board_destroy")
public func nativeBoardDestroy(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool {
        MainActor.assumeIsolated { nativeBoard(pointer).destroy() }
        Unmanaged<NativeBoard>.fromOpaque(pointer).release()
    }
}

@_cdecl("fd_native_board_live")
public func nativeBoardLive() -> Int32 { liveBoards }

private let boardStateText = ReturnedString()

/// Drives the board as the panel and the operator would, for the window's
/// tests (nativeboard_darwin.h), and answers what it shows.
@_cdecl("fd_test_native_board_run")
public func testNativeBoardRun(_ pointer: UnsafeMutableRawPointer, _ command: UnsafePointer<CChar>) -> UnsafePointer<CChar> {
    let command = String(cString: command)
    nonisolated(unsafe) let pointer = pointer
    let text = autoreleasepool {
        MainActor.assumeIsolated { () -> String in
            let board = nativeBoard(pointer)
            let model = board.model
            let (verb, rest) = command.firstIndex(of: ":").map { (String(command[..<$0]), String(command[command.index(after: $0)...])) }
                ?? (command, "")
            switch verb {
            case "isolate":
                model.isolate()
            case "snapshot":
                if let snap = try? Snapshot.decode(Data(rest.utf8)) { model.apply(snap) }
            case "docs":
                if let docs = try? JSONDecoder().decode([Doc].self, from: Data(rest.utf8)) { model.setDocs(docs) }
            case "find":
                model.query = rest
            case "resize":
                // Hit the padding next to the real column scroll view. This
                // also catches a grip with no height or a view blocking it.
                guard let window = board.host.window, let parent = board.host.superview,
                      let scroll = model.scrollView("column:\(rest)") else { return board.state() }
                let rect = scroll.convert(scroll.bounds, to: nil)
                let point = NSPoint(x: rect.maxX + 4, y: rect.midY)
                guard let target = board.host.hitTest(parent.convert(point, from: nil)) as? ColumnGrip.Handle else {
                    return board.state()
                }
                let number = window.windowNumber
                func event(_ type: NSEvent.EventType, _ dx: CGFloat) -> NSEvent? {
                    NSEvent.mouseEvent(with: type, location: NSPoint(x: point.x + dx, y: point.y), modifierFlags: [],
                                       timestamp: 0, windowNumber: number, context: nil,
                                       eventNumber: 0, clickCount: 1, pressure: 1)
                }
                if let down = event(.leftMouseDown, 0), let drag = event(.leftMouseDragged, 25), let up = event(.leftMouseUp, 50) {
                    target.mouseDown(with: down)
                    target.mouseDragged(with: drag)
                    target.mouseUp(with: up)
                }
            case "older":
                model.toggleOlder()
            case "fold":
                model.toggleFold(rest)
            case "drag":
                // drag:<path>:<stage> -- the card picked up and held over a column.
                let parts = rest.split(separator: ":").map(String.init)
                if let tile = model.columns.flatMap(\.tiles).first(where: { $0.path == parts.first }) {
                    model.dragStarted(tile)
                    model.dragMoved(to: .zero, over: parts.count > 1 ? parts[1] : nil)
                }
            case "begin":
                // begin:<path>:<stage> -- a move with nothing left to ask, not yet answered.
                let parts = rest.split(separator: ":").map(String.init)
                if parts.count == 2 { model.began(MoveRequest(path: parts[0], from: "", to: parts[1]), .move) }
            case "form":
                model.toggleForm()
            case "submitFixture":
                model.form.title = "Draft"
                model.submit { _ in
                    if rest == "failure" { return .failure(Refusal("fixture refused")) }
                    return .success(CreatedCard(path: "/saved.md", committed: true))
                }
            case "domain":
                // domain:<name> -- a domain's window as the sessions list opens it, "" a new one.
                if let data = try? JSONSerialization.data(withJSONObject: ["type": "domain", "name": rest]) {
                    board.receive(String(decoding: data, as: UTF8.self))
                }
            case "domainFound":
                // domainFound:<dir>:<repo,repo> -- a folder chosen and what the panel found in it.
                let parts = rest.split(separator: ":", maxSplits: 1).map(String.init)
                model.newDomain?.picked(dir: parts.first ?? "", found: parts.count > 1 ? parts[1].split(separator: ",").map(String.init) : [],
                                        domains: model.snapshot?.domains ?? [])
            case "domainInDir":
                model.domainRepos?.inDir = rest.split(separator: ",").map(String.init)
            case "domainCreate":
                model.createDomain()
            case "domainAdd":
                model.addDomainRepo(rest)
            case "domainDelete":
                model.deleteDomain()
            case "key":
                // key:esc -- Esc pressed in the board.
                _ = board.escape()
            case "choose":
                if let s = BoardSection(rawValue: rest) { model.choose(s) }
                board.sync()
            case "report":
                board.host.layoutSubtreeIfNeeded()
                let value: Any? = switch rest {
                case "scrolling": board.scrollReport().flatMap { standObject($0) }
                case "topband": standObject(board.bandReport())
                case "controls": standObject(board.controlsReport())
                default: nil
                }
                let data = value.flatMap { try? JSONSerialization.data(withJSONObject: $0, options: [.sortedKeys]) } ?? Data("null".utf8)
                return String(decoding: data, as: UTF8.self)
            case "stand":
                board.reportOnStand()
            case "scrollTop":
                return model.scrollTop(rest).map { String(Int($0.rounded())) } ?? "null"
            default:
                break
            }
            return board.state()
        }
    }
    return boardStateText.hand(text)
}
