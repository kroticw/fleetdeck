import Foundation
import Testing
@testable import FleetdeckCore

// --- web/tests/domains.test.js -------------------------------------------------------------

private let english = Strings(language: "en")

private func snap(_ json: String) throws -> Snapshot { try Snapshot.decode(Data(json.utf8)) }

private let world = #"""
{"domains":[{"name":"VPN","dir":"vpn","repos":["vpn/a"]},{"name":"Home","repos":["home/x"]}],
 "sessions":[{"short":"a1","repo":"home/x"}],"cards":[]}
"""#

@Suite struct DomainsTests {
    @Test func activityCountsSessionsAndCardsPerRepositoryWhateverWayACardSpellsIt() throws {
        let counts = domainActivity(try snap(#"""
        {"sessions":[{"short":"a","repo":"vpn/a"},{"short":"b","repo":"vpn/a"},{"short":"c"}],
         "cards":[{"path":"/1","repo":"~/vpn/a/"},{"path":"/2","repo":"vpn/b"},{"path":"/3","repo":""}]}
        """#))
        #expect(counts["vpn/a"] == RepoActivity(sessions: 2, cards: 1))
        #expect(counts["vpn/b"] == RepoActivity(sessions: 0, cards: 1))
        #expect(counts.count == 2)
        #expect(RepoActivity(sessions: 2, cards: 1).text(english) == "cards: 1 · sessions: 2")
    }

    @Test func theRepositoriesAPersonWorksInComeFirst() {
        let counts = ["z": RepoActivity(sessions: 1), "m": RepoActivity(cards: 30)]
        #expect(byActivity(["a", "m", "z", "b"], counts) == ["z", "m", "a", "b"])
    }

    @Test func aFolderChosenNamesTheDomainAndChecksTheRepositoriesNoDomainHolds() throws {
        let s = try snap(world)
        var form = NewDomainForm()
        form.picked(dir: "src/vpn", found: ["vpn/a", "vpn/b"], domains: s.domains)
        #expect(form.name == "vpn" && !form.named)
        #expect(form.checked == ["vpn/b"])
        #expect(form.rows(s, english) == [RepoRow(repo: "vpn/a", note: "in domain VPN"), RepoRow(repo: "vpn/b", note: "")])
        // A name typed is kept through another folder.
        form.name = "Network"
        form.picked(dir: "net", found: [], domains: s.domains)
        #expect(form.name == "Network")
        #expect(form.submission == DomainSubmission(name: "Network", dir: "net", repos: []))
    }

    @Test func selectAllAndClearAllAndTheSearchOnlyForALongList() {
        var form = NewDomainForm()
        form.picked(dir: "d", found: ["a", "b"], domains: [])
        #expect(form.allChecked && !form.searchShown)
        form.toggleAll()
        #expect(form.checked.isEmpty)
        form.toggle("b")
        #expect(form.submission.repos == ["b"])
        form.picked(dir: "d", found: (1...8).map { "r\($0)" }, domains: [])
        #expect(form.searchShown)
        form.search = "R8"
        #expect(form.rows(nil, english).map(\.repo) == ["r8"])
    }

    @Test func aDomainsWindowOffersTheFolderAndTheRecentOnesNotYetIn() throws {
        let s = try snap(world)
        var d = try #require(DomainRepos("VPN", in: s.domains))
        d.inDir = ["vpn/a", "vpn/b"]
        let offered = d.offered(s, english)
        #expect(offered.map(\.title) == ["In the folder ~/vpn", "Recent"])
        #expect(offered[0].rows == [RepoRow(repo: "vpn/b", note: "")])
        #expect(offered[1].rows == [RepoRow(repo: "home/x", note: "move from Home")])
        d.added("vpn/b")
        #expect(d.repos == ["vpn/a", "vpn/b"])
        #expect(d.offered(s, english).map(\.title) == ["Recent"])
        d.removed("vpn/a")
        #expect(d.repos == ["vpn/b"])
    }

    @Test func aDomainJustMadeOpensFromWhatWasSentBeforeTheSnapshotHasIt() {
        let known = DomainSubmission(name: "New", dir: "n", repos: [])
        #expect(DomainRepos("New", in: [], known: known)?.dir == "n")
        #expect(DomainRepos("Gone", in: [], known: known) == nil)
    }

    @Test func theRoutesAreTheWebs() throws {
        let e = try #require(PanelEndpoints(page: "http://127.0.0.1:7777/?fleet=work"))
        #expect(e.domainRepos("V P").absoluteString == "http://127.0.0.1:7777/api/domains/V%20P/repos")
        #expect(e.domainRepo("VPN", repo: "vpn/a").absoluteString == "http://127.0.0.1:7777/api/domains/VPN/repos?repo=vpn%2Fa")
        #expect(e.repos(in: "src/x").absoluteString == "http://127.0.0.1:7777/api/repos?dir=src%2Fx")
    }
}
