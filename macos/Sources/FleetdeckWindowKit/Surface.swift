import AppKit
import FleetdeckGoExports
import WebKit

// The orchestrator and sessions surfaces: WKWebViews the window makes itself,
// behind the C interface of cmd/fleetdeck-window/surface_darwin.h. Go calls
// every entry point on the main thread.

// The tests' measure of a surface that leaves nothing behind.
nonisolated(unsafe) private var liveHandlers: Int32 = 0
nonisolated(unsafe) private var liveWebViews: Int32 = 0
nonisolated(unsafe) private var handlerClassRegistrations: Int32 = 0

/// Tied to a surface's web view and freed only with it: a web view destroy
/// forgets to release stays counted.
private final class WebViewLife {
    init() { liveWebViews += 1 }
    deinit { liveWebViews -= 1 }
}

// Only an address to key the association by; never read through.
nonisolated(unsafe) private let lifeKey = UnsafeRawPointer(UnsafeMutableRawPointer.allocate(byteCount: 1, alignment: 1))

/// The origin of the document in a frame, as scheme://host[:port]: WebKit
/// reports a scheme's default port as 0, and the origin is then without it.
@MainActor
private func origin(of frame: WKFrameInfo) -> String {
    let origin = frame.securityOrigin
    return origin.port != 0 ? "\(origin.protocol)://\(origin.host):\(origin.port)" : "\(origin.protocol)://\(origin.host)"
}

@MainActor
private final class SurfaceHandler: NSObject, WKScriptMessageHandler {
    let name: String

    init(name: String) {
        self.name = name
        if handlerClassRegistrations == 0 { handlerClassRegistrations = 1 }
        liveHandlers += 1
    }

    deinit { liveHandlers -= 1 }

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        // The host script posts JSON text; anything else is not a call.
        guard let body = message.body as? String else { return }
        // Go takes a call only from the panel's own main frame (acceptSurfaceMessage).
        let frame = message.frameInfo
        name.withCString { name in
            body.withCString { body in
                origin(of: frame).withCString { origin in
                    fleetdeckSurfaceMessage(UnsafeMutablePointer(mutating: name), UnsafeMutablePointer(mutating: body),
                                            UnsafeMutablePointer(mutating: origin), frame.isMainFrame ? 1 : 0)
                }
            }
        }
    }
}

/// Asks Go where each navigation goes, reports each one as the board's
/// delegate does, and never opens a second web view.
@MainActor
private final class SurfaceNavigator: NavigationReporter, WKUIDelegate {
    private func allowed(_ action: WKNavigationAction, mainFrame: Bool) -> Bool {
        let target = action.request.url?.absoluteString ?? ""
        return name.withCString { name in
            target.withCString { target in
                fleetdeckSurfaceNavigation(UnsafeMutablePointer(mutating: name), UnsafeMutablePointer(mutating: target),
                                           mainFrame ? 1 : 0) != 0
            }
        }
    }

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler: @escaping @MainActor @Sendable (WKNavigationActionPolicy) -> Void) {
        // The window's policy is for the page itself: its main frame, or a new
        // window, which has no target frame.
        let mainFrame = action.targetFrame?.isMainFrame ?? true
        decisionHandler(allowed(action, mainFrame: mainFrame) ? .allow : .cancel)
    }

    func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration,
                 for action: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? {
        _ = allowed(action, mainFrame: true)
        return nil
    }
}

@MainActor
private final class Surface {
    let webView: WKWebView
    let configuration: WKWebViewConfiguration
    let handler: SurfaceHandler
    let navigator: SurfaceNavigator

    init(board: WKWebView, container: NSView, name: String, scripts: [String]) {
        configuration = WKWebViewConfiguration()
        // One store with the board: a surface on a store of its own would have a
        // localStorage of its own, and the theme would split. (Process pools have
        // had no effect since macOS 12, so there is none to share.)
        configuration.websiteDataStore = board.configuration.websiteDataStore
        // What Board.swift turns on for the board: paste into a terminal needs them.
        for key in ["fullScreenEnabled", "javaScriptCanAccessClipboard", "DOMPasteAllowed"] {
            configuration.preferences.setValue(true, forKey: key)
        }
        let content = configuration.userContentController
        for source in scripts {
            content.addUserScript(WKUserScript(source: source, injectionTime: .atDocumentStart, forMainFrameOnly: true))
        }
        handler = SurfaceHandler(name: name)
        content.add(handler, name: "fleetdeck")
        navigator = SurfaceNavigator(name: name)

        webView = WKWebView(frame: container.bounds, configuration: configuration)
        objc_setAssociatedObject(webView, lifeKey, WebViewLife(), .OBJC_ASSOCIATION_RETAIN_NONATOMIC)
        // Transparent, so the glass under the web view is what shows.
        webView.setValue(false, forKey: "drawsBackground")
        webView.underPageBackgroundColor = .clear
        webView.navigationDelegate = navigator
        webView.uiDelegate = navigator
        webView.autoresizingMask = [.width, .height]
        container.addSubview(webView)
    }

    /// Takes the web view down: stop, drop the delegates, let the content
    /// controller go of the handler, then the view.
    func destroy() {
        webView.stopLoading()
        webView.navigationDelegate = nil
        webView.uiDelegate = nil
        let content = configuration.userContentController
        content.removeScriptMessageHandler(forName: "fleetdeck")
        content.removeAllUserScripts()
        webView.removeFromSuperview()
    }
}

private func surface(_ pointer: UnsafeMutableRawPointer) -> Surface {
    Unmanaged<Surface>.fromOpaque(pointer).takeUnretainedValue()
}

private func object<T: AnyObject>(_ pointer: UnsafeMutableRawPointer, as _: T.Type) -> T {
    Unmanaged<T>.fromOpaque(pointer).takeUnretainedValue()
}

@_cdecl("fd_surface_create")
public func surfaceCreate(_ board: UnsafeMutableRawPointer, _ container: UnsafeMutableRawPointer,
                          _ name: UnsafePointer<CChar>, _ scripts: UnsafePointer<UnsafePointer<CChar>?>?,
                          _ count: Int32) -> UnsafeMutableRawPointer {
    let name = String(cString: name)
    let sources = (0..<Int(count)).compactMap { i in scripts?[i].map { String(cString: $0) } }
    nonisolated(unsafe) let board = board, container = container
    // Autoreleased objects would otherwise wait for a run loop turn the caller
    // may never take, and keep the web view alive with them.
    let made = autoreleasepool {
        MainActor.assumeIsolated {
            Surface(board: object(board, as: WKWebView.self), container: object(container, as: NSView.self),
                    name: name, scripts: sources)
        }
    }
    return Unmanaged.passRetained(made).toOpaque()
}

@_cdecl("fd_surface_load")
public func surfaceLoad(_ pointer: UnsafeMutableRawPointer, _ url: UnsafePointer<CChar>) {
    guard let url = URL(string: String(cString: url)) else { return }
    nonisolated(unsafe) let pointer = pointer
    MainActor.assumeIsolated { _ = surface(pointer).webView.load(URLRequest(url: url)) }
}

@_cdecl("fd_surface_eval")
public func surfaceEval(_ pointer: UnsafeMutableRawPointer, _ js: UnsafePointer<CChar>) {
    let js = String(cString: js)
    nonisolated(unsafe) let pointer = pointer
    MainActor.assumeIsolated { surface(pointer).webView.evaluateJavaScript(js) }
}

@_cdecl("fd_surface_focus")
public func surfaceFocus(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    MainActor.assumeIsolated {
        let webView = surface(pointer).webView
        webView.window?.makeFirstResponder(webView)
    }
}

@_cdecl("fd_surface_destroy")
public func surfaceDestroy(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool {
        MainActor.assumeIsolated { surface(pointer).destroy() }
        Unmanaged<Surface>.fromOpaque(pointer).release()
    }
}

@_cdecl("fd_surface_live_handlers")
public func surfaceLiveHandlers() -> Int32 { liveHandlers }

@_cdecl("fd_surface_live_webviews")
public func surfaceLiveWebViews() -> Int32 { liveWebViews }

@_cdecl("fd_surface_handler_class_registrations")
public func surfaceHandlerClassRegistrations() -> Int32 { handlerClassRegistrations }

// --- for the tests -----------------------------------------------------------------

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

@_cdecl("fd_test_surface_webview")
public func testSurfaceWebView(_ pointer: UnsafeMutableRawPointer) -> UnsafeMutableRawPointer {
    nonisolated(unsafe) let pointer = pointer
    let webView = MainActor.assumeIsolated { surface(pointer).webView }
    return Unmanaged.passUnretained(webView).toOpaque()
}

@_cdecl("fd_test_reports_navigation")
public func testReportsNavigation(_ pointer: UnsafeMutableRawPointer) -> Int32 {
    nonisolated(unsafe) let pointer = pointer
    return MainActor.assumeIsolated {
        let navigator = surface(pointer).navigator
        let selectors = ["webView:didCommitNavigation:", "webView:didFailProvisionalNavigation:withError:",
                         "webViewWebContentProcessDidTerminate:"]
        return selectors.allSatisfy { navigator.responds(to: NSSelectorFromString($0)) } ? 1 : 0
    }
}

@_cdecl("fd_test_draws_background")
public func testDrawsBackground(_ pointer: UnsafeMutableRawPointer) -> Int32 {
    nonisolated(unsafe) let pointer = pointer
    return MainActor.assumeIsolated {
        (object(pointer, as: WKWebView.self).value(forKey: "drawsBackground") as? Bool) == true ? 1 : 0
    }
}


@_cdecl("fd_test_shares_store")
public func testSharesStore(_ pointer: UnsafeMutableRawPointer, _ board: UnsafeMutableRawPointer) -> Int32 {
    nonisolated(unsafe) let pointer = pointer, board = board
    return MainActor.assumeIsolated {
        surface(pointer).webView.configuration.websiteDataStore
            === object(board, as: WKWebView.self).configuration.websiteDataStore ? 1 : 0
    }
}

@_cdecl("fd_test_user_scripts")
public func testUserScripts(_ pointer: UnsafeMutableRawPointer) -> Int32 {
    nonisolated(unsafe) let pointer = pointer
    return MainActor.assumeIsolated { Int32(surface(pointer).configuration.userContentController.userScripts.count) }
}

@_cdecl("fd_test_subview_count")
public func testSubviewCount(_ pointer: UnsafeMutableRawPointer) -> Int32 {
    nonisolated(unsafe) let pointer = pointer
    return MainActor.assumeIsolated { Int32(object(pointer, as: NSView.self).subviews.count) }
}

/// Turns the main run loop for a moment, as the window always does between
/// events: what AppKit keeps until then — a view waiting to be laid out or
/// drawn — is let go. For the window's tests, which have no run loop of their own.
@_cdecl("fd_test_turn_run_loop")
public func testTurnRunLoop(_ seconds: Double) {
    _ = CFRunLoopRunInMode(.defaultMode, seconds, false)
}
