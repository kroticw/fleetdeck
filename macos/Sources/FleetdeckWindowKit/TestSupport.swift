import AppKit
import WebKit

// What cmd/fleetdeck-window's tests need of AppKit, behind the C interface of
// cmd/fleetdeck-window/testhelpers_darwin.h. Go calls every entry point on the
// main thread.

/// A window with a bare web view for its content, standing in for the board.
@_cdecl("fd_test_board_window")
public func testBoardWindow(_ width: Double, _ height: Double) -> UnsafeMutableRawPointer {
    let window = MainActor.assumeIsolated {
        let rect = NSRect(x: 0, y: 0, width: width, height: height)
        let window = NSWindow(contentRect: rect, styleMask: [.titled, .closable, .miniaturizable, .resizable],
                              backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = WKWebView(frame: rect, configuration: WKWebViewConfiguration())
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
