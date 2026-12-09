import AppKit
import FleetdeckCore
import FleetdeckGoExports
import SwiftUI

// The window's own screens, behind the C interface of
// cmd/fleetdeck-window/panelstate_darwin.h: the state screen over the
// window's wall while no screen of the panel's is up (starting, taking over,
// replacing, a failed start, a panel that does not answer, a window started
// from an update's staging directory), in place of the HTML pages the window
// once put into its web view; and the
// notice about a panel of another build, a strip across the window's bottom
// over whatever is up. Their words are FleetdeckCore's (PanelScreens.swift).
// A button press and, for a stand, what each shows go to the window through
// fleetdeckPanelState. Go calls every entry point on the main thread.

nonisolated(unsafe) private var liveScreens: Int32 = 0

@MainActor @Observable
final class PanelScreenModel {
    /// "notice", or the state of the window's page shown.
    private(set) var kind: String
    private(set) var screen: PanelScreen
    private(set) var shownAt = Date()
    /// The button was pressed, and the window has not put up anything since.
    private(set) var busy = false

    init(kind: String, screen: PanelScreen) {
        self.kind = kind
        self.screen = screen
        liveScreens += 1
    }

    deinit { liveScreens -= 1 }

    func show(kind: String, screen: PanelScreen) {
        self.kind = kind
        self.screen = screen
        shownAt = Date()
        busy = false
    }

    func press() {
        guard let action = screen.action, !busy else { return }
        busy = true
        say(action.message)
    }

    /// What it shows, for a stand's log and the window's tests.
    func report(shown: Bool, size: NSSize) -> String {
        let fields: [String: Any] = [
            "report": kind == "notice" ? "panelNotice" : "panelState", "state": kind,
            "heading": screen.heading.map(\.text).joined(), "text": screen.text,
            "button": screen.action == nil ? "" : busy ? screen.busyTitle : screen.actionTitle,
            "buttonEnabled": screen.action != nil && !busy, "logPath": screen.logPath ?? "",
            "elapsed": screen.elapsed(Date().timeIntervalSince(shownAt)) ?? "",
            "shown": shown, "width": Double(size.width), "height": Double(size.height),
        ]
        let data = (try? JSONSerialization.data(withJSONObject: fields, options: [.sortedKeys, .withoutEscapingSlashes])) ?? Data()
        return String(data: data, encoding: .utf8) ?? "{}"
    }
}

private func say(_ message: String) {
    message.withCString { fleetdeckPanelState(UnsafeMutablePointer(mutating: $0)) }
}

/// Phrases as one run of text: code in the mono font on --code-bg, strong
/// words in semibold.
private func attributed(_ phrases: [Phrase], size: CGFloat) -> AttributedString {
    var out = AttributedString()
    for phrase in phrases {
        var run = AttributedString(phrase.text)
        if phrase.code {
            run.swiftUI.font = Design.mono(size - 1)
            run.swiftUI.backgroundColor = Design.codeBg
        } else if phrase.strong {
            run.swiftUI.font = Design.ui(size, .semibold)
        }
        out += run
    }
    return out
}

/// A screen's words and its button: the heading, each paragraph, the blocks
/// of code, the time it has been up, the button.
struct PanelScreenBody: View {
    let model: PanelScreenModel
    var headingSize: CGFloat = Design.fsMd
    var preHeight: CGFloat = 256

    var body: some View {
        let screen = model.screen
        VStack(alignment: .leading, spacing: 12) {
            Text(attributed(screen.heading, size: headingSize))
                .font(Design.ui(headingSize, .semibold))
                .foregroundStyle(Design.text)
                .textSelection(.enabled)
            ForEach(Array(screen.blocks.enumerated()), id: \.offset) { _, block in
                switch block {
                case .text(let phrases):
                    Text(attributed(phrases, size: Design.fsSm))
                        .font(Design.ui(Design.fsSm))
                        .foregroundStyle(Design.textMuted)
                        .lineSpacing(3)
                        .fixedSize(horizontal: false, vertical: true)
                        .textSelection(.enabled)
                case .pre(let lines):
                    ScrollView {
                        Text(lines)
                            .font(Design.mono(Design.fsXs))
                            .foregroundStyle(Design.text)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .textSelection(.enabled)
                            .padding(Design.gap + 4)
                    }
                    .frame(maxHeight: preHeight)
                    .fixedSize(horizontal: false, vertical: true)
                    .background(RoundedRectangle(cornerRadius: Design.radiusSm).fill(Design.codeBg))
                }
            }
            if screen.countsAfter != nil {
                TimelineView(.periodic(from: model.shownAt, by: 0.25)) { context in
                    if let elapsed = screen.elapsed(context.date.timeIntervalSince(model.shownAt)) {
                        Text(elapsed).font(Design.ui(Design.fsSm)).foregroundStyle(Design.textMuted)
                    }
                }
            }
            if screen.action != nil {
                Button(model.busy ? screen.busyTitle : screen.actionTitle) { model.press() }
                    .buttonStyle(CapsuleButtonStyle(height: Design.button))
                    .disabled(model.busy)
            }
        }
    }
}

/// The state screen: the window's ground, the screen's words in a column in
/// its middle.
struct PanelStateRoot: View {
    let model: PanelScreenModel

    var body: some View {
        PanelScreenBody(model: model)
            .frame(maxWidth: 640, alignment: .leading)
            .padding(32)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(Design.bg)
    }
}

/// The notice: a strip on the attention tint across the window's bottom, its
/// edge above it.
struct PanelNoticeRoot: View {
    let model: PanelScreenModel

    var body: some View {
        let strip = PanelScreenBody(model: model, headingSize: Design.fsSm, preHeight: 120)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, Design.gapLg)
            .padding(.vertical, 10)
        // Its own height when that fits (NoticeHolder measures it so), and
        // scrolling in the room it is given when it does not.
        ViewThatFits(in: .vertical) {
            strip
            ScrollView { strip }
        }
        .background(Design.attnSoft)
        .background(Design.surface)
        .overlay(alignment: .top) { Rectangle().fill(Design.attnEdge).frame(height: 1) }
    }
}

final class PanelStateHost: NSHostingView<PanelStateRoot> {
    // Keys go to the screen, not to what is under it.
    override var acceptsFirstResponder: Bool { true }
}

/// The notice's place: the whole window, passing every click on but those on
/// the strip, which it keeps at its content's height, up to 45% of the window.
final class NoticeHolder: NSView {
    let model: PanelScreenModel
    let controller: NSHostingController<PanelNoticeRoot>

    override var isFlipped: Bool { true }

    override func hitTest(_ point: NSPoint) -> NSView? {
        let hit = super.hitTest(point)
        return hit === self ? nil : hit
    }

    init(frame: NSRect, model: PanelScreenModel) {
        self.model = model
        controller = NSHostingController(rootView: PanelNoticeRoot(model: model))
        controller.sizingOptions = []
        controller.safeAreaRegions = []
        super.init(frame: frame)
        autoresizingMask = [.width, .height]
        addSubview(controller.view)
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }

    override func layout() {
        super.layout()
        let fits = controller.sizeThatFits(in: NSSize(width: bounds.width, height: .greatestFiniteMagnitude))
        let height = min(ceil(fits.height), (bounds.height * 0.45).rounded(.down))
        controller.view.frame = NSRect(x: 0, y: bounds.height - height, width: bounds.width, height: height)
    }
}

extension Frame {
    /// The room the window's title bar keeps at its top: the band a state
    /// screen gives the window to be dragged by.
    private var titleBand: Double { max(0, root.bounds.height - window.contentLayoutRect.height) }

    /// The band the window is dragged by: the native board's, and at least
    /// the title bar's while a screen of the window's own is up.
    func applyBand() {
        let height = stateScreen == nil && startScreen == nil && wizardScreen == nil ? pageBand : max(pageBand, titleBand)
        band.frame = NSRect(x: 0, y: 0, width: root.bounds.width, height: max(height, 0))
        band.isHidden = !(height > 0)
    }

    /// Puts page up as the state screen, over the wall and under the band, or
    /// takes the screen down (nil).
    func showState(_ page: OwnPage?) {
        guard let page else {
            guard let host = stateScreen else { return }
            if let responder = window.firstResponder as? NSView, responder.isDescendant(of: host) {
                window.makeFirstResponder(board)
            }
            host.removeFromSuperview()
            stateScreen = nil
            applyBand()
            return
        }
        if let host = stateScreen {
            host.rootView.model.show(kind: page.state, screen: PanelScreen(page))
        } else {
            let host = PanelStateHost(rootView: PanelStateRoot(model: PanelScreenModel(kind: page.state, screen: PanelScreen(page))))
            host.sizingOptions = []
            // Under the title bar, whose safe area would push the words down.
            host.safeAreaRegions = []
            host.frame = root.bounds
            host.autoresizingMask = [.width, .height]
            root.addSubview(host, positioned: .below, relativeTo: band)
            stateScreen = host
        }
        window.makeFirstResponder(stateScreen)
        applyBand()
        reportLater(stateScreen?.rootView.model, view: stateScreen)
    }

    /// Puts notice up across the window's bottom, over everything, or takes
    /// it down (nil).
    func showNotice(_ notice: PanelNotice?) {
        guard let notice else {
            noticeHolder?.removeFromSuperview()
            noticeHolder = nil
            return
        }
        if let holder = noticeHolder {
            holder.model.show(kind: "notice", screen: PanelScreen(notice))
            holder.needsLayout = true
        } else {
            let holder = NoticeHolder(frame: root.bounds, model: PanelScreenModel(kind: "notice", screen: PanelScreen(notice)))
            root.addSubview(holder)
            noticeHolder = holder
        }
        reportLater(noticeHolder?.model, view: noticeHolder?.controller.view)
    }

    /// Says what model shows once AppKit has laid it out.
    private func reportLater(_ model: PanelScreenModel?, view: NSView?) {
        DispatchQueue.main.async { [weak model, weak view] in
            MainActor.assumeIsolated {
                guard let model, let view else { return }
                say(model.report(shown: view.window != nil && !view.isHiddenOrHasHiddenAncestor, size: view.frame.size))
            }
        }
    }
}

private func frame(_ pointer: UnsafeMutableRawPointer) -> Frame {
    Unmanaged<Frame>.fromOpaque(pointer).takeUnretainedValue()
}

private func decoded<T: Decodable>(_ json: UnsafePointer<CChar>, as _: T.Type) -> T? {
    let text = String(cString: json)
    return text.isEmpty ? nil : try? JSONDecoder().decode(T.self, from: Data(text.utf8))
}

@_cdecl("fd_frame_show_state")
public func frameShowState(_ pointer: UnsafeMutableRawPointer, _ page: UnsafePointer<CChar>) {
    let page = decoded(page, as: OwnPage.self)
    nonisolated(unsafe) let pointer = pointer
    // What SwiftUI autoreleases would hold a screen taken down until a run
    // loop turn the caller may not take.
    autoreleasepool { MainActor.assumeIsolated { frame(pointer).showState(page) } }
}

@_cdecl("fd_frame_show_notice")
public func frameShowNotice(_ pointer: UnsafeMutableRawPointer, _ notice: UnsafePointer<CChar>) {
    let notice = decoded(notice, as: PanelNotice.self)
    nonisolated(unsafe) let pointer = pointer
    autoreleasepool { MainActor.assumeIsolated { frame(pointer).showNotice(notice) } }
}

@_cdecl("fd_panel_screens_live")
public func panelScreensLive() -> Int32 { liveScreens }

private let testRunText = ReturnedString()

/// For the window's tests: "press:state" or "press:notice" presses that one's
/// button; then the answer is what both show, as their stand reports would
/// say it, null for one not up.
@_cdecl("fd_test_panel_screens_run")
public func testPanelScreensRun(_ pointer: UnsafeMutableRawPointer, _ command: UnsafePointer<CChar>) -> UnsafePointer<CChar> {
    let command = String(cString: command)
    nonisolated(unsafe) let pointer = pointer
    let text = autoreleasepool {
        MainActor.assumeIsolated {
            let f = frame(pointer)
            f.root.layoutSubtreeIfNeeded()
            let state = f.stateScreen.map { (model: $0.rootView.model, view: $0 as NSView) }
            let notice = f.noticeHolder.map { (model: $0.model, view: $0.controller.view) }
            switch command {
            case "press:state": state?.model.press()
            case "press:notice": notice?.model.press()
            default: break
            }
            let report = { (shown: (model: PanelScreenModel, view: NSView)?) in
                shown.map { $0.model.report(shown: !$0.view.isHiddenOrHasHiddenAncestor && $0.view.superview != nil, size: $0.view.frame.size) } ?? "null"
            }
            return #"{"state":\#(report(state)),"notice":\#(report(notice)),"band":\#(Double(f.band.isHidden ? 0 : f.band.frame.height))}"#
        }
    }
    return testRunText.hand(text)
}
