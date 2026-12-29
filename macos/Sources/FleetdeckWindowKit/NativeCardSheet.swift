import AppKit
import FleetdeckCore
import SwiftUI

// The card sheet and the document reader drawn natively over the board, in
// place of the board page's #card-panel (web/js/card.js, cardtabs.js,
// carddock.js, findbar.js) and #reader-panel (reader.js), behind the C
// interface of cmd/fleetdeck-window/nativecard_darwin.h. Go calls every entry
// point on the main thread; the frame gives the sheet the session sheet's
// place and scrim (Frame.swift), and the window keeps one of the three open at
// a time. Calls to the window go out as a page's do, through
// fleetdeckSurfaceMessage, and are fired and forgotten: fleetdeckOpen for a
// session, another document, a card from the reader, the orchestrator and the
// review; fleetdeckSheet "close" for ✕, Esc and a press on the scrim.
//
// The card sheet: a head, a row of tabs (the card, then each document it
// links), and a stage holding the open tab's pane and the place the author's
// session docks in, below or beside it. The reader: one document, the cards
// linking to it, its body.

nonisolated(unsafe) private var liveCardSheets: Int32 = 0

/// The type size the docked terminal remembers (FONT_KEYS.screen).
let dockFontKey = "fleetdeck-terminal-font-screen"

enum BodyState: Equatable {
    case loading
    case text(String)
    case failed(String)
}

@MainActor @Observable
final class CardSheetModel {
    enum Kind: String { case card, reader }

    let kind: Kind
    let name: String
    /// The card shown, or in the reader the document; a link moves it.
    private(set) var current: String
    /// The open tab: "card", or a document's path.
    private(set) var active = "card"
    private(set) var snapshot: Snapshot?
    /// The documentation list, nil until it arrives or when there is none.
    private(set) var docs: [Doc]?
    /// A document's markdown by path, read once for the sheet's life.
    private(set) var bodies: [String: BodyState] = [:]
    /// The card's own body, read from the panel: the stream carries heads.
    private(set) var cardBody: BodyState = .loading
    private(set) var pending: [String: String] = [:]
    private(set) var outcomes: [String: FieldOutcome] = [:]
    private(set) var executorIssue = ""
    /// What is typed into the repo and not written yet.
    var repoDraft: String?
    /// The control the last write was made from, which takes the focus back.
    var focusField: String?
    var find = FindRequest()
    private(set) var findTotal = 0
    /// Bumped to put the keys in the find field.
    private(set) var findFocus = 0
    private(set) var images: [String: NSImage] = [:]

    // The author's session (carddock.js).
    private(set) var chosen: DockPlace
    private(set) var sizes: [DockPlace: Double]
    private(set) var dockOpen: Bool
    let dockRequests = RequestModel()
    private(set) var terminal: LiveTerminal?
    private(set) var attached = false
    var resuming: Bool { dockRequests.resumingTerminal }
    private(set) var resumeError = ""
    var selectedDockSession = ""
    private(set) var teamDiffPreview: TeamDiffSummary?
    var showingTeamDiff = false

    @ObservationIgnored private(set) var endpoints: PanelEndpoints?
    @ObservationIgnored private var client: PanelClient?
    @ObservationIgnored private let feed = SnapshotFeed()
    @ObservationIgnored let caller: SurfaceCaller
    @ObservationIgnored private var fontWriter: TerminalFontWriter?
    @ObservationIgnored private var themeChoice: String
    @ObservationIgnored private var wanted: String?
    @ObservationIgnored private var docsRevision: String?
    @ObservationIgnored private var listing = false
    @ObservationIgnored private var relist = false
    @ObservationIgnored private var writes: [String: Int] = [:]
    @ObservationIgnored private var nextToken = 0
    /// The card head the body was read for: another one reads it again.
    @ObservationIgnored private var bodyFor: Card?
    @ObservationIgnored private var readerToken = 0
    @ObservationIgnored private let tasks = PanelTasks()
    @ObservationIgnored private var loadingImages: Set<String> = []
    @ObservationIgnored private var attachedShort = ""
    /// The terminal opened, once, when first placed with room.
    @ObservationIgnored private weak var opened: LiveTerminal?
    @ObservationIgnored let stand: StandCardDoc?
    @ObservationIgnored private var flipped = false
    @ObservationIgnored private let defaults = UserDefaults.standard
    /// The stage's width as last laid out, which decides the place.
    @ObservationIgnored var stageWidth: Double = 0
    /// Where the sheet's parts are, in its own coordinates, for a stand.
    @ObservationIgnored var boxes: [String: CGRect] = [:]
    @ObservationIgnored private var memo: [String: (key: String, body: NSAttributedString)] = [:]

    init(kind: Kind, name: String, path: String, doc: String, theme: String, standOpen: String) {
        self.kind = kind
        self.name = name
        current = path
        wanted = doc.isEmpty ? nil : doc
        themeChoice = theme
        caller = SurfaceCaller(name: name)
        stand = StandCardDoc.of(standOpen)
        let prefs = CardDock.read(UserDefaults.standard)
        chosen = stand?.chosen ?? prefs.place
        sizes = [.bottom: prefs.height, .right: prefs.width]
        dockOpen = stand?.expand ?? false
        liveCardSheets += 1
    }

    deinit { liveCardSheets -= 1 }

    var strings: Strings { Strings(language: snapshot?.language) }
    var cards: [Card] { snapshot?.cards ?? [] }
    var card: Card? { kind == .card ? cards.first { $0.path == current } : nil }
    var tabs: [CardTab] { card.map { CardTab.of($0, cards: cards, docs: docs) } ?? [.card] }
    /// The open tab's document, nil on the card's own tab and in the reader.
    var openDoc: Doc? { tabs.first { $0.key == active }?.doc }
    /// The reader's document, once the list names it.
    var readerDoc: Doc? { docs?.first { $0.path == current } }
    var standing: (orphan: Bool, stopped: Bool) { CardSheet.standing(of: current, in: snapshot) }
    /// Who answers on the open tab: the document's author, or the card's session.
    var author: DocAuthor? { card.flatMap { DocAuthor.of(openDoc, card: $0) } }
    var authorState: AuthorState? { author.map { AuthorState.of($0.short, in: snapshot) } }
    var place: DockPlace { CardDock.effective(chosen, width: stageWidth) }
    var findable: Bool { kind == .reader || openDoc != nil }

    func shown(_ field: String) -> String {
        if let value = pending[field] { return value }
        return Self.value(of: field, card)
    }

    private static func value(of field: String, _ card: Card?) -> String {
        guard let card else { return "" }
        return switch field {
        case "stage": card.stage ?? ""
        case "progress": String(card.progress)
        case "executor": card.workerExecutor
        case "repo": card.repo ?? ""
        default: ""
        }
    }

    // --- the stream, the list and the bodies ------------------------------------------------

    func load(_ page: String) {
        stop()
        endpoints = PanelEndpoints(page: page)
        caller.origin = endpoints?.origin
        guard let endpoints else { return }
        client = PanelClient(endpoints: endpoints)
        fontWriter = TerminalFontWriter(endpoints: endpoints)
        let url = kind == .card ? endpoints.snapshot.appending(queryItems: [URLQueryItem(name: "teams", value: "1")]) : endpoints.snapshot
        feed.start(url, apply: { [weak self] in self?.apply($0) }, lost: {})
        listDocs()
        if kind == .reader { readDocument(current) }
    }

    func stop() {
        feed.stop()
        fontWriter?.cancel()
        tasks.cancelAll()
        listing = false
        relist = false
        stopTerminal()
    }

    func apply(_ snap: Snapshot) {
        if let revision = snap.docsRevision, revision != docsRevision {
            // The first revision is the one the opening list answers for.
            let moved = docsRevision != nil
            docsRevision = revision
            if moved { docsMoved() }
        }
        if snap != snapshot { snapshot = snap }
        refresh()
    }

    /// Everything that follows from a new snapshot or list.
    func refresh() {
        guard kind == .card else { return }
        let card = self.card
        for (field, value) in pending where card.map({ Self.value(of: field, $0) == value }) ?? false {
            pending[field] = nil
        }
        // The tabs come from the card, so the document asked for waits for the
        // snapshot that brings it too: the list may answer first.
        if let name = wanted, docs != nil, card != nil {
            wanted = nil
            if let doc = docForLink(docs, name) ?? docs?.first(where: { $0.path == name }), tabs.contains(where: { $0.key == doc.path }) {
                active = doc.path
                readDocument(doc.path)
            }
        }
        if !tabs.contains(where: { $0.key == active }) { active = "card" }
        if let card, card != bodyFor { readCardBody(card) }
        if let terminal, let snapshot {
            terminal.strings = strings
            if terminal.cards != snapshot.cards { terminal.cards = snapshot.cards }
            terminal.configuredFontSize = snapshot.terminalFontSize
            recolour()
        }
        refreshDock()
    }

    private func listDocs() {
        guard let client else { return }
        if listing {
            relist = true
            return
        }
        listing = true
        relist = false
        tasks.run { [weak self] in
            var list: [Doc]?
            do { list = try await client.listDocs() } catch { list = nil }
            guard let self, !Task.isCancelled else { return }
            listing = false
            // No roots, or none readable: unknown rather than empty, or every
            // document link would be called broken.
            setDocs(list)
            if relist { listDocs() }
        }
    }

    func setDocs(_ list: [Doc]?) {
        docs = list
        refresh()
    }

    /// Something under the roots changed: the open tab's body is read again
    /// in place, the rest dropped until their tab is picked.
    private func docsMoved() {
        for path in bodies.keys {
            if path == active { readDocument(path, again: true) } else { bodies[path] = nil }
        }
        listDocs()
    }

    private func readDocument(_ path: String, again: Bool = false) {
        guard let client, again || bodies[path] == nil else { return }
        if !again { bodies[path] = .loading }
        tasks.run { [weak self] in
            let state: BodyState
            do throws(Refusal) { state = .text(try await client.document(path: path)) } catch { state = .failed(error.text) }
            guard let self, !Task.isCancelled else { return }
            bodies[path] = state
        }
    }

    private func readCardBody(_ card: Card) {
        guard let client else { return }
        let path = current
        // A body already shown stays until the new one arrives.
        if bodyFor?.path != card.path { cardBody = .loading }
        bodyFor = card
        tasks.run { [weak self] in
            let state: BodyState
            do throws(Refusal) { state = .text(try await client.cardBody(path: path)) } catch { state = .failed(error.text) }
            guard let self, !Task.isCancelled, current == path else { return }
            cardBody = state
        }
    }

    // --- moving ------------------------------------------------------------------------

    func pick(_ key: String) {
        guard key != active else { return }
        active = key
        // A document that could not be read is asked for again: what failed may be gone.
        if case .failed? = bodies[key] { bodies[key] = nil }
        if key != "card" { readDocument(key) }
        if !findable { find.open = false }
        refreshDock()
    }

    /// The sheet moves to another card, on its own tab. Answers in flight find
    /// current changed and drop themselves.
    func goTo(_ path: String) {
        guard kind == .card else { return openCard(path) }
        current = path
        active = "card"
        pending = [:]
        outcomes = [:]
        executorIssue = ""
        repoDraft = nil
        bodyFor = nil
        cardBody = .loading
        find.open = false
        refresh()
    }

    /// The reader moves to another document.
    func readOther(_ path: String) {
        current = path
        bodies[path] = nil
        readDocument(path)
    }

    /// A link in a body: a card, a document, or one of the card's attachments.
    func follow(_ url: URL) {
        switch BodyLink(url) {
        case .card(let name):
            if case .card(let path)? = CardSheet.follow(card: name, cards: cards) { goTo(path) }
        case .doc(let name):
            if kind == .reader {
                if let doc = docForLink(docs, name) { readOther(doc.path) }
                return
            }
            switch CardSheet.follow(doc: name, card: card, cards: cards, docs: docs) {
            case .tab(let path)?: pick(path)
            case .reader(let path)?: call("fleetdeckOpen", ["kind": "doc", "path": path])
            default: break
            }
        case nil:
            NSWorkspace.shared.open(url)
        }
    }

    // --- the fields ----------------------------------------------------------------------

    private(set) var updatingTeam = false
    private(set) var teamError = ""

    func resumeParticipant(_ job: Participant) {
        guard !updatingTeam, let client, let card, let id = card.id else { return }
        let body = ["action": "resume", "id": job.id, "card": id, "owner": card.session ?? ""]
        let path = current
        updatingTeam = true
        teamError = ""
        tasks.run { [weak self] in
            defer { self?.updatingTeam = false }
            do throws(Refusal) {
                try await client.updateTeam(body)
                if !Task.isCancelled, self?.current == path { self?.openParticipant(job.session) }
            } catch {
                if self?.current == path { self?.teamError = error.text }
            }
        }
    }

    func changeTeam(_ action: String, provider: String = "", job: String = "", role: String = "", text: String = "", to: String = "") {
        guard let client, let card, let id = card.id, !updatingTeam else { return }
        var request = ["action": action, "provider": provider, "id": job, "card": id, "owner": card.session ?? ""]
        if !role.isEmpty { request["role"] = role }
        if !text.isEmpty { request["text"] = text }
        if !to.isEmpty { request["to"] = to }
        updatingTeam = true
        teamError = ""
        tasks.run { [weak self] in
            defer { self?.updatingTeam = false }
            do throws(Refusal) {
                if action == "diff" {
                    let reply = try await client.queryTeam(request)
                    if let diff = reply.diff {
                        self?.teamDiffPreview = diff
                        self?.showingTeamDiff = true
                    }
                } else {
                    try await client.updateTeam(request)
                }
            } catch {
                if self?.card?.id == id { self?.teamError = error.text }
            }
        }
    }

    func requestCrossReview(_ provider: String) {
        guard let client, let card, let id = card.id, !updatingTeam else { return }
        let snap = snapshot
        updatingTeam = true
        teamError = ""
        tasks.run { [weak self] in
            defer { self?.updatingTeam = false }
            do throws(Refusal) {
                try await CrossReview.run(client: client, card: card, snapshot: snap, provider: provider)
            } catch {
                if self?.card?.id == id { self?.teamError = error.text }
            }
        }
    }

    func assignExecutor(_ value: String) {
        guard let client, let snapshot, pending["executor"] == nil,
              card?.executorChange(to: value, codexEnabled: snapshot.codexEnabled, junieEnabled: snapshot.junieEnabled, antigravityEnabled: snapshot.antigravityEnabled) == .assign else { return }
        let path = current
        nextToken += 1
        let token = nextToken
        writes["executor"] = token
        executorIssue = ""
        pending["executor"] = value
        let t = strings
        tasks.run { [weak self] in
            do throws(Refusal) {
                try await client.assignExecutor(path: path, executor: value, strings: t)
            } catch {
                guard let self, !Task.isCancelled, current == path, writes["executor"] == token else { return }
                pending["executor"] = nil
                executorIssue = error.text
            }
        }
    }

    func write(_ field: String, _ value: String) {
        guard let client, card != nil else { return }
        let path = current
        nextToken += 1
        let token = nextToken
        writes[field] = token
        outcomes[field] = nil
        pending[field] = value
        focusField = field
        let lang = strings.russian ? "ru" : "en"
        tasks.run { [weak self] in
            let result: Result<CardWrite, Refusal>
            do throws(Refusal) {
                result = .success(try await client.setCardField(path: path, field: field, value: value, expect: nil, lang: lang))
            } catch {
                result = .failure(error)
            }
            // Moved to another card, or edited again: the answer is about
            // something no longer on screen.
            guard let self, !Task.isCancelled, current == path, writes[field] == token else { return }
            let outcome = FieldOutcome.of(result, strings)
            if outcome?.written == false { pending[field] = nil }
            outcomes[field] = outcome
            focusField = field
        }
    }

    /// The repo is written on Enter or when the field is left; an unchanged one writes nothing.
    func commitRepo() {
        guard let draft = repoDraft else { return }
        repoDraft = nil
        let next = CardSheet.repoFromHome(draft)
        if next != shown("repo") { write("repo", next) }
    }

    // --- the bodies, drawn -------------------------------------------------------------------

    /// A body drawn, drawn again only when what goes into it changed: the
    /// card's in the card's type, a document's in the reading type.
    func rendered(_ slot: String, text: String, attachments: Bool, missing: Bool) -> NSAttributedString {
        let known = Set(cards.map(\.noteName))
        let docs = self.docs
        let key = [text, known.sorted().joined(separator: "\n"), docs?.map(\.path).joined(separator: "\n") ?? "-",
                   String(images.count), strings.russian ? "ru" : "en", String(missing && docs != nil)].joined(separator: "\u{1}")
        if let made = memo[slot], made.key == key { return made.body }
        let endpoints = self.endpoints
        let blocks = Markdown.parse(text, cards: known, docs: { docForLink(docs, $0) != nil },
                                    missingTitle: missing && docs != nil ? strings["card_doc_missing"] : nil,
                                    attachment: attachments ? { endpoints?.attachment($0)?.absoluteString } : nil)
        loadImages(blocks)
        let made = MarkdownRenderer.render(blocks, images: images, style: attachments ? .card : .doc)
        memo[slot] = (key, made)
        return made
    }

    private func loadImages(_ blocks: [MarkdownBlock]) {
        for url in Self.imageURLs(blocks) where images[url] == nil && !loadingImages.contains(url) {
            guard let target = URL(string: url) else { continue }
            loadingImages.insert(url)
            tasks.run { [weak self] in
                let data = try? await URLSession.shared.data(from: target).0
                guard let self, !Task.isCancelled, let data, let image = NSImage(data: data) else { return }
                images[url] = image
            }
        }
    }

    private static func imageURLs(_ blocks: [MarkdownBlock]) -> [String] {
        func walk(_ items: [MarkdownInline]) -> [String] {
            items.flatMap { item -> [String] in
                switch item {
                case .image(let url, _): [url]
                case .children(let blocks): imageURLs(blocks)
                case .italic(let inner), .strike(let inner), .bold(let inner), .cardLink(_, let inner), .docLink(_, let inner), .missingLink(let inner, _): walk(inner)
                default: []
                }
            }
        }
        return blocks.flatMap { block -> [String] in
            switch block {
            case .heading(_, let items), .paragraph(let items): walk(items)
            case .quote(let body): imageURLs(body)
            case .list(_, _, let items): items.flatMap(walk)
            case .table(let header, _, let rows): header.flatMap(walk) + rows.flatMap { $0.flatMap(walk) }
            case .code: []
            }
        }
    }

    // --- find --------------------------------------------------------------------------------

    func openFind() {
        guard findable else { return }
        find.open = true
        findFocus += 1
    }

    func closeFind() { find.open = false }

    func found(_ total: Int) {
        findTotal = total
        if find.current >= max(total, 1) { find.current = 0 }
    }

    func stepFind(_ by: Int) {
        guard findTotal > 0 else { return }
        find.current = (find.current + by + findTotal) % findTotal
    }

    // --- the author's session -----------------------------------------------------------------

    func setOpen(_ open: Bool) {
        dockOpen = open
        refreshDock()
    }

    func choose(_ place: DockPlace) {
        guard place == .bottom || stageWidth >= CardDock.rightMin else { return }
        chosen = place
        if stand == nil { CardDock.write(CardDock.placeKey, place.rawValue, defaults) }
        refreshDock()
    }

    /// The grip dragged: the size follows it, and is written down where the drag ends.
    func resize(_ pct: Double, done: Bool) {
        sizes[place] = pct
        if done, stand == nil {
            CardDock.write(place == .right ? CardDock.widthKey : CardDock.heightKey, String(Int(pct)), defaults)
        }
    }

    /// Attaches a terminal when the place is open and its author live, and
    /// again only when the author changes; lets it go otherwise.
    func refreshDock() {
        guard let author, let state = authorState, dockOpen, let endpoints,
              state == .stopped || CardDock.hasTerminal(state) else {
            stopTerminal()
            return
        }
        let sameSession = attachedShort == author.short
        if !sameSession || (state == .stopped && terminal != nil) {
            stopTerminal()
            attachedShort = author.short
            dockRequests.bind(author.short, endpoints, strings)
        }
        dockRequests.strings = strings
        // Keep the chat and its draft bound while the terminal is absent.
        guard state != .stopped else { return }
        if terminal != nil {
            dockRequests.pollRequests(snapshot)
            return flipOnStand()
        }
        if sameSession {
            if dockRequests.resumingTerminal {
                dockRequests.switchView(to: "terminal")
            }
            dockRequests.resumingTerminal = false
            resumeError = ""
        } else {
            dockRequests.configure(snapshot)
        }
        // No reconnect, as the page's xterm: folding and opening attaches anew.
        let made = LiveTerminal(endpoints: endpoints, short: author.short, reconnect: false, fontKey: dockFontKey,
                                strings: strings, palette: TerminalPalette(themeChoice: themeChoice, snapshot: snapshot))
        made.openCard = { [weak self] path in self?.goTo(path) }
        made.onFontStep = { [weak self] value in self?.fontWriter?.write(value) }
        made.onReady = { [weak self] in
            self?.attached = true
            self?.flipOnStand()
        }
        if let snapshot {
            made.cards = snapshot.cards
            made.configuredFontSize = snapshot.terminalFontSize
        }
        dockRequests.observe(made)
        terminal = made
    }

    /// The terminal is in its place with room: it attaches at the place's size.
    func placed(_ view: LiveTerminal) {
        guard view === terminal, opened !== view else { return }
        opened = view
        view.open()
    }

    /// carddoc-flip: beside, attached, then moved below as the operator did.
    private func flipOnStand() {
        guard stand?.flip == true, attached, !flipped, place == .right else { return }
        flipped = true
        chosen = .bottom
    }

    private func stopTerminal() {
        dockRequests.reset()
        resumeError = ""
        attachedShort = ""
        attached = false
        guard let terminal else { return }
        if let window = terminal.window, let responder = window.firstResponder as? NSView, responder.isDescendant(of: terminal) {
            window.makeFirstResponder(nil)
        }
        terminal.stop()
        terminal.removeFromSuperview()
        self.terminal = nil
    }

    func resume() {
        guard !resuming, !dockRequests.resumingChat, authorState == .stopped,
              let client, let short = author?.short else { return }
        dockRequests.resumingTerminal = true
        resumeError = ""
        tasks.run { [weak self] in
            do throws(Refusal) {
                try await client.resume(short: short)
                // refreshDock opens the terminal once the live snapshot arrives.
            } catch {
                guard let self, !Task.isCancelled, attachedShort == short, resuming else { return }
                dockRequests.resumingTerminal = false
                resumeError = error.text
            }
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

    // --- the window -----------------------------------------------------------------------------

    func call(_ binding: String, _ args: Any) { caller.call(binding, args) }
    func close() { call("fleetdeckSheet", "close") }
    func openCard(_ path: String) { call("fleetdeckOpen", ["kind": "card", "path": path]) }

    /// The card's session: the orchestrator's is its own panel.
    func openParticipant(_ short: String) {
        call("fleetdeckOpen", ["kind": "session", "short": short, "path": current])
    }

    func openSession(_ short: String) {
        if short == snapshot?.orchestratorSession { toOrchestrator() } else { call("fleetdeckOpen", ["kind": "session", "short": short]) }
    }

    func toOrchestrator() { call("fleetdeckOpen", ["kind": "orchestrator"]) }

    /// The review is the window's sheet in this one's place
    /// (NativeReviewSheet.swift); its way back opens this card again on this tab.
    func openReview() {
        var args: [String: Any] = ["kind": "review", "path": current]
        if active != "card" { args["doc"] = active }
        call("fleetdeckOpen", args)
    }

    func reveal(_ path: String) { revealInFinder(path) }
}


// --- drawing ------------------------------------------------------------------------------------
//
// In the page's design (web/app.css, #card-panel and what is in it), with the
// shared tokens of Design.swift.

/// The space every part of the sheet is measured in, for a stand.
private let sheetSpace = "card-sheet"

private extension View {
    /// Keeps where the view is, under key, for the stand's report. A box left
    /// from a view gone is never read: the report asks only for parts shown.
    func measured(_ model: CardSheetModel, _ key: String) -> some View {
        onGeometryChange(for: CGRect.self) { $0.frame(in: .named(sheetSpace)) } action: { model.boxes[key] = $0 }
    }
}

struct CardSheetRoot: View {
    let model: CardSheetModel

    var body: some View {
        VStack(alignment: .leading, spacing: Design.gap) {
            if model.kind == .reader {
                ReaderView(model: model)
            } else {
                CardHead(model: model)
                TabsRow(model: model)
                Stage(model: model)
            }
        }
        .padding(Design.gapLg)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(Design.surfaceRaised)
        .foregroundStyle(Design.text)
        .environment(\.accent, Accent(preset: model.snapshot?.accent))
        .coordinateSpace(.named(sheetSpace))
    }
}

/// A round icon button of the sheet's head (.btn .btn-icon .btn-md).
struct HeadButton: View {
    let glyph: String
    var symbol = false
    let words: String
    let action: () -> Void

    var body: some View {
        Button(action: action) { symbol ? AnyView(Image(systemName: glyph).font(Design.ui(Design.fsSm))) : AnyView(Text(glyph)) }
            .buttonStyle(RoundIconButtonStyle(size: Design.button, foreground: Design.textMuted))
            .help(words)
            .accessibilityLabel(words)
    }
}

/// The sheet's title (.card-title): the page's 17 px, bold.
private struct Title: View {
    let text: String

    var body: some View {
        Text(text).font(Design.ui(Design.fsMd, .bold)).lineLimit(1).truncationMode(.tail)
    }
}

private struct CardHead: View {
    @State private var changing = false
    let model: CardSheetModel

    var body: some View {
        let t = model.strings
        let card = model.card
        HStack(spacing: Design.gap) {
            Title(text: card?.displayTitle ?? WikiLinks.noteName(model.current))
            Spacer(minLength: Design.gap)
            if let card, ["new", "active", "blocked", "review"].contains(card.stage ?? ""), let snapshot = model.snapshot, let endpoints = model.endpoints {
                HeadButton(glyph: "arrow.left.arrow.right", symbol: true, words: t["switch_worker"]) { changing = true }
                    .sheet(isPresented: $changing) { TransferSheet(endpoints: endpoints, snapshot: snapshot, card: card) }
            }
            if let card, !(card.session ?? "").isEmpty, !(card.id ?? "").isEmpty {
                HeadButton(glyph: "checklist", symbol: true, words: t["review_open"]) { model.openReview() }
            }
            HeadButton(glyph: "✕", words: t["card_close"]) { model.close() }
        }
    }
}

/// The dot of a document's author (.card-tab-dot, .card-dock-dot): a hollow
/// ring for a session that is gone or not known.
struct StateDot: View {
    let state: AuthorState
    @Environment(\.accent) private var accent

    var body: some View {
        Group {
            switch state {
            case .dead, .unknown, .unreported: Circle().strokeBorder(Design.textFaint, lineWidth: 1.5)
            case .waiting: Circle().fill(Design.attn)
            case .stalled: Circle().fill(Design.danger)
            case .working, .idle: Circle().fill(Design.ok)
            case .orchestrator: Circle().fill(accent.color)
            case .stopped: Circle().fill(Design.textFaint)
            }
        }
        .frame(width: 8, height: 8)
    }
}

/// The card's tab and one per document, each with its author's dot, as
/// words over a rule with the open one underlined in the accent (.card-tabs);
/// the tabs that do not fit are counted on a menu listing every tab.
private struct TabsRow: View {
    let model: CardSheetModel
    @State private var ends: [String: CGFloat] = [:]
    @State private var row: CGFloat = 0

    var body: some View {
        let t = model.strings
        let tabs = model.tabs
        let hidden = CardTab.hidden(ends: tabs.map { Double(ends[$0.key] ?? 0) }, row: Double(row))
        HStack(spacing: 0) {
            ScrollViewReader { scroller in
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 2) {
                        ForEach(tabs, id: \.key) { tab in
                            TabButton(model: model, tab: tab)
                                .id(tab.key)
                                .onGeometryChange(for: CGFloat.self) { $0.frame(in: .named("tabs")).maxX } action: { ends[tab.key] = $0 }
                        }
                    }
                }
                .coordinateSpace(.named("tabs"))
                .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { row = $0 }
                .onChange(of: model.active) { _, key in withAnimation { scroller.scrollTo(key) } }
            }
            if hidden > 0 {
                Menu {
                    ForEach(tabs, id: \.key) { tab in Button(tab.label(t)) { model.pick(tab.key) } }
                } label: {
                    Text(CardTab.moreLabel(hidden, t)).font(Design.ui(Design.fsXs)).foregroundStyle(Design.textMuted)
                        .padding(.horizontal, 10).padding(.vertical, 6)
                }
                .menuStyle(.button)
                .buttonStyle(.plain)
                .menuIndicator(.hidden)
                .fixedSize()
            }
        }
        .overlay(alignment: .bottom) { Rectangle().fill(Design.border).frame(height: 1) }
    }
}

private struct TabButton: View {
    let model: CardSheetModel
    let tab: CardTab
    @Environment(\.accent) private var accent

    var body: some View {
        let t = model.strings
        let selected = tab.key == model.active
        let state = tab.doc.flatMap { DocAuthor.of($0, card: model.card) }.map { AuthorState.of($0.short, in: model.snapshot) }
        let label = tab.label(t)
        Button { model.pick(tab.key) } label: {
            HStack(spacing: 6) {
                if let state { StateDot(state: state) }
                // shortcut: cut by characters, not by the page's 26ch; a ScrollView
                // proposes no width, so a frame cannot truncate here.
                Text(label.count > 26 ? label.prefix(25) + "…" : label).lineLimit(1)
            }
            .font(Design.ui(Design.fsSm, selected ? .semibold : .regular))
            .foregroundStyle(selected ? Design.text : Design.textMuted)
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .overlay(alignment: .bottom) { Rectangle().fill(selected ? accent.color : .clear).frame(height: 2) }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(tab.doc?.displayTitle ?? "")
        .accessibilityLabel(state.map { "\(label) — \(t[$0.wordKey])" } ?? label)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

/// The open tab's pane and the author's place, below or beside it.
private struct Stage: View {
    let model: CardSheetModel

    var body: some View {
        GeometryReader { geo in
            let width = geo.size.width
            let place = CardDock.effective(model.chosen, width: Double(width))
            let shown = model.author != nil
            let size = CGFloat(model.sizes[place] ?? 50) / 100
            Group {
                if !shown {
                    Pane(model: model)
                } else if place == .bottom {
                    VStack(spacing: 0) {
                        Pane(model: model)
                        if model.dockOpen { Grip(model: model, place: .bottom) }
                        Dock(model: model, place: .bottom)
                            .frame(height: model.dockOpen ? geo.size.height * size : nil)
                            .padding(.top, model.dockOpen ? 0 : Design.gap)
                    }
                } else {
                    HStack(spacing: 0) {
                        Pane(model: model)
                        if model.dockOpen { Grip(model: model, place: .right) }
                        Dock(model: model, place: .right)
                            .frame(width: model.dockOpen ? width * size : CGFloat(CardDock.railWidth))
                            .padding(.leading, model.dockOpen ? 0 : Design.gap)
                    }
                }
            }
            .onAppear { model.stageWidth = Double(width) }
            .onChange(of: width) { _, now in
                model.stageWidth = Double(now)
                model.refreshDock()
            }
        }
        .measured(model, "stage")
    }
}

/// The grip between the document and the session (.card-dock-grip): 8 px of
/// nothing to drag.
private struct Grip: View {
    let model: CardSheetModel
    let place: DockPlace

    var body: some View {
        Color.clear
            .frame(width: place == .right ? 8 : nil, height: place == .bottom ? 8 : nil)
            .contentShape(Rectangle())
            .onHover { inside in (inside ? (place == .right ? NSCursor.columnResize : NSCursor.rowResize) : NSCursor.arrow).set() }
            .gesture(DragGesture(coordinateSpace: .named(sheetSpace))
                .onChanged { drag in size(drag.location, done: false) }
                .onEnded { drag in size(drag.location, done: true) })
    }

    private func size(_ point: CGPoint, done: Bool) {
        guard let stage = model.boxes["stage"] else { return }
        model.resize(CardDock.size(at: point, in: stage, place: place), done: done)
    }
}

private struct Pane: View {
    let model: CardSheetModel

    var body: some View {
        Group {
            if let doc = model.openDoc {
                DocPane(model: model, doc: doc)
            } else {
                CardPane(model: model)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .measured(model, "pane")
    }
}

// --- the card's own tab --------------------------------------------------------------------------

private enum Field: Hashable { case stage, progress, executor, repo }

private struct WorkerTransfer: Identifiable {
    let id = UUID()
    let card: Card
    let snapshot: Snapshot
    let target: String
}

/// The ground of a field's control (.card-field select, input): 34 high,
/// filled and rimmed, rounded 11.
private struct FieldGround: ViewModifier {
    func body(content: Content) -> some View {
        content
            .padding(.horizontal, 12)
            .frame(height: 34)
            .background(RoundedRectangle(cornerRadius: 11).fill(Design.field))
            .overlay(RoundedRectangle(cornerRadius: 11).strokeBorder(Design.border, lineWidth: 1))
            .contentShape(RoundedRectangle(cornerRadius: 11))
    }
}

/// The dot before a stage's value, in the board's column colour.
private func stageColour(_ stage: String, _ accent: Accent) -> Color {
    switch stage {
    case "active": accent.color
    case "review": Design.attn
    case "blocked": Design.danger
    case "done": Design.ok
    default: Design.textFaint
    }
}

private struct CardPane: View {
    let model: CardSheetModel
    @FocusState private var focus: Field?
    @State private var transfer: WorkerTransfer?
    @Environment(\.accent) private var accent

    var body: some View {
        let t = model.strings
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                if model.snapshot == nil {
                    Text(t["card_waiting"]).foregroundStyle(Design.textMuted)
                } else if let card = model.card {
                    if let error = card.parseError {
                        // A card that does not parse refuses every write: no controls.
                        Text("\(t["card_parse_error"]): \(error)").font(Design.ui(Design.fsSm)).foregroundStyle(Design.danger)
                            .textSelection(.enabled).padding(.bottom, 14)
                    } else {
                        fields(t).padding(.top, Design.gap).padding(.bottom, 14)
                    }
                    MetaRow(model: model, card: card).padding(.bottom, 14)
                    if model.snapshot?.teamEnabled == true, card.parseError == nil, card.id != nil {
                        TeamSection(model: model, card: card).padding(.bottom, 14)
                    }
                    DocumentsList(model: model, card: card)
                    outcomes(t)
                    cardText(t)
                    Backlinks(model: model)
                } else {
                    Text(t["card_gone"]).foregroundStyle(Design.textMuted)
                }
            }
            .padding(.trailing, Design.gap)
            .padding(.bottom, Design.gapLg)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .sheet(item: $transfer) { change in
            if let endpoints = model.endpoints {
                TransferSheet(endpoints: endpoints, snapshot: change.snapshot, card: change.card, selectedExecutor: change.target)
            }
        }
        .onChange(of: model.focusField) { _, field in
            focus = switch field {
            case "stage": .stage
            case "progress": .progress
            case "executor": .executor
            case "repo": .repo
            default: nil
            }
        }
        .onChange(of: focus) { was, _ in
            if was == .repo { model.commitRepo() }
        }
    }

    /// A field is its caption above its control, as in the new-card dialog.
    private func field(_ name: String, @ViewBuilder _ control: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            SectionLabel(text: name)
            control()
        }
    }

    @ViewBuilder
    private func fields(_ t: Strings) -> some View {
        ViewThatFits(in: .horizontal) {
            HStack(alignment: .top, spacing: 10) {
                stageAndProgress(t)
                executorField(t).frame(width: 154)
                repository(t).frame(minWidth: 200)
            }
            VStack(alignment: .leading, spacing: 10) {
                HStack(spacing: 10) { stageAndProgress(t) }
                HStack(spacing: 10) {
                    executorField(t).frame(width: 154)
                    repository(t)
                }
            }
        }
        if !model.executorIssue.isEmpty {
            Text(model.executorIssue).font(Design.ui(Design.fsSm)).foregroundStyle(Design.danger).textSelection(.enabled)
        }
    }

    @ViewBuilder
    private func stageAndProgress(_ t: Strings) -> some View {
        field(t["card_field_stage"]) { choice("stage", CardSheet.stages, .stage) }.frame(width: 150)
        field(t["card_field_progress"]) { choice("progress", CardSheet.progress, .progress) }.frame(width: 150)
    }

    private func executorField(_ t: Strings) -> some View {
        field(t["new_card_executor"]) {
            choice("executor", ["claude", "codex", "junie"] + (model.snapshot?.antigravityEnabled == true ? ["antigravity"] : []), .executor)
                .disabled(model.pending["executor"] != nil || !["claude", "codex", "junie", "antigravity"].contains { canChoose($0) })
                .accessibilityLabel(t["new_card_executor"])
        }
    }

    private func canChoose(_ target: String) -> Bool {
        model.card?.executorChange(to: target, codexEnabled: model.snapshot?.codexEnabled == true, junieEnabled: model.snapshot?.junieEnabled == true, antigravityEnabled: model.snapshot?.antigravityEnabled == true) != nil
    }

    private func chooseExecutor(_ target: String) {
        guard let card = model.card, let snapshot = model.snapshot,
              let action = card.executorChange(to: target, codexEnabled: snapshot.codexEnabled, junieEnabled: snapshot.junieEnabled, antigravityEnabled: snapshot.antigravityEnabled) else { return }
        switch action {
        case .assign: model.assignExecutor(target)
        case .transfer: transfer = WorkerTransfer(card: card, snapshot: snapshot, target: target)
        }
    }

    private func repository(_ t: Strings) -> some View {
        field(t["card_field_repo"]) {
            TextField(t["card_repo_home"], text: Binding(get: { model.repoDraft ?? model.shown("repo") },
                                                          set: { model.repoDraft = $0 }))
                .textFieldStyle(.plain)
                .font(Design.mono(12.5))
                .modifier(FieldGround())
                .focused($focus, equals: .repo)
                .onSubmit { model.commitRepo() }
        }
        .frame(maxWidth: .infinity)
    }

    /// A select drawn as the page's: the value, the stage's dot before it,
    /// the menu of choices on a press.
    private func choice(_ field: String, _ values: [String], _ id: Field) -> some View {
        let shown = model.shown(field)
        func title(_ value: String) -> String {
            guard id == .executor else { return value }
            if value == "antigravity" { return "Antigravity" }
            return value == "junie" ? (model.snapshot?.junieLabel(helper: false) ?? "Junie") : (value == "codex" ? "Codex" : "Claude Code")
        }
        return Menu {
            ForEach(CardSheet.choices(values, current: shown), id: \.value) { choice in
                Button(title(choice.value)) {
                    guard choice.value != shown else { return }
                    if id == .executor { chooseExecutor(choice.value) }
                    else { model.write(field, choice.value) }
                }
                .disabled(!choice.enabled || (id == .executor && !canChoose(choice.value)))
            }
        } label: {
            HStack(spacing: 8) {
                if field == "stage" { Circle().fill(stageColour(shown, accent)).frame(width: 7, height: 7) }
                Text(title(shown)).font(Design.ui(Design.fsSm)).foregroundStyle(Design.text).lineLimit(1)
                Spacer(minLength: 4)
                Image(systemName: "chevron.up.chevron.down").font(.system(size: 9, weight: .semibold)).foregroundStyle(Design.textMuted)
            }
            .modifier(FieldGround())
        }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .focused($focus, equals: id)
    }

    @ViewBuilder
    private func outcomes(_ t: Strings) -> some View {
        ForEach(["stage", "progress", "repo"], id: \.self) { field in
            if let outcome = model.outcomes[field] {
                ForEach(Array(outcome.lines(field: field, t).enumerated()), id: \.offset) { _, line in
                    Text(line.text).font(Design.ui(Design.fsSm)).foregroundStyle(line.error ? Design.danger : Design.attn)
                        .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                        .padding(.bottom, Design.gap)
                }
            }
        }
    }

    @ViewBuilder
    private func cardText(_ t: Strings) -> some View {
        switch model.cardBody {
        case .loading:
            Text(t["card_doc_loading"]).foregroundStyle(Design.textMuted)
        case .failed(let why):
            Text("\(t["card_doc_failed"]): \(why)").font(Design.ui(Design.fsSm)).foregroundStyle(Design.danger)
        case .text(let text):
            MarkdownFlow(text: model.rendered("card", text: text, attachments: true, missing: true)) { model.follow($0) }
                .padding(.top, Design.gap)
        }
    }
}

struct HelperChoices: View {
    let selected: [String]
    let codex: Bool
    let junie: Bool
    let antigravity: Bool
    let junieLabel: String
    let pick: (String) -> Void
    @Environment(\.accent) private var accent

    var body: some View {
        Flow(spacing: 6) {
            ForEach(["claude", "codex", "junie"] + (antigravity || selected.contains("antigravity") ? ["antigravity"] : []), id: \.self) { id in
                let on = selected.contains(id)
                let enabled = id == "claude" || (id == "codex" ? codex : (id == "antigravity" ? antigravity : junie))
                Button { pick(id) } label: {
                    HStack(spacing: 6) {
                        Image(systemName: on ? "checkmark.circle.fill" : "circle")
                            .foregroundStyle(on ? accent.color : Design.textFaint)
                        Text(id == "junie" ? junieLabel : (id == "antigravity" ? "Antigravity" : (id == "codex" ? "Codex" : "Claude Code")))
                            .font(Design.ui(Design.fsSm, .medium))
                            .foregroundStyle(on ? accent.strong : Design.textMuted)
                    }
                    .fixedSize()
                    .padding(.horizontal, 13).frame(height: 32)
                    .background(Capsule().fill(on ? accent.soft : Design.neutralSoft))
                    .overlay(Capsule().strokeBorder(on ? accent.color.opacity(0.32) : Design.border, lineWidth: 1))
                    .contentShape(Capsule())
                }
                .buttonStyle(.plain).disabled(!enabled && !on).opacity(enabled ? 1 : 0.55)
                .accessibilityAddTraits(on ? [.isSelected, .isToggle] : .isToggle)
            }
        }
    }
}

private struct TeamSection: View {
    let model: CardSheetModel
    let card: Card
    private var t: Strings { model.strings }
    private var team: CardTeam? { model.snapshot?.teams[card.id ?? ""] }
    private var jobs: [Participant] { team?.jobs ?? [] }
    private var allowed: [String] { team?.allowed ?? [] }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if card.stage != "done", let snap = model.snapshot {
                CrossReviewCard(card: card, snapshot: snap, strings: t, busy: model.updatingTeam,
                                start: { model.requestCrossReview($0) },
                                openReview: { model.openReview() },
                                openSession: { model.openParticipant($0) })
                Text(t["team_title"].uppercased())
                    .font(Design.ui(Design.fs2xs, .semibold)).tracking(0.8).foregroundStyle(Design.textFaint)
                HelperChoices(selected: allowed, codex: snap.codexEnabled, junie: snap.junieEnabled, antigravity: snap.antigravityEnabled,
                              junieLabel: snap.junieLabel(helper: true)) { id in
                    model.changeTeam(allowed.contains(id) ? "deny" : "allow", provider: id)
                }
                .disabled(model.updatingTeam)
            }
            if team?.paused == true {
                HStack(spacing: 8) {
                    Image(systemName: "pause.circle.fill").foregroundStyle(Design.attn)
                    Text(t["team_paused_hops"]).font(Design.ui(Design.fsXs)).foregroundStyle(Design.attn)
                    Spacer()
                    Button(t["team_resume_hops"]) { model.changeTeam("resumeTeam") }
                        .buttonStyle(ChipButtonStyle())
                        .disabled(model.updatingTeam)
                }
                .padding(8)
                .background(Design.attnSoft, in: RoundedRectangle(cornerRadius: 8))
            }
            if !model.teamError.isEmpty {
                Text(model.teamError).font(Design.ui(Design.fsSm)).foregroundStyle(Design.danger).textSelection(.enabled)
            }
            ForEach(jobs) { job in
                let session = model.snapshot?.sessions.first { $0.short == job.session }
                ParticipantRow(job: job, label: job.provider == "junie" ? "Junie" : t["executor_\(job.provider)"],
                               waiting: LiveState.of(job.session, in: model.snapshot) == .waiting,
                               retry: card.stage == "active" && card.session == job.owner && allowed.contains(job.provider),
                               busy: model.updatingTeam, t: t, lifecycle: session?.lifecycle,
                               canResume: card.stage != "done" && job.owner == card.session && allowed.contains(job.provider),
                               open: {
                                   if session?.isResumable == true { model.resumeParticipant(job) }
                                   else { model.openParticipant(job.session) }
                               }, reveal: { model.reveal(job.worktree) },
                               action: { model.changeTeam($0, job: job.id) })
            }
            if let messages = team?.messages, !messages.isEmpty {
                DisclosureGroup("\(t["team_tab_all"]) (\(messages.count))") {
                    VStack(alignment: .leading, spacing: 6) {
                        ForEach(messages.suffix(12)) { msg in
                            HStack(alignment: .firstTextBaseline, spacing: 6) {
                                Text("\(msg.from) → \(msg.to)").font(Design.mono(Design.fs2xs, .semibold))
                                Text(verbatim: msg.text).font(Design.ui(Design.fsXs)).textSelection(.enabled)
                            }
                        }
                    }
                    .padding(.top, 4)
                }
                .font(Design.ui(Design.fsXs))
                .foregroundStyle(Design.textMuted)
            }
        }
        .popover(isPresented: Binding(get: { model.showingTeamDiff }, set: { model.showingTeamDiff = $0 })) {
            if let diff = model.teamDiffPreview {
                VStack(alignment: .leading, spacing: 8) {
                    HStack {
                        Text(diff.worktree).font(Design.mono(Design.fsXs)).lineLimit(1).truncationMode(.middle)
                        Spacer()
                        Text("+\(diff.additions)").foregroundStyle(Design.ok).monospacedDigit()
                        Text("-\(diff.deletions)").foregroundStyle(Design.danger).monospacedDigit()
                    }
                    ScrollView {
                        Text(verbatim: diff.diff.isEmpty ? "Clean working tree" : diff.diff)
                            .font(Design.mono(Design.fs2xs))
                            .textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
                .padding(12)
                .frame(width: 560, height: 360)
            }
        }
    }
}

private struct ParticipantRow: View {
    let job: Participant
    let label: String
    let waiting, retry, busy: Bool
    let t: Strings
    var lifecycle: String? = nil
    var canResume = false
    let open, reveal: () -> Void
    let action: (String) -> Void
    @State private var expanded = false
    @Environment(\.accent) private var accent

    private var failureMessage: String {
        guard failed, !expanded else { return job.result }
        if job.result == "a Git checkout is required for helpers" { return t["team_no_git"] }
        if job.result.contains("junie-lite missing") { return t["set_junie_lite_missing"] }
        if job.result.contains("junie not found") { return t["team_junie_missing"] }
        if job.result.contains("executor unavailable") { return t["team_executor_unavailable"] }
        if job.result.contains("git rev-parse") { return t["team_git_unavailable"] }
        if job.result.contains("Participant stopped") { return t["team_incomplete"] }
        if job.result.contains("Participant reported") { return t["team_runtime_error"] }
        return job.result
    }
    private var failed: Bool { job.state == "failed" || job.state == "unknown" }
    private var status: String { job.state == "running" && (waiting || job.needsDelivery) ? "waiting" : job.state }
    private var color: Color {
        if failed { return Design.danger }
        if status == "completed" { return Design.ok }
        if status == "waiting" { return Design.attn }
        return status == "running" ? accent.strong : Design.textMuted
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 7) {
            Flow(spacing: 8) {
                Text(job.displayHandle).font(Design.mono(Design.fsXs, .semibold)).foregroundStyle(accent.strong)
                Text(label).font(Design.ui(Design.fsSm, .semibold))
                Badge(text: t["team_role_\(job.effectiveRole)"], fill: Design.neutralSoft, foreground: Design.textMuted)
                Badge(text: job.needsDelivery ? t["helper_unconfirmed"] : (failed && !job.hasTerminal ? t["team_before_start"] : t["team_\(status)"]),
                      fill: color.opacity(0.11), foreground: color, dot: true)
                if let add = job.additions, let del = job.deletions, (add > 0 || del > 0) {
                    Text("+\(add) -\(del)").font(Design.mono(Design.fs2xs)).foregroundStyle(Design.textMuted)
                }
                if job.integrated == true {
                    Badge(text: t["team_integrated"], fill: Design.okSoft, foreground: Design.ok)
                }
                if !job.worktree.isEmpty && job.pruned != true {
                    Button(t["team_diff"]) { action("diff") }.buttonStyle(ChipButtonStyle()).disabled(busy)
                    if !job.isReadOnly && job.integrated != true {
                        Button(t["team_integrate"]) { action("integrate") }.buttonStyle(ChipButtonStyle()).disabled(busy)
                    }
                }
                if job.hasTerminal && lifecycle != "dead" {
                    let stopped = lifecycle == "stopped"
                    Button(action: open) {
                        Label(t[stopped ? "dock_resume" : "team_terminal"], systemImage: stopped ? "play.fill" : "terminal")
                    }.buttonStyle(ChipButtonStyle()).disabled(stopped && (busy || !canResume))
                }
                if job.canRetry && retry {
                    Button { action("retry") } label: { Label(t["team_retry"], systemImage: "arrow.clockwise") }
                        .buttonStyle(ChipButtonStyle()).disabled(busy)
                }
                if job.hasTerminal && lifecycle == "live" && ["running", "unknown", "completed", "failed"].contains(job.state) {
                    Button(t["team_stop"]) { action("stop") }.buttonStyle(ChipButtonStyle()).disabled(busy)
                }
                if !job.worktree.isEmpty {
                    Button(action: reveal) { Image(systemName: "folder") }.buttonStyle(ChipButtonStyle()).help(job.worktree)
                }
                Button { expanded.toggle() } label: {
                    Label(t["team_details"], systemImage: expanded ? "chevron.up" : "chevron.down")
                }.buttonStyle(ChipButtonStyle())
            }
            Text(job.task).font(Design.ui(Design.fsSm)).foregroundStyle(Design.textMuted)
                .lineLimit(expanded ? nil : 1).textSelection(.enabled)
            if job.needsDelivery {
                Text(t["helper_check_delivery"]).font(Design.ui(Design.fsSm)).foregroundStyle(Design.attn)
            }
            if !job.result.isEmpty {
                let reason = failureMessage
                Text(reason).font(Design.ui(Design.fsSm)).foregroundStyle(failed ? Design.danger : Design.text)
                    .lineLimit(expanded ? nil : 2).textSelection(.enabled)
            }
            if expanded && !job.worktree.isEmpty {
                Text(job.worktree).font(Design.mono(Design.fsXs)).foregroundStyle(Design.textFaint).textSelection(.enabled)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading).padding(12)
        .background(Design.field, in: RoundedRectangle(cornerRadius: Design.radius))
        .overlay(RoundedRectangle(cornerRadius: Design.radius).strokeBorder(Design.border, lineWidth: 1))
    }
}

/// The row under the fields (.card-meta): the card's number, its session's
/// chip, and how that session is.
private struct MetaRow: View {
    let model: CardSheetModel
    let card: Card
    @Environment(\.accent) private var accent

    var body: some View {
        let t = model.strings
        let standing = model.standing
        let session = card.session ?? ""
        Flow(spacing: 6) {
            if card.parseError == nil {
                let number = CardSheet.number(card, t)
                if number.numbered {
                    Text(number.text).font(Design.mono(Design.fsXs)).foregroundStyle(Design.text)
                        .padding(.horizontal, 9).frame(height: 24)
                        .background(Capsule().fill(Design.neutralSoft))
                        .help(number.hint)
                } else {
                    Text(number.text).font(Design.ui(Design.fsSm)).italic().foregroundStyle(Design.textFaint).help(number.hint)
                }
            }
            if !session.isEmpty {
                if CardSheet.canJump(card, orphan: standing.orphan, stopped: standing.stopped) {
                    Button { model.openSession(session) } label: {
                        HStack(spacing: 4) {
                            Text(session).font(Design.mono(Design.fsXs))
                            Text("↗").font(Design.ui(Design.fsXs))
                        }
                    }
                    .buttonStyle(ChipButtonStyle())
                } else {
                    Text(session).font(Design.mono(Design.fsXs)).frame(height: 24)
                }
            }
            if ["junie", "antigravity"].contains(card.workerExecutor), !session.isEmpty, !standing.orphan, !standing.stopped,
               card.stage != "done", model.snapshot?.teamEnabled == true {
                Button(t["team_stop"]) { model.changeTeam("stopWorker") }
                    .buttonStyle(ChipButtonStyle()).disabled(model.updatingTeam)
            }
            if standing.orphan { Badge(text: t["session_dead"], dot: true) }
            if standing.stopped { Badge(text: t["session_stopped"], dot: true) }
            if !session.isEmpty, !standing.orphan, !standing.stopped, let live = LiveState.of(session, in: model.snapshot) {
                switch live {
                case .working: Badge(text: t[live.wordKey], fill: accent.soft, foreground: accent.color, dot: true)
                case .waiting: Badge(text: t[live.wordKey], fill: Design.attnSoft, foreground: Design.attn, dot: true)
                case .stalled, .idle, .unreported: Badge(text: t[live.wordKey], dot: true)
                }
            }
        }
    }
}

/// The card's documents (.card-docs): a caption and a chip each, the links
/// that open nothing as words with why, ruled off from the body.
private struct DocumentsList: View {
    let model: CardSheetModel
    let card: Card

    var body: some View {
        let t = model.strings
        let documents = documentsOf(card, cards: model.cards, docs: model.docs)
        let broken = brokenLinksOf(card, cards: model.cards, docs: model.docs)
        if !documents.isEmpty || !broken.isEmpty {
            Flow(spacing: 6) {
                SectionLabel(text: t["card_docs"]).padding(.trailing, 4)
                ForEach(documents, id: \.path) { doc in
                    Button(doc.displayTitle) { model.pick(doc.path) }.buttonStyle(ChipButtonStyle())
                }
                ForEach(broken, id: \.self) { name in
                    (Text(name).foregroundStyle(Design.textFaint) + Text(" — \(t["card_doc_missing"])").foregroundStyle(Design.textMuted))
                        .font(Design.ui(Design.fsXs))
                }
            }
            .padding(.bottom, 14)
            .overlay(alignment: .bottom) { Rectangle().fill(Design.border).frame(height: 1) }
            .padding(.bottom, 14)
        }
    }
}

/// The cards linking to this one (.card-backlinks): a caption and a chip each.
private struct Backlinks: View {
    let model: CardSheetModel

    var body: some View {
        let backlinks = CardSheet.backlinks(to: model.current, in: model.cards)
        if !backlinks.isEmpty {
            Flow(spacing: 6) {
                SectionLabel(text: model.strings["backlinks"]).padding(.trailing, 4)
                ForEach(backlinks, id: \.path) { card in
                    Button(card.displayTitle) { model.goTo(card.path ?? "") }.buttonStyle(ChipButtonStyle())
                }
            }
            .padding(.top, Design.gapLg)
        }
    }
}

// --- a document ----------------------------------------------------------------------------------

/// The cards linking to a document (doccards.js): a caption, and a chip each
/// of the card's number and title.
private struct DocCardsRow: View {
    let model: CardSheetModel
    let cards: [Card]
    let open: (String) -> Void

    var body: some View {
        let t = model.strings
        if !cards.isEmpty {
            Flow(spacing: 6) {
                SectionLabel(text: t["doc_cards"]).padding(.trailing, 4)
                ForEach(cards, id: \.path) { card in
                    let number = CardSheet.number(card, t)
                    Button { open(card.path ?? "") } label: {
                        HStack(spacing: 6) {
                            Text(number.text)
                                .font(number.numbered ? Design.mono(Design.fs2xs) : Design.ui(Design.fs2xs).italic())
                                .foregroundStyle(number.numbered ? Design.textMuted : Design.textFaint)
                                .help(number.hint)
                            Text(card.displayTitle)
                        }
                    }
                    .buttonStyle(ChipButtonStyle())
                }
            }
        }
    }
}

/// The reading width of a document's body (.card-doc-body's 80ch).
private let readingWidth: CGFloat = 700

private struct DocPane: View {
    let model: CardSheetModel
    let doc: Doc

    var body: some View {
        let t = model.strings
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: Design.gapSm) {
                Text(doc.displayTitle).font(Design.ui(Design.fsMd, .bold)).textSelection(.enabled)
                DocCardsRow(model: model, cards: cardsLinkingTo(doc, cards: model.cards, docs: model.docs)) { model.goTo($0) }
                if let author = DocAuthor.of(doc, card: model.card) {
                    Text(author.line(t)).font(Design.ui(Design.fsXs)).foregroundStyle(Design.textMuted)
                }
            }
            .padding(.top, Design.gapSm)
            .padding(.bottom, Design.gap)
            .frame(maxWidth: .infinity, alignment: .leading)
            .overlay(alignment: .bottom) { Rectangle().fill(Design.border).frame(height: 1) }
            HStack(spacing: Design.gap) {
                Text(doc.path).font(Design.mono(Design.fs2xs)).foregroundStyle(Design.textFaint).lineLimit(1).truncationMode(.middle)
                    .textSelection(.enabled)
                Button(t["docs_reveal"]) { model.reveal(doc.path) }.buttonStyle(CapsuleButtonStyle())
            }
            .padding(.top, Design.gap)
            .padding(.bottom, 10)
            DocBody(model: model, state: model.bodies[doc.path], slot: doc.path, missing: true)
        }
    }
}

/// A document's body under its head, with the find bar over it: the text
/// moves down from under the bar while it is open, as the page's did.
private struct DocBody: View {
    let model: CardSheetModel
    let state: BodyState?
    let slot: String
    let missing: Bool

    var body: some View {
        let t = model.strings
        switch state {
        case .failed(let why)?:
            Text("\(t[model.kind == .reader ? "doc_open_failed" : "card_doc_failed"]): \(why)")
                .font(Design.ui(Design.fsSm)).foregroundStyle(Design.danger)
            Spacer()
        case .text(let text)?:
            let body = model.rendered(slot, text: documentBody(text), attachments: false, missing: missing)
            ZStack(alignment: .topTrailing) {
                MarkdownScroll(text: body, find: model.find, maxWidth: readingWidth, onLink: { model.follow($0) },
                               found: { model.found($0) })
                    .padding(.top, model.find.open ? 46 : 0)
                if model.find.open { FindBar(model: model).padding(.trailing, 14) }
            }
        default:
            Text(t[model.kind == .reader ? "doc_opening" : "card_doc_loading"]).font(Design.ui(Design.fsXs)).foregroundStyle(Design.textMuted)
            Spacer()
        }
    }
}

/// The find bar (.find-bar): a frosted pill at the document's top right.
private struct FindBar: View {
    let model: CardSheetModel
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
                Button { model.stepFind(-1) } label: { Text("↑") }.help(t["find_prev"]).accessibilityLabel(t["find_prev"])
                Button { model.stepFind(1) } label: { Text("↓") }.help(t["find_next"]).accessibilityLabel(t["find_next"])
                Button { model.closeFind() } label: { Text("×") }.help(t["find_close"]).accessibilityLabel(t["find_close"])
            }
            .buttonStyle(RoundIconButtonStyle())
        }
        .padding(.leading, 12)
        .padding(.trailing, 6)
        .frame(height: 38)
        .background(.ultraThinMaterial, in: shape)
        .background(Design.surfaceOnGlass, in: shape)
        .overlay(shape.strokeBorder(Design.glassControlEdge, lineWidth: 0.5))
        .shadow(color: Design.shadow, radius: 12, y: 4)
        .onAppear { focused = true }
        .onChange(of: model.findFocus) { _, _ in focused = true }
    }
}

// --- the author's session --------------------------------------------------------------------------

/// The author's place (.card-dock): a rounded box on the surface, its handle
/// on top and the terminal or a note under it; folded beside the document, a
/// narrow rail.
private struct Dock: View {
    let model: CardSheetModel
    let place: DockPlace

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: Design.radiusLg)
        Group {
            if !model.dockOpen && place == .right {
                Rail(model: model)
            } else {
                VStack(spacing: 0) {
                    DockHandle(model: model, place: place)
                    if model.dockOpen {
                        DockBody(model: model)
                    }
                }
            }
        }
        .background(Design.surface)
        .clipShape(shape)
        .overlay(shape.strokeBorder(Design.border, lineWidth: 1))
        .measured(model, "dock")
    }
}

/// Folded beside the document: the round button that unfolds it, and the
/// session's two-letter mark, which opens it too.
private struct Rail: View {
    let model: CardSheetModel
    @Environment(\.accent) private var accent

    var body: some View {
        let t = model.strings
        let short = model.author?.short ?? ""
        let session = model.snapshot?.sessions.first { $0.short == short }
        let state = model.authorState ?? .unknown
        let mark = RoundedRectangle(cornerRadius: Design.radiusSm)
        VStack(spacing: Design.gap) {
            Button { model.setOpen(true) } label: {
                Text("«").font(Design.ui(Design.fsMd, .semibold)).foregroundStyle(accent.strong)
                    .frame(width: 40, height: 40)
                    .background(Circle().fill(Design.glassControl))
                    .overlay(Circle().strokeBorder(Design.glassControlEdge, lineWidth: 0.5))
                    .contentShape(Circle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(t["dock_open"])
            .measured(model, "control")
            Button { model.setOpen(true) } label: {
                Text(session.map(sessionMark) ?? String(short.prefix(2)).uppercased())
                    .font(Design.ui(Design.fs2xs, .bold))
                    .tracking(0.33)
                    .foregroundStyle(state == .waiting ? Color.white : state == .stalled ? Design.textMuted : Design.text)
                    .frame(width: 34, height: 30)
                    .background(mark.fill(state == .waiting ? Design.danger : state == .stalled ? Design.surface : Design.surfaceRaised))
                    .overlay(mark.strokeBorder(state == .waiting ? Design.danger : Design.borderStrong,
                                               style: StrokeStyle(lineWidth: 1, dash: state == .stalled ? [3, 2] : [])))
                    .contentShape(mark)
            }
            .buttonStyle(.plain)
            .help("\(session?.title ?? short) — \(t["dock_state_\(state.rawValue)"])")
            Spacer()
        }
        .padding(.vertical, Design.gapSm)
        .frame(maxWidth: .infinity)
    }
}

/// The handle (.card-dock-handle): who and what on one line, the places and
/// the fold beside them, or under them where both do not fit.
private struct DockHandle: View {
    let model: CardSheetModel
    let place: DockPlace

    var body: some View {
        let t = model.strings
        let state = model.authorState ?? .unknown
        let short = model.author?.short ?? ""
        let session = model.snapshot?.sessions.first { $0.short == short }
        let name = session?.label.flatMap { $0.isEmpty ? nil : $0 } ?? session?.name ?? ""
        let room = model.stageWidth >= CardDock.rightMin
        ViewThatFits(in: .horizontal) {
            HStack(spacing: Design.gap) { about(t, state, short, name, session); Spacer(minLength: Design.gap); controls(t, room) }
            VStack(alignment: .leading, spacing: 6) { about(t, state, short, name, session); controls(t, room) }
        }
        .font(Design.ui(Design.fsXs))
        .padding(.horizontal, 10)
        .padding(.vertical, 6)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Design.surfaceHover)
    }

    private func about(_ t: Strings, _ state: AuthorState, _ short: String, _ name: String, _ session: Session?) -> some View {
        HStack(spacing: Design.gap) {
            StateDot(state: state)
            Text(short).font(Design.mono(Design.fsXs)).fixedSize()
            if !name.isEmpty { Text(name).fontWeight(.semibold).truncationMode(.tail) }
            Text(t["dock_state_\(state.rawValue)"]).fontWeight(.semibold)
                .foregroundStyle(state == .waiting ? Design.attn : Design.text).fixedSize()
            if state == .waiting, let needs = session?.needs, !needs.isEmpty {
                Text(needs).foregroundStyle(Design.textMuted).truncationMode(.tail)
            }
        }
        .lineLimit(1)
    }

    private func controls(_ t: Strings, _ room: Bool) -> some View {
        HStack(spacing: Design.gap) {
            if model.dockOpen, model.author != nil {
                if model.authorState == .stopped {
                    Button {
                        model.resume()
                    } label: {
                        Label(t[model.resuming ? "dock_resuming" : "resume"], systemImage: "terminal")
                    }
                    .buttonStyle(CapsuleButtonStyle(height: Design.button, primary: true))
                    .disabled(model.resuming || model.dockRequests.resumingChat)
                    .help(t["resume_hint"])
                } else {
                    SessionViewToggle(model: model.dockRequests, strings: t)
                }
            }
            HStack(spacing: 2) {
                Button("⬓") { model.choose(.bottom) }
                    .buttonStyle(CapsuleButtonStyle(primary: place == .bottom))
                    .accessibilityLabel(t["dock_bottom"]).help(t["dock_bottom"])
                Button("◨") { model.choose(.right) }
                    .buttonStyle(CapsuleButtonStyle(primary: place == .right))
                    .disabled(!room)
                    .accessibilityLabel(t["dock_right"]).help(room ? t["dock_right"] : t["dock_right_no_room"])
            }
            Button(model.dockOpen ? t["dock_close"] : t["dock_open"]) { model.setOpen(!model.dockOpen) }
                .buttonStyle(CapsuleButtonStyle())
                .measured(model, "control")
        }
        .fixedSize()
    }
}

private struct DockBody: View {
    let model: CardSheetModel

    var body: some View {
        let t = model.strings
        let state = model.authorState ?? .unknown
        Group {
            if CardDock.hasTerminal(state) || state == .stopped {
                if let leadShort = model.author?.short, let api = model.endpoints {
                    let jobs = (model.card?.id).flatMap { model.snapshot?.teams[$0]?.jobs } ?? []
                    let activeShort = (!model.selectedDockSession.isEmpty && jobs.contains { $0.session == model.selectedDockSession })
                        ? model.selectedDockSession : leadShort
                    VStack(spacing: 0) {
                        if !model.resumeError.isEmpty {
                            Text(model.resumeError).font(Design.ui(Design.fsXs)).foregroundStyle(Design.danger)
                        }
                        if !jobs.isEmpty {
                            ScrollView(.horizontal, showsIndicators: false) {
                                HStack(spacing: 6) {
                                    Button("★ @lead") { model.selectedDockSession = "" }
                                        .buttonStyle(CapsuleButtonStyle(height: 24, primary: activeShort == leadShort))
                                    ForEach(jobs.filter { !$0.session.isEmpty }) { job in
                                        Button("\(job.displayHandle) · \(job.provider)") { model.selectedDockSession = job.session }
                                            .buttonStyle(CapsuleButtonStyle(height: 24, primary: activeShort == job.session))
                                    }
                                }
                                .padding(.horizontal, 10)
                                .padding(.vertical, 5)
                            }
                            Divider()
                        }
                        ExecutorChat(short: activeShort, endpoints: api, strings: t, snapshot: model.snapshot,
                                     pending: model.dockRequests,
                                     terminal: activeShort == leadShort ? model.terminal : nil,
                                     placed: model.placed,
                                     onOpenCard: { model.openCard($0) })
                            .id(activeShort)
                            .padding(model.dockRequests.terminalMode && activeShort == leadShort ? 0 : Design.gapSm)
                            .measured(model, "term")
                    }
                } else {
                    Color.clear.measured(model, "term")
                }
            } else {
                VStack(alignment: .leading, spacing: Design.gap) {
                    switch state {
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
}

// --- the reader -------------------------------------------------------------------------------------

private struct ReaderView: View {
    let model: CardSheetModel

    var body: some View {
        let t = model.strings
        HStack(spacing: Design.gap) {
            Title(text: model.readerDoc?.displayTitle ?? WikiLinks.noteName(model.current))
            Spacer(minLength: Design.gap)
            HeadButton(glyph: "✕", words: t["reader_close"]) { model.close() }
        }
        DocCardsRow(model: model, cards: cardsLinkingTo(model.readerDoc, cards: model.cards, docs: model.docs)) { model.openCard($0) }
        DocBody(model: model, state: model.bodies[model.current], slot: model.current, missing: false)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .measured(model, "pane")
    }
}

// --- the sheet ----------------------------------------------------------------------------------------

/// The hosting view the sheet's keys start from: it takes the first responder.
final class CardSheetHost: NSHostingView<CardSheetRoot> {
    override var acceptsFirstResponder: Bool { true }
}

/// What the stand's report says of a rectangle, rounded to a tenth as the page's was.
private func boxJSON(_ r: CGRect?) -> Any {
    guard let r else { return NSNull() }
    let tenth = { (v: CGFloat) in (Double(v) * 10).rounded() / 10 }
    return ["x": tenth(r.minX), "y": tenth(r.minY), "w": tenth(r.width), "h": tenth(r.height)]
}

@MainActor
private final class NativeCardSheet {
    let model: CardSheetModel
    let host: CardSheetHost
    private weak var scrim: SheetScrim?
    private var monitor: Any?
    private var standTimer: Timer?
    private var standSaid = ""

    init(container: NSView, name: String, kind: CardSheetModel.Kind, path: String, doc: String, theme: String,
         onStand: Bool, standOpen: String) {
        model = CardSheetModel(kind: kind, name: name, path: path, doc: doc, theme: theme, standOpen: onStand ? standOpen : "")
        host = CardSheetHost(rootView: CardSheetRoot(model: model))
        host.sizingOptions = []
        host.frame = container.bounds
        host.autoresizingMask = [.width, .height]
        container.addSubview(host)
        // A press on the dimmed board closes this sheet, as one outside the page's did.
        scrim = container.superview?.subviews.lazy.compactMap { $0 as? SheetScrim }.first
        scrim?.onPress = { [weak model] in model?.close() }
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
            MainActor.assumeIsolated { self?.key(event) ?? false } ? nil : event
        }
        guard onStand else { return }
        standTimer = Timer.scheduledTimer(withTimeInterval: 0.5, repeats: true) { [weak self] _ in
            MainActor.assumeIsolated { self?.reportOnStand() }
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

    /// Esc closes the find bar from its field and the sheet from anywhere
    /// else but the terminal, where it is the session's; Cmd+F opens the find
    /// bar over a document; Left and Right move between tabs when no control
    /// has the keys.
    func key(_ event: NSEvent) -> Bool {
        guard let responder = ours(event) else { return false }
        if event.keyCode == 53 {
            if let input = responder as? ChatTextView {
                if input.hasMarkedText() { return false }
                if input.keyAction?(event) == true { return true }
            }
            if model.dockRequests.chatDraft?.dismissMenu() == true { return true }
        }
        let inTerminal = (model.terminal.map { (responder as? NSView)?.isDescendant(of: $0) ?? false }) ?? false
        let inField = (responder as? NSTextView)?.isFieldEditor == true
        let flags = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
        if event.keyCode == 53 {
            if inTerminal { return false }
            if inField, model.find.open, model.findable {
                model.closeFind()
                host.window?.makeFirstResponder(host)
            } else {
                model.close()
            }
            return true
        }
        if flags == .command, event.charactersIgnoringModifiers?.lowercased() == "f", model.findable {
            model.openFind()
            return true
        }
        if flags.contains(.shift), event.keyCode == 36, inField, model.find.open {
            model.stepFind(-1)
            return true
        }
        guard responder === host, model.kind == .card, event.keyCode == 123 || event.keyCode == 124 else { return false }
        if let key = CardTab.step(from: model.active, by: event.keyCode == 124 ? 1 : -1, in: model.tabs) { model.pick(key) }
        return true
    }

    private var focused: Bool {
        guard let terminal = model.terminal else { return false }
        return terminal.window?.firstResponder === terminal.terminal
    }

    /// The page's card sheet report, field for field and in its order: a
    /// stand's script reads it with patterns (scripts/ci-window-stand.sh).
    func report() -> String {
        let b = model.boxes
        let shown = model.author != nil && b["dock"] != nil
        var terminal: Any = NSNull()
        if shown, let term = b["term"] ?? (model.dockOpen ? nil : CGRect.zero) {
            var t: [(String, Any)] = [("open", model.dockOpen), ("attached", model.attached)]
            var screen: Any = NSNull()
            if let view = model.terminal?.terminal, view.window != nil { screen = boxJSON(view.convert(view.bounds, to: host)) }
            t.append(("screen", screen))
            if let box = boxJSON(term) as? [String: Double] {
                for k in ["x", "y", "w", "h"] { t.append((k, box[k] ?? 0)) }
            }
            terminal = t
        }
        var body: Any = NSNull()
        if let doc = model.openDoc, case .text? = model.bodies[doc.path] {
            body = String(drawnBody(doc.path).trimmingCharacters(in: .whitespacesAndNewlines).prefix(300))
        }
        let author: Any = shown ? [("short", model.author?.short ?? ""), ("from", model.author?.from == .document ? "document" : "card")] as [(String, Any)] : NSNull()
        let pairs: [(String, Any)] = [
            ("report", "cardSheet"), ("open", true), ("stage", boxJSON(b["stage"])), ("pane", boxJSON(b["pane"])),
            ("dock", shown ? boxJSON(b["dock"]) : NSNull()), ("terminal", terminal),
            ("place", model.author != nil ? model.place.rawValue : "bottom"),
            ("chosen", model.author != nil ? model.chosen.rawValue : NSNull()), ("tab", model.active), ("author", author),
            ("control", shown ? boxJSON(b["control"]) : NSNull()), ("body", body),
        ]
        return orderedJSON(pairs)
    }

    /// The open document's text as drawn.
    private func drawnBody(_ path: String) -> String {
        guard case .text(let text)? = model.bodies[path] else { return "" }
        return model.rendered(path, text: documentBody(text), attachments: false, missing: true).string
    }

    private func reportOnStand() {
        guard model.endpoints != nil, model.kind == .card else { return }
        let text = report()
        guard text != standSaid, let value = try? JSONSerialization.jsonObject(with: Data(text.utf8)) else { return }
        standSaid = text
        model.call("fleetdeckStandReport", value)
    }

    /// One of the window's messages: theme.
    func receive(_ json: String) {
        guard let message = (try? JSONSerialization.jsonObject(with: Data(json.utf8))) as? [String: Any] else { return }
        if message["type"] as? String == "theme" { model.setTheme(message["choice"] as? String ?? "") }
    }

    func focus() { host.window?.makeFirstResponder(host) }

    func destroy() {
        standTimer?.invalidate()
        standTimer = nil
        if let monitor { NSEvent.removeMonitor(monitor) }
        monitor = nil
        scrim?.onPress = nil
        model.stop()
        if let window = host.window, let responder = window.firstResponder as? NSView, responder.isDescendant(of: host) {
            window.makeFirstResponder(nil)
        }
        host.removeFromSuperview()
    }

    /// The tests' view of the sheet.
    func state() -> String {
        host.layoutSubtreeIfNeeded()
        let state: [String: Any] = [
            "kind": model.kind.rawValue, "current": model.current, "active": model.active,
            "tabs": model.tabs.map(\.key), "author": model.author?.short ?? "", "terminal": model.terminal != nil,
            "body": model.cardBody == .loading ? "loading" : "read", "scrim": scrim?.onPress != nil,
        ]
        let data = (try? JSONSerialization.data(withJSONObject: state, options: [.sortedKeys])) ?? Data()
        return String(decoding: data, as: UTF8.self)
    }
}

/// JSON of pairs in their order, nested pair lists as objects, NSNull as null.
private func orderedJSON(_ value: Any) -> String {
    if let pairs = value as? [(String, Any)] {
        return "{" + pairs.map { "\(orderedJSON($0.0)):\(orderedJSON($0.1))" }.joined(separator: ",") + "}"
    }
    if let dict = value as? [String: Double] {
        return orderedJSON(["x", "y", "w", "h"].compactMap { k in dict[k].map { (k, $0 as Any) } } as [(String, Any)])
    }
    if value is NSNull { return "null" }
    if let flag = value as? Bool { return flag ? "true" : "false" }
    // The shortest spelling, as the page's tenths read: 426.7, not 426.69999999999999.
    if let number = value as? Double { return number == number.rounded() ? String(Int(number)) : "\(number)" }
    let data = (try? JSONSerialization.data(withJSONObject: value, options: [.fragmentsAllowed, .withoutEscapingSlashes])) ?? Data("null".utf8)
    return String(decoding: data, as: UTF8.self)
}

private func cardSheet(_ pointer: UnsafeMutableRawPointer) -> NativeCardSheet {
    Unmanaged<NativeCardSheet>.fromOpaque(pointer).takeUnretainedValue()
}

@_cdecl("fd_native_card_create")
public func nativeCardCreate(_ container: UnsafeMutableRawPointer, _ name: UnsafePointer<CChar>, _ kind: UnsafePointer<CChar>,
                             _ path: UnsafePointer<CChar>, _ doc: UnsafePointer<CChar>, _ theme: UnsafePointer<CChar>,
                             _ onStand: Int32, _ standOpen: UnsafePointer<CChar>) -> UnsafeMutableRawPointer {
    let name = String(cString: name), kind = String(cString: kind), path = String(cString: path)
    let doc = String(cString: doc), theme = String(cString: theme), standOpen = String(cString: standOpen)
    nonisolated(unsafe) let container = container
    let made = autoreleasepool {
        MainActor.assumeIsolated {
            NativeCardSheet(container: Unmanaged<NSView>.fromOpaque(container).takeUnretainedValue(), name: name,
                            kind: kind == "doc" ? .reader : .card, path: path, doc: doc, theme: theme,
                            onStand: onStand != 0, standOpen: standOpen)
        }
    }
    return Unmanaged.passRetained(made).toOpaque()
}

@_cdecl("fd_native_card_load")
public func nativeCardLoad(_ pointer: UnsafeMutableRawPointer, _ url: UnsafePointer<CChar>) {
    let url = String(cString: url)
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { cardSheet(pointer).model.load(url) } }
}

@_cdecl("fd_native_card_receive")
public func nativeCardReceive(_ pointer: UnsafeMutableRawPointer, _ json: UnsafePointer<CChar>) {
    let json = String(cString: json)
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { cardSheet(pointer).receive(json) } }
}

@_cdecl("fd_native_card_focus")
public func nativeCardFocus(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { cardSheet(pointer).focus() } }
}

@_cdecl("fd_native_card_destroy")
public func nativeCardDestroy(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool {
        MainActor.assumeIsolated { cardSheet(pointer).destroy() }
        Unmanaged<NativeCardSheet>.fromOpaque(pointer).release()
    }
}

@_cdecl("fd_native_card_live")
public func nativeCardLive() -> Int32 { liveCardSheets }

private let cardStateText = ReturnedString()

/// Hands the sheet a snapshot ("snapshot:<json>"), a documentation list
/// ("docs:<json>") or nothing (""), and answers what it shows, for the
/// window's tests.
@_cdecl("fd_test_native_card_run")
public func testNativeCardRun(_ pointer: UnsafeMutableRawPointer, _ command: UnsafePointer<CChar>) -> UnsafePointer<CChar> {
    let command = String(cString: command)
    nonisolated(unsafe) let pointer = pointer
    let text = autoreleasepool {
        MainActor.assumeIsolated {
            let made = cardSheet(pointer)
            if command == "quote-layout" {
                // TextKit can keep the paragraph attributes but omit the
                // border and padding from the actual line fragments.
                let blocks = Markdown.parse("before\n\n> quoted words with a long continuation ending\n\nafter")
                for style in [MarkdownStyle.doc, .card] {
                    let view = BodyTextView()
                    view.textStorage?.setAttributedString(MarkdownRenderer.render(blocks, images: [:], style: style))
                    guard let manager = view.layoutManager, let container = view.textContainer else { return "no layout" }
                    let rendered = view.string as NSString
                    func left(_ word: String) -> CGFloat {
                        let range = rendered.range(of: word)
                        guard range.location != NSNotFound else { return -1 }
                        let glyphs = manager.glyphRange(forCharacterRange: range, actualCharacterRange: nil)
                        return manager.boundingRect(forGlyphRange: glyphs, in: container).minX
                    }
                    for width: CGFloat in [180, 580] {
                        view.frame = CGRect(x: 0, y: 0, width: width, height: 500)
                        _ = view.height(for: width)
                        guard left("quoted") >= 10, left("ending") >= 10, left("after") == left("before") else {
                            return "missing or leaking quote indent at width \(width)"
                        }
                    }
                }
                return "ok"
            }
            if command == "resume-terminal" {
                made.model.resume()
                return "requested"
            }
            if command == "dock-mode" {
                return made.model.dockRequests.terminalMode ? "terminal" : "chat"
            }
            if command == "write-draft" {
                guard let draft = made.model.dockRequests.chatDraft else { return "no editor" }
                draft.text = "hello"
                return "written"
            }
            if command == "submit-draft" {
                func input(_ view: NSView) -> ChatTextView? {
                    if let text = view as? ChatTextView { return text }
                    for child in view.subviews {
                        if let text = input(child) { return text }
                    }
                    return nil
                }
                guard let field = input(made.host), field.string == "hello", field.isEditable,
                      let event = NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0,
                                                   windowNumber: 0, context: nil, characters: "\r", charactersIgnoringModifiers: "\r",
                                                   isARepeat: false, keyCode: 36) else { return "editor unavailable" }
                field.keyDown(with: event)
                return "submitted"
            }
            if command == "chat-escape" {
                return probeChatEscape(made.host, made.model.dockRequests, made.key)
            }
            if command.hasPrefix("snapshot:"), let snap = try? Snapshot.decode(Data(command.dropFirst("snapshot:".count).utf8)) {
                made.model.apply(snap)
            } else if command.hasPrefix("docs:"), let docs = try? JSONDecoder().decode([Doc].self, from: Data(command.dropFirst("docs:".count).utf8)) {
                made.model.setDocs(docs)
            } else if command.hasPrefix("pick:") {
                made.model.pick(String(command.dropFirst("pick:".count)))
            } else if command == "report" {
                return made.report()
            }
            return made.state()
        }
    }
    return cardStateText.hand(text)
}
