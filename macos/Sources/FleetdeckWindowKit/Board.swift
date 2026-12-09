import AppKit
import FleetdeckGoExports

// The app and its window, behind the C interface of
// cmd/fleetdeck-window/board_darwin.h: the launch and the window webview_go's
// Cocoa engine (webview.h, cocoa_wkwebview_engine) once made, done the same
// way, with the window's wall (WallView, Frame.swift) for its content in
// place of the web view it had. Everything in the window is drawn natively.
// One window a process. Every entry point but fd_board_dispatch and
// fd_board_terminate is called by Go on the main thread.

/// Stops NSApp.run: stop: takes effect only once the run loop handles an
/// event, so one is posted.
@MainActor
private func stopRunLoop() {
    let app = NSApplication.shared
    app.stop(nil)
    if let event = NSEvent.otherEvent(with: .applicationDefined, location: .zero, modifierFlags: [], timestamp: 0,
                                      windowNumber: 0, context: nil, subtype: 0, data1: 0, data2: 0) {
        app.postEvent(event, atStart: true)
    }
}

/// Finishes launching inside fd_board_new's run, then stops it, so the window
/// is made with the app launched.
@MainActor
private final class BoardAppDelegate: NSObject, NSApplicationDelegate {
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { false }

    func applicationDidFinishLaunching(_ notification: Notification) {
        stopRunLoop()
        // A binary outside an .app (go test, a bare build) is not activated by
        // anyone: without this it has no Dock icon and its window stays behind.
        if !Bundle.main.bundlePath.hasSuffix(".app") {
            let app = NSApplication.shared
            app.setActivationPolicy(.regular)
            activateIgnoringOtherApps(app)
        }
        board?.setUpWindow()
    }
}

/// activateIgnoringOtherApps: as webview_go sent it; the Swift name is
/// deprecated, and activate() would wait for the frontmost app to yield.
@MainActor
private func activateIgnoringOtherApps(_ app: NSApplication) {
    let selector = NSSelectorFromString("activateIgnoringOtherApps:")
    guard let imp = app.method(for: selector) else { return }
    typealias Activate = @convention(c) (AnyObject, Selector, Bool) -> Void
    unsafeBitCast(imp, to: Activate.self)(app, selector, true)
}

/// Closing the window ends the run, until Menu.swift's close-to-hide replaces
/// this delegate.
@MainActor
private final class BoardWindowDelegate: NSObject, NSWindowDelegate {
    func windowWillClose(_ notification: Notification) {
        DispatchQueue.main.async { stopRunLoop() }
    }
}

@MainActor
private final class Board {
    let appDelegate = BoardAppDelegate()
    let windowDelegate = BoardWindowDelegate()
    var window: NSWindow?

    func setUpWindow() {
        autoreleasepool {
            let window = NSWindow(contentRect: .zero, styleMask: .titled, backing: .buffered, defer: false)
            // Held here, and let go of in destroy.
            window.isReleasedWhenClosed = false
            window.delegate = windowDelegate
            self.window = window
            window.contentView = WallView(frame: .zero)
            window.makeKeyAndOrderFront(nil)
        }
    }

    func destroy() {
        autoreleasepool {
            if let window {
                // No delegate callbacks while it goes.
                window.delegate = nil
                window.close()
                self.window = nil
            }
            NSApplication.shared.delegate = nil
        }
        // Turns the run loop until a block posted now has run, so the window is
        // off the screen when this returns.
        let ran = Flag()
        DispatchQueue.main.async { ran.set = true }
        while !ran.set {
            autoreleasepool {
                if let event = NSApplication.shared.nextEvent(matching: .any, until: nil, inMode: .default, dequeue: true) {
                    NSApplication.shared.sendEvent(event)
                }
            }
        }
    }
}

@MainActor
private final class Flag {
    var set = false
}

@MainActor private var board: Board?

/// Makes the app and finishes its launching, then the window, shown. AppKit's
/// will- and did-finish-launching have both run when this returns.
@_cdecl("fd_board_new")
public func boardNew() {
    MainActor.assumeIsolated {
        let made = Board()
        board = made
        let app = NSApplication.shared
        app.delegate = made.appDelegate
        // Returns once applicationDidFinishLaunching: has made the window.
        app.run()
    }
}

@_cdecl("fd_board_window")
public func boardWindow() -> UnsafeMutableRawPointer? {
    let window = MainActor.assumeIsolated { board?.window }
    return window.map { Unmanaged.passUnretained($0).toOpaque() }
}

@_cdecl("fd_board_set_title")
public func boardSetTitle(_ title: UnsafePointer<CChar>) {
    let title = String(cString: title)
    MainActor.assumeIsolated { board?.window?.title = title }
}

/// The window's frame, resizable, centered on the screen.
@_cdecl("fd_board_set_size")
public func boardSetSize(_ width: Int32, _ height: Int32) {
    MainActor.assumeIsolated {
        guard let window = board?.window else { return }
        autoreleasepool {
            window.styleMask = [.titled, .closable, .miniaturizable, .resizable]
            window.setFrame(NSRect(x: 0, y: 0, width: Int(width), height: Int(height)), display: true, animate: false)
            window.center()
        }
    }
}

/// Runs Go's function id (fleetdeckBoardDispatch) on the main queue; from any
/// thread.
@_cdecl("fd_board_dispatch")
public func boardDispatch(_ id: UInt) {
    DispatchQueue.main.async { fleetdeckBoardDispatch(id) }
}

@_cdecl("fd_board_run")
public func boardRun() {
    MainActor.assumeIsolated { NSApplication.shared.run() }
}

/// Ends fd_board_run; from any thread.
@_cdecl("fd_board_terminate")
public func boardTerminate() {
    if Thread.isMainThread {
        MainActor.assumeIsolated { stopRunLoop() }
    } else {
        DispatchQueue.main.async { stopRunLoop() }
    }
}

/// Closes the window and lets go of it and the app's delegate.
@_cdecl("fd_board_destroy")
public func boardDestroy() {
    MainActor.assumeIsolated {
        board?.destroy()
        board = nil
    }
}
