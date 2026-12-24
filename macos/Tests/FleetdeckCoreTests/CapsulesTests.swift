import Foundation
import Testing
@testable import FleetdeckCore

private let english = Strings(language: "en")
private let russian = Strings(language: "ru")

private func decoded(_ json: String) throws -> Snapshot { try Snapshot.decode(Data(json.utf8)) }

// --- web/js/_tests/capsules.test.js ----------------------------------------------------

private let colors = CapsuleColors(levels: [.cool: "#2f9e44", .warm: "#a15c00", .hot: "#c92a2a", .stale: "#5b6470", .off: "#8791a0"],
                                   attn: "#c2410c", muted: "#6b7280")

private func model(build: Build? = nil, limits: [LimitSummary] = [], limitsMenu: LimitsMenu? = nil, update: String = "",
                   counts: HeaderCounts = HeaderCounts(waiting: 1, stalled: 0, unknown: 0), theme: String? = nil,
                   accent: String? = nil, opaque: Bool = false) -> CapsuleModel {
    capsuleModel(build: build ?? Build(version: "1.8.0", revision: "abcdef1234"), fleet: "obsidian",
                 fleets: [FleetEntry(name: "obsidian", current: true, waiting: 1), FleetEntry(name: "work", current: false, waiting: 0)],
                 limits: limits, limitsMenu: limitsMenu, update: update, counts: counts, theme: theme, colors: colors,
                 accent: accent, opaque: opaque, strings: russian)
}

private func object(_ m: CapsuleModel) throws -> NSDictionary {
    try #require(try JSONSerialization.jsonObject(with: m.json()) as? NSDictionary)
}

@Suite struct CapsulesTests {
    @Test func theBarCarriesTheBrandTheFleetAndItsMenuInThePagesWords() throws {
        let m = model()
        #expect(m.version == 1)
        #expect(m.brand == .init(name: "fleetdeck", version: "1.8.0"))
        #expect(m.fleet == .init(name: "obsidian", label: "флот",
                                 fleets: [FleetEntry(name: "obsidian", current: true, waiting: 1), FleetEntry(name: "work", current: false, waiting: 0)],
                                 all: "Все флоты", add: "Завести флот…"))
        #expect(m.limitsLabel == "Лимиты")
        let json = try object(m)
        #expect(json["tabs"] == nil && json["newCard"] == nil, "the tabs and the new card button are the board's own head")
    }

    @Test func aBuildFromACheckoutIsNamedAsTheWebBrandNamesIt() {
        #expect(model(build: Build(version: "dev", revision: "abcdef1234", modified: true)).brand.version == "dev abcdef1*")
        #expect(buildLabel(Build(version: "dev")) == "dev")
        #expect(buildLabel(Build(revision: "abcdef1234")) == "abcdef1")
        #expect(buildLabel(nil) == "")
    }

    @Test func aLimitCarriesItsLevelAndTheColourOfThatLevel() {
        #expect(model(limits: [LimitSummary(label: "Codex", pct: 63, level: .warm)]).limits ==
                [.init(label: "Codex", text: "63%", level: .warm, color: "#a15c00")])
    }

    @Test func aLimitWithNoNumberSaysSoInsteadOfAZero() {
        #expect(model(limits: [LimitSummary(label: "7д", pct: nil, level: .off)]).limits[0].text == "—")
    }

    @Test func aVersionOnOfferIsTheUpdateCapsuleNoneIsNoCapsule() {
        #expect(model().update == nil)
        #expect(model(update: "1.9.0").update == .init(text: "Доступна 1.9.0", action: "Обновить"))
    }

    @Test func theCountersSayHowManyWaitAndHowManyStalledInTheirColours() throws {
        #expect(model().counters == [.init(text: "1 ждёт ответа", color: "#c2410c"), .init(text: "0 остановились", color: "#6b7280", hollow: true)])
        #expect(model(counts: HeaderCounts(waiting: 0, stalled: 2, unknown: 3)).counters ==
                [.init(text: "0+? ждут ответа", color: "#6b7280"), .init(text: "2 остановились", color: "#c2410c")])
        let counts = HeaderCounts(waiting: 11, stalled: 21, unknown: 0)
        #expect(model(counts: counts).counters.map(\.text) == ["11 ждут ответа", "21 остановилась"])
        let pills = try #require(try object(model(counts: HeaderCounts(waiting: 0, stalled: 2, unknown: 0)))["counters"] as? [NSDictionary])
        #expect(pills[1]["hollow"] == nil, "hollow is said only when true")
    }

    @Test func theThemeIsItsThreeSegmentsAndTheChoice() {
        #expect(model().theme == .init(label: "Тема", choice: "system", light: "Светлая", system: "Авто", dark: "Тёмная", settings: "Настройки"))
        #expect(model(theme: "dark").theme.choice == "dark")
    }

    @Test func theLimitsMenuCarriesEveryModelsWindowsInTheirColours() {
        let menu = LimitsMenu(models: [LimitsMenuModel(name: "Codex", kind: "5 ч и неделя", level: .warm, rows: [
            LimitsMenuRow(title: "5 часов", text: "63%", pct: 63, level: .warm, note: "сброс через 2 ч"),
            LimitsMenuRow(title: "7 дней", text: "—", pct: nil, level: .off, note: ""),
        ])], updated: "обновлено Codex: 1 мин")
        #expect(model(limitsMenu: menu).limitsMenu == .init(title: "Лимиты", note: "сначала самые занятые", models: [
            .init(name: "Codex", kind: "5 ч и неделя", color: "#a15c00", rows: [
                .init(title: "5 часов", text: "63%", pct: 63, note: "сброс через 2 ч", color: "#a15c00"),
                .init(title: "7 дней", text: "—", pct: -1, note: "", color: "#8791a0"),
            ]),
        ], updated: "обновлено Codex: 1 мин", sources: "Источники…"))
        #expect(model().limitsMenu == nil, "no menu, no menu in the model")
    }

    @Test func theBarCarriesTheAccentAndTheWishForNoTransparency() throws {
        let m = model(accent: "#4f56d9", opaque: true)
        #expect(m.accent == "#4f56d9" && m.opaque == true)
        let plain = try object(model())
        #expect(plain["accent"] == nil && plain["opaque"] == nil)
    }

    // The JSON cmd/fleetdeck-window/capsulemodel.go reads.
    @Test func theJSONHasTheShapeTheWindowReads() throws {
        let json = try object(model(limits: [LimitSummary(label: "Claude", pct: 51, level: .cool)], update: "1.9.0"))
        #expect(Set(json.allKeys as! [String]) == ["version", "brand", "fleet", "limitsLabel", "limits", "update", "counters", "theme"])
        #expect(json["version"] as? Int == 1)
        #expect((json["limits"] as? [NSDictionary])?.first == ["label": "Claude", "text": "51%", "level": "cool", "color": "#2f9e44"] as NSDictionary)
        #expect(json["theme"] as? NSDictionary == ["label": "Тема", "choice": "system", "light": "Светлая", "system": "Авто", "dark": "Тёмная", "settings": "Настройки"] as NSDictionary)
    }

    // publishCapsules: the snapshot's theme, accent and glass.
    @Test func fromTheSnapshotTheThemeDecidesTheColoursAndTheAccent() throws {
        let now = Date(timeIntervalSince1970: 0)
        let light = capsuleModel(try decoded(#"{"theme": "light", "accent": "teal"}"#), systemDark: true, now: now, strings: english)
        #expect(light.theme.choice == "light")
        #expect(light.accent == "#0f766e")
        #expect(light.counters[0].color == "#4a4d55")
        let system = capsuleModel(try decoded(#"{"glass": "opaque"}"#), systemDark: true, now: now, strings: english)
        #expect(system.theme.choice == "system")
        #expect(system.accent == "#8b93ff", "indigo, dark")
        #expect(system.opaque == true)
        #expect(system.limitsMenu != nil, "the menu is always there for the window")
        #expect(capsuleModel(nil, update: "2.0.0", systemDark: false, now: now, strings: english).update?.text == "2.0.0 is available")
    }
}

// --- web/tests/limits.test.js, limitslist.test.js and header.test.js's limits ------------

private let now = parseGoTime("2026-11-05T12:00:00Z")!
private let claude = #"{"fiveHour": {"utilization": 13, "resetsAt": "2026-11-05T14:00:00Z"}, "sevenDay": {"utilization": 51, "resetsAt": "2026-11-09T00:00:00Z"}, "fetchedAt": "2026-11-05T11:59:30Z"}"#
private let codex = #"{"fiveHour": {"utilization": 20, "resetsAt": "2026-11-05T15:00:00Z"}, "sevenDay": {"utilization": 64, "resetsAt": "2026-11-10T00:00:00Z"}, "fetchedAt": "2026-11-05T11:59:00Z"}"#
private let gemini = #"{"name": "Gemini", "kind": "windows", "windows": [{"id": "7d", "utilization": 28, "resetsAt": "2026-11-09T00:00:00Z"}], "fetchedAt": "2026-11-05T11:58:00Z"}"#
private let router = #"{"name": "OpenRouter", "kind": "balance", "balance": {"amount": 37.6, "total": 50, "currency": "USD", "spentToday": 1.82}, "fetchedAt": "2026-11-05T11:58:00Z"}"#

@Suite struct LimitsTests {
    @Test func eachProviderIsSummarisedByItsWorstWindow() throws {
        let providers = providerLimits(try decoded(#"{"limits": \#(claude), "codexLimits": \#(codex)}"#), now: now, english)
        #expect(providers.map { "\($0.name) \($0.pct!) \($0.level)" } == ["Claude 51 cool", "Codex 64 warm"])
        #expect(providers[1].windows.map(\.pct) == [20, 64])
    }

    @Test func withoutCodexLimitsOnlyClaudeIsListedAndWithoutAnyADash() throws {
        #expect(providerLimits(try decoded(#"{"limits": \#(claude)}"#), now: now, english).map(\.name) == ["Claude"])
        let none = providerLimits(try decoded("{}"), now: now, english)
        #expect(none.count == 1)
        #expect(none[0].pct == nil)
    }

    @Test func anOldCodexReadingIsStaleWhateverClaudesErrorSays() throws {
        let oldCodex = codex.replacingOccurrences(of: "2026-11-05T11:59:00Z", with: "2026-11-05T11:00:00Z")
        #expect(providerLimits(try decoded(#"{"limits": \#(claude), "codexLimits": \#(oldCodex)}"#), now: now, english)[1].level == .stale)
        let fresh = providerLimits(try decoded(#"{"limits": \#(claude), "usageError": "keychain", "codexLimits": \#(codex)}"#), now: now, english)
        #expect(fresh[0].level == .stale)
        #expect(fresh[1].level == .warm)
    }

    @Test func theWindowCapsuleCarriesTheBusiestProvider() throws {
        #expect(limitsOf(try decoded(#"{"limits": \#(claude), "codexLimits": \#(codex)}"#), now: now, english) ==
                [LimitSummary(label: "Codex", pct: 64, level: .warm)])
    }

    @Test func theWindowsMenuIsEveryModelBusiestFirstWithItsWindows() throws {
        let menu = limitsMenuOf(try decoded(#"{"limits": \#(claude), "codexLimits": \#(codex)}"#), now: now, english)
        #expect(menu.models.map(\.name) == ["Codex", "Claude"])
        let codexModel = menu.models[0]
        #expect(codexModel.level == .warm)
        #expect(codexModel.kind == "5 h and a week")
        #expect(codexModel.rows.map { "\($0.title) \($0.text) \($0.pct!) \($0.level)" } == ["5 hours 20% 20 cool", "7 days 64% 64 warm"])
        #expect(codexModel.rows[0].note == "resets in 3h 0m")
        #expect(menu.updated == "updated Codex: 1m · Claude: 0m")
    }

    @Test func aWindowWithNoNumberIsADashInTheWindowsMenu() throws {
        let menu = limitsMenuOf(try decoded("{}"), now: now, english)
        #expect(menu.models.map(\.name) == ["Claude"])
        #expect(menu.models[0].rows.map { "\($0.text)|\($0.pct.map(String.init) ?? "nil")|\($0.note)" } == ["—|nil|", "—|nil|"])
        #expect(menu.updated == "")
    }

    // limitslist.test.js

    @Test func theBusiestModelComesFirst() throws {
        #expect(limitsMenuOf(try decoded(#"{"limits": \#(claude), "codexLimits": \#(codex)}"#), now: now, english).models.first?.name == "Codex")
    }

    @Test func aModelWithOnlyAWeeklyWindowShowsThatWindowAlone() throws {
        let menu = limitsMenuOf(try decoded(#"{"limits": \#(claude), "providers": [\#(gemini)]}"#), now: now, english)
        let model = try #require(menu.models.first { $0.name == "Gemini" })
        #expect(model.kind == english["limits_kind_week"])
        #expect(model.rows.map(\.text) == ["28%"])
        #expect(model.rows.map(\.title) == [english["limits_7d"]])
    }

    @Test func anAPIKeyShowsItsBalanceAndTodaysSpendNotAPercentage() throws {
        let menu = limitsMenuOf(try decoded(#"{"limits": \#(claude), "providers": [\#(router)]}"#), now: now, english)
        let model = try #require(menu.models.first { $0.name == "OpenRouter" })
        #expect(model.kind == english["limits_kind_balance"])
        #expect(model.rows == [LimitsMenuRow(title: "Balance", text: "$37.60 of $50.00", pct: 25, level: .off, note: "today $1.82 · no reset")])
    }

    @Test func theCapsuleNamesTheBusiestModelOnly() throws {
        #expect(limitsOf(try decoded(#"{"limits": \#(claude), "codexLimits": \#(codex), "providers": [\#(gemini), \#(router)]}"#), now: now, english) ==
                [LimitSummary(label: "Codex", pct: 64, level: .warm)])
        #expect(limitsOf(try decoded("{}"), now: now, english) == [LimitSummary(label: "Claude", pct: nil, level: .off)])
    }

    @Test func eachModelCarriesTheOperatorsLabelForItsSubscription() throws {
        let menu = limitsMenuOf(try decoded(#"{"limits": \#(claude), "codexLimits": \#(codex), "limitsLabels": {"claude": "подписка Max"}}"#), now: now, english)
        #expect(menu.models.first { $0.name == "Claude" }?.kind == "5 h and a week · подписка Max")
        #expect(menu.models.first { $0.name == "Codex" }?.kind == "5 h and a week", "a model with no label shows none")
    }

    // header.test.js "the limits as data: each provider's worst window, or none"
    @Test func theLimitsAsDataEachProvidersWorstWindowOrNone() throws {
        let at = parseGoTime("2026-09-14T10:00:00Z")!
        let fresh = #"{"fetchedAt": "2026-09-14T09:59:30Z", "fiveHour": {"utilization": 37.4}, "sevenDay": {"utilization": 91}}"#
        #expect(limitsOf(try decoded(#"{"limits": \#(fresh)}"#), now: at, english) == [LimitSummary(label: "Claude", pct: 91, level: .hot)])
        #expect(limitsOf(try decoded("{}"), now: at, english) == [LimitSummary(label: "Claude", pct: nil, level: .off)])
        let old = fresh.replacingOccurrences(of: "2026-09-14T09:59:30Z", with: "2026-09-13T10:00:00Z")
        #expect(limitsOf(try decoded(#"{"limits": \#(old)}"#), now: at, english).map(\.level) == [.stale])
    }

    @Test func spansReadAsDaysHoursAndMinutes() {
        #expect(humanSpan(nil) == "0m")
        #expect(humanSpan(-5) == "0m")
        #expect(humanSpan(59) == "0m")
        #expect(humanSpan(3 * 3600 + 20 * 60) == "3h 20m")
        #expect(humanSpan(2 * 86400 + 5 * 3600) == "2d 5h")
    }
}

// --- header.test.js's counters and fleet.test.js's switcher ------------------------------

@Suite struct HeaderCountsTests {
    @Test func theCountersCountThisFleetAndTheUnclaimedNeverAnotherFleets() throws {
        let snap = try decoded(#"{"fleet": "B", "fleets": ["A", "B"], "sessions": [{"short": "b1", "fleets": ["B"], "waiting": "yes"}, {"short": "n1", "needs": "usage limit reached", "waiting": "no", "stalled": true}, {"short": "a1", "fleets": ["A"], "waiting": "yes"}, {"short": "a2", "fleets": ["A"], "waiting": "no", "stalled": true}]}"#)
        #expect(headerSessions(snap).map(\.short) == ["b1", "n1"])
        #expect(headerCounts(snap) == HeaderCounts(waiting: 1, stalled: 1, unknown: 0))
    }

    @Test func sessionsThatDoNotReportAreCountedApart() throws {
        let snap = try decoded(#"{"sessions": [{"short": "a", "waiting": "yes"}, {"short": "b", "waiting": "no"}, {"short": "c", "state": "working"}, {"short": "d"}]}"#)
        #expect(headerCounts(snap) == HeaderCounts(waiting: 1, stalled: 0, unknown: 2))
    }

    @Test func stoppedSessionsAreNotCounted() throws {
        let snap = try decoded(#"{"sessions": [{"short": "a", "waiting": "yes", "lifecycle": "stopped"}, {"short": "b", "waiting": "yes", "lifecycle": "dead"}]}"#)
        #expect(headerCounts(snap) == HeaderCounts(waiting: 0, stalled: 0, unknown: 0))
    }

    @Test func theSwitcherListsEveryFleetWithItsOwnWaitingCount() throws {
        let snap = try decoded(#"{"fleet": "B", "fleets": ["A", "B", "C"], "sessions": [{"short": "a1", "fleets": ["A"]}, {"short": "b1", "fleets": ["B"], "waiting": "yes"}, {"short": "ab", "fleets": ["A", "B"]}, {"short": "ac", "fleets": ["A", "C"], "waiting": "yes"}, {"short": "n1"}, {"short": "n2", "fleets": []}]}"#)
        #expect(fleetEntries(snap) == [FleetEntry(name: "A", current: false, waiting: 1), FleetEntry(name: "B", current: true, waiting: 1),
                                       FleetEntry(name: "C", current: false, waiting: 1)])
    }
}

@Test func enabledCodexDoesNotDisappearWhileAwaitingLimits() throws {
    let empty = providerLimits(try decoded(#"{"codexEnabled":true}"#), now: now, english)
    #expect(empty.map(\.name) == ["Claude", "Codex"])
    let weekly = providerLimits(try decoded(#"{"codexEnabled":true,"codexLimits":{"sevenDay":{"utilization":18}}}"#), now: now, english)
    #expect(weekly.last?.windows.map(\.pct) == [nil, 18])
}
