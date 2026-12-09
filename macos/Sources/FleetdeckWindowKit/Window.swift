import AppKit
import FleetdeckGoExports

// What the glass window needs of AppKit besides its views — the appearance, the
// browser, first responder, defaults and word of the window changing — behind
// the C interface of cmd/fleetdeck-window/window_darwin.h. Go calls every entry
// point on the main thread.

/// A C string handed to Go, which copies it at once (C.GoString). Valid until
/// the next call that returns through the same holder, as the C version's
/// static buffers were.
final class ReturnedString: @unchecked Sendable {
    private var pointer: UnsafeMutablePointer<CChar>?

    func hand(_ value: String) -> UnsafePointer<CChar> {
        free(pointer)
        pointer = strdup(value)
        return UnsafePointer(pointer!)
    }
}

private let effectiveName = ReturnedString()
private let systemName = ReturnedString()

private func window(_ pointer: UnsafeMutableRawPointer) -> NSWindow {
    Unmanaged<NSWindow>.fromOpaque(pointer).takeUnretainedValue()
}

@_cdecl("fd_window_set_appearance")
public func setAppearance(_ choice: UnsafePointer<CChar>) {
    let choice = String(cString: choice)
    MainActor.assumeIsolated {
        switch choice {
        case "light": NSApplication.shared.appearance = NSAppearance(named: .aqua)
        case "dark": NSApplication.shared.appearance = NSAppearance(named: .darkAqua)
        default: NSApplication.shared.appearance = nil  // the system's
        }
    }
}

@_cdecl("fd_window_effective_appearance")
public func effectiveAppearance() -> UnsafePointer<CChar> {
    let name = MainActor.assumeIsolated { NSApplication.shared.effectiveAppearance.name.rawValue }
    return effectiveName.hand(name)
}

/// The system's appearance, as AppKit draws an app with none of its own; ""
/// once the app has one, when AppKit no longer says it.
@_cdecl("fd_window_system_appearance")
public func systemAppearance() -> UnsafePointer<CChar> {
    let name = MainActor.assumeIsolated {
        NSApplication.shared.appearance == nil ? NSApplication.shared.effectiveAppearance.name.rawValue : ""
    }
    return systemName.hand(name)
}

@_cdecl("fd_open_external")
public func openExternal(_ url: UnsafePointer<CChar>) {
    guard let url = URL(string: String(cString: url)) else { return }
    MainActor.assumeIsolated { _ = NSWorkspace.shared.open(url) }
}

@_cdecl("fd_focus_view")
public func focusView(_ view: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let view = view
    MainActor.assumeIsolated {
        let nsview = Unmanaged<NSView>.fromOpaque(view).takeUnretainedValue()
        nsview.window?.makeFirstResponder(nsview)
    }
}

// --- defaults ----------------------------------------------------------------

/// The defaults the widths go to: the app's own, or a suite fd_defaults_use_suite
/// named, for the life of the process.
nonisolated(unsafe) private var suite: UserDefaults?
private var defaults: UserDefaults { suite ?? .standard }

@_cdecl("fd_defaults_use_suite")
public func defaultsUseSuite(_ name: UnsafePointer<CChar>) {
    suite = UserDefaults(suiteName: String(cString: name))
}

@_cdecl("fd_defaults_double")
public func defaultsDouble(_ key: UnsafePointer<CChar>, _ found: UnsafeMutablePointer<Int32>) -> Double {
    let key = String(cString: key)
    found.pointee = defaults.object(forKey: key) != nil ? 1 : 0
    return defaults.double(forKey: key)
}

@_cdecl("fd_defaults_set_double")
public func defaultsSetDouble(_ key: UnsafePointer<CChar>, _ value: Double) {
    defaults.set(value, forKey: String(cString: key))
}

@_cdecl("fd_defaults_bool")
public func defaultsBool(_ key: UnsafePointer<CChar>) -> Int32 {
    defaults.bool(forKey: String(cString: key)) ? 1 : 0
}

@_cdecl("fd_defaults_set_bool")
public func defaultsSetBool(_ key: UnsafePointer<CChar>, _ value: Int32) {
    defaults.set(value != 0, forKey: String(cString: key))
}

private let defaultsText = ReturnedString()

@_cdecl("fd_defaults_string")
public func defaultsString(_ key: UnsafePointer<CChar>) -> UnsafePointer<CChar> {
    defaultsText.hand(defaults.string(forKey: String(cString: key)) ?? "")
}

@_cdecl("fd_defaults_set_string")
public func defaultsSetString(_ key: UnsafePointer<CChar>, _ value: UnsafePointer<CChar>) {
    defaults.set(String(cString: value), forKey: String(cString: key))
}

// --- word of the window changing ----------------------------------------------

private func tell(_ kind: String) {
    kind.withCString { fleetdeckWindowChanged(UnsafeMutablePointer(mutating: $0)) }
}

/// Kept for the life of the process, like the window it watches.
@MainActor private var observers: [NSObjectProtocol] = []

@_cdecl("fd_observe_window")
public func observeWindow(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    MainActor.assumeIsolated {
        let watched = window(pointer)
        let center = NotificationCenter.default
        // Posted on the main thread, so the handler runs there, as Go expects.
        observers.append(center.addObserver(forName: NSWindow.didResizeNotification, object: watched,
                                            queue: nil) { _ in tell("size") })
        for name in [NSWindow.didEnterFullScreenNotification, NSWindow.didExitFullScreenNotification] {
            observers.append(center.addObserver(forName: name, object: watched, queue: nil) { _ in
                tell("fullscreen")
            })
        }
        observers.append(NSWorkspace.shared.notificationCenter.addObserver(
            forName: NSWorkspace.accessibilityDisplayOptionsDidChangeNotification, object: nil,
            queue: nil) { _ in tell("glass") })
    }
}

@_cdecl("fd_window_content_size")
public func windowContentSize(_ pointer: UnsafeMutableRawPointer,
                              _ width: UnsafeMutablePointer<Double>, _ height: UnsafeMutablePointer<Double>) {
    nonisolated(unsafe) let pointer = pointer
    let size = MainActor.assumeIsolated { window(pointer).contentView?.bounds.size ?? .zero }
    width.pointee = size.width
    height.pointee = size.height
}

/// The menu bar's height in points, whether or not it is shown: in full screen
/// it comes out over the top of the window.
@_cdecl("fd_window_menu_bar_height")
public func menuBarHeight() -> Double {
    MainActor.assumeIsolated { Double(NSApplication.shared.mainMenu?.menuBarHeight ?? 0) }
}

/// Whether the menu bar is shown: it hides as the window settles in full screen.
@_cdecl("fd_window_menu_bar_visible")
public func menuBarVisible() -> Int32 {
    MainActor.assumeIsolated { NSMenu.menuBarVisible() ? 1 : 0 }
}

@_cdecl("fd_window_set_toolbar_visible")
public func setToolbarVisible(_ pointer: UnsafeMutableRawPointer, _ visible: Int32) {
    nonisolated(unsafe) let pointer = pointer
    MainActor.assumeIsolated { window(pointer).toolbar?.isVisible = visible != 0 }
}

@_cdecl("fd_window_toolbar_visible")
public func toolbarVisible(_ pointer: UnsafeMutableRawPointer) -> Int32 {
    nonisolated(unsafe) let pointer = pointer
    return MainActor.assumeIsolated { window(pointer).toolbar?.isVisible == true ? 1 : 0 }
}

/// A stand's trip into full screen and out: what the window's green button does.
@_cdecl("fd_window_toggle_fullscreen")
public func toggleFullScreen(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    MainActor.assumeIsolated { window(pointer).toggleFullScreen(nil) }
}

@_cdecl("fd_window_is_fullscreen")
public func isFullScreen(_ pointer: UnsafeMutableRawPointer) -> Int32 {
    nonisolated(unsafe) let pointer = pointer
    return MainActor.assumeIsolated { window(pointer).styleMask.contains(.fullScreen) ? 1 : 0 }
}
