import Foundation

// The routes the native card sheet and documents reader call, after
// web/js/api.js (setCardField, attachmentURL, resumeSession, inFleet) and
// web/js/docs.js (listDocs, fetchDoc). Every route with a body sends
// application/json: the server's guard answers 415 to anything else
// (internal/server/guard.go).

/// encodeURIComponent: everything but A-Z a-z 0-9 - _ . ! ~ * ' ( ) escaped.
func encodeURIComponent(_ text: String) -> String {
    var allowed = CharacterSet()
    allowed.insert(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.!~*'()")
    return text.addingPercentEncoding(withAllowedCharacters: allowed) ?? text
}

extension PanelEndpoints {
    /// A panel path in this page's fleet (inFleet, fleet.js withFleet): the
    /// server reads the fleet from the same parameter as the snapshot.
    public func inFleet(_ path: String) -> URL {
        guard let fleet else { return URL(string: origin + path)! }
        let separator = path.contains("?") ? "&" : "?"
        return URL(string: "\(origin)\(path)\(separator)fleet=\(encodeURIComponent(fleet))")!
    }

    /// PATCH {path, field, value, expect?, lang}: one frontmatter field of one card.
    public var cardWrite: URL { inFleet("/api/cards") }
    /// GET: the documents under the documentation roots.
    public var docs: URL { inFleet("/api/docs") }
    /// GET: one document's markdown, by the path the list handed out.
    public func docContent(path: String) -> URL { inFleet("/api/docs/content?path=\(encodeURIComponent(path))") }
    /// GET: one card's body, for a client streaming card heads alone.
    public func cardBody(path: String) -> URL { inFleet("/api/cards/body?path=\(encodeURIComponent(path))") }

    /// Where a card's link to one of its attachments is served. A card writes
    /// it as ../attachments/T-NNN/<name>, relative to itself; any other target
    /// is not an attachment, and gets nil (attachmentURL).
    public func attachment(_ src: String) -> URL? {
        let prefix = "../attachments/"
        guard src.hasPrefix(prefix) else { return nil }
        let rest = src.dropFirst(prefix.count)
        // `.+` in the JS: at least one character, and no line break.
        guard !rest.isEmpty, !rest.contains(where: \.isNewline) else { return nil }
        return inFleet("/api/attachments?path=\(encodeURIComponent(String(rest)))")
    }
}

/// One thing the server did around a card write: the agent told its card
/// moved, the session behind an accepted card tidied away (orchestrator.Step).
public struct CardWriteStep: Decodable, Equatable, Sendable {
    public var name: String
    public var note: String?
    public var error: String?

    public init(name: String, note: String? = nil, error: String? = nil) {
        self.name = name
        self.note = note
        self.error = error
    }
}

/// Which of the server's two successes a card write was: committed (204, or
/// 200 with committed true), or written to the file without its commit, with
/// the reason. Both are successes; a thrown Refusal means nothing was written.
public struct CardWrite: Equatable, Sendable {
    public var committed: Bool
    public var reason: String
    public var steps: [CardWriteStep]

    public init(committed: Bool, reason: String = "", steps: [CardWriteStep] = []) {
        self.committed = committed
        self.reason = reason
        self.steps = steps
    }
}

/// The panel's HTTP routes for the card sheet. Every failure is a Refusal:
/// the server's own words and code, or why no answer came.
public struct PanelClient: Sendable {
    public let endpoints: PanelEndpoints
    private let session: URLSession

    public init(endpoints: PanelEndpoints, session: URLSession = .shared) {
        self.endpoints = endpoints
        self.session = session
    }

    /// Writes one field. value is always a string: the route rejects a number.
    /// expect is sent only when given; lang is the page's language, which a
    /// stage set by hand is announced to the card's session in.
    public func setCardField(path: String, field: String, value: String, expect: String? = nil,
                             lang: String) async throws(Refusal) -> CardWrite {
        var body = ["path": path, "field": field, "value": value, "lang": lang]
        if let expect { body["expect"] = expect }
        let (data, status) = try await exchange(endpoints.cardWrite, method: "PATCH", body: body)
        switch status {
        case 204:
            return CardWrite(committed: true)
        case 200:
            // A 200 whose body cannot be read is not committed: claiming a
            // commit nobody can see is the one mistake here that misleads.
            struct Answer: Decodable {
                var committed: Bool?
                var reason: String?
                var steps: [CardWriteStep]?
            }
            let answer = try? JSONDecoder().decode(Answer.self, from: data)
            return CardWrite(committed: answer?.committed == true, reason: answer?.reason ?? "", steps: answer?.steps ?? [])
        default:
            throw refusal(data, status)
        }
    }

    /// The documentation list; a 404 says there are no roots, or none readable.
    public func listDocs() async throws(Refusal) -> [Doc] {
        let (data, status) = try await exchange(endpoints.docs, method: "GET", body: nil)
        guard (200..<300).contains(status) else { throw refusal(data, status) }
        do {
            return try JSONDecoder().decode([Doc]?.self, from: data) ?? []
        } catch {
            throw Refusal(error.localizedDescription, status: status)
        }
    }

    /// One document's markdown, frontmatter included (documentBody cuts it).
    public func document(path: String) async throws(Refusal) -> String {
        let (data, status) = try await exchange(endpoints.docContent(path: path), method: "GET", body: nil)
        guard (200..<300).contains(status) else { throw refusal(data, status) }
        struct Answer: Decodable { var body: String? }
        do {
            return try JSONDecoder().decode(Answer.self, from: data).body ?? ""
        } catch {
            throw Refusal(error.localizedDescription, status: status)
        }
    }

    /// One card's body, by its path on the fleet's board.
    public func cardBody(path: String) async throws(Refusal) -> String {
        let (data, status) = try await exchange(endpoints.cardBody(path: path), method: "GET", body: nil)
        guard (200..<300).contains(status) else { throw refusal(data, status) }
        struct Answer: Decodable { var body: String? }
        do {
            return try JSONDecoder().decode(Answer.self, from: data).body ?? ""
        } catch {
            throw Refusal(error.localizedDescription, status: status)
        }
    }

    /// Brings a stopped session back; answers once it is up or failed to come up.
    public func resume(short: String) async throws(Refusal) {
        let (data, status) = try await exchange(endpoints.resume(short: short), method: "POST", body: [:], timeout: 180)
        guard (200..<300).contains(status) else { throw refusal(data, status) }
    }

    private func exchange(_ url: URL, method: String, body: [String: String]?,
                          timeout: TimeInterval = 30) async throws(Refusal) -> (Data, Int) {
        var request = URLRequest(url: url)
        request.httpMethod = method
        request.timeoutInterval = timeout
        request.cachePolicy = .reloadIgnoringLocalCacheData
        if let body {
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.httpBody = try? JSONSerialization.data(withJSONObject: body, options: [.sortedKeys])
        }
        do {
            let (data, response) = try await session.data(for: request)
            return (data, (response as? HTTPURLResponse)?.statusCode ?? 0)
        } catch {
            throw Refusal(error.localizedDescription)
        }
    }

    /// The server's error text when it sent one, its status otherwise, and the
    /// rule's code when there is one (refusal, messageFor).
    private func refusal(_ data: Data, _ status: Int) -> Refusal {
        let object = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any]
        let error = (object?["error"] as? String).flatMap { $0.isEmpty ? nil : $0 }
        let code = (object?["code"] as? String).flatMap { $0.isEmpty ? nil : $0 }
        return Refusal(error ?? "HTTP \(status)", code: code, status: status)
    }
}
