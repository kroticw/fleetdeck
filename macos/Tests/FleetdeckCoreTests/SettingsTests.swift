import Foundation
import Testing
@testable import FleetdeckCore

// --- web/tests/settings.test.js, the parts that are not the page's drawing ---------------

private let english = Strings(language: "en")

private func page(_ values: [String: Any] = [:]) throws -> SettingsPage {
    var v: [String: Any] = [
        "workers.model": "", "workers.effort": "high", "workers.permission_mode": "", "workers.sandbox": false,
        "default_executor": "claude", "executors.codex.enabled": true, "executors.codex.model": "gpt-6.1-sol",
        "executors.codex.effort": "medium", "executors.codex.sandbox": "workspace-write", "executors.codex.approval_policy": "on-request",
        "executors.codex.home": "", "executors.codex.profile": "", "notify.enabled.waiting": true, "notify.enabled.failed": true,
        "notify.enabled.silent": true, "notify.enabled.card_blocked": true, "notify.silence_after": "30m", "usage.enabled": true,
        "server.port": 7777, "daemon.poll_interval": "2s", "agent.command": [String](), "agent.config_dir": "", "statusline.wrap": "",
        "statusline.rate_limits_path": "", "ui.theme": "", "ui.terminal_font_size": 0,
    ]
    v.merge(values) { _, new in new }
    let json: [String: Any] = [
        "values": v,
        "antigravity": ["models": [["id": "present"]]],
        "restart": ["agent.command", "agent.config_dir", "daemon.poll_interval", "server.port", "statusline.rate_limits_path", "statusline.wrap"],
        "claude": ["version": "2.1.316", "defaultModel": "opus", "models": ["fable", "opus", "sonnet", "haiku"],
                   "efforts": ["low", "medium", "high", "xhigh", "max"], "defaultPermissionMode": "auto",
                   "permissionModes": ["acceptEdits", "auto", "bypassPermissions", "manual", "dontAsk", "plan"]],
        "codex": ["version": "0.166.0", "models": [
            ["id": "gpt-6.1-sol", "name": "GPT-6.1-Sol", "default": true, "efforts": ["low", "medium", "high", "xhigh", "max", "ultra"]],
            ["id": "gpt-6-luna", "name": "GPT-6-Luna", "efforts": ["low", "medium"]],
        ]],
    ]
    return try SettingsPage.decode(JSONSerialization.data(withJSONObject: json))
}


@Suite struct SettingsPageTests {
    @Test func antigravityHelperChecksInheritedModel() throws {
        let missing = try page(["executors.antigravity.model": "gone", "helpers.antigravity.model": ""])
        #expect(!missing.antigravityModelAvailable(helper: true))
        #expect(!missing.antigravityModelAvailable(helper: false))
        let override = try page(["executors.antigravity.model": "gone", "helpers.antigravity.model": "present"])
        #expect(override.antigravityModelAvailable(helper: true))
        let inherited = try page(["executors.antigravity.model": "present"])
        #expect(inherited.antigravityModelAvailable(helper: true))
        let automatic = try page()
        #expect(automatic.antigravityModelAvailable(helper: true))
        #expect(automatic.antigravityModelAvailable(helper: false))
    }

    @Test func independentWorkerAndHelperSettings() throws {
        let p = try page(["executors.junie.enabled": true, "helpers.codex.model": "gpt-6-luna", "helpers.junie.model": "junie-lite"])
        #expect(p.defaultExecutors().map(\.value) == ["claude", "codex", "junie"])
        #expect(p.helperEfforts("codex", english).map(\.value) == ["", "low", "medium"])
        #expect(p.helperEfforts("claude", english).first?.value == "")
        #expect(p.junieModel(helper: true) == "junie-lite")
        #expect(p.list("helpers.allowed").isEmpty)
    }

    @Test func executorViewCanBeSavedWithoutRestart() throws {
        #expect(settingKinds["ui.executor_view"] == .string)
        let p = try page(["ui.executor_view": "chat"])
        #expect(p.string("ui.executor_view") == "chat")
        #expect(!p.needsRestart("ui.executor_view"))
    }

    @Test func everyKeyTheServerWritesIsKnownWithItsKind() {
        #expect(settingKinds["executors.antigravity.enabled"] == .bool)
        #expect(settingKinds["executors.antigravity.model"] == .string)
        #expect(settingKinds["helpers.antigravity.model"] == .string)
        #expect(settingKinds.count == 52 && settingKinds["helpers.junie.trust"] == .string && settingKinds["helpers.allowed"] == .list && settingKinds["executors.junie.enabled"] == .bool && settingKinds["executors.codex.board_write"] == .bool)
        #expect(settingKinds["server.port"] == .int && settingKinds["agent.command"] == .list && settingKinds["usage.enabled"] == .bool)
    }

    @Test func thePageCarriesEachValueInItsKind() throws {
        let p = try page(["agent.command": ["/opt/claude", "--x"]])
        #expect(p.string("workers.effort") == "high")
        #expect(p.bool("usage.enabled") && !p.bool("workers.sandbox"))
        #expect(p.int("server.port") == 7777)
        #expect(p.list("agent.command") == ["/opt/claude", "--x"])
        #expect(p.claude.version == "2.1.316" && p.codex.models.first?.isDefault == true)
    }

    @Test func onlyTheKeysReadAtStartTakeARestart() throws {
        let p = try page()
        #expect(settingKinds.keys.filter(p.needsRestart).count == 6)
        #expect(p.needsRestart("server.port") && !p.needsRestart("ui.theme"))
    }

    @Test func aCodexModelsEffortsFollowTheModelChosen() throws {
        #expect(try page().codexEfforts(english).map(\.value) == ["", "low", "medium", "high", "xhigh", "max", "ultra"])
        let luna = try page(["executors.codex.model": "gpt-6-luna", "executors.codex.effort": ""])
        #expect(luna.codexEfforts(english).map(\.value) == ["", "low", "medium"])
        // An effort no model declares is kept as a choice, not lost.
        let odd = try page(["executors.codex.model": "gpt-6-luna", "executors.codex.effort": "ultra"])
        #expect(odd.codexEfforts(english).map(\.value).last == "ultra")
    }

    @Test func codexOffCannotBeTheDefaultExecutor() throws {
        #expect(try page(["executors.codex.enabled": false]).defaultExecutors().map(\.disabled) == [false, true])
        #expect(try page().defaultExecutors().map(\.disabled) == [false, false])
        #expect(try page(["executors.codex.enabled": false]).codexStatus(english) == (false, "Off"))
    }

    @Test func anUnsetCodexModelIsItsOwnOptionAndTheDefaultModelCanBePicked() throws {
        let options = try page(["executors.codex.model": ""]).codexModels(english) ?? []
        #expect(options.first == SettingOption("", "Codex default — gpt-6.1-sol"))
        #expect(options.contains(SettingOption("gpt-6.1-sol", "gpt-6.1-sol")))
        // A model Codex did not list is kept as a choice; no list at all is a field.
        #expect(try page(["executors.codex.model": "o9"]).codexModels(english)?.last?.value == "o9")
        var none = try page()
        none.codex.models = []
        #expect(none.codexModels(english) == nil)
    }

    @Test func claudesModelOffersTheDefaultTheAliasesAndOther() throws {
        let (options, chosen, other) = try page().claudeModels(english)
        #expect(options.map(\.label) == ["Opus (default)", "Fable", "Sonnet", "Haiku", "Other…"])
        #expect(chosen == "" && !other)
        let typed = try page(["workers.model": "claude-x-1"]).claudeModels(english)
        #expect(typed.chosen == otherModel && typed.other)
    }

    @Test func otherAsksForANameRatherThanWritingOne() throws {
        var p = try page()
        p.askOtherModel()
        #expect(p.claudeModels(english).other)
        #expect(p.string("workers.model") == " ")
    }

    @Test func theApprovalShownIsTheOneBothKeysMake() throws {
        #expect(try page().approval?.id == "auto")
        #expect(try page(["executors.codex.approval_policy": "never"]).approval == nil)
        let full = try page().approvalOptions(english).first { $0.value == "full" }
        #expect(full?.writes == ["executors.codex.sandbox": "danger-full-access", "executors.codex.approval_policy": "never"])
    }

    @Test func theLanguageIsChosenAmongTheSystemsEnglishAndRussian() throws {
        #expect(try page().languages(english).map(\.label) == ["System", "English", "Русский"])
    }

    @Test func theAccentShownIsAPresetAndTheFontStepsStayInRange() throws {
        #expect(try page(["ui.accent": "teal"]).accent == "teal")
        #expect(try page(["ui.accent": "plaid"]).accent == "indigo")
        let p = try page()
        #expect(p.fontSize == 12 && p.fontStep(1) == 13 && p.fontStep(-1) == 11)
        let small = try page(["ui.terminal_font_size": 9])
        #expect(small.fontStep(-1) == 9)
        // Back to the default is written as 0, the default's own word.
        #expect(try page(["ui.terminal_font_size": 13]).fontStep(-1) == 0)
    }

    @Test func aClaudeNotFoundSaysWhy() throws {
        var p = try page()
        p.claude.version = ""
        p.claude.versionError = "claude: not in PATH"
        #expect(p.claudeStatus(english) == (false, "claude: not in PATH"))
        #expect(try page().claudeStatus(english).words == "Connected · needed by the orchestrator, cannot be switched off")
    }
}

@Suite struct SettingWriteTests {
    @Test func aPortIsANumberAndWhatIsNoNumberGoesForThePanelToRefuse() {
        #expect(SettingWrite(key: "server.port", text: " 7778 ") == .int(7778))
        #expect(SettingWrite(key: "server.port", text: "") == .int(0))
        #expect(SettingWrite(key: "server.port", text: "port") == .null)
    }

    @Test func aValueDecodedFromThePageIsTheKindItCameIn() throws {
        let v = try JSONDecoder().decode([String: SettingValue].self, from: Data(#"{"a":true,"b":3,"c":"x","d":["y"],"e":null}"#.utf8))
        #expect(v == ["a": .bool(true), "b": .int(3), "c": .string("x"), "d": .list(["y"]), "e": .string("")])
    }

    @Test func theSectionsAreInTheirOrder() {
        #expect(SettingsSection.allCases.map { english[$0.labelKey] } == ["Executors", "Notifications", "Panel", "Appearance"])
    }
}
