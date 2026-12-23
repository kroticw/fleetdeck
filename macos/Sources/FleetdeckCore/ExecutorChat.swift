import Foundation

public struct ChatEntry: Decodable, Identifiable, Equatable, Sendable {
    public let id, role, text: String
    public let toolSteps: [String]?
}

public struct ChatScroll: Sendable {
    public private(set) var following = true
    public init() {}

    /// Only reader movement changes the policy. A growing answer can't turn it off.
    public mutating func moved(distance: CGFloat) { following = distance <= 44 }
}

public struct ChatTool: Sendable {
    public let action, status: String
    public var failed: Bool { status == "failed" }

    public init(_ text: String) {
        let parts = text.split(separator: " ")
        let kind = parts.first.map(String.init) ?? ""
        action = ["read", "edit", "delete", "move", "search", "execute", "think", "fetch", "switch_mode"].contains(kind) ? kind : "tool"
        let state = parts.last.map(String.init) ?? ""
        status = ["completed", "failed", "pending", "in_progress"].contains(state) ? state : "unknown"
    }

    public func label(_ t: Strings) -> String {
        "\(t["chat_\(action)"]) · \(t["chat_\(status)"])"
    }
}

extension Strings {
    func counterVerb(_ n: Int, singular: String, key: String) -> String {
        russian && n % 10 == 1 && n % 100 != 11 ? singular : self[key]
    }

    public enum SessionCount { case live, waiting, stopped }

    public func countSessions(_ n: Int, _ kind: SessionCount) -> String {
        let forms: (String, String, String, String) = switch kind {
        case .live: ("живая", "живые", "живых", "live")
        case .waiting: ("ожидающая", "ожидающие", "ожидающих", "waiting")
        case .stopped: ("остановленная", "остановленные", "остановленных", "stopped")
        }
        guard russian else { return "\(n) \(forms.3)" }
        let word: String = switch (n % 100, n % 10) {
        case (11...14, _): forms.2
        case (_, 1): forms.0
        case (_, 2...4): forms.1
        default: forms.2
        }
        return "\(n) \(word)"
    }
}

public struct ChatPage: Decodable, Sendable {
    public let entries: [ChatEntry]?
    public let next: String?
}

/// Keep the cursor of the oldest loaded page. The head can roll forward by
/// a turn between polls, and a page boundary can overlap a previous read.
public struct ChatHistory: Sendable {
    public private(set) var entries: [ChatEntry] = []
    public private(set) var groups: [ChatGroup] = []
    public private(set) var next = ""
    public init() {}

    public mutating func refresh(_ page: ChatPage) {
        let rows = page.entries ?? []
        if let cursor = page.next, !cursor.isEmpty, let first = rows.first,
           let boundary = entries.firstIndex(where: { $0.id == first.id }) {
            if entries[boundary...].elementsEqual(rows) { return }
            entries.replaceSubrange(boundary..., with: rows)
        } else {
            next = page.next ?? ""
            guard entries != rows else { return }
            entries = rows
        }
        groups = ChatGroup.group(entries)
    }

    public mutating func prepend(_ page: ChatPage) {
        let seen = Set(entries.map(\.id))
        entries.insert(contentsOf: (page.entries ?? []).filter { !seen.contains($0.id) }, at: 0)
        next = page.next == next ? "" : (page.next ?? "")
        groups = ChatGroup.group(entries)
    }
}

public struct ChatGroup: Identifiable, Sendable {
    public let first: ChatEntry
    public var id: String { first.id }
    public private(set) var tools: [ChatEntry] = []
    public private(set) var completed = 0
    public private(set) var failed = false
    public private(set) var current: ChatTool?

    public static func group(_ rows: [ChatEntry]) -> [Self] {
        var groups = [Self]()
        for row in rows {
            if row.role != "tool" || groups.last?.first.role != "tool" {
                groups.append(Self(first: row))
            }
            if row.role == "tool" { groups[groups.count - 1].append(row) }
        }
        return groups
    }

    private mutating func append(_ row: ChatEntry) {
        tools.append(row)
        let tool = ChatTool(row.text)
        switch tool.status {
        case "completed": completed += 1
        case "failed": failed = true
        case "in_progress": current = tool
        default: if current == nil { current = tool }
        }
    }
}
