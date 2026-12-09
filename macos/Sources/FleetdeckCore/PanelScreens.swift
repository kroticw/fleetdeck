import Foundation

// The window's own screens while no screen of the panel's is up -- starting,
// taking over, replacing, a failed start, a panel that does not answer, a
// window started from an update's staging directory -- and the notice about a
// panel of another build,
// as cmd/fleetdeck-window hands them (ownPage in owner.go, noticeView in
// foreign.go). The words are here, in the window's two languages; the window
// draws them (PanelState.swift in FleetdeckWindowKit).

/// One of the window's own pages (ownPage in cmd/fleetdeck-window/owner.go).
public struct OwnPage: Decodable, Equatable, Sendable {
    public var state: String
    public var url: String
    public var detail: String?
    public var asked: Bool?
    public var logTail: String?
    public var logPath: String?
    public var waitedMs: Int?
    public var shownAfterMs: Int?
    public var language: String?
    /// The installed app beside the staging directory, for "staged".
    public var installed: String?

    public init(state: String, url: String, detail: String? = nil, asked: Bool? = nil, logTail: String? = nil,
                logPath: String? = nil, waitedMs: Int? = nil, shownAfterMs: Int? = nil, language: String? = nil,
                installed: String? = nil) {
        self.state = state
        self.url = url
        self.detail = detail
        self.asked = asked
        self.logTail = logTail
        self.logPath = logPath
        self.waitedMs = waitedMs
        self.shownAfterMs = shownAfterMs
        self.language = language
        self.installed = installed
    }
}

/// The notice about the panel the window shows, which it did not start
/// (noticeView in cmd/fleetdeck-window/foreign.go).
public struct PanelNotice: Decodable, Equatable, Sendable {
    public var notAPanel: Bool?
    public var url: String
    public var panel: String?
    public var window: String?
    public var executable: String?
    public var otherWindow: Int?
    public var agentLabel: String?
    public var agentHolds: Bool?
    public var agentProgram: String?
    public var removeAgent: String?
    /// The panel the replace button names; none, no button.
    public var pid: Int?
    public var language: String?
}

/// A run of words: plain, or code -- an address, a path, a command -- drawn
/// in the mono font, or strong.
public struct Phrase: Equatable, Sendable {
    public let text: String
    public var code = false
    public var strong = false

    public init(_ text: String, code: Bool = false, strong: Bool = false) {
        self.text = text
        self.code = code
        self.strong = strong
    }
}

public enum ScreenBlock: Equatable, Sendable {
    case text([Phrase])
    /// Lines drawn as a block of code, selectable: a log's tail, commands to
    /// copy into a terminal.
    case pre(String)
}

/// What a screen's button asks of the window.
public enum ScreenAction: Equatable, Sendable {
    /// Start the panel again (the keeper's Retry).
    case retry
    /// Ask the panel again for what the window shows.
    case reload
    /// Replace the panel of another build with the app's (the keeper's Replace).
    case replace(pid: Int)

    /// The message the window takes (fleetdeckPanelState).
    public var message: String {
        switch self {
        case .retry: #"{"action":"retry"}"#
        case .reload: #"{"action":"reload"}"#
        case .replace(let pid): #"{"action":"replace","pid":\#(pid)}"#
        }
    }
}

/// A screen as drawn: a heading, its blocks and at most one button.
public struct PanelScreen: Equatable, Sendable {
    public var heading: [Phrase]
    public var blocks: [ScreenBlock]
    public var action: ScreenAction?
    public var actionTitle = ""
    /// The button's words once pressed, until the window answers.
    public var busyTitle = ""
    /// Past this many seconds the screen says how long it has been up; nil, never.
    public var countsAfter: Double?
    /// A log the screen names, selectable on its own.
    public var logPath: String?
    let elapsedTemplate: String

    /// How long the screen has been up, past countsAfter; nil before, or never.
    public func elapsed(_ seconds: Double) -> String? {
        guard let countsAfter, seconds >= countsAfter else { return nil }
        return elapsedTemplate.replacingOccurrences(of: "{n}", with: String(Int(seconds)))
    }

    /// The screen's words in one string, for a stand's report.
    public var text: String {
        ([heading] + blocks.map { block in
            switch block {
            case .text(let phrases): phrases
            case .pre(let lines): [Phrase(lines)]
            }
        }).map { $0.map(\.text).joined() }.joined(separator: "\n")
    }
}

/// The phrases of the template under key, each {name} in it the phrase values
/// names.
func phrases(_ t: Strings, _ key: String, _ values: [String: Phrase] = [:]) -> [Phrase] {
    var out: [Phrase] = []
    var rest = Substring(t[key])
    while let open = rest.firstIndex(of: "{"), let close = rest[open...].firstIndex(of: "}"),
          let value = values[String(rest[rest.index(after: open)..<close])] {
        if open > rest.startIndex { out.append(Phrase(String(rest[..<open]))) }
        out.append(value)
        rest = rest[rest.index(after: close)...]
    }
    if !rest.isEmpty { out.append(Phrase(String(rest))) }
    return out
}

extension PanelScreen {
    /// The screen for one of the window's own pages; an unknown state is
    /// said as the URL alone, rather than nothing.
    public init(_ page: OwnPage) {
        let t = Strings(language: page.language?.isEmpty == false ? page.language : nil)
        let url = Phrase(page.url, code: true)
        elapsedTemplate = t["own_elapsed"]
        switch page.state {
        case "starting", "takingOver":
            let taking = page.state == "takingOver"
            heading = phrases(t, taking ? "own_takeover_heading" : "own_starting_heading")
            blocks = [.text(phrases(t, taking ? "own_takeover_text" : "own_starting_text", ["url": url]))]
            countsAfter = Double(page.shownAfterMs ?? 0) / 1000
        case "replacing":
            heading = phrases(t, "own_replacing_heading")
            blocks = [.text(page.asked == true ? phrases(t, "own_replacing_asked")
                : phrases(t, "own_replacing_left", ["whose": Phrase(page.detail ?? "")]))]
        case "failed":
            heading = phrases(t, "own_failed_heading")
            let why = page.detail?.isEmpty == false ? page.detail! : t["own_failed_unknown"]
            let tail = page.logTail?.isEmpty == false ? page.logTail! : t["own_failed_empty"]
            blocks = [.text(phrases(t, "own_failed_text", ["url": url, "why": Phrase(why)])),
                      .text(phrases(t, "own_failed_tail")), .pre(tail)]
            if let path = page.logPath, !path.isEmpty {
                blocks.append(.text(phrases(t, "own_failed_log", ["path": Phrase(path, code: true)])))
                logPath = path
            }
            action = .retry
            actionTitle = t["own_failed_retry"]
            busyTitle = t["own_failed_retrying"]
        case "pageFailed":
            heading = phrases(t, "own_notloaded_heading")
            let wait = t["own_seconds"].replacingOccurrences(
                of: "{n}", with: String(format: "%.1f", Double(page.waitedMs ?? 0) / 1000))
            blocks = [.text(phrases(t, "own_notloaded_text", ["url": url, "wait": Phrase(wait)]))]
            action = .reload
            actionTitle = t["own_reopen"]
            busyTitle = t["own_reopening"]
        case "staged":
            heading = phrases(t, "own_staged_heading")
            let installed = Phrase(page.installed ?? "", code: true)
            blocks = [.text(phrases(t, "own_staged_text", ["staged": url])),
                      .text(page.detail?.isEmpty == false
                          ? phrases(t, "own_staged_failed", ["installed": installed, "why": Phrase(page.detail!)])
                          : phrases(t, "own_staged_missing", ["installed": installed])),
                      .text(phrases(t, "own_staged_after"))]
        default:
            heading = [url]
            blocks = []
        }
    }

    /// The notice about a panel of another build, or what answers not being a
    /// panel at all.
    public init(_ n: PanelNotice) {
        let t = Strings(language: n.language?.isEmpty == false ? n.language : nil)
        let url = Phrase(n.url, code: true)
        elapsedTemplate = ""
        blocks = []
        if n.notAPanel == true {
            heading = phrases(t, "notice_not_panel", ["url": url])
            blocks = [.text(phrases(t, "notice_not_panel_text"))]
            return
        }
        heading = phrases(t, "notice_other_build", ["url": url])
        let name = { (s: String?) in Phrase(s?.isEmpty == false ? s! : t["notice_unknown_build"], strong: true) }
        var builds: [String: Phrase] = ["panel": name(n.panel), "window": name(n.window)]
        if let exe = n.executable, !exe.isEmpty { builds["executable"] = Phrase(exe, code: true) }
        blocks.append(.text(phrases(t, builds["executable"] == nil ? "notice_builds" : "notice_builds_from", builds)))
        let agent = ["label": Phrase(n.agentLabel ?? "", code: true), "init": Phrase("fleetdeck init", code: true),
                     "program": Phrase(n.agentProgram ?? "", code: true)]
        let holds = n.agentLabel != nil && n.agentHolds == true
        if let other = n.otherWindow, other != 0 {
            blocks.append(.text(phrases(t, "notice_other_window", ["pid": Phrase(String(other))])))
        } else if holds {
            blocks.append(.text(phrases(t, "notice_agent_holds", agent)))
            blocks.append(.pre(n.removeAgent ?? ""))
            blocks.append(.text(phrases(t, "notice_agent_holds_after")))
        } else if n.pid != nil {
            blocks.append(.text(phrases(t, "notice_can_replace")))
        } else {
            blocks.append(.text(phrases(t, "notice_not_ours")))
        }
        if n.agentLabel != nil && !holds {
            blocks.append(.text(phrases(t, "notice_agent_also", agent)))
            blocks.append(.pre(n.removeAgent ?? ""))
        }
        if let pid = n.pid {
            action = .replace(pid: pid)
            actionTitle = t["notice_replace"]
            busyTitle = t["notice_replacing"]
        }
    }
}
