import Foundation
import Testing
@testable import FleetdeckCore

private func startSnapshot(_ json: String) throws -> Snapshot { try Snapshot.decode(Data(json.utf8)) }

@Suite struct StartScreenTests {
    // Three fleets: a session of work's waiting, an unclaimed one running, a
    // stopped one of home's, and one of both.
    let snap = #"""
    {"fleet":"work","fleets":["work","home","lab"],"sessions":[
      {"id":"1","short":"a","fleets":["work"],"waiting":"yes","lifecycle":"running"},
      {"id":"2","short":"b","waiting":"no","lifecycle":"running"},
      {"id":"3","short":"c","fleets":["home"],"waiting":"no","lifecycle":"stopped"},
      {"id":"4","short":"d","fleets":["home","lab"],"waiting":"yes","lifecycle":"running"}
    ]}
    """#

    @Test func eachFleetIsARowWithItsRunningSessionsAndItsOwnQuestions() throws {
        let rows = startRows(try startSnapshot(snap), last: "home")
        #expect(rows == [
            StartRow(name: "work", last: false, sessions: 2, waiting: 1, deletable: false),
            StartRow(name: "home", last: true, sessions: 2, waiting: 1, deletable: true),
            StartRow(name: "lab", last: false, sessions: 2, waiting: 1, deletable: true),
        ])
    }

    @Test func noFleetsYetIsNoRowsAndNoMarkWithoutALastFleet() throws {
        #expect(startRows(nil, last: "work").isEmpty)
        #expect(startRows(try startSnapshot(#"{"sessions":[]}"#), last: "").isEmpty)
        #expect(startRows(try startSnapshot(#"{"fleets":["work"]}"#), last: "").map(\.last) == [false])
    }

    @Test func theFormAsksForANameThenAFolder() {
        #expect(NewFleet(name: "  ", path: "/x").refusal == "start_name_required")
        #expect(NewFleet(name: "lab", path: " ").refusal == "setup_path_required")
        let form = NewFleet(name: " lab ", path: " ~/fleets/lab ")
        #expect(form.refusal == nil)
        #expect(form.body == ["name": "lab", "path": "~/fleets/lab"])
        let t = Strings(language: "ru")
        #expect(t["start_name_required"] == "Укажите имя флота" && t["setup_path_required"] == "Укажите папку")
    }

    @Test func aChosenFolderTakesTheFleetsNameInside() {
        var form = NewFleet(name: "lab")
        form.chose("/Users/me/fleets/")
        #expect(form.path == "/Users/me/fleets/lab")
        var unnamed = NewFleet()
        unnamed.chose("/Users/me/fleets")
        #expect(unnamed.path == "/Users/me/fleets")
        unnamed.chose("")
        #expect(unnamed.path == "/Users/me/fleets")
    }

    @Test func theStepsReadAsTheWebsStepList() throws {
        let made = try JSONDecoder().decode(FleetMade.self, from: Data(#"""
        {"ok":false,"steps":[{"name":"folder","note":"made","detail":"/x/lab"},{"name":"panel","error":"port busy"}]}
        """#.utf8))
        let t = Strings(language: "en")
        #expect(made.steps.map { $0.line(t) } == ["folder: made", "panel: skipped: port busy"])
        #expect(made.steps[0].detail == "/x/lab" && !made.steps[0].refused && made.steps[1].refused)
        #expect(made.statusKey == "start_not_served")
        #expect(FleetMade(ok: false, steps: [FleetStep(name: "config", error: "no")]).statusKey == "start_failed")
        #expect(FleetMade(ok: true, steps: []).statusKey == "start_made")
        #expect(try JSONDecoder().decode(FleetMade.self, from: Data("{}".utf8)) == FleetMade(ok: false, steps: []))
    }

    @Test func theDeleteDialogNamesTheFleetAndWhatWasKept() {
        let t = Strings(language: "en")
        #expect(deleteQuestion("lab", t).hasPrefix("Fleet lab: its running sessions are stopped"))
        #expect(deletedStatus(kept: [], t) == "The fleet is deleted.")
        #expect(deletedStatus(kept: ["/d/a", "/d/b"], t) == "The fleet is deleted. Left on the disk, outside its folder: /d/a, /d/b")
        #expect(deleteQuestion("lab", Strings(language: "ru")).hasPrefix("Флот lab:"))
    }

    @Test func theWindowsHandOffDecodes() throws {
        let page = try JSONDecoder().decode(StartPage.self, from: Data(#"{"url":"http://127.0.0.1:7777/","openNew":true,"last":"work","language":"ru"}"#.utf8))
        #expect(page == StartPage(url: "http://127.0.0.1:7777/", openNew: true, last: "work", language: "ru"))
        #expect(try JSONDecoder().decode(StartPage.self, from: Data(#"{"url":"u"}"#.utf8)).openNew == nil)
    }
}

extension PanelAPITests {
    @Test func makingAFleetPostsItsNameAndFolder() async throws {
        answer(200, #"{"ok":true,"steps":[{"name":"folder","note":"made"}]}"#)
        let made = try await client.createFleet(NewFleet(name: " lab ", path: "/x/lab"))
        #expect(made == FleetMade(ok: true, steps: [FleetStep(name: "folder", note: "made")]))
        let request = try #require(seen.first)
        #expect(request.method == "POST")
        #expect(request.url == "http://127.0.0.1:7777/api/fleets")
        #expect(request.contentType == "application/json")
        #expect(request.body == ["name": "lab", "path": "/x/lab"])
    }

    @Test func aPanelThatMakesNoFleetsRefusesWith503() async throws {
        answer(503, #"{"error":"this panel does not make fleets"}"#)
        let refusal = await #expect(throws: Refusal.self) { try await client.createFleet(NewFleet(name: "lab", path: "/x")) }
        #expect(refusal == Refusal("this panel does not make fleets", status: 503))
    }

    @Test func deletingAFleetNamesItInThePathAndSaysWhatWasKept() async throws {
        answer(200, #"{"ok":true,"kept":["/docs/lab"]}"#)
        #expect(try await client.deleteFleet("my lab") == ["/docs/lab"])
        let request = try #require(seen.first)
        #expect(request.method == "DELETE")
        #expect(request.url == "http://127.0.0.1:7777/api/fleets/my%20lab")
        answer(409, #"{"error":"the fleet's orchestrator is running"}"#)
        let refusal = await #expect(throws: Refusal.self) { try await client.deleteFleet("lab") }
        #expect(refusal?.text == "the fleet's orchestrator is running")
    }
}
