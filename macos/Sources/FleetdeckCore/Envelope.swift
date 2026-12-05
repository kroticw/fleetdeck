import Foundation

// The envelopes the fleet wraps its messages in, and how to get a message back
// out of one: a port of web/js/envelope.js. Nothing here renders; a reason is
// carried verbatim and only the tag around it comes off.

private func regex(_ pattern: String) -> Regex<AnyRegexOutput> {
    try! Regex(pattern)
}

private nonisolated(unsafe) let agentMessage = regex(#"^<agent-message\s+([^>]*)>([\s\S]*?)(?:</agent-message>([\s\S]*))?$"#)
private nonisolated(unsafe) let crossSession = regex(#"^<cross-session-message\s+([^>]*)>([\s\S]*?)(?:</cross-session-message>([\s\S]*))?$"#)
private nonisolated(unsafe) let taskNotification = regex(#"^<task-notification>([\s\S]*?)(?:</task-notification>([\s\S]*))?$"#)
private nonisolated(unsafe) let attribute = regex(#"([a-z-]+)="([^"]*)""#)
private nonisolated(unsafe) let incomingTag = regex(#"<(agent-message|cross-session-message)\s[^>]*>"#)

private func group(_ match: Regex<AnyRegexOutput>.Match, _ i: Int) -> String {
    match.output[i].substring.map(String.init) ?? ""
}

private func attributes(_ text: String) -> [String: String] {
    var out: [String: String] = [:]
    for m in text.matches(of: attribute) { out[group(m, 1)] = group(m, 2) }
    return out
}

private func trimmed(_ s: String) -> String { s.trimmingCharacters(in: .whitespacesAndNewlines) }

private func joinParts(_ inside: String, _ after: String) -> String {
    [trimmed(inside), trimmed(after)].filter { !$0.isEmpty }.joined(separator: "\n\n")
}

struct Envelope: Equatable {
    var from: String
    var at: String
    var body: String
}

func parseAgentMessage(_ text: String) -> Envelope? {
    guard let m = trimmed(text).wholeMatch(of: agentMessage) else { return nil }
    let a = attributes(group(m, 1))
    guard let from = a["from"], !from.isEmpty else { return nil }
    return Envelope(from: from, at: a["at"] ?? "", body: joinParts(group(m, 2), group(m, 3)))
}

func parseCrossSessionMessage(_ text: String) -> Envelope? {
    guard let m = trimmed(text).wholeMatch(of: crossSession) else { return nil }
    let a = attributes(group(m, 1))
    let from = [a["from-name"], a["from"]].compactMap { $0 }.first { !$0.isEmpty }
    guard let from else { return nil }
    return Envelope(from: from, at: "", body: joinParts(group(m, 2), group(m, 3)))
}

private func nested(_ text: String, _ name: String) -> String {
    guard let m = text.firstMatch(of: regex("<\(name)>([\\s\\S]*?)</\(name)>")) else { return "" }
    return trimmed(group(m, 1))
}

/// envelopeText is the label and the body of an envelope as one line, or the
/// text unchanged when it is no envelope.
public func envelopeText(_ text: String, strings: Strings) -> String {
    if let e = parseAgentMessage(text) ?? parseCrossSessionMessage(text) {
        let label = e.at.isEmpty ? e.from : "\(e.from) · \(e.at)"
        return [label, e.body].filter { !$0.isEmpty }.joined(separator: " · ")
    }
    if let m = trimmed(text).wholeMatch(of: taskNotification) {
        let inner = group(m, 1)
        let status = nested(inner, "status"), summary = nested(inner, "summary")
        if !status.isEmpty || !summary.isEmpty {
            let label = [strings["background_task"], status, summary].filter { !$0.isEmpty }.joined(separator: " · ")
            let result = nested(inner, "result")
            let body = joinParts(result.isEmpty ? nested(inner, "note") : result, group(m, 2))
            return [label, body].filter { !$0.isEmpty }.joined(separator: " · ")
        }
    }
    return text
}

private let toolNotes: [(start: String, end: String)] = [
    (#"\[m-[0-9a-z]{6}\] This is a message from another agent\b"#, "answering into the void."),
    (#"This came from another Claude session\b"#, "permission laundering."),
]

/// stripToolNote takes out the runtime's instructions bolted onto a message
/// from another agent, matched by both of its ends.
func stripToolNote(_ text: String) -> String {
    var out = text
    for note in toolNotes {
        guard let from = out.firstMatch(of: regex(note.start)),
              let closes = out.range(of: note.end, range: from.range.lowerBound..<out.endIndex) else { continue }
        out.removeSubrange(from.range.lowerBound..<closes.upperBound)
    }
    return trimmed(out.replacing(regex(#"\n{3,}"#), with: "\n\n"))
}

public struct IncomingPart: Equatable, Sendable {
    public var from: String
    public var body: String
}

public struct IncomingMessage: Equatable, Sendable {
    public var parts: [IncomingPart]
}

/// incomingMessage is a session's detail read as a message somebody sent to
/// it, or nil when it is the session's own words.
public func incomingMessage(_ text: String?) -> IncomingMessage? {
    let source = trimmed(text ?? "")
    let opens = source.matches(of: incomingTag).filter { m in
        let a = attributes(String(m.output[0].substring ?? ""))
        if group(m, 1) == "cross-session-message" { return a["from"] != nil || a["from-name"] != nil }
        guard a["from"] != nil else { return false }
        return m.range.lowerBound == source.startIndex || (a["id"] != nil && a["at"] != nil)
    }
    guard let first = opens.first else { return nil }
    var parts: [IncomingPart] = []
    let before = stripToolNote(String(source[..<first.range.lowerBound]))
    if !before.isEmpty { parts.append(IncomingPart(from: "", body: before)) }
    for (i, open) in opens.enumerated() {
        let end = i + 1 < opens.count ? opens[i + 1].range.lowerBound : source.endIndex
        let piece = String(source[open.range.lowerBound..<end])
        guard let e = parseAgentMessage(piece) ?? parseCrossSessionMessage(piece) else { continue }
        parts.append(IncomingPart(from: e.from, body: stripToolNote(e.body)))
    }
    return IncomingMessage(parts: parts)
}

public func incomingText(_ message: IncomingMessage, strings: Strings) -> String {
    message.parts.map { part in
        part.from.isEmpty ? "\(strings["incoming"]): \(part.body)" : "\(strings["incoming_from"]) \(part.from): \(part.body)"
    }.joined(separator: " · ")
}
