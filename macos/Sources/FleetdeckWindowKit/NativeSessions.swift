import AppKit
import FleetdeckCore
import FleetdeckGoExports
import SwiftUI

// The sessions panel drawn natively, in place of the web page's sessions
// surface (web/js/sessions.js), behind the C interface of
// cmd/fleetdeck-window/nativesessions_darwin.h. Go calls every entry point on
// the main thread. Its calls to the window go out the way a page's do, through
// fleetdeckSurfaceMessage, and are fired and forgotten: nothing answers them.

// The tests' measure of a panel that leaves nothing behind.
nonisolated(unsafe) private var livePanels: Int32 = 0

private let orderKey = "fleetdeck.sessions.order"
private let foldedKey = "fleetdeck.sessions.folded"

@MainActor @Observable
final class SessionsModel {
    let name: String
    private(set) var endpoints: PanelEndpoints?
    private(set) var snapshot: Snapshot?
    private(set) var connected = false
    /// The window's word: the panel is folded to its strip.
    var folded = false
    var glass: String
    /// What the operator asked for, which no snapshot knows about.
    private(set) var resuming: Set<String> = []
    private(set) var resumeErrors: [String: String] = [:]
    private(set) var labelError = ""
    /// The short id of the session whose name is being edited.
    var editing: String?
    private(set) var order: SessionOrder
    private(set) var foldedKeys: Set<String>

    @ObservationIgnored private var feed: Task<Void, Never>?
    @ObservationIgnored private var socket: URLSessionWebSocketTask?
    @ObservationIgnored private var nextCall = 0

    init(name: String, glass: String) {
        self.name = name
        self.glass = glass
        let defaults = UserDefaults.standard
        order = defaults.data(forKey: orderKey).flatMap { try? JSONDecoder().decode(SessionOrder.self, from: $0) }
            ?? SessionOrder()
        foldedKeys = Set(defaults.stringArray(forKey: foldedKey) ?? [])
        livePanels += 1
    }

    deinit { livePanels -= 1 }

    var strings: Strings { Strings(language: snapshot?.language) }

    // --- the snapshot stream -----------------------------------------------------------

    func load(_ page: String) {
        stop()
        endpoints = PanelEndpoints(page: page)
        guard let endpoints else { return }
        let url = endpoints.snapshot
        feed = Task { [weak self] in
            var backoff = 1
            while !Task.isCancelled {
                let socket = URLSession.shared.webSocketTask(with: url)
                socket.maximumMessageSize = TerminalProtocol.maxMessageBytes
                self?.socket = socket
                socket.resume()
                do {
                    while !Task.isCancelled {
                        let data: Data
                        switch try await socket.receive() {
                        case .string(let text): data = Data(text.utf8)
                        case .data(let bytes): data = bytes
                        @unknown default: continue
                        }
                        let snap = try await Task.detached { try Snapshot.decode(data) }.value
                        self?.apply(snap)
                        backoff = 1
                    }
                } catch {
                    socket.cancel(with: .goingAway, reason: nil)
                    self?.connected = false
                }
                try? await Task.sleep(for: .seconds(backoff))
                backoff = min(backoff * 2, 5)
            }
        }
        // The page's own word, as the page load script says it: the panel is
        // drawn, so the window sends it the theme, the glass and the fold.
        call("fleetdeckPageLoaded", "panel")
    }

    func stop() {
        feed?.cancel()
        socket?.cancel(with: .goingAway, reason: nil)
        feed = nil
        socket = nil
    }

    private func apply(_ snap: Snapshot) {
        if snap != snapshot { snapshot = snap }
        connected = true
        // A failure is about a row still there: one that came back loses it.
        let gone = Set(snap.sessions.filter { !$0.isLive }.map(\.short))
        for short in resumeErrors.keys where !gone.contains(short) { resumeErrors[short] = nil }
    }

    // --- the window -------------------------------------------------------------------

    /// call is a binding call as a page makes it, fired and forgotten.
    func call(_ binding: String, _ args: Any) {
        guard let origin = endpoints?.origin else { return }
        nextCall += 1
        let body: [String: Any] = ["id": nextCall, "name": binding, "args": args]
        guard let data = try? JSONSerialization.data(withJSONObject: body),
              let json = String(data: data, encoding: .utf8) else { return }
        name.withCString { name in
            json.withCString { json in
                origin.withCString { origin in
                    fleetdeckSurfaceMessage(UnsafeMutablePointer(mutating: name), UnsafeMutablePointer(mutating: json),
                                            UnsafeMutablePointer(mutating: origin), 1)
                }
            }
        }
    }

    func open(_ short: String) {
        if let pinned = snapshot?.orchestratorSession, !pinned.isEmpty, pinned == short {
            call("fleetdeckOpen", ["kind": "orchestrator"])
        } else {
            call("fleetdeckOpen", ["kind": "session", "short": short])
        }
    }

    func openCard(_ path: String) { call("fleetdeckOpen", ["kind": "card", "path": path]) }
    func openDomain(_ name: String) { call("fleetdeckOpen", ["kind": "domain", "path": name]) }
    func switchFleet(_ name: String) { call("fleetdeckSwitchFleet", name) }
    func fold(_ folded: Bool) { call("fleetdeckPanel", ["side": "sessions", "folded": folded]) }

    // --- folds and order --------------------------------------------------------------

    func isOpen(_ key: String) -> Bool { !foldedKeys.contains(key) }

    func toggle(_ key: String) {
        if foldedKeys.remove(key) == nil { foldedKeys.insert(key) }
        UserDefaults.standard.set(Array(foldedKeys).sorted(), forKey: foldedKey)
    }

    /// move puts key before or after target among siblings, the keys of its
    /// list as drawn, and keeps the order.
    func move(_ drag: DragKey, onto target: String, siblings: [String]) {
        guard let from = siblings.firstIndex(of: drag.key), let to = siblings.firstIndex(of: target) else { return }
        let next = moveKey(siblings, key: drag.key, target: target, after: from < to)
        switch drag.kind {
        case "group": order.top = next
        case "sub": order.subs[drag.scope] = next
        default: order.sessions[drag.scope] = next
        }
        if let data = try? JSONEncoder().encode(order) { UserDefaults.standard.set(data, forKey: orderKey) }
    }

    // --- writes -----------------------------------------------------------------------

    func rename(_ session: Session, to label: String) {
        editing = nil
        guard let id = session.sessionId, let url = endpoints?.label(sessionId: id) else { return }
        let next = label.trimmingCharacters(in: .whitespacesAndNewlines)
        Task { [weak self] in
            let failure = await SessionsModel.send(url, method: "PATCH", body: ["label": next], timeout: 30)
            guard let self else { return }
            if let failure {
                labelError = "\(strings["label_save_failed"]): \(failure)"
                return
            }
            labelError = ""
            // Shown at once; the next snapshot replaces it with the panel's own.
            if var snap = snapshot, let i = snap.sessions.firstIndex(where: { $0.short == session.short }) {
                snap.sessions[i].label = next
                snapshot = snap
            }
        }
    }

    func resume(_ short: String) {
        guard !resuming.contains(short), let url = endpoints?.resume(short: short) else { return }
        resuming.insert(short)
        resumeErrors[short] = nil
        Task { [weak self] in
            // The call returns once the session is up or has failed to come up.
            let failure = await SessionsModel.send(url, method: "POST", body: [:], timeout: 180)
            guard let self else { return }
            resuming.remove(short)
            resumeErrors[short] = failure
        }
    }

    /// send makes one JSON request and answers nil on success, or the error the
    /// panel gave ({"error": ...}), or why there was no answer.
    nonisolated static func send(_ url: URL, method: String, body: [String: String], timeout: TimeInterval) async -> String? {
        var request = URLRequest(url: url)
        request.httpMethod = method
        request.timeoutInterval = timeout
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = try? JSONSerialization.data(withJSONObject: body)
        do {
            let (data, response) = try await URLSession.shared.data(for: request)
            let code = (response as? HTTPURLResponse)?.statusCode ?? 0
            if (200..<300).contains(code) { return nil }
            let said = (try? JSONSerialization.jsonObject(with: data) as? [String: Any])?["error"] as? String
            return said ?? "HTTP \(code)"
        } catch {
            return error.localizedDescription
        }
    }
}

/// What is dragged: a session, a repository in a domain, or a top-level group,
/// within the list of its siblings (scope).
struct DragKey: Equatable {
    var kind: String
    var scope: String
    var key: String

    private static let separator: Character = "\u{1F}"

    var text: String { [kind, scope, key].joined(separator: String(DragKey.separator)) }

    init(kind: String, scope: String, key: String) {
        self.kind = kind
        self.scope = scope
        self.key = key
    }

    init?(_ text: String) {
        let parts = text.split(separator: DragKey.separator, omittingEmptySubsequences: false).map(String.init)
        guard parts.count == 3 else { return nil }
        self.init(kind: parts[0], scope: parts[1], key: parts[2])
    }
}

@MainActor
private final class NativeSessionsPanel {
    let model: SessionsModel
    let host: NSHostingView<SessionsRoot>

    init(container: NSView, name: String, glass: String) {
        model = SessionsModel(name: name, glass: glass)
        host = NSHostingView(rootView: SessionsRoot(model: model))
        // The panel's size is the frame's to set, never the content's.
        host.sizingOptions = []
        host.frame = container.bounds
        host.autoresizingMask = [.width, .height]
        container.addSubview(host)
    }

    /// receive is one of the window's messages: theme, glass, folded.
    func receive(_ json: String) {
        guard let message = (try? JSONSerialization.jsonObject(with: Data(json.utf8))) as? [String: Any] else { return }
        switch message["type"] as? String {
        case "theme":
            switch message["choice"] as? String {
            case "light": host.appearance = NSAppearance(named: .aqua)
            case "dark": host.appearance = NSAppearance(named: .darkAqua)
            default: host.appearance = nil
            }
        case "glass":
            if let glass = message["glass"] as? String { model.glass = glass }
        case "folded":
            model.folded = message["folded"] as? Bool == true
        default:
            break
        }
    }

    func destroy() {
        model.stop()
        // A window keeps its first responder: a focused panel would outlive this.
        if let window = host.window, let responder = window.firstResponder as? NSView, responder.isDescendant(of: host) {
            window.makeFirstResponder(nil)
        }
        host.removeFromSuperview()
    }
}

private func panel(_ pointer: UnsafeMutableRawPointer) -> NativeSessionsPanel {
    Unmanaged<NativeSessionsPanel>.fromOpaque(pointer).takeUnretainedValue()
}

@_cdecl("fd_native_sessions_create")
public func nativeSessionsCreate(_ container: UnsafeMutableRawPointer, _ name: UnsafePointer<CChar>,
                                 _ glass: UnsafePointer<CChar>) -> UnsafeMutableRawPointer {
    let name = String(cString: name), glass = String(cString: glass)
    nonisolated(unsafe) let container = container
    let made = autoreleasepool {
        MainActor.assumeIsolated {
            NativeSessionsPanel(container: Unmanaged<NSView>.fromOpaque(container).takeUnretainedValue(),
                                name: name, glass: glass)
        }
    }
    return Unmanaged.passRetained(made).toOpaque()
}

@_cdecl("fd_native_sessions_load")
public func nativeSessionsLoad(_ pointer: UnsafeMutableRawPointer, _ url: UnsafePointer<CChar>) {
    let url = String(cString: url)
    nonisolated(unsafe) let pointer = pointer
    MainActor.assumeIsolated { panel(pointer).model.load(url) }
}

@_cdecl("fd_native_sessions_receive")
public func nativeSessionsReceive(_ pointer: UnsafeMutableRawPointer, _ json: UnsafePointer<CChar>) {
    let json = String(cString: json)
    nonisolated(unsafe) let pointer = pointer
    MainActor.assumeIsolated { panel(pointer).receive(json) }
}

@_cdecl("fd_native_sessions_focus")
public func nativeSessionsFocus(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    // What AppKit autoreleases here would hold the panel past its destroy
    // until a run loop turn the caller may never take.
    autoreleasepool {
        MainActor.assumeIsolated {
            let host = panel(pointer).host
            host.window?.makeFirstResponder(host)
        }
    }
}

@_cdecl("fd_native_sessions_destroy")
public func nativeSessionsDestroy(_ pointer: UnsafeMutableRawPointer) {
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool {
        MainActor.assumeIsolated { panel(pointer).destroy() }
        Unmanaged<NativeSessionsPanel>.fromOpaque(pointer).release()
    }
}

@_cdecl("fd_native_sessions_live")
public func nativeSessionsLive() -> Int32 { livePanels }
