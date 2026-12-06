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
private let dockFontKey = "fleetdeck-terminal-font-screen"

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
    private(set) var terminal: LiveTerminal?
    private(set) var attached = false
    private(set) var resuming = false
    private(set) var resumeError = ""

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
    @ObservationIgnored private var tasks: [Task<Void, Never>] = []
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
    @ObservationIgnored private var memo: [String: (key: String, segments: [BodySegment])] = [:]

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
        feed.start(endpoints.snapshot, apply: { [weak self] in self?.apply($0) }, lost: {})
        listDocs()
        if kind == .reader { readDocument(current) }
    }

    func stop() {
        feed.stop()
        fontWriter?.cancel()
        tasks.forEach { $0.cancel() }
        tasks = []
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
        if let name = wanted, docs != nil {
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
        tasks.append(Task { [weak self] in
            var list: [Doc]?
            do { list = try await client.listDocs() } catch { list = nil }
            guard let self, !Task.isCancelled else { return }
            listing = false
            // No roots, or none readable: unknown rather than empty, or every
            // document link would be called broken.
            setDocs(list)
            if relist { listDocs() }
        })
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
        tasks.append(Task { [weak self] in
            let state: BodyState
            do throws(Refusal) { state = .text(try await client.document(path: path)) } catch { state = .failed(error.text) }
            guard let self, !Task.isCancelled else { return }
            bodies[path] = state
        })
    }

    private func readCardBody(_ card: Card) {
        guard let client else { return }
        let path = current
        // A body already shown stays until the new one arrives.
        if bodyFor?.path != card.path { cardBody = .loading }
        bodyFor = card
        tasks.append(Task { [weak self] in
            let state: BodyState
            do throws(Refusal) { state = .text(try await client.cardBody(path: path)) } catch { state = .failed(error.text) }
            guard let self, !Task.isCancelled, current == path else { return }
            cardBody = state
        })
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
        tasks.append(Task { [weak self] in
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
        })
    }

    /// The repo is written on Enter or when the field is left; an unchanged one writes nothing.
    func commitRepo() {
        guard let draft = repoDraft else { return }
        repoDraft = nil
        let next = CardSheet.repoFromHome(draft)
        if next != shown("repo") { write("repo", next) }
    }

    // --- the bodies, drawn -------------------------------------------------------------------

    /// A body's pieces, drawn again only when what goes into them changed.
    func segments(_ slot: String, text: String, attachments: Bool, missing: Bool) -> [BodySegment] {
        let known = Set(cards.map(\.noteName))
        let docs = self.docs
        let key = [text, known.sorted().joined(separator: "\n"), docs?.map(\.path).joined(separator: "\n") ?? "-",
                   String(images.count), strings.russian ? "ru" : "en", String(missing && docs != nil)].joined(separator: "\u{1}")
        if let made = memo[slot], made.key == key { return made.segments }
        let endpoints = self.endpoints
        let blocks = Markdown.parse(text, cards: known, docs: { docForLink(docs, $0) != nil },
                                    missingTitle: missing && docs != nil ? strings["card_doc_missing"] : nil,
                                    attachment: attachments ? { endpoints?.attachment($0)?.absoluteString } : nil)
        loadImages(blocks)
        let made = MarkdownRenderer.segments(blocks, images: images)
        memo[slot] = (key, made)
        return made
    }

    private func loadImages(_ blocks: [MarkdownBlock]) {
        for url in Self.imageURLs(blocks) where images[url] == nil && !loadingImages.contains(url) {
            guard let target = URL(string: url) else { continue }
            loadingImages.insert(url)
            tasks.append(Task { [weak self] in
                let data = try? await URLSession.shared.data(from: target).0
                guard let self, !Task.isCancelled, let data, let image = NSImage(data: data) else { return }
                images[url] = image
            })
        }
    }

    private static func imageURLs(_ blocks: [MarkdownBlock]) -> [String] {
        func walk(_ items: [MarkdownInline]) -> [String] {
            items.flatMap { item -> [String] in
                switch item {
                case .image(let url, _): [url]
                case .bold(let inner), .cardLink(_, let inner), .docLink(_, let inner), .missingLink(let inner, _): walk(inner)
                default: []
                }
            }
        }
        return blocks.flatMap { block -> [String] in
            switch block {
            case .heading(_, let items), .paragraph(let items): walk(items)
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
        guard let author, let state = authorState, dockOpen, CardDock.hasTerminal(state) else {
            stopTerminal()
            return
        }
        guard attachedShort != author.short else { return flipOnStand() }
        stopTerminal()
        guard let endpoints else { return }
        attachedShort = author.short
        // No reconnect, as the page's xterm: folding and opening attaches anew.
        let made = LiveTerminal(endpoints: endpoints, short: author.short, reconnect: false, fontKey: dockFontKey,
                                strings: strings, palette: palette())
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
        guard !resuming, let client, let short = author?.short else { return }
        resuming = true
        resumeError = ""
        tasks.append(Task { [weak self] in
            var failed = ""
            do throws(Refusal) { try await client.resume(short: short) } catch { failed = error.text }
            guard let self, !Task.isCancelled else { return }
            resuming = false
            resumeError = failed
        })
    }

    func setTheme(_ choice: String) {
        themeChoice = choice
        recolour()
    }

    private func palette() -> TerminalPalette {
        let system = NSApp?.effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        let dark = themeChoice == "dark" || (themeChoice != "light" && system)
        return TerminalPalette(dark: dark, accent: snapshot?.accent, terminalBackground: snapshot?.terminalBackground)
    }

    private func recolour() {
        let next = palette()
        if terminal?.palette != next { terminal?.palette = next }
    }

    // --- the window -----------------------------------------------------------------------------

    func call(_ binding: String, _ args: Any) { caller.call(binding, args) }
    func close() { call("fleetdeckSheet", "close") }
    func openCard(_ path: String) { call("fleetdeckOpen", ["kind": "card", "path": path]) }

    /// The card's session: the orchestrator's is its own panel.
    func openSession(_ short: String) {
        if short == snapshot?.orchestratorSession { toOrchestrator() } else { call("fleetdeckOpen", ["kind": "session", "short": short]) }
    }

    func toOrchestrator() { call("fleetdeckOpen", ["kind": "orchestrator"]) }

    /// The review is still the board page's: the window closes this sheet for
    /// it, and its way back opens this card again on this tab.
    func openReview() {
        var args: [String: Any] = ["kind": "review", "path": current]
        if active != "card" { args["doc"] = active }
        call("fleetdeckOpen", args)
    }

    func reveal(_ path: String) { revealInFinder(path) }
}


// --- drawing ------------------------------------------------------------------------------------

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
        VStack(alignment: .leading, spacing: 8) {
            if model.kind == .reader {
                ReaderView(model: model)
            } else {
                CardHead(model: model)
                TabsRow(model: model)
                Stage(model: model)
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(Color(nsColor: .windowBackgroundColor))
        .coordinateSpace(.named(sheetSpace))
    }
}

private struct CloseButton: View {
    let words: String
    let close: () -> Void

    var body: some View {
        Button(action: close) { Image(systemName: "xmark").frame(width: 24, height: 24) }
            .buttonStyle(.borderless)
            .help(words)
            .accessibilityLabel(words)
    }
}

private struct CardHead: View {
    let model: CardSheetModel

    var body: some View {
        let t = model.strings
        let card = model.card
        HStack(spacing: 8) {
            Text(card?.displayTitle ?? WikiLinks.noteName(model.current))
                .font(.title3.weight(.semibold)).lineLimit(1).truncationMode(.tail)
            Spacer(minLength: 8)
            if let card, !(card.session ?? "").isEmpty, !(card.id ?? "").isEmpty {
                Button { model.openReview() } label: { Image(systemName: "checklist").frame(width: 24, height: 24) }
                    .buttonStyle(.borderless)
                    .help(t["review_open"])
                    .accessibilityLabel(t["review_open"])
            }
            CloseButton(words: t["card_close"]) { model.close() }
        }
    }
}

/// The card's tab and one per document, each with its author's dot; the
/// tabs that do not fit are counted on a menu listing every tab.
private struct TabsRow: View {
    let model: CardSheetModel
    @State private var ends: [String: CGFloat] = [:]
    @State private var row: CGFloat = 0

    var body: some View {
        let t = model.strings
        let tabs = model.tabs
        let hidden = CardTab.hidden(ends: tabs.map { Double(ends[$0.key] ?? 0) }, row: Double(row))
        HStack(spacing: 6) {
            ScrollViewReader { scroller in
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 4) {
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
                Menu(CardTab.moreLabel(hidden, t)) {
                    ForEach(tabs, id: \.key) { tab in Button(tab.label(t)) { model.pick(tab.key) } }
                }
                .menuStyle(.borderlessButton)
                .fixedSize()
            }
        }
        .frame(height: 28)
    }
}

private struct TabButton: View {
    let model: CardSheetModel
    let tab: CardTab

    var body: some View {
        let t = model.strings
        let selected = tab.key == model.active
        let state = tab.doc.flatMap { DocAuthor.of($0, card: model.card) }.map { AuthorState.of($0.short, in: model.snapshot) }
        Button { model.pick(tab.key) } label: {
            HStack(spacing: 5) {
                if let state { Circle().fill(dotColour(state)).frame(width: 7, height: 7) }
                Text(tab.label(t)).lineLimit(1)
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 4)
            .background(Capsule().fill(selected ? Color.accentColor.opacity(0.18) : Color.clear))
        }
        .buttonStyle(.plain)
        .help(tab.doc?.displayTitle ?? "")
        .accessibilityLabel(state.map { "\(tab.label(t)) — \(t[$0.wordKey])" } ?? tab.label(t))
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

private func dotColour(_ state: AuthorState) -> Color {
    switch state {
    case .waiting: .orange
    case .stalled: .red
    case .working: .green
    case .orchestrator: .accentColor
    case .stopped, .dead, .unknown: .secondary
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
                    }
                } else {
                    HStack(spacing: 0) {
                        Pane(model: model)
                        if model.dockOpen { Grip(model: model, place: .right) }
                        Dock(model: model, place: .right)
                            .frame(width: model.dockOpen ? width * size : CGFloat(CardDock.railWidth))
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

private struct Grip: View {
    let model: CardSheetModel
    let place: DockPlace

    var body: some View {
        Rectangle()
            .fill(Color.secondary.opacity(0.25))
            .frame(width: place == .right ? 4 : nil, height: place == .bottom ? 4 : nil)
            .padding(place == .right ? .horizontal : .vertical, 2)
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

private enum Field: Hashable { case stage, progress, repo }

private struct CardPane: View {
    let model: CardSheetModel
    @FocusState private var focus: Field?

    var body: some View {
        let t = model.strings
        ScrollView {
            VStack(alignment: .leading, spacing: 10) {
                if model.snapshot == nil {
                    Text(t["card_waiting"]).foregroundStyle(.secondary)
                } else if let card = model.card {
                    if let error = card.parseError {
                        // A card that does not parse refuses every write: no controls.
                        Text("\(t["card_parse_error"]): \(error)").foregroundStyle(.red).textSelection(.enabled)
                    } else {
                        fields(t)
                    }
                    MetaRow(model: model, card: card)
                    DocumentsList(model: model, card: card)
                    outcomes(t)
                    cardText(t)
                    Backlinks(model: model)
                } else {
                    Text(t["card_gone"]).foregroundStyle(.secondary)
                }
            }
            .padding(.vertical, 4)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .onChange(of: model.focusField) { _, field in
            focus = switch field {
            case "stage": .stage
            case "progress": .progress
            case "repo": .repo
            default: nil
            }
        }
        .onChange(of: focus) { was, _ in
            if was == .repo { model.commitRepo() }
        }
    }

    @ViewBuilder
    private func fields(_ t: Strings) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 14) {
            choice(t["card_field_stage"], "stage", CardSheet.stages, .stage)
            choice(t["card_field_progress"], "progress", CardSheet.progress, .progress)
            LabeledContent(t["card_field_repo"]) {
                TextField(t["card_repo_home"], text: Binding(get: { model.repoDraft ?? model.shown("repo") },
                                                              set: { model.repoDraft = $0 }))
                    .textFieldStyle(.roundedBorder)
                    .frame(minWidth: 140)
                    .focused($focus, equals: .repo)
                    .onSubmit { model.commitRepo() }
            }
        }
    }

    private func choice(_ label: String, _ field: String, _ values: [String], _ id: Field) -> some View {
        let shown = model.shown(field)
        return Picker(label, selection: Binding(get: { shown }, set: { if $0 != shown { model.write(field, $0) } })) {
            ForEach(CardSheet.choices(values, current: shown), id: \.value) { choice in
                Text(choice.value).tag(choice.value).disabled(!choice.enabled)
            }
        }
        .fixedSize()
        .focused($focus, equals: id)
    }

    @ViewBuilder
    private func outcomes(_ t: Strings) -> some View {
        ForEach(["stage", "progress", "repo"], id: \.self) { field in
            if let outcome = model.outcomes[field] {
                ForEach(Array(outcome.lines(field: field, t).enumerated()), id: \.offset) { _, line in
                    Text(line.text).font(.callout).foregroundStyle(line.error ? Color.red : Color.orange)
                        .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                }
            }
        }
    }

    @ViewBuilder
    private func cardText(_ t: Strings) -> some View {
        switch model.cardBody {
        case .loading:
            Text(t["card_doc_loading"]).foregroundStyle(.secondary)
        case .failed(let why):
            Text("\(t["card_doc_failed"]): \(why)").foregroundStyle(.red)
        case .text(let text):
            MarkdownFlow(segments: model.segments("card", text: text, attachments: true, missing: true)) { model.follow($0) }
        }
    }
}

private struct MetaRow: View {
    let model: CardSheetModel
    let card: Card

    var body: some View {
        let t = model.strings
        let standing = model.standing
        let session = card.session ?? ""
        HStack(spacing: 8) {
            if card.parseError == nil {
                let number = CardSheet.number(card, t)
                Text(number.text)
                    .font(.callout.monospacedDigit().weight(number.numbered ? .semibold : .regular))
                    .foregroundStyle(number.numbered ? .primary : .secondary)
                    .padding(.horizontal, 6).padding(.vertical, 1)
                    .background(RoundedRectangle(cornerRadius: 5).strokeBorder(Color.secondary.opacity(0.4)))
                    .help(number.hint)
            }
            if !session.isEmpty {
                if CardSheet.canJump(card, orphan: standing.orphan, stopped: standing.stopped) {
                    Button(session) { model.openSession(session) }.buttonStyle(.link).font(.callout.monospaced())
                } else {
                    Text(session).font(.callout.monospaced()).foregroundStyle(.secondary)
                }
            }
            if standing.orphan { Text(t["session_dead"]).font(.callout).foregroundStyle(.red) }
            if standing.stopped { Text(t["session_stopped"]).font(.callout).foregroundStyle(.secondary) }
            if !session.isEmpty, !standing.orphan, !standing.stopped, let live = LiveState.of(session, in: model.snapshot) {
                Text(t[live.wordKey]).font(.caption)
                    .padding(.horizontal, 7).padding(.vertical, 1)
                    .background(Capsule().fill(liveColour(live).opacity(0.16)))
                    .foregroundStyle(liveColour(live))
            }
        }
    }

    private func liveColour(_ state: LiveState) -> Color {
        switch state {
        case .waiting: .orange
        case .stalled: .red
        case .working: .green
        }
    }
}

private struct DocumentsList: View {
    let model: CardSheetModel
    let card: Card

    var body: some View {
        let t = model.strings
        let documents = documentsOf(card, cards: model.cards, docs: model.docs)
        let broken = brokenLinksOf(card, cards: model.cards, docs: model.docs)
        if !documents.isEmpty || !broken.isEmpty {
            VStack(alignment: .leading, spacing: 3) {
                Text(t["card_docs"]).font(.subheadline.weight(.semibold))
                ForEach(documents, id: \.path) { doc in
                    Button(doc.displayTitle) { model.pick(doc.path) }.buttonStyle(.link)
                }
                // A link that opens nothing is listed as text, with why.
                ForEach(broken, id: \.self) { name in
                    Text("\(name) — \(t["card_doc_missing"])").foregroundStyle(.secondary)
                }
            }
        }
    }
}

private struct Backlinks: View {
    let model: CardSheetModel

    var body: some View {
        let backlinks = CardSheet.backlinks(to: model.current, in: model.cards)
        if !backlinks.isEmpty {
            VStack(alignment: .leading, spacing: 3) {
                Text(model.strings["backlinks"]).font(.subheadline.weight(.semibold))
                ForEach(backlinks, id: \.path) { card in
                    Button(card.displayTitle) { model.goTo(card.path ?? "") }.buttonStyle(.link)
                }
            }
        }
    }
}

// --- a document ----------------------------------------------------------------------------------

/// The cards linking to a document, each its number and title (doccards.js).
private struct DocCardsRow: View {
    let model: CardSheetModel
    let cards: [Card]
    let open: (String) -> Void

    var body: some View {
        let t = model.strings
        if !cards.isEmpty {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    Text(t["doc_cards"]).foregroundStyle(.secondary)
                    ForEach(cards, id: \.path) { card in
                        let number = CardSheet.number(card, t)
                        Button { open(card.path ?? "") } label: {
                            HStack(spacing: 4) {
                                Text(number.text).bold().help(number.hint)
                                Text(card.displayTitle)
                            }
                            .padding(.horizontal, 8).padding(.vertical, 2)
                            .background(Capsule().strokeBorder(Color.secondary.opacity(0.35)))
                        }
                        .buttonStyle(.plain)
                    }
                }
                .font(.callout)
            }
        }
    }
}

private struct DocPane: View {
    let model: CardSheetModel
    let doc: Doc

    var body: some View {
        let t = model.strings
        VStack(alignment: .leading, spacing: 6) {
            Text(doc.displayTitle).font(.headline).textSelection(.enabled)
            DocCardsRow(model: model, cards: cardsLinkingTo(doc, cards: model.cards, docs: model.docs)) { model.goTo($0) }
            if let author = DocAuthor.of(doc, card: model.card) {
                Text(author.line(t)).font(.caption).foregroundStyle(.secondary)
            }
            HStack(spacing: 8) {
                Text(doc.path).font(.caption.monospaced()).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
                    .textSelection(.enabled)
                Button(t["docs_reveal"]) { model.reveal(doc.path) }.controlSize(.small)
            }
            DocBody(model: model, state: model.bodies[doc.path], slot: doc.path, missing: true)
        }
    }
}

/// A document's body under its head, with the find bar over it.
private struct DocBody: View {
    let model: CardSheetModel
    let state: BodyState?
    let slot: String
    let missing: Bool

    var body: some View {
        let t = model.strings
        switch state {
        case .failed(let why)?:
            Text("\(t[model.kind == .reader ? "doc_open_failed" : "card_doc_failed"]): \(why)").foregroundStyle(.red)
            Spacer()
        case .text(let text)?:
            let segments = model.segments(slot, text: documentBody(text), attachments: false, missing: missing)
            ZStack(alignment: .topTrailing) {
                MarkdownScroll(segments: segments, find: model.find, onLink: { model.follow($0) },
                               found: { model.found($0) })
                if model.find.open { FindBar(model: model).padding(6) }
            }
        default:
            Text(t[model.kind == .reader ? "doc_opening" : "card_doc_loading"]).foregroundStyle(.secondary)
            Spacer()
        }
    }
}

private struct FindBar: View {
    let model: CardSheetModel
    @FocusState private var focused: Bool

    var body: some View {
        let t = model.strings
        HStack(spacing: 4) {
            TextField(t["find_placeholder"], text: Binding(get: { model.find.query }, set: {
                model.find.query = $0
                model.find.current = 0
            }))
            .textFieldStyle(.roundedBorder)
            .frame(width: 180)
            .focused($focused)
            .onSubmit { model.stepFind(1) }
            .accessibilityLabel(t["find_label"])
            Text(FindMatches.count(total: model.findTotal, current: model.find.current, query: model.find.query, t))
                .font(.caption.monospacedDigit()).foregroundStyle(.secondary).frame(minWidth: 44)
            Button { model.stepFind(-1) } label: { Image(systemName: "chevron.up") }.help(t["find_prev"])
            Button { model.stepFind(1) } label: { Image(systemName: "chevron.down") }.help(t["find_next"])
            Button { model.closeFind() } label: { Image(systemName: "xmark") }.help(t["find_close"])
        }
        .buttonStyle(.borderless)
        .padding(6)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 8))
        .onAppear { focused = true }
        .onChange(of: model.findFocus) { _, _ in focused = true }
    }
}

// --- the author's session --------------------------------------------------------------------------

private struct Dock: View {
    let model: CardSheetModel
    let place: DockPlace

    var body: some View {
        Group {
            if !model.dockOpen && place == .right {
                Rail(model: model)
            } else {
                VStack(alignment: .leading, spacing: 6) {
                    DockHandle(model: model, place: place)
                    if model.dockOpen { DockBody(model: model) }
                }
                .padding(8)
            }
        }
        .background(RoundedRectangle(cornerRadius: 10).fill(Color.secondary.opacity(0.08)))
        .measured(model, "dock")
    }
}

/// Folded beside the document: the round button that unfolds it, and the
/// session's two-letter mark, which opens it too.
private struct Rail: View {
    let model: CardSheetModel

    var body: some View {
        let t = model.strings
        let short = model.author?.short ?? ""
        let session = model.snapshot?.sessions.first { $0.short == short }
        VStack(spacing: 8) {
            Button { model.setOpen(true) } label: {
                Text("«").frame(width: 40, height: 40).background(Circle().fill(Color.secondary.opacity(0.15)))
            }
            .buttonStyle(.plain)
            .accessibilityLabel(t["dock_open"])
            .measured(model, "control")
            Button { model.setOpen(true) } label: {
                Text(session.map(sessionMark) ?? String(short.prefix(2)).uppercased())
                    .font(.caption.weight(.semibold))
                    .frame(width: 32, height: 32)
                    .background(Circle().fill(dotColour(model.authorState ?? .unknown).opacity(0.25)))
            }
            .buttonStyle(.plain)
            .help("\(session?.title ?? short) — \(t["dock_state_\(model.authorState?.rawValue ?? "unknown")"])")
            Spacer()
        }
        .padding(.vertical, 6)
        .frame(maxWidth: .infinity)
    }
}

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
            HStack(spacing: 6) { about(t, state, short, name, session); Spacer(minLength: 6); controls(t, room) }
            VStack(alignment: .leading, spacing: 4) { about(t, state, short, name, session); controls(t, room) }
        }
    }

    private func about(_ t: Strings, _ state: AuthorState, _ short: String, _ name: String, _ session: Session?) -> some View {
        HStack(spacing: 6) {
            Circle().fill(dotColour(state)).frame(width: 8, height: 8)
            Text(short).font(.callout.monospaced())
            if !name.isEmpty { Text(name).font(.callout).lineLimit(1) }
            Text(t["dock_state_\(state.rawValue)"]).font(.caption).foregroundStyle(.secondary)
            if state == .waiting, let needs = session?.needs, !needs.isEmpty {
                Text("— \(needs)").font(.caption).foregroundStyle(.orange).lineLimit(1)
            }
        }
        .lineLimit(1)
    }

    private func controls(_ t: Strings, _ room: Bool) -> some View {
        HStack(spacing: 4) {
            Button("⬓") { model.choose(.bottom) }
                .accessibilityLabel(t["dock_bottom"]).help(t["dock_bottom"])
                .background(place == .bottom ? Capsule().fill(Color.accentColor.opacity(0.2)) : nil)
            Button("◨") { model.choose(.right) }
                .disabled(!room)
                .accessibilityLabel(t["dock_right"]).help(room ? t["dock_right"] : t["dock_right_no_room"])
                .background(place == .right ? Capsule().fill(Color.accentColor.opacity(0.2)) : nil)
            Button(model.dockOpen ? t["dock_close"] : t["dock_open"]) { model.setOpen(!model.dockOpen) }
                .measured(model, "control")
        }
        .controlSize(.small)
    }
}

private struct DockBody: View {
    let model: CardSheetModel

    var body: some View {
        let t = model.strings
        let state = model.authorState ?? .unknown
        Group {
            if CardDock.hasTerminal(state) {
                if let terminal = model.terminal {
                    TerminalHost(terminal: terminal) { model.placed($0) }
                        .id(ObjectIdentifier(terminal))
                        .clipShape(RoundedRectangle(cornerRadius: 8))
                        .measured(model, "term")
                } else {
                    Color.clear.measured(model, "term")
                }
            } else {
                VStack(alignment: .leading, spacing: 8) {
                    switch state {
                    case .stopped:
                        Text(t["dock_stopped_note"]).font(.callout).fixedSize(horizontal: false, vertical: true)
                        Button(model.resuming ? t["dock_resuming"] : t["dock_resume"]) { model.resume() }
                            .buttonStyle(.borderedProminent).disabled(model.resuming)
                        if !model.resumeError.isEmpty { Text(model.resumeError).font(.callout).foregroundStyle(.red) }
                    case .dead, .unknown:
                        Text(t["dock_gone"]).font(.callout)
                        Button(t["dock_write_orchestrator"]) { model.toOrchestrator() }.buttonStyle(.borderedProminent)
                    case .orchestrator:
                        Button(t["dock_to_orchestrator"]) { model.toOrchestrator() }.buttonStyle(.borderedProminent)
                    default:
                        EmptyView()
                    }
                    Spacer()
                }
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
        HStack(spacing: 8) {
            Text(model.readerDoc?.displayTitle ?? WikiLinks.noteName(model.current))
                .font(.title3.weight(.semibold)).lineLimit(1).truncationMode(.tail)
            Spacer(minLength: 8)
            CloseButton(words: t["reader_close"]) { model.close() }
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
    private func key(_ event: NSEvent) -> Bool {
        guard let responder = ours(event) else { return false }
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
            var t: [(String, Any)] = [("open", model.dockOpen), ("attached", model.attached), ("native", false)]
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
        return model.segments(path, text: documentBody(text), attachments: false, missing: true).map(\.text.string).joined(separator: "\n")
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
