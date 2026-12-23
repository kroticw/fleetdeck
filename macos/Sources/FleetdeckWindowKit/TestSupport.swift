import AppKit
import FleetdeckCore

// What cmd/fleetdeck-window's tests need of AppKit, behind the C interface of
// cmd/fleetdeck-window/testhelpers_darwin.h. Go calls every entry point on the
// main thread.

/// A window with the wall for its content, as the app's own window has.
@_cdecl("fd_test_board_window")
public func testBoardWindow(_ width: Double, _ height: Double) -> UnsafeMutableRawPointer {
    let window = MainActor.assumeIsolated {
        let rect = NSRect(x: 0, y: 0, width: width, height: height)
        let window = NSWindow(contentRect: rect, styleMask: [.titled, .closable, .miniaturizable, .resizable],
                              backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = WallView(frame: rect)
        return window
    }
    return Unmanaged.passRetained(window).toOpaque()
}

@_cdecl("fd_test_subview_count")
public func testSubviewCount(_ pointer: UnsafeMutableRawPointer) -> Int32 {
    nonisolated(unsafe) let pointer = pointer
    return MainActor.assumeIsolated { Int32(Unmanaged<NSView>.fromOpaque(pointer).takeUnretainedValue().subviews.count) }
}

/// Turns the main run loop for a moment, as the window always does between
/// events: what AppKit keeps until then — a view waiting to be laid out or
/// drawn — is let go. For the window's tests, which have no run loop of their own.
@_cdecl("fd_test_turn_run_loop")
public func testTurnRunLoop(_ seconds: Double) {
    _ = CFRunLoopRunInMode(.defaultMode, seconds, false)
}

/// Exercise the Edit menu's validation and key equivalent on an isolated
/// pasteboard. Never read or replace the operator's clipboard.
@MainActor
func probeChatPaste(_ host: NSView) -> String {
    guard let window = host.window else { return "missing window" }
    let board = NSPasteboard.withUniqueName()
    let field = ChatTextView(frame: NSRect(x: 0, y: 0, width: 300, height: 60))
    let previous = window.firstResponder
    defer {
        window.makeFirstResponder(previous)
        field.removeFromSuperview()
        board.releaseGlobally()
    }
    field.isRichText = false
    field.pasteSource = { board }
    host.addSubview(field)
    guard window.makeFirstResponder(field),
          let key = NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: .command, timestamp: 0,
                                     windowNumber: window.windowNumber, context: nil, characters: "v",
                                     charactersIgnoringModifiers: "v", isARepeat: false, keyCode: 9) else { return "focus" }
    let menu = NSMenu(title: "Edit")
    let paste = NSMenuItem(title: "Paste", action: #selector(NSText.paste(_:)), keyEquivalent: "v")
    paste.target = field
    menu.addItem(paste)
    let image = NSImage(size: NSSize(width: 8, height: 8), flipped: false) { rect in
        NSColor.blue.setFill()
        rect.fill()
        return true
    }
    guard let tiff = image.tiffRepresentation else { return "fixture" }
    board.clearContents()
    guard board.setData(tiff, forType: .tiff) else { return "TIFF" }
    menu.update()
    guard !paste.isEnabled else { return "enabled without image support" }
    let draft = ChatDraft()
    field.pasteImages = { draft.add($0, clipboard: true, strings: Strings(language: "en")) }
    menu.update()
    guard paste.isEnabled, menu.performKeyEquivalent(with: key), draft.pictures.count == 1,
          draft.pictures.first?.payload.mimeType == "image/png", field.string.isEmpty else { return "image paste" }
    let text = "first\nsecond"
    for mixed in [false, true] {
        field.string = ""
        board.clearContents()
        let item = NSPasteboardItem()
        item.setString(text, forType: .string)
        if mixed { item.setData(tiff, forType: .tiff) }
        guard board.writeObjects([item]) else { return "text fixture" }
        menu.update()
        guard paste.isEnabled, menu.performKeyEquivalent(with: key),
              field.string == text, draft.pictures.count == 1 else { return mixed ? "mixed paste" : "text paste" }
    }
    field.isEditable = false
    menu.update()
    guard !paste.isEnabled else { return "read-only paste" }
    return "images attached, text inserted"
}
