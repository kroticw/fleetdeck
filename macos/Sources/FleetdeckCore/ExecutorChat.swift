import Foundation

public struct ChatToolDetail: Decodable, Equatable, Sendable {
    public let category: String
    public let name: String?
    public let target: String?
    public let status: String
    public let durationMs: Int64?
    public let additions: Int?
    public let deletions: Int?
    public let diff: String?
    public let diffTruncated: Bool?
    public let errorTail: String?
    public let hasFullOutput: Bool?

    public init(category: String, name: String? = nil, target: String? = nil, status: String,
                durationMs: Int64? = nil, additions: Int? = nil, deletions: Int? = nil,
                diff: String? = nil, diffTruncated: Bool? = nil, errorTail: String? = nil,
                hasFullOutput: Bool? = nil) {
        self.category = category
        self.name = name
        self.target = target
        self.status = status
        self.durationMs = durationMs
        self.additions = additions
        self.deletions = deletions
        self.diff = diff
        self.diffTruncated = diffTruncated
        self.errorTail = errorTail
        self.hasFullOutput = hasFullOutput
    }
}

public struct ChatSubagentDetail: Decodable, Equatable, Sendable {
    public let jobId: String
    public let handle: String
    public let provider: String
    public let role: String
    public let session: String?
    public let model: String?
    public let state: String
    public let worktree: String?
    public let additions: Int?
    public let deletions: Int?
    public let summary: String?
}

public struct ChatTeamMessageDetail: Decodable, Equatable, Sendable {
    public let from: String
    public let to: String
    public let kind: String?
}

public struct ChatEntry: Decodable, Identifiable, Equatable, Sendable {
    public let id, role: String
    public var text: String
    public let toolSteps: [String]?
    public let imageCount: Int?
    public var streaming: Bool?
    public let delivery: String?
    public let mentions: [String]?
    public let tool: ChatToolDetail?
    public let subagent: ChatSubagentDetail?
    public let teamMessage: ChatTeamMessageDetail?

    public init(id: String, role: String, text: String, toolSteps: [String]? = nil,
                imageCount: Int? = nil, streaming: Bool? = nil, delivery: String? = nil,
                mentions: [String]? = nil, tool: ChatToolDetail? = nil,
                subagent: ChatSubagentDetail? = nil, teamMessage: ChatTeamMessageDetail? = nil) {
        self.id = id
        self.role = role
        self.text = text
        self.toolSteps = toolSteps
        self.imageCount = imageCount
        self.streaming = streaming
        self.delivery = delivery
        self.mentions = mentions
        self.tool = tool
        self.subagent = subagent
        self.teamMessage = teamMessage
    }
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

    public init(_ text: String, detail: ChatToolDetail? = nil) {
        if let detail {
            let k = detail.category
            action = ["read", "edit", "delete", "move", "search", "execute", "think", "fetch", "switch_mode"].contains(k) ? k : "tool"
            let st = detail.status
            status = ["completed", "failed", "pending", "in_progress"].contains(st) ? st : "unknown"
            return
        }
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
    public let controls: ChatControls?
    public let entries: [ChatEntry]?
    public let next: String?

    public init(controls: ChatControls? = nil, entries: [ChatEntry]? = nil, next: String? = nil) {
        self.controls = controls
        self.entries = entries
        self.next = next
    }
}

public struct ChatStreamEvent: Decodable, Sendable {
    public let seq: UInt64?
    public let next: String?
    public let kind: String
    public let session: String?
    public let cardId: String?
    public let entry: ChatEntry?
    public let itemId: String?
    public let delta: String?
    public let entries: [ChatEntry]?
    public let controls: ChatControls?
    public let requests: [CodexRequest]?
    public let queue: [ChatControls.QueuedItem]?
    public let queuePaused: Bool?
    public let viewMode: String?
    public let team: CardTeam?
}

/// Keep the cursor of the oldest loaded page. The head can roll forward by
/// a turn between polls, and a page boundary can overlap a previous read.
public struct ChatHistory: Sendable {
    public private(set) var entries: [ChatEntry] = []
    public private(set) var groups: [ChatGroup] = []
    public private(set) var next = ""
    public init() {}

    public mutating func refresh(_ page: ChatPage, acknowledging id: String? = nil) {
        // Local journal rows have positional IDs. Retire only the placeholder
        // confirmed by this POST, never match by text or discard another send.
        if let id { settleOptimistic(id: id) }
        let rows = page.entries ?? []
        let pendingOptimistic = entries.filter { opt in
            guard opt.delivery == "sending" else { return false }
            let rawID = opt.id.hasPrefix("chat:") ? String(opt.id.dropFirst(5)) : opt.id
            return !rows.contains { r in
                r.id == opt.id || r.id == rawID
            }
        }
        // ACP sends transient updates only. Keep the visible summary in this
        // chat, anchored to its preceding row, without writing it to disk.
        var summaries: [String: ChatEntry] = [:]
        for (index, entry) in entries.enumerated() where index > 0 && entry.id.hasPrefix("thought:") {
            var collapsed = entry
            collapsed.streaming = false
            summaries[entries[index - 1].id] = collapsed
        }
        var mergedRows: [ChatEntry] = []
        for (index, row) in rows.enumerated() {
            mergedRows.append(row)
            if let summary = summaries[row.id],
               index + 1 == rows.count || rows[index + 1].role != "thinking" {
                mergedRows.append(summary)
            }
        }
        if !pendingOptimistic.isEmpty {
            mergedRows.append(contentsOf: pendingOptimistic)
        }
        if let cursor = page.next, !cursor.isEmpty, let first = rows.first,
           let boundary = entries.firstIndex(where: { $0.id == first.id }) {
            if entries[boundary...].elementsEqual(mergedRows) { return }
            entries.replaceSubrange(boundary..., with: mergedRows)
        } else {
            next = page.next ?? ""
            guard entries != mergedRows else { return }
            entries = mergedRows
        }
        groups = ChatGroup.group(entries)
    }

    public mutating func insertOptimistic(_ entry: ChatEntry) {
        entries.append(entry)
        groups = ChatGroup.group(entries)
    }

    public mutating func removeEntry(id: String) {
        entries.removeAll { $0.id == id }
        groups = ChatGroup.group(entries)
    }

    /// Drops an optimistic bubble the engine never echoed. A real row that
    /// reuses the same id is left alone.
    public mutating func settleOptimistic(id: String) {
        let before = entries.count
        entries.removeAll { $0.id == id && $0.delivery == "sending" }
        if entries.count != before { groups = ChatGroup.group(entries) }
    }

    public mutating func prepend(_ page: ChatPage) {
        let seen = Set(entries.map(\.id))
        entries.insert(contentsOf: (page.entries ?? []).filter { !seen.contains($0.id) }, at: 0)
        next = page.next == next ? "" : (page.next ?? "")
        groups = ChatGroup.group(entries)
    }

    public mutating func applyDelta(itemID: String, delta: String) {
        guard !itemID.isEmpty, !delta.isEmpty else { return }
        if let idx = entries.lastIndex(where: { $0.id == itemID }) {
            entries[idx].text += delta
            entries[idx].streaming = true
        } else {
            entries.append(ChatEntry(id: itemID, role: "assistant", text: delta, streaming: true))
        }
        groups = ChatGroup.group(entries)
    }

    public mutating func upsert(_ entry: ChatEntry) {
        if let idx = entries.lastIndex(where: { $0.id == entry.id }) {
            guard entries[idx] != entry else { return }
            entries[idx] = entry
        } else {
            entries.append(entry)
        }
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
    public private(set) var totalAdditions = 0
    public private(set) var totalDeletions = 0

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
        let tool = ChatTool(row.text, detail: row.tool)
        totalAdditions += row.tool?.additions ?? 0
        totalDeletions += row.tool?.deletions ?? 0
        switch tool.status {
        case "completed": completed += 1
        case "failed": failed = true
        case "in_progress": current = tool
        default: if current == nil { current = tool }
        }
    }
}

public struct ChatCommand: Decodable, Sendable, Equatable, Identifiable {
    public struct Input: Decodable, Equatable, Sendable {
        public let hint: String?
        public init(hint: String? = nil) { self.hint = hint }
    }
    public let name: String
    public let description: String?
    public let local: String?
    public let input: Input?
    public var id: String { name }

    public init(name: String, description: String? = nil, local: String? = nil, input: Input? = nil) {
        self.name = name
        self.description = description
        self.local = local
        self.input = input
    }

    public static func matches(_ text: String, _ commands: [Self]) -> [Self] {
        guard text.hasPrefix("/"), !text.contains(where: \.isWhitespace) else { return [] }
        let prefix = text.dropFirst().lowercased()
        return commands.filter { $0.name.lowercased().hasPrefix(prefix) }
    }

    public static func refreshedIndex(_ index: Int, from old: [Self], to new: [Self]) -> Int? {
        guard old.indices.contains(index) else { return nil }
        return new.firstIndex { $0.name == old[index].name }
    }

    public static func supported(_ text: String, _ commands: [Self]) -> Bool {
        guard let token = text.split(whereSeparator: \.isWhitespace).first, token.first == "/" else { return true }
        return commands.contains { $0.name == token.dropFirst() }
    }
}

/// Interactive suggestion items for `/command`, `@handle` / `@file`, and `[[card]]` / `[[doc]]` triggers.
public struct ChatSuggestion: Equatable, Sendable, Identifiable {
    public enum Kind: String, Equatable, Sendable {
        case command, agent, file, card, doc
    }
    public let kind: Kind
    public let label: String
    public let hint: String
    public let subtitle: String
    public let replacement: String
    public let localAction: String?
    public let tokenRangeStart: Int

    public var id: String { "\(kind.rawValue):\(label)" }

    public init(kind: Kind, label: String, hint: String = "", subtitle: String = "",
                replacement: String, localAction: String? = nil, tokenRangeStart: Int) {
        self.kind = kind
        self.label = label
        self.hint = hint
        self.subtitle = subtitle
        self.replacement = replacement
        self.localAction = localAction
        self.tokenRangeStart = tokenRangeStart
    }
}

public enum ChatLinks {
    /// Converts `[[target]]` or `[[target|label]]` outside fenced/inline code into
    /// clickable `fleetdeck://wiki/...` Markdown links for native card/doc navigation.
    public static func enrichMarkdown(_ text: String) -> String {
        guard text.contains("[[") else { return text }
        var out = ""
        var inFence = false
        for line in text.split(separator: "\n", omittingEmptySubsequences: false) {
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            if trimmed.hasPrefix("```") || trimmed.hasPrefix("~~~") {
                inFence.toggle()
                out += line + "\n"
                continue
            }
            if inFence {
                out += line + "\n"
                continue
            }
            out += replaceWikiLinksInLine(String(line)) + "\n"
        }
        if !text.hasSuffix("\n") && out.hasSuffix("\n") {
            out.removeLast()
        }
        return out
    }

    private static func replaceWikiLinksInLine(_ line: String) -> String {
        var result = ""
        var i = line.startIndex
        var inBacktick = false
        while i < line.endIndex {
            let ch = line[i]
            if ch == "`" {
                inBacktick.toggle()
                result.append(ch)
                i = line.index(after: i)
                continue
            }
            if !inBacktick, line[i...].hasPrefix("[[") {
                let start = line.index(i, offsetBy: 2)
                if let close = line[start...].range(of: "]]") {
                    let inner = String(line[start..<close.lowerBound])
                    if !inner.isEmpty && !inner.contains("\n") {
                        let parts = inner.split(separator: "|", maxSplits: 1).map(String.init)
                        let target = parts[0].split(separator: "#", maxSplits: 1).first.map(String.init) ?? parts[0]
                        let display = parts.count > 1 ? parts[1] : "[[\(parts[0])]]"
                        let encoded = encodeURIComponent(target.trimmingCharacters(in: .whitespaces))
                        result += "[\(display)](fleetdeck://wiki/\(encoded))"
                        i = close.upperBound
                        continue
                    }
                }
            }
            result.append(ch)
            i = line.index(after: i)
        }
        return result
    }

    /// Detects active `@query` or `[[query` token at the end of text for autocomplete.
    public static func activeTrigger(in text: String) -> (prefix: String, query: String, startOffset: Int)? {
        if let bracketRange = text.range(of: "[[", options: .backwards) {
            let tail = text[bracketRange.upperBound...]
            if !tail.contains("]]") && !tail.contains("\n") {
                let offset = text.distance(from: text.startIndex, to: bracketRange.lowerBound)
                return ("[[", String(tail), offset)
            }
        }
        if let atIdx = text.lastIndex(of: "@") {
            let beforeOk = atIdx == text.startIndex || text[text.index(before: atIdx)].isWhitespace
            if beforeOk {
                let tail = text[text.index(after: atIdx)...]
                if !tail.contains(where: \.isWhitespace) {
                    let offset = text.distance(from: text.startIndex, to: atIdx)
                    return ("@", String(tail), offset)
                }
            }
        }
        return nil
    }
}

public enum ChatKey {
    case compose, newline, select, send, ignore

    public static func enter(marked: Bool, shift: Bool, menu: Bool, blocked: Bool) -> Self {
        if marked { return .compose }
        if shift { return .newline }
        if menu { return .select }
        return blocked ? .ignore : .send
    }
}

public struct ChatControls: Decodable, Sendable, Equatable {
    public struct Model: Decodable, Sendable, Equatable, Identifiable {
        public let modelId: String
        public let name: String
        public let description: String?
        public let efforts: [String]?
        public let defaultEffort: String?
        public var id: String { modelId }

        public init(modelId: String, name: String, description: String? = nil,
                    efforts: [String]? = nil, defaultEffort: String? = nil) {
            self.modelId = modelId
            self.name = name
            self.description = description
            self.efforts = efforts
            self.defaultEffort = defaultEffort
        }
    }

    public struct QueuedItem: Decodable, Sendable, Equatable, Identifiable {
        public let id: String
        public let text: String
        public let target: String?
        public let mentions: [String]?
        public let imageCount: Int?
    }

    public struct MCPServerInfo: Decodable, Sendable, Equatable, Identifiable {
        public let name: String
        public let status: String
        public let tools: Int?
        public var id: String { name }
    }

    public struct SessionMeta: Decodable, Sendable, Equatable {
        public let nativeId: String?
        public let cwd: String?
        public let gitBranch: String?
        public let contextTokens: Int64?
        public let contextWindow: Int64?
        public let contextPercent: Int?
        public let costUsd: Double?
        public let sandbox: String?
        public let permissionMode: String?
        public let availablePermissions: [String]?
        public let mcpServers: [MCPServerInfo]?

        public var shortFolder: String {
            guard let cwd, !cwd.isEmpty else { return "" }
            return cwd.replacing(#/^/(Users|home)/[^/]+/#, with: "~", maxReplacements: 1)
        }

        public static func compactTokens(_ n: Int64) -> String {
            if n >= 1_000_000 { return String(format: "%.1fM", Double(n) / 1_000_000.0) }
            if n >= 1_000 { return "\((n + 500) / 1_000)K" }
            return "\(n)"
        }
    }

    public let model: String
    public let effort: String?
    public let efforts: [String]?
    public let models: [Model]?
    public let commands: [ChatCommand]?
    public let images, working, changing: Bool
    public let started: Int64?
    public let viewMode: String?
    public let canSwitchView: Bool?
    public let canInterrupt: Bool?
    public let canSteer: Bool?
    public let canQueue: Bool?
    public let queuePaused: Bool?
    public let queue: [QueuedItem]?
    public let session: SessionMeta?
    public let historyWarning: String?

    enum CodingKeys: String, CodingKey {
        case model, effort, efforts, models, commands, images, working, changing, started
        case historyWarning, viewMode, canSwitchView, canInterrupt, canSteer, canQueue, queuePaused, queue, session
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        model = try c.decodeIfPresent(String.self, forKey: .model) ?? ""
        effort = try c.decodeIfPresent(String.self, forKey: .effort)
        efforts = try c.decodeIfPresent([String].self, forKey: .efforts)
        models = try c.decodeIfPresent([Model].self, forKey: .models)
        commands = try c.decodeIfPresent([ChatCommand].self, forKey: .commands)
        images = try c.decodeIfPresent(Bool.self, forKey: .images) ?? false
        working = try c.decodeIfPresent(Bool.self, forKey: .working) ?? false
        changing = try c.decodeIfPresent(Bool.self, forKey: .changing) ?? false
        started = try c.decodeIfPresent(Int64.self, forKey: .started)
        viewMode = try c.decodeIfPresent(String.self, forKey: .viewMode)
        canSwitchView = try c.decodeIfPresent(Bool.self, forKey: .canSwitchView)
        canInterrupt = try c.decodeIfPresent(Bool.self, forKey: .canInterrupt)
        canSteer = try c.decodeIfPresent(Bool.self, forKey: .canSteer)
        canQueue = try c.decodeIfPresent(Bool.self, forKey: .canQueue)
        queuePaused = try c.decodeIfPresent(Bool.self, forKey: .queuePaused)
        queue = try c.decodeIfPresent([QueuedItem].self, forKey: .queue)
        historyWarning = try c.decodeIfPresent(String.self, forKey: .historyWarning)
        session = try c.decodeIfPresent(SessionMeta.self, forKey: .session)
    }
}
