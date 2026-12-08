import AppKit
import FleetdeckGoExports

// The app's menu bar and the window's close-to-hide, behind the C interface of
// cmd/fleetdeck-window/menu_darwin.h. Every entry point is called by Go on the
// main thread.

/// The target of Reload and Check for Updates…: the window, not the responder
/// chain. WKWebView's own reload: would reach only the focused one of the
/// window's three web views.
@MainActor
private final class MenuTarget: NSObject {
    static let shared = MenuTarget()

    @objc func fleetdeckReloadAll(_ sender: Any?) { fleetdeckMenuReload() }
    @objc func fleetdeckCheckForUpdates(_ sender: Any?) { fleetdeckMenuCheckForUpdates() }
    @objc func fleetdeckSettings(_ sender: Any?) { fleetdeckMenuSettings() }
}

@_cdecl("fleetdeck_install_menu")
public func installMenu(_ appName: UnsafePointer<CChar>) {
    let name = String(cString: appName)
    MainActor.assumeIsolated {
        let menubar = NSMenu(title: "")

        // Without any menu Cmd+Q, like Cmd+V, has nothing to route through.
        let appMenu = NSMenu(title: name)
        let check = NSMenuItem(title: "Check for Updates…",
                               action: #selector(MenuTarget.fleetdeckCheckForUpdates(_:)), keyEquivalent: "")
        check.target = MenuTarget.shared
        appMenu.addItem(check)
        appMenu.addItem(.separator())
        // The panel's settings, in a window of their own (NativeSettings.swift).
        let settings = NSMenuItem(title: "Settings…", action: #selector(MenuTarget.fleetdeckSettings(_:)), keyEquivalent: ",")
        settings.target = MenuTarget.shared
        appMenu.addItem(settings)
        appMenu.addItem(.separator())
        appMenu.addItem(NSMenuItem(title: "Quit \(name)",
                                   action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q"))
        menubar.addItem(submenu: appMenu, titled: name)

        // The menu is the only route for Cmd+X/C/V/A/Z into the web views. A
        // capital "Z" is Cmd+Shift+Z: AppKit reads the case as Shift.
        let edit = NSMenu(title: "Edit")
        edit.addItem(NSMenuItem(title: "Undo", action: Selector(("undo:")), keyEquivalent: "z"))
        edit.addItem(NSMenuItem(title: "Redo", action: Selector(("redo:")), keyEquivalent: "Z"))
        edit.addItem(.separator())
        edit.addItem(NSMenuItem(title: "Cut", action: #selector(NSText.cut(_:)), keyEquivalent: "x"))
        edit.addItem(NSMenuItem(title: "Copy", action: #selector(NSText.copy(_:)), keyEquivalent: "c"))
        edit.addItem(NSMenuItem(title: "Paste", action: #selector(NSText.paste(_:)), keyEquivalent: "v"))
        edit.addItem(.separator())
        edit.addItem(NSMenuItem(title: "Select All", action: #selector(NSText.selectAll(_:)), keyEquivalent: "a"))
        menubar.addItem(submenu: edit, titled: "Edit")

        // No zoom items: Cmd+=, Cmd+-, Cmd+0 must reach the page as keydown.
        let view = NSMenu(title: "View")
        let reload = NSMenuItem(title: "Reload",
                                action: #selector(MenuTarget.fleetdeckReloadAll(_:)), keyEquivalent: "r")
        reload.target = MenuTarget.shared
        view.addItem(reload)
        menubar.addItem(submenu: view, titled: "View")

        NSApplication.shared.mainMenu = menubar
    }
}

private extension NSMenu {
    func addItem(submenu: NSMenu, titled title: String) {
        let item = NSMenuItem(title: title, action: nil, keyEquivalent: "")
        item.submenu = submenu
        addItem(item)
    }
}

// --- close-to-hide ---------------------------------------------------------
//
// Closing the window must not decide the panel's or a session's fate: the red
// button hides the window, the process and its web views keep running, and a
// Dock click brings the same window back.

@MainActor
private final class HideOnCloseDelegate: NSObject, NSWindowDelegate {
    weak var window: NSWindow?

    func windowShouldClose(_ sender: NSWindow) -> Bool {
        window?.orderOut(nil)
        return false
    }

    // AppKit auto-hides the toolbar (which places the window's buttons) only
    // together with full screen, and full screen only with an auto-hiding menu
    // bar; left as proposed, the toolbar stayed as a black band over the
    // capsule row.
    func window(_ window: NSWindow,
                willUseFullScreenPresentationOptions proposed: NSApplication.PresentationOptions = [])
        -> NSApplication.PresentationOptions {
        proposed.union([.fullScreen, .autoHideMenuBar, .autoHideToolbar])
    }
}

@MainActor
private final class ReopenDelegate: NSObject, NSApplicationDelegate {
    weak var window: NSWindow?

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows: Bool) -> Bool {
        if !hasVisibleWindows { window?.makeKeyAndOrderFront(nil) }
        return true
    }
}

// The window and the app hold their delegates weakly; these keep them alive
// for as long as the process runs, as the C version's never-released ones did.
@MainActor private var windowDelegate: HideOnCloseDelegate?
@MainActor private var appDelegate: ReopenDelegate?

@_cdecl("fleetdeck_install_close_to_hide")
public func installCloseToHide(_ window: UnsafeMutableRawPointer) {
    // Go calls on the main thread; the pointer never leaves it.
    nonisolated(unsafe) let window = window
    return MainActor.assumeIsolated {
        let nswindow = Unmanaged<NSWindow>.fromOpaque(window).takeUnretainedValue()
        let onClose = HideOnCloseDelegate()
        onClose.window = nswindow
        nswindow.delegate = onClose
        windowDelegate = onClose

        let reopen = ReopenDelegate()
        reopen.window = nswindow
        NSApplication.shared.delegate = reopen
        appDelegate = reopen
    }
}

@_cdecl("fleetdeck_window_should_close_for_test")
public func windowShouldCloseForTest(_ window: UnsafeMutableRawPointer) -> Int32 {
    // Go calls on the main thread; the pointer never leaves it.
    nonisolated(unsafe) let window = window
    return MainActor.assumeIsolated {
        let nswindow = Unmanaged<NSWindow>.fromOpaque(window).takeUnretainedValue()
        guard let delegate = nswindow.delegate,
              let shouldClose = delegate.windowShouldClose else { return -1 }
        // Through the protocol requirement AppKit itself calls.
        return shouldClose(nswindow) ? 1 : 0
    }
}

@_cdecl("fleetdeck_window_full_screen_options_for_test")
public func windowFullScreenOptionsForTest(_ window: UnsafeMutableRawPointer, _ proposed: UInt) -> Int {
    // Go calls on the main thread; the pointer never leaves it.
    nonisolated(unsafe) let window = window
    return MainActor.assumeIsolated {
        let nswindow = Unmanaged<NSWindow>.fromOpaque(window).takeUnretainedValue()
        guard let delegate = nswindow.delegate,
              let options = delegate.window(_:willUseFullScreenPresentationOptions:) else { return -1 }
        return Int(options(nswindow, NSApplication.PresentationOptions(rawValue: proposed)).rawValue)
    }
}
