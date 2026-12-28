import Foundation

public struct TransferView: Decodable, Sendable {
    public let operationId, revision, state, target, summary, warning: String
    public let canInterrupt: Bool
    public let source, executor: String?
    public let history: [String]?
    public let recovery: String?
    public let worktreeBlocked: Bool?
    public let directory: String?

    public var requiresShutdownConfirmation: Bool { recovery == "unknown" }

    public func canTransfer(stopped: Bool, directoryConfirmed: Bool = false) -> Bool {
        (directory == nil || directoryConfirmed) && worktreeBlocked != true && (!requiresShutdownConfirmation || stopped)
    }

    public func action(_ name: String, text: String, stopped: Bool = false, directoryConfirmed: Bool = false) -> [String: String] {
        var request = ["action": name, "revision": revision]
        if name == "confirm" {
            request["summary"] = text
            if directoryConfirmed { request["confirmedDirectory"] = directory }
            if stopped && requiresShutdownConfirmation { request["stoppedSession"] = source }
        }
        return request
    }
}

public struct ExternalThread: Decodable, Identifiable, Sendable {
    public struct Status: Decodable, Sendable { public let type: String }
    public let id, name, cwd: String
    public let status: Status
    public let updatedAt: Int64
    public let desktopProfile: Bool?
    public let managed: Bool?
    public let preview: String?
    public var title: String {
        if !name.isEmpty { return name }
        if let preview, !preview.isEmpty { return preview }
        return cwd.isEmpty ? String(id.prefix(8)) : cwd
    }

    public static func initialTab(_ rows: [Self]) -> Bool {
        !rows.isEmpty && rows.allSatisfy { $0.managed == true }
    }

    public static func filtered(_ rows: [Self], managed: Bool, query: String) -> [Self] {
        rows.filter { row in
            (row.managed == true) == managed && (query.isEmpty ||
                [row.name, row.cwd, row.preview ?? ""].contains { $0.localizedCaseInsensitiveContains(query) })
        }
    }
}

public struct Conversation: Decodable, Sendable {
    public struct Line: Decodable, Sendable { public let role, text: String }
    public let entries: [Line]?
    public let next: String?
}

extension PanelClient {
    public func updateTeam(_ body: [String: String]) async throws(Refusal) {
        let (data, status) = try await exchange(endpoints.inFleet("/api/team"), method: "POST", body: body, timeout: 100)
        guard status == 200 else { throw refusal(data, status) }
    }

    public func queryTeam(_ body: [String: String]) async throws(Refusal) -> CardTeam {
        let (data, status) = try await exchange(endpoints.inFleet("/api/team"), method: "POST", body: body, timeout: 100)
        guard status == 200, let reply = try? JSONDecoder().decode(CardTeam.self, from: data) else {
            throw refusal(data, status)
        }
        return reply
    }

    /// Reuse the board's revision check. Only a new card with no session
    /// allows confirmation from the menu without reviewing a handoff.
    public func assignExecutor(path: String, executor: String, strings: Strings) async throws(Refusal) {
        let row = try await transfer(["kind": "card", "card": path, "expectedSession": "",
                                      "executor": executor, "lang": langCode(strings)])
        guard row.state == "preview", (row.source ?? "").isEmpty, row.target.isEmpty, row.executor == executor,
              !row.revision.isEmpty, !row.operationId.isEmpty else { throw Refusal(strings["executor_changed"]) }
        let result = try await transfer(row.action("confirm", text: ""), id: row.operationId)
        guard result.state == "sent" else {
            throw Refusal(result.warning.isEmpty ? strings["executor_changed"] : result.warning)
        }
    }

    public func transfer(_ body: [String: String], id: String? = nil) async throws(Refusal) -> TransferView {
        let path = id.map { "/api/transfers/\(encodeURIComponent($0))/actions" } ?? "/api/transfers/preview"
        let (data, status) = try await exchange(endpoints.inFleet(path), method: "POST", body: body, timeout: 200)
        if (status == 200 || status == 409), let result = try? JSONDecoder().decode(TransferView.self, from: data) {
            return result
        }
        throw refusal(data, status)
    }

    public func transferState(_ id: String) async throws(Refusal) -> TransferView {
        let path = "/api/transfers/\(encodeURIComponent(id))"
        let (data, status) = try await exchange(endpoints.inFleet(path), method: "GET", body: nil, timeout: 200)
        guard status == 200, let row = try? JSONDecoder().decode(TransferView.self, from: data) else { throw refusal(data, status) }
        return row
    }

    public func externalThreads() async throws(Refusal) -> [ExternalThread] {
        let (data, status) = try await exchange(endpoints.inFleet("/api/codex/external?scope=all"), method: "GET", body: nil)
        guard status == 200, let rows = try? JSONDecoder().decode([ExternalThread].self, from: data) else { throw refusal(data, status) }
        return rows.sorted { $0.updatedAt > $1.updatedAt }
    }

    public func conversation(_ ref: String, cursor: String) async throws(Refusal) -> Conversation {
        let path = "/api/codex/external/\(encodeURIComponent(ref))/history?scope=all&cursor=\(encodeURIComponent(cursor))"
        let (data, status) = try await exchange(endpoints.inFleet(path), method: "GET", body: nil)
        guard status == 200, let page = try? JSONDecoder().decode(Conversation.self, from: data) else { throw refusal(data, status) }
        return page
    }
}

/// Files stay on the Mac. Only the visible excerpt can become part of a reviewed message.
public enum TranscriptExcerpt {
    public static func read(_ raw: String, jsonLines: Bool) -> String {
        let lines = raw.components(separatedBy: .newlines)
        let text = jsonLines ? lines.compactMap(message).suffix(12).joined(separator: "\n\n") : raw
        let sensitive = #"(?i)authorization:|bearer |api[_-]?key|password|secret|token[ :=]|private key|sk-[a-zA-Z0-9_-]{12,}|gh[pousr]_"#
        let clean = text.components(separatedBy: .newlines).map { line in
            line.range(of: sensitive, options: .regularExpression) == nil ? line : "[redacted]"
        }.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
        if clean.count <= 8000 { return clean }
        return String(clean.prefix(2500)) + "\n[…]\n" + String(clean.suffix(5400))
    }

    private static func message(_ line: String) -> String? {
        guard let row = try? JSONSerialization.jsonObject(with: Data(line.utf8)) as? [String: Any],
              let type = row["type"] as? String else { return nil }
        let role: String
        let body: [String: Any]
        if type == "response_item", let item = row["payload"] as? [String: Any],
           item["type"] as? String == "message", let author = item["role"] as? String {
            role = author
            body = item
        } else if let item = row["message"] as? [String: Any], row["isMeta"] as? Bool != true {
            role = type
            body = item
        } else { return nil }
        guard role == "assistant" || role == "user" else { return nil }
        let blocks = body["content"] as? [[String: Any]] ?? []
        let text = body["content"] as? String ?? blocks.compactMap { part -> String? in
            guard ["text", "input_text", "output_text"].contains(part["type"] as? String ?? "") else { return nil }
            return part["text"] as? String
        }.joined(separator: "\n")
        guard !text.isEmpty, !text.hasPrefix("<environment_context>"), !text.hasPrefix("# AGENTS.md") else { return nil }
        return role + " · " + text
    }
}
