import AppKit
import FleetdeckCore
import ImageIO
import SwiftUI
import UniformTypeIdentifiers

struct ChatPicture: Identifiable {
    struct Payload: Encodable, Sendable {
        let mimeType: String
        let data: Data
    }
    let id = UUID()
    let payload: Payload
    let preview: NSImage

    // Re-encode pixels to drop file metadata. Only the clipboard may supply TIFF.
    @MainActor static func decode(_ data: Data, clipboard: Bool) -> Self? {
        guard data.count <= (clipboard ? 70 << 20 : 6 << 20),
              let source = CGImageSourceCreateWithData(data as CFData, nil),
              let tag = CGImageSourceGetType(source) as String?,
              tag == UTType.png.identifier || tag == UTType.jpeg.identifier || (clipboard && tag == UTType.tiff.identifier),
              let props = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
              let w = props[kCGImagePropertyPixelWidth] as? Int, let h = props[kCGImagePropertyPixelHeight] as? Int,
              w > 0, h > 0, w <= 16_000_000 / h else { return nil }
        let settings: [CFString: Any] = [kCGImageSourceCreateThumbnailFromImageAlways: true,
                                        kCGImageSourceCreateThumbnailWithTransform: true,
                                        kCGImageSourceThumbnailMaxPixelSize: max(w, h)]
        guard let pixels = CGImageSourceCreateThumbnailAtIndex(source, 0, settings as CFDictionary) else { return nil }
        let jpeg = tag == UTType.jpeg.identifier
        let bitmap = NSBitmapImageRep(cgImage: pixels)
        guard let encoded = bitmap.representation(using: jpeg ? .jpeg : .png, properties: jpeg ? [.compressionFactor: 0.92] : [:]),
              encoded.count <= 6 << 20 else { return nil }
        var previewSettings = settings
        previewSettings[kCGImageSourceThumbnailMaxPixelSize] = 256
        guard let preview = CGImageSourceCreateThumbnailAtIndex(source, 0, previewSettings as CFDictionary) else { return nil }
        let small = NSImage(cgImage: preview, size: .zero)
        return Self(payload: Payload(mimeType: jpeg ? "image/jpeg" : "image/png", data: encoded), preview: small)
    }
}

@MainActor @Observable
final class ChatDraft {
    var text = "" {
        didSet {
            if oldValue != text {
                index = 0
                dismissed = nil
            }
        }
    }
    var pictures: [ChatPicture] = []
    // Keep small previews only in the current view. The journal stores a count.
    private(set) var previews: [String: [NSImage]] = [:]
    private var previewOrder = [String]()

    func remember(_ pictures: [ChatPicture], clientID: String) {
        let key = "chat:" + clientID
        previews[key] = pictures.map(\.preview)
        previewOrder.append(key)
        if previewOrder.count > 16 { previews[previewOrder.removeFirst()] = nil }
    }
    // A successful HTTP write only starts the ACP turn. Keep the submitted
    // content until the agent settles it, independently of the next draft.
    private var submitted: (id: String, text: String, pictures: [ChatPicture])?
    private(set) var retryAvailable = false

    func submitted(_ id: String, text: String, pictures: [ChatPicture]) {
        submitted = ("chat:" + id, text, pictures)
        if !pictures.isEmpty { remember(pictures, clientID: id) }
    }

    func settle(_ entries: [ChatEntry]) {
        guard let pending = submitted, !retryAvailable,
              let start = entries.lastIndex(where: { $0.id == pending.id }) else { return }
        let turn = entries.dropFirst(start + 1).prefix { $0.role != "user" }
        if turn.contains(where: { $0.role == "error" }) {
            retryAvailable = true
            if text.isEmpty && pictures.isEmpty { recover() }
        } else { submitted = nil }
    }

    func keepCurrent() {
        submitted = nil
        retryAvailable = false
    }

    func recover() {
        guard retryAvailable, let pending = submitted, text.isEmpty, pictures.isEmpty else { return }
        text = pending.text
        pictures = pending.pictures
        retryAvailable = false
        submitted = nil
        focus += 1
    }

    var dismissed: String?
    private(set) var commands = [ChatCommand]()
    var contextHandles: [(handle: String, subtitle: String)] = []
    var contextFiles: [String] = []
    var contextCards: [(id: String, title: String)] = []
    var contextDocs: [String] = []
    var targetHandle: String?
    var mentions: [String] = []

    var suggestions: [ChatCommand] {
        guard !showModels, !showEfforts, !showPermissions, dismissed != text else { return [] }
        return ChatCommand.matches(text, commands)
    }

    var unifiedSuggestions: [ChatSuggestion] {
        guard !showModels, !showEfforts, !showPermissions, dismissed != text else { return [] }
        let cmds = suggestions
        if !cmds.isEmpty {
            return cmds.map { cmd in
                // Pickers open locally; argument-taking engine commands keep a trailing space.
                let picker = cmd.local?.hasPrefix("picker:") == true
                return ChatSuggestion(kind: .command, label: "/" + cmd.name, hint: cmd.input?.hint ?? "",
                                      subtitle: cmd.description ?? "",
                                      replacement: "/" + cmd.name + (cmd.input == nil || picker ? "" : " "),
                                      localAction: cmd.local, tokenRangeStart: 0)
            }
        }
        guard let trigger = ChatLinks.activeTrigger(in: text) else { return [] }
        let q = trigger.query.lowercased()
        if trigger.prefix == "[[" {
            var out: [ChatSuggestion] = []
            for card in contextCards where q.isEmpty || card.id.lowercased().contains(q) || card.title.lowercased().contains(q) {
                out.append(ChatSuggestion(kind: .card, label: "[[\(card.id)]]", subtitle: card.title,
                                          replacement: "[[\(card.id)]] ", tokenRangeStart: trigger.startOffset))
                if out.count >= 12 { break }
            }
            for doc in contextDocs where q.isEmpty || doc.lowercased().contains(q) {
                out.append(ChatSuggestion(kind: .doc, label: "[[\(doc)]]", subtitle: "Document",
                                          replacement: "[[\(doc)]] ", tokenRangeStart: trigger.startOffset))
                if out.count >= 18 { break }
            }
            return out
        }
        if trigger.prefix == "@" {
            var out: [ChatSuggestion] = []
            for h in contextHandles where q.isEmpty || h.handle.lowercased().contains(q) {
                let clean = h.handle.hasPrefix("@") ? h.handle : "@" + h.handle
                out.append(ChatSuggestion(kind: .agent, label: clean, subtitle: h.subtitle,
                                          replacement: clean + " ", tokenRangeStart: trigger.startOffset))
            }
            for file in contextFiles where q.isEmpty || file.lowercased().contains(q) {
                out.append(ChatSuggestion(kind: .file, label: "@" + file, subtitle: "File",
                                          replacement: "@" + file + " ", tokenRangeStart: trigger.startOffset))
                if out.count >= 20 { break }
            }
            return out
        }
        return []
    }

    func updateCommands(_ next: [ChatCommand]) {
        guard commands != next else { return }
        let previous = suggestions
        commands = next
        if !previous.isEmpty {
            index = ChatCommand.refreshedIndex(index, from: previous, to: suggestions) ?? -1
        } else { index = 0 }
    }

    func escape(_ event: NSEvent, interrupt: (() -> Void)?) -> Bool {
        if dismissMenu() { return true }
        guard let interrupt, event.modifierFlags.intersection([.command, .control, .option, .shift]).isEmpty else { return false }
        if !event.isARepeat { interrupt() }
        return true
    }

    func dismissMenu() -> Bool {
        guard showModels || showEfforts || showPermissions || !unifiedSuggestions.isEmpty else { return false }
        dismissed = text
        showModels = false
        showEfforts = false
        showPermissions = false
        return true
    }

    /// Opens a local picker for `/model`, `/effort`, `/permissions` typed without an argument.
    /// Returns true when the draft was consumed by a picker instead of being sent.
    func openPicker(for text: String) -> Bool {
        switch text.trimmingCharacters(in: .whitespacesAndNewlines) {
        case "/model": showModels = true
        case "/effort": showEfforts = true
        case "/permissions": showPermissions = true
        default: return false
        }
        self.text = ""
        focus += 1
        return true
    }

    var index = 0
    var showModels = false
    var showEfforts = false
    var showPermissions = false
    var error = ""
    var height: CGFloat = 32
    var focused = false
    var focus = 0

    func choose(_ command: ChatCommand) {
        text = "/" + command.name + (command.input == nil ? "" : " ")
        dismissed = text
        focus += 1
    }

    func applySuggestion(_ item: ChatSuggestion) {
        if item.kind == .command {
            text = item.replacement
            if let local = item.localAction, local.hasPrefix("picker:"), openPicker(for: item.replacement) {
                dismissed = nil
                return
            }
        } else {
            let safeOffset = max(0, min(text.count, item.tokenRangeStart))
            let idx = text.index(text.startIndex, offsetBy: safeOffset)
            text = String(text[..<idx]) + item.replacement
            if item.kind == .agent {
                targetHandle = item.label
            } else if item.kind == .file {
                let path = String(item.label.dropFirst())
                if !mentions.contains(path) { mentions.append(path) }
            }
        }
        dismissed = text
        focus += 1
    }

    func add(_ data: [Data], clipboard: Bool, strings: Strings) {
        var batch = pictures
        var total = batch.reduce(0) { $0 + $1.payload.data.count }
        for item in data {
            guard batch.count < 4, let image = ChatPicture.decode(item, clipboard: clipboard),
                  image.payload.data.count <= (6 << 20) - total else {
                error = strings["chat_image_limit"]
                return
            }
            batch.append(image)
            total += image.payload.data.count
        }
        pictures = batch
        error = ""
        focus += 1
    }

    func pick(_ strings: Strings) {
        let panel = NSOpenPanel()
        panel.allowedContentTypes = [.png, .jpeg]
        panel.allowsMultipleSelection = true
        panel.canChooseDirectories = false
        panel.begin { [weak self] response in
            guard response == .OK, let self else { return }
            do {
                guard panel.urls.count + pictures.count <= 4 else { error = strings["chat_image_limit"]; return }
                let data = try panel.urls.map { url in
                    let size = try url.resourceValues(forKeys: [.fileSizeKey]).fileSize ?? 0
                    guard size > 0 && size <= 6 << 20 else { throw CocoaError(.fileReadTooLarge) }
                    return try Data(contentsOf: url, options: .mappedIfSafe)
                }
                add(data, clipboard: false, strings: strings)
            } catch { self.error = strings["chat_image_limit"] }
        }
    }
}

final class ChatTextView: NSTextView {
    var focusChanged: ((Bool) -> Void)?

    override func becomeFirstResponder() -> Bool {
        guard super.becomeFirstResponder() else { return false }
        focusChanged?(true)
        return true
    }

    override func resignFirstResponder() -> Bool {
        guard super.resignFirstResponder() else { return false }
        focusChanged?(false)
        return true
    }

    var keyAction: ((NSEvent) -> Bool)?
    var pasteImages: (([Data]) -> Void)?
    var pasteSource: () -> NSPasteboard = { .general }
    private static let imageTypes: [NSPasteboard.PasteboardType] = [.png, .init("public.jpeg"), .tiff]

    override func keyDown(with event: NSEvent) {
        if !hasMarkedText(), keyAction?(event) == true { return }
        super.keyDown(with: event)
    }

    // AppKit otherwise disables Paste on a plain-text view before paste(_:)
    // can handle an image. Check advertised types without loading their data.
    override func validateMenuItem(_ item: NSMenuItem) -> Bool {
        guard item.action == #selector(NSText.paste(_:)) else { return super.validateMenuItem(item) }
        guard isEditable else { return false }
        let board = pasteSource()
        return board.availableType(from: [.string]) != nil ||
            (pasteImages != nil && board.availableType(from: Self.imageTypes) != nil)
    }

    override func paste(_ sender: Any?) {
        guard isEditable else { return }
        let board = pasteSource()
        if board.availableType(from: [.string]) != nil {
            _ = readSelection(from: board, type: .string)
            return
        }
        guard let pasteImages else { return }
        let images = (board.pasteboardItems ?? []).compactMap { item -> Data? in
            guard let type = item.availableType(from: Self.imageTypes) else { return nil }
            return item.data(forType: type)
        }
        if !images.isEmpty { pasteImages(images) }
    }
}

struct ChatInput: NSViewRepresentable {
    let draft: ChatDraft
    let menu: [ChatSuggestion]
    let blocked: Bool
    let send: () -> Void
    var enqueue: (() -> Void)? = nil
    var interrupt: (() -> Void)? = nil
    let paste: (([Data]) -> Void)?

    @MainActor final class Coordinator: NSObject, NSTextViewDelegate {
        let draft: ChatDraft
        var focus: Int

        init(_ draft: ChatDraft) {
            self.draft = draft
            focus = draft.focus
        }

        func textDidChange(_ notification: Notification) {
            guard let view = notification.object as? ChatTextView, !view.hasMarkedText() else { return }
            draft.text = view.string
            measure(view)
        }

        func measure(_ view: NSTextView) {
            guard let layout = view.layoutManager, let container = view.textContainer else { return }
            layout.ensureLayout(for: container)
            let h = min(134, max(32, ceil(layout.usedRect(for: container).height) + 12))
            if draft.height != h { draft.height = h }
        }
    }

    func makeCoordinator() -> Coordinator { Coordinator(draft) }

    func makeNSView(context: Context) -> NSScrollView {
        let scroll = NSScrollView()
        scroll.drawsBackground = false
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        let view = ChatTextView(frame: .zero)
        view.isRichText = false
        view.isAutomaticQuoteSubstitutionEnabled = false
        view.isAutomaticDashSubstitutionEnabled = false
        view.drawsBackground = false
        view.textColor = .labelColor
        view.font = .systemFont(ofSize: 15)
        view.delegate = context.coordinator
        view.focusChanged = { [weak draft] focused in
            DispatchQueue.main.async { [weak draft] in draft?.focused = focused }
        }
        view.textContainerInset = NSSize(width: 0, height: 5)
        view.isVerticallyResizable = true
        view.isHorizontallyResizable = false
        view.autoresizingMask = [.width]
        view.textContainer?.widthTracksTextView = true
        scroll.documentView = view
        return scroll
    }

    func updateNSView(_ scroll: NSScrollView, context: Context) {
        guard let view = scroll.documentView as? ChatTextView else { return }
        if !view.hasMarkedText(), view.string != draft.text {
            view.string = draft.text
            view.setSelectedRange(NSRange(location: view.string.utf16.count, length: 0))
        }
        view.pasteImages = paste
        view.keyAction = { event in
            switch event.keyCode {
            case 125, 126:
                guard !menu.isEmpty else { return false }
                if draft.index < 0 { draft.index = event.keyCode == 125 ? 0 : menu.count - 1 }
                else { draft.index = (draft.index + (event.keyCode == 125 ? 1 : -1) + menu.count) % menu.count }
            case 53:
                return draft.escape(event, interrupt: interrupt)
            case 48:
                // Tab completes the highlighted suggestion without running it, like a console.
                guard !menu.isEmpty, menu.indices.contains(draft.index), draft.unifiedSuggestions == menu else { return false }
                draft.applySuggestion(menu[draft.index])
            case 36, 76:
                if event.isARepeat || draft.showModels || draft.showEfforts || draft.showPermissions { return true }
                if event.modifierFlags.contains(.option), !event.modifierFlags.contains(.shift), menu.isEmpty {
                    if let enqueue { enqueue() } else if !blocked { send() }
                    return true
                }
                switch ChatKey.enter(marked: false, shift: event.modifierFlags.contains(.shift), menu: !menu.isEmpty, blocked: blocked) {
                case .compose, .newline: return false
                case .select:
                    guard menu.indices.contains(draft.index), draft.unifiedSuggestions == menu else { return true }
                    let item = menu[draft.index]
                    draft.applySuggestion(item)
                    // Argument-less commands run immediately on Enter, like the CLI.
                    if item.kind == .command, item.localAction == "exec" || item.localAction == "clear" || (item.localAction == nil && !item.replacement.hasSuffix(" ")) {
                        send()
                    }
                case .send: send()
                case .ignore: break
                }
            default: return false
            }
            return true
        }
        let focus = context.coordinator.focus != draft.focus
        context.coordinator.focus = draft.focus
        DispatchQueue.main.async { [weak view, weak coordinator = context.coordinator] in
            guard let view else { return }
            coordinator?.measure(view)
            if focus { view.window?.makeFirstResponder(view) }
        }
    }

    static func dismantleNSView(_ scroll: NSScrollView, coordinator: Coordinator) {
        guard let view = scroll.documentView as? ChatTextView else { return }
        view.focusChanged?(false)
        view.focusChanged = nil
        view.delegate = nil
        view.keyAction = nil
        view.pasteImages = nil
    }
}

/// Used by the three existing native sheet probes. Route through their
/// actual key monitors before the text view gets a chance to consume Escape.
@MainActor
func probeChatEscape(_ host: NSView, _ model: RequestModel, _ route: (NSEvent) -> Bool) -> String {
    guard let window = host.window,
          let event = NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0,
                                       windowNumber: window.windowNumber, context: nil, characters: "\u{1b}",
                                       charactersIgnoringModifiers: "\u{1b}", isARepeat: false, keyCode: 53),
          let commands = try? JSONDecoder().decode([ChatCommand].self, from: Data(#"[{"name":"usage"}]"#.utf8)) else { return "no window" }
    let previous = model.chatDraft
    let responder = window.firstResponder
    defer {
        model.chatDraft = previous
        window.makeFirstResponder(responder)
    }
    window.makeFirstResponder(host)
    let draft = ChatDraft()
    model.chatDraft = draft
    draft.updateCommands(commands)
    draft.text = "/us"
    guard !draft.suggestions.isEmpty, route(event), draft.suggestions.isEmpty, draft.text == "/us" else { return "command menu" }
    draft.showModels = true
    guard route(event), !draft.showModels, draft.text == "/us", !draft.dismissMenu() else { return "model menu" }
    let editor = ChatTextView(frame: .zero)
    host.addSubview(editor)
    defer { editor.removeFromSuperview() }
    var stops = 0
    editor.keyAction = { event in draft.escape(event) { stops += 1 } }
    draft.text = "pending clarification"
    draft.showEfforts = true
    guard window.makeFirstResponder(editor), route(event), stops == 0, !draft.showEfforts,
          route(event), stops == 1, draft.text == "pending clarification" else { return "escape routing failed" }
    return "menus dismissed, turn interrupted, draft retained"
}
