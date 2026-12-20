import Foundation
import Synchronization
import Testing
@testable import FleetdeckCore

/// Answers every request of the session it is installed in with the one
/// canned answer, and keeps the request it was asked.
final class StubProtocol: URLProtocol {
    struct Answer: Sendable {
        var status: Int
        var body: String
    }

    struct Seen: Sendable {
        var method: String
        var url: String
        var contentType: String?
        var body: [String: String]?
        /// The body as sent, for one whose values are not all strings.
        var raw: Data?
    }

    static let state = Mutex<(answer: Answer?, failure: URLError.Code?, seen: [Seen])>((nil, nil, []))

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func stopLoading() {}

    override func startLoading() {
        var data = request.httpBody
        if data == nil, let stream = request.httpBodyStream {
            stream.open()
            var bytes = Data()
            var buffer = [UInt8](repeating: 0, count: 4096)
            while stream.hasBytesAvailable {
                let n = stream.read(&buffer, maxLength: buffer.count)
                if n <= 0 { break }
                bytes.append(buffer, count: n)
            }
            stream.close()
            data = bytes
        }
        let seen = Seen(method: request.httpMethod ?? "", url: request.url?.absoluteString ?? "",
                        contentType: request.value(forHTTPHeaderField: "Content-Type"),
                        body: data.flatMap { try? JSONDecoder().decode([String: String].self, from: $0) }, raw: data)
        let (answer, failure) = StubProtocol.state.withLock { state in
            state.seen.append(seen)
            return (state.answer, state.failure)
        }
        if let failure {
            client?.urlProtocol(self, didFailWithError: URLError(failure))
            return
        }
        let reply = answer ?? Answer(status: 500, body: "")
        let response = HTTPURLResponse(url: request.url!, statusCode: reply.status, httpVersion: "HTTP/1.1", headerFields: nil)!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(reply.body.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }
}

// One stub for the suite, so its cases take turns.
@Suite(.serialized) struct PanelAPITests {
    let client: PanelClient

    init() {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [StubProtocol.self]
        client = PanelClient(endpoints: PanelEndpoints(page: "http://127.0.0.1:7777/?fleet=work%20one")!,
                             session: URLSession(configuration: configuration))
        StubProtocol.state.withLock { $0 = (nil, nil, []) }
    }

    func answer(_ status: Int, _ body: String = "") {
        StubProtocol.state.withLock { $0.answer = StubProtocol.Answer(status: status, body: body) }
    }

    var seen: [StubProtocol.Seen] { StubProtocol.state.withLock { $0.seen } }

    @Test func settingsWritesUseTheControlTypesOnTheWire() async throws {
        answer(200, #"{"values":{"ui.terminal_font_size":13},"restart":[],"claude":{},"codex":{}}"#)
        let page = try await client.writeSettings([
            "workers.sandbox": .bool(true),
            "ui.terminal_font_size": SettingWrite(key: "ui.terminal_font_size", text: "13"),
            "agent.command": SettingWrite(key: "agent.command", text: "/opt/claude\n --x \n\n"),
            "notify.silence_after": SettingWrite(key: "notify.silence_after", text: "45m"),
        ])
        #expect(page.int("ui.terminal_font_size") == 13)
        let sent = try #require(seen.first)
        #expect(sent.method == "PATCH")
        #expect(sent.contentType == "application/json")
        let data = try #require(sent.raw)
        let object = try JSONDecoder().decode([String: SettingValue].self, from: data)
        #expect(object == ["workers.sandbox": .bool(true), "ui.terminal_font_size": .int(13),
                           "agent.command": .list(["/opt/claude", "--x"]), "notify.silence_after": .string("45m")])
    }

    @Test func anInvalidPortReachesThePanelAsNullAndReportsItsRefusal() async throws {
        answer(400, #"{"error":"invalid port"}"#)
        do {
            _ = try await client.writeSettings(["server.port": SettingWrite(key: "server.port", text: "port")])
            Issue.record("accepted an invalid port")
        } catch {
            #expect(error.text == "invalid port")
        }
        let data = try #require(seen.first?.raw)
        #expect(String(decoding: data, as: UTF8.self) == #"{"server.port":null}"#)
    }

    @Test func aNewCardNeverConfirmsAnExistingWorkersTransfer() async throws {
        answer(200, #"{"operationId":"other","revision":"r","state":"preview","source":"a1111111","executor":"codex","target":"","summary":"task","warning":"","canInterrupt":false}"#)
        await #expect(throws: Refusal.self) {
            try await client.assignExecutor(path: "/c.md", executor: "codex", strings: Strings(language: "en"))
        }
        #expect(seen.count == 1)
        #expect(seen.first?.body?["expectedSession"] == "")
        #expect(seen.first?.body?["executor"] == "codex")
    }

    @Test func aCardWriteIsAJSONPatchInTheFleet() async throws {
        answer(204)
        let write = try await client.setCardField(path: "/b/T-1.md", field: "progress", value: "40", lang: "ru")
        #expect(write == CardWrite(committed: true))
        let request = try #require(seen.first)
        #expect(request.method == "PATCH")
        #expect(request.url == "http://127.0.0.1:7777/api/cards?fleet=work%20one")
        #expect(request.contentType == "application/json")
        // No expect key unless one is given: absent means whatever the card holds.
        #expect(request.body == ["path": "/b/T-1.md", "field": "progress", "value": "40", "lang": "ru"])
    }

    @Test func anExpectationIsSentWhenGivenEvenEmpty() async throws {
        answer(204)
        _ = try await client.setCardField(path: "/b/T-1.md", field: "stage", value: "active", expect: "", lang: "en")
        #expect(seen.first?.body?["expect"] == "")
    }

    @Test func aWriteWithoutItsCommitIsASuccessWithItsReasonAndSteps() async throws {
        answer(200, #"{"written": true, "committed": false, "reason": "gpg failed", "steps": [{"name": "tell", "error": "busy"}]}"#)
        let write = try await client.setCardField(path: "/b/T-1.md", field: "stage", value: "done", lang: "en")
        #expect(write == CardWrite(committed: false, reason: "gpg failed", steps: [CardWriteStep(name: "tell", error: "busy")]))
    }

    @Test func aCommittedWriteWithStepsIsCommitted() async throws {
        answer(200, #"{"written": true, "committed": true, "steps": [{"name": "tell", "note": "sent"}]}"#)
        let write = try await client.setCardField(path: "/b/T-1.md", field: "stage", value: "done", lang: "en")
        #expect(write == CardWrite(committed: true, steps: [CardWriteStep(name: "tell", note: "sent")]))
    }

    @Test func aTwoHundredThatCannotBeReadIsNotCommitted() async throws {
        answer(200, "not json")
        #expect(try await client.setCardField(path: "/b/T-1.md", field: "stage", value: "done", lang: "en") == CardWrite(committed: false))
    }

    @Test func aRuleRefusalCarriesItsCode() async throws {
        answer(422, #"{"error": "board: session required", "code": "session_required"}"#)
        let refusal = await #expect(throws: Refusal.self) {
            try await client.setCardField(path: "/b/T-1.md", field: "stage", value: "active", lang: "en")
        }
        #expect(refusal == Refusal("board: session required", code: "session_required", status: 422))
    }

    @Test func aRefusalWithoutABodyIsItsStatus() async throws {
        answer(409, "")
        let refusal = await #expect(throws: Refusal.self) {
            try await client.setCardField(path: "/b/T-1.md", field: "stage", value: "active", lang: "en")
        }
        #expect(refusal == Refusal("HTTP 409", code: nil, status: 409))
    }

    @Test func noAnswerIsARefusalWithNoStatus() async throws {
        StubProtocol.state.withLock { $0.failure = .cannotConnectToHost }
        let refusal = await #expect(throws: Refusal.self) { try await client.listDocs() }
        #expect(refusal?.status == 0)
    }

    @Test func theDocumentationListDecodes() async throws {
        answer(200, #"[{"path": "/d/r.md", "title": "r.md", "root": "/d", "session": "ab12", "created": "2026-12-01T00:00:00Z"}, {"path": "/d/s.md", "title": "s.md", "root": "/d"}]"#)
        let docs = try await client.listDocs()
        #expect(docs == [Doc(path: "/d/r.md", title: "r.md", root: "/d", session: "ab12", created: "2026-12-01T00:00:00Z"),
                         Doc(path: "/d/s.md", title: "s.md", root: "/d")])
        #expect(seen.first?.url == "http://127.0.0.1:7777/api/docs?fleet=work%20one")
        #expect(seen.first?.method == "GET")
    }

    @Test func noDocumentationRootsIsARefusal() async throws {
        answer(404, #"{"error": "no documentation roots are configured"}"#)
        let refusal = await #expect(throws: Refusal.self) { try await client.listDocs() }
        #expect(refusal?.text == "no documentation roots are configured")
    }

    @Test func aDocumentIsReadByItsPath() async throws {
        answer(200, #"{"path": "/d/r r.md", "body": "---\nsession: ab\n---\n# R\n"}"#)
        #expect(try await client.document(path: "/d/r r.md") == "---\nsession: ab\n---\n# R\n")
        #expect(seen.first?.url == "http://127.0.0.1:7777/api/docs/content?path=%2Fd%2Fr%20r.md&fleet=work%20one")
    }

    @Test func aCardsBodyIsReadByItsPathInTheFleet() async throws {
        answer(200, ##"{"body": "# T-1\n\nText [[x]].\n"}"##)
        #expect(try await client.cardBody(path: "/b/active/T-1.md") == "# T-1\n\nText [[x]].\n")
        #expect(seen.first?.method == "GET")
        #expect(seen.first?.url == "http://127.0.0.1:7777/api/cards/body?path=%2Fb%2Factive%2FT-1.md&fleet=work%20one")
    }

    @Test func aCardOffTheBoardHasNoBody() async {
        answer(404, #"{"error": "no card at /x.md on this board"}"#)
        await #expect(throws: Refusal("no card at /x.md on this board", status: 404)) { try await client.cardBody(path: "/x.md") }
    }

    @Test func aResumeIsAPostWithAnEmptyObject() async throws {
        answer(204)
        try await client.resume(short: "ab12")
        #expect(seen.first?.method == "POST")
        #expect(seen.first?.url == "http://127.0.0.1:7777/api/sessions/ab12/resume")
        #expect(seen.first?.contentType == "application/json")
        #expect(seen.first?.body == [:])
    }

    @Test func aResumeTheDaemonRefusesSaysWhy() async throws {
        answer(409, #"{"error": "session is not resumable"}"#)
        let refusal = await #expect(throws: Refusal.self) { try await client.resume(short: "ab12") }
        #expect(refusal?.text == "session is not resumable")
    }
}

@Suite struct AttachmentURLTests {
    @Test func anAttachmentIsServedFromTheAttachmentsRouteInTheFleet() {
        let fleet = PanelEndpoints(page: "http://127.0.0.1:7777/?fleet=work")!
        #expect(fleet.attachment("../attachments/T-001/отчёт.pdf")?.absoluteString
            == "http://127.0.0.1:7777/api/attachments?path=T-001%2F%D0%BE%D1%82%D1%87%D1%91%D1%82.pdf&fleet=work")
        let plain = PanelEndpoints(page: "http://127.0.0.1:7777/")!
        #expect(plain.attachment("../attachments/T-1/a b(1).png")?.absoluteString
            == "http://127.0.0.1:7777/api/attachments?path=T-1%2Fa%20b(1).png")
    }

    @Test(arguments: ["../attachments/", "attachments/T-1/a.png", "https://example.com/a.png", "../attachments/a\nb"])
    func anythingElseIsNoAttachment(src: String) {
        #expect(PanelEndpoints(page: "http://127.0.0.1:7777/")!.attachment(src) == nil)
    }

    @Test func encodeURIComponentKeepsWhatJavaScriptKeeps() {
        #expect(encodeURIComponent("aZ09-_.!~*'()") == "aZ09-_.!~*'()")
        #expect(encodeURIComponent("/ ?&=#+é") == "%2F%20%3F%26%3D%23%2B%C3%A9")
    }
}
