import AppKit
import FleetdeckGoExports
import WebKit

// What WKWebView says of each navigation — begun, committed, finished, failed
// before or after it committed — and a web content process that went away,
// reported to Go (fleetdeckNavigationEvent in nav_darwin.go), behind the C
// interface of cmd/fleetdeck-window/nav_darwin.h. Deciding anything from it is
// the Go side's business.

/// Kinds, as nav_darwin.go numbers them.
private enum NavigationKind: Int32 {
    case started = 1, committed, finished, failedProvisional, failed, processGone
}

/// Reports every navigation of the web view it is set on (the board's). Setting a navigation delegate changes
/// what WebKit does by itself: a page whose web content process went away is no
/// longer reloaded, and the window asks for it again (navscreen.go).
@MainActor
class NavigationReporter: NSObject, WKNavigationDelegate {
    private func report(_ kind: NavigationKind, _ webView: WKWebView, _ navigation: WKNavigation?, _ error: Error?) {
        let href = webView.url?.absoluteString ?? ""
        let id = navigation.map { UInt(bitPattern: Unmanaged.passUnretained($0).toOpaque()) } ?? 0
        let nserror = error as NSError?
        href.withCString { href in
            (nserror?.domain ?? "").withCString { domain in
                fleetdeckNavigationEvent(kind.rawValue, id, UnsafeMutablePointer(mutating: href), nserror?.code ?? 0,
                                         UnsafeMutablePointer(mutating: domain), webProcess(webView))
            }
        }
    }

    /// A navigation of the main frame the window takes instead -- a fleet's
    /// board, which the window draws natively rather than load its page
    /// (boardopen.go) -- is cancelled here; every other is let through.
    func webView(_ webView: WKWebView, decidePolicyFor navigationAction: WKNavigationAction,
                 decisionHandler: @escaping @MainActor @Sendable (WKNavigationActionPolicy) -> Void) {
        let href = navigationAction.request.url?.absoluteString ?? ""
        let takes = navigationAction.targetFrame?.isMainFrame == true
            && href.withCString { fleetdeckBoardNavigation(UnsafeMutablePointer(mutating: $0)) } != 0
        decisionHandler(takes ? .cancel : .allow)
    }

    func webView(_ webView: WKWebView, didStartProvisionalNavigation navigation: WKNavigation!) {
        report(.started, webView, navigation, nil)
    }

    func webView(_ webView: WKWebView, didCommit navigation: WKNavigation!) {
        report(.committed, webView, navigation, nil)
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        report(.finished, webView, navigation, nil)
    }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        report(.failedProvisional, webView, navigation, error)
    }

    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
        report(.failed, webView, navigation, error)
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        report(.processGone, webView, nil, nil)
    }
}

/// The web content process WKWebView runs the page in: a private property,
/// asked only when WKWebView answers to it, and 0 otherwise.
@MainActor
private func webProcess(_ webView: WKWebView) -> Int32 {
    let selector = NSSelectorFromString("_webProcessIdentifier")
    guard webView.responds(to: selector), let imp = webView.method(for: selector) else { return 0 }
    typealias Getter = @convention(c) (AnyObject, Selector) -> Int32
    return unsafeBitCast(imp, to: Getter.self)(webView, selector)
}

/// The board's delegate, kept for the life of the process: WKWebView holds its
/// navigation delegate weakly.
@MainActor private var boardReporter: NavigationReporter?

/// Sets the reporting delegate on the board's web view, the one Board.swift made.
/// Returns 0, and sets nothing, for a view that is not a WKWebView.
@_cdecl("fleetdeck_observe_navigation")
public func observeNavigation(_ view: UnsafeMutableRawPointer?) -> Int32 {
    guard let view else { return 0 }
    nonisolated(unsafe) let pointer = view
    return MainActor.assumeIsolated {
        guard let webView = Unmanaged<AnyObject>.fromOpaque(pointer).takeUnretainedValue() as? WKWebView else {
            return 0
        }
        let reporter = NavigationReporter()
        webView.navigationDelegate = reporter
        boardReporter = reporter
        return 1
    }
}
