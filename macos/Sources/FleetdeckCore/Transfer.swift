import Foundation

public struct TransferView: Decodable, Sendable {
    public let operationId, revision, state, target, summary, warning: String
    public let canInterrupt: Bool
    public let source, executor: String?
    public let history: [String]?

    public func action(_ name: String, text: String) -> [String: String] {
        var request = ["action": name, "revision": revision]
        if name == "confirm" { request["summary"] = text }
        return request
    }
}

public struct ExternalThread: Decodable, Identifiable, Sendable {
    public struct Status: Decodable, Sendable { public let type: String }
    public let id, name, cwd: String
    public let status: Status
    public let updatedAt: Int64
    public var title: String { name.isEmpty ? cwd : name }
}

public struct Conversation: Decodable, Sendable {
    public struct Line: Decodable, Sendable { public let role, text: String }
    public let entries: [Line]?
    public let next: String?
}

extension PanelClient {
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
        let (data, status) = try await exchange(endpoints.inFleet("/api/codex/external"), method: "GET", body: nil)
        guard status == 200, let rows = try? JSONDecoder().decode([ExternalThread].self, from: data) else { throw refusal(data, status) }
        return rows.sorted { $0.updatedAt > $1.updatedAt }
    }

    public func conversation(_ ref: String, cursor: String) async throws(Refusal) -> Conversation {
        let path = "/api/codex/external/\(encodeURIComponent(ref))/history?cursor=\(encodeURIComponent(cursor))"
        let (data, status) = try await exchange(endpoints.inFleet(path), method: "GET", body: nil)
        guard status == 200, let page = try? JSONDecoder().decode(Conversation.self, from: data) else { throw refusal(data, status) }
        return page
    }
}
