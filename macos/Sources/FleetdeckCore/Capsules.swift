import Foundation

// What the window draws in the bar across its top, computed from the snapshot:
// the model the board page hands the window with fleetdeckCapsules
// (web/js/capsules.js, publishCapsules in web/js/main.js), read by
// cmd/fleetdeck-window/capsulemodel.go. The helpers are header.js's limitsOf,
// limitsMenuOf and headerCounts, fleet.js's fleetEntries and buildcheck.js's
// buildLabel.

/// The build's short name: its version, or "dev <rev>" for a checkout, with a
/// star when built from modified files.
public func buildLabel(_ build: Build?) -> String {
    let version = build?.version ?? ""
    let short = String((build?.revision ?? "").prefix(7))
    var label = short
    if version == "dev" { label = short.isEmpty ? "dev" : "dev \(short)" } else if !version.isEmpty { label = version }
    return label.isEmpty ? "" : label + (build?.modified == true ? "*" : "")
}

// --- the fleet and the counters ----------------------------------------------------

public struct FleetEntry: Encodable, Sendable, Equatable {
    public var name: String
    public var current: Bool
    public var waiting: Int
}

/// Every fleet, which one this window shows, and how many of each fleet's own
/// sessions wait for an answer.
public func fleetEntries(_ snap: Snapshot?) -> [FleetEntry] {
    let current = snap?.fleet ?? ""
    return (snap?.fleets ?? []).map { name in
        FleetEntry(name: name, current: name == current,
                   waiting: (snap?.sessions ?? []).filter { $0.fleets.contains(name) && $0.isWaiting }.count)
    }
}

/// What the counters count: this fleet's live sessions and the unclaimed ones.
public func headerSessions(_ snap: Snapshot?) -> [Session] {
    let current = snap?.fleet ?? ""
    return (snap?.sessions ?? []).filter { ($0.fleets.isEmpty || $0.fleets.contains(current)) && $0.isLive }
}

/// How many wait for an answer, how many stalled, and how many never said
/// whether anyone waits: the last makes the waiting count a floor ("+?").
public struct HeaderCounts: Sendable, Equatable {
    public var waiting: Int
    public var stalled: Int
    public var unknown: Int
}

public func headerCounts(_ snap: Snapshot?) -> HeaderCounts {
    let counted = headerSessions(snap)
    return HeaderCounts(waiting: counted.filter(\.isWaiting).count, stalled: counted.filter(\.stalled).count,
                        unknown: counted.filter { $0.waiting == .unknown }.count)
}

// --- limits -------------------------------------------------------------------------

/// A limit's level: no number, an old number, then by use.
public enum LimitLevel: String, Encodable, Sendable {
    case off, stale, cool, warm, hot
}

/// How old a reading may be before it is drawn as stale rather than live.
public let limitsAgeWorthShowing: TimeInterval = 120

public struct LimitWindow: Sendable, Equatable {
    public var id: String
    public var title: String
    public var label: String
    public var pct: Int?
    public var level: LimitLevel
    public var resetsAt: String?
}

public struct ProviderLimits: Sendable, Equatable {
    public var name: String
    /// "windows" or "balance".
    public var kind: String
    public var fetchedAt: String?
    /// The operator's word for the subscription (usage.labels).
    public var source: String
    public var balance: Provider.Balance?
    /// The worst window's.
    public var pct: Int?
    public var level: LimitLevel
    public var windows: [LimitWindow]
}

/// Math.round, which rounds halves up.
private func jsRound(_ x: Double) -> Int { Int((x + 0.5).rounded(.down)) }

private func level(_ pct: Int) -> LimitLevel { pct >= 90 ? .hot : pct >= 60 ? .warm : .cool }

private func age(_ iso: String?, _ now: Date) -> TimeInterval? {
    iso.flatMap(parseGoTime).map { now.timeIntervalSince($0) }
}

private func windowOf(_ id: String, utilization: Double?, resetsAt: String?, present: Bool, stale: Bool, _ t: Strings) -> LimitWindow {
    let titles = ["5h": ("limits_5h", "limit_5h"), "7d": ("limits_7d", "limit_7d")]
    let (title, label) = titles[id].map { (t[$0.0], t[$0.1]) } ?? (id, id)
    guard present else { return LimitWindow(id: id, title: title, label: label, pct: nil, level: .off) }
    let pct = max(0, min(100, jsRound(utilization ?? 0)))
    return LimitWindow(id: id, title: title, label: label, pct: pct, level: stale ? .stale : level(pct), resetsAt: resetsAt)
}

private func summarised(_ base: ProviderLimits) -> ProviderLimits {
    var p = base
    let known = p.windows.filter { $0.pct != nil }
    guard let worst = known.dropFirst().reduce(known.first, { a, b in b.pct! > a!.pct! ? b : a }) else {
        p.pct = nil
        p.level = .off
        return p
    }
    p.pct = worst.pct
    p.level = worst.level
    return p
}

/// Each model's limits, summarised by its worst window: Claude always, Codex
/// when enabled or reporting, then every other provider the snapshot lists.
public func providerLimits(_ snap: Snapshot, now: Date, _ t: Strings) -> [ProviderLimits] {
    let sourceOf = { (name: String) in snap.limitsLabels[name.lowercased()] ?? "" }
    func account(_ name: String, _ limits: Limits?, stale: Bool) -> ProviderLimits {
        summarised(ProviderLimits(name: name, kind: "windows", fetchedAt: limits?.fetchedAt, source: sourceOf(name), level: .off, windows: [
            windowOf("5h", utilization: limits?.fiveHour?.utilization, resetsAt: limits?.fiveHour?.resetsAt,
                     present: limits?.fiveHour != nil, stale: stale, t),
            windowOf("7d", utilization: limits?.sevenDay?.utilization, resetsAt: limits?.sevenDay?.resetsAt,
                     present: limits?.sevenDay != nil, stale: stale, t),
        ]))
    }
    let old = { (limits: Limits?) in (age(limits?.fetchedAt, now) ?? 0) > limitsAgeWorthShowing }
    let claudeStale = snap.limits != nil && (!(snap.usageError ?? "").isEmpty || old(snap.limits))
    var list = [account("Claude", snap.limits, stale: claudeStale)]
    if snap.codexEnabled || snap.codexLimits != nil {
        list.append(account("Codex", snap.codexLimits, stale: old(snap.codexLimits)))
    }
    for p in snap.providers {
        let stale = (age(p.fetchedAt, now) ?? 0) > limitsAgeWorthShowing
        let name = p.name ?? ""
        list.append(summarised(ProviderLimits(
            name: name, kind: p.kind == "balance" ? "balance" : "windows", fetchedAt: p.fetchedAt, source: sourceOf(name),
            balance: p.balance, level: .off,
            windows: (p.windows ?? []).map { windowOf($0.id, utilization: $0.utilization, resetsAt: $0.resetsAt, present: true, stale: stale, t) })))
    }
    return list
}

/// The fullest first; a model with no percentage after every one that has one.
private func busiestFirst(_ providers: [ProviderLimits]) -> [ProviderLimits] {
    providers.enumerated().sorted { a, b in
        let (x, y) = (a.element.pct ?? -1, b.element.pct ?? -1)
        return x != y ? x > y : a.offset < b.offset
    }.map(\.element)
}

public struct LimitSummary: Sendable, Equatable {
    public var label: String
    public var pct: Int?
    public var level: LimitLevel
}

/// The limits capsule: the busiest model alone; the menu lists them all.
public func limitsOf(_ snap: Snapshot, now: Date, _ t: Strings) -> [LimitSummary] {
    let busiest = busiestFirst(providerLimits(snap, now: now, t))[0]
    return [LimitSummary(label: busiest.name, pct: busiest.pct, level: busiest.level)]
}

/// "3h 20m" from now to a time ahead (humanDuration), or since one past (humanAge).
func humanSpan(_ seconds: TimeInterval?) -> String {
    guard let seconds, seconds.isFinite, seconds > 0 else { return "0m" }
    let minutes = Int(seconds / 60)
    let days = minutes / 1440, hours = minutes % 1440 / 60
    if days > 0 { return "\(days)d \(hours)h" }
    if hours > 0 { return "\(hours)h \(minutes % 60)m" }
    return "\(minutes)m"
}

private func money(_ amount: Double?, _ currency: String?) -> String {
    let value = String(format: "%.2f", amount ?? 0)
    if let currency, !currency.isEmpty, currency != "USD" { return "\(value) \(currency)" }
    return "$\(value)"
}

private func kindLabel(_ p: ProviderLimits, _ t: Strings) -> String {
    if p.kind == "balance" { return t["limits_kind_balance"] }
    let ids = Set(p.windows.filter { $0.pct != nil }.map(\.id))
    if ids.contains("5h") && ids.contains("7d") { return t["limits_kind_both"] }
    if ids.contains("7d") { return t["limits_kind_week"] }
    if ids.contains("5h") { return t["limits_kind_5h"] }
    return ""
}

public struct LimitsMenuRow: Sendable, Equatable {
    public var title: String
    public var text: String
    public var pct: Int?
    public var level: LimitLevel
    public var note: String
}

public struct LimitsMenuModel: Sendable, Equatable {
    public var name: String
    public var kind: String
    public var level: LimitLevel
    public var rows: [LimitsMenuRow]
}

public struct LimitsMenu: Sendable, Equatable {
    public var models: [LimitsMenuModel]
    public var updated: String
}

/// The window's limits menu: every model, the busiest first, a row per window
/// or its balance, then when each last spoke.
public func limitsMenuOf(_ snap: Snapshot, now: Date, _ t: Strings) -> LimitsMenu {
    let providers = busiestFirst(providerLimits(snap, now: now, t))
    func windowRow(_ w: LimitWindow) -> LimitsMenuRow {
        LimitsMenuRow(title: w.title, text: w.pct.map { "\($0)%" } ?? "—", pct: w.pct, level: w.level,
                      note: w.pct == nil ? "" : "\(t["resets_in"]) \(humanSpan(age(w.resetsAt, now).map { -$0 }))")
    }
    func balanceRow(_ p: ProviderLimits) -> LimitsMenuRow {
        let b = p.balance
        let total = b?.total ?? 0
        let spent = total > 0 ? max(0, min(100, jsRound((total - (b?.amount ?? 0)) / total * 100))) : nil
        let today = b?.spentToday.map { "\(t["limits_spent_today"]) \(money($0, b?.currency))" } ?? ""
        let of = total > 0 ? " \(t["limits_balance_of"]) \(money(total, b?.currency))" : ""
        return LimitsMenuRow(title: t["limits_balance"], text: "\(money(b?.amount, b?.currency))\(of)", pct: spent, level: p.level,
                             note: [today, t["limits_no_reset"]].filter { !$0.isEmpty }.joined(separator: " · "))
    }
    let ages = providers.filter { !($0.fetchedAt ?? "").isEmpty }
        .map { "\($0.name): \(humanSpan(age($0.fetchedAt, now)))" }.joined(separator: " · ")
    return LimitsMenu(
        models: providers.map { p in
            LimitsMenuModel(name: p.name, kind: [kindLabel(p, t), p.source].filter { !$0.isEmpty }.joined(separator: " · "),
                            level: p.level, rows: p.kind == "balance" ? [balanceRow(p)] : p.windows.map(windowRow))
        },
        updated: ages.isEmpty ? "" : "\(t["limits_updated"]) \(ages)")
}

// --- colours ------------------------------------------------------------------------

/// The page's colour tokens the bar is drawn in (web/app.css): each level's,
/// attn and muted, in the theme shown.
public struct CapsuleColors: Sendable, Equatable {
    public var levels: [LimitLevel: String]
    public var attn: String
    public var muted: String

    public init(levels: [LimitLevel: String], attn: String, muted: String) {
        self.levels = levels
        self.attn = attn
        self.muted = muted
    }

    /// --ok, --attn, --danger, --text-muted, --text-faint.
    public init(dark: Bool) {
        let (ok, attn, danger, muted, faint) = dark
            ? ("#4ade80", "#f5b03c", "#f87171", "#aaaeb6", "#8d929b")
            : ("#15803d", "#b45309", "#c81e1e", "#4a4d55", "#60636b")
        self.init(levels: [.cool: ok, .warm: attn, .hot: danger, .stale: muted, .off: faint], attn: attn, muted: muted)
    }

    public func of(_ level: LimitLevel) -> String { levels[level] ?? muted }
}

// --- the model ----------------------------------------------------------------------

/// The bar's model, version 1, in capsulemodel.go's JSON shape.
public struct CapsuleModel: Encodable, Sendable, Equatable {
    public struct Brand: Encodable, Sendable, Equatable {
        public var name: String
        public var version: String
    }

    public struct Fleet: Encodable, Sendable, Equatable {
        public var name: String
        public var label: String
        public var fleets: [FleetEntry]
        public var all: String
        public var add: String
    }

    public struct Cap: Encodable, Sendable, Equatable {
        public var label: String
        public var text: String
        public var level: LimitLevel
        public var color: String
    }

    public struct MenuRow: Encodable, Sendable, Equatable {
        public var title: String
        public var text: String
        /// -1 where there is no number.
        public var pct: Int
        public var note: String
        public var color: String
    }

    public struct MenuModel: Encodable, Sendable, Equatable {
        public var name: String
        public var kind: String
        public var color: String
        public var rows: [MenuRow]
    }

    public struct Menu: Encodable, Sendable, Equatable {
        public var title: String
        public var note: String
        public var models: [MenuModel]
        public var updated: String
        public var sources: String
    }

    public struct Update: Encodable, Sendable, Equatable {
        public var text: String
        public var action: String
    }

    public struct Pill: Encodable, Sendable, Equatable {
        public var text: String
        public var color: String
        /// true only: the dot is a ring.
        public var hollow: Bool?
    }

    public struct Theme: Encodable, Sendable, Equatable {
        public var label: String
        /// "light", "dark" or "system".
        public var choice: String
        public var light: String
        public var system: String
        public var dark: String
        /// The gear beside the segments, which opens the Settings window.
        public var settings: String
    }

    public var version = 1
    public var brand: Brand
    public var fleet: Fleet
    public var limitsLabel: String
    public var limits: [Cap]
    public var limitsMenu: Menu?
    public var update: Update?
    public var counters: [Pill]
    public var theme: Theme
    public var accent: String?
    /// true only: the operator's "no transparency".
    public var opaque: Bool?

    public func json() -> Data {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        return (try? encoder.encode(self)) ?? Data()
    }
}

/// The bar's model from its parts, as capsules.js's capsuleModel takes them.
/// theme is "light", "dark" or nil for the system's; update "" for none.
public func capsuleModel(build: Build?, fleet: String, fleets: [FleetEntry], limits: [LimitSummary], limitsMenu: LimitsMenu?,
                         update: String, counts: HeaderCounts, theme: String?, colors: CapsuleColors, accent: String? = nil,
                         opaque: Bool = false, strings t: Strings) -> CapsuleModel {
    CapsuleModel(
        brand: .init(name: "fleetdeck", version: buildLabel(build)),
        fleet: .init(name: fleet, label: t["fleet_menu"], fleets: fleets, all: t["fleet_menu_all"], add: t["fleet_menu_new"]),
        limitsLabel: t["limits_title"],
        limits: limits.map { .init(label: $0.label, text: $0.pct.map { "\($0)%" } ?? "—", level: $0.level, color: colors.of($0.level)) },
        limitsMenu: limitsMenu.map { menu in
            .init(title: t["limits_title"], note: t["limits_busiest_first"],
                  models: menu.models.map { m in
                      .init(name: m.name, kind: m.kind, color: colors.of(m.level), rows: m.rows.map {
                          .init(title: $0.title, text: $0.text, pct: $0.pct ?? -1, note: $0.note, color: colors.of($0.level))
                      })
                  },
                  updated: menu.updated, sources: t["limits_sources"])
        },
        update: update.isEmpty ? nil : .init(text: t["update_available"].replacingOccurrences(of: "{version}", with: update),
                                             action: t["update_button"]),
        counters: [
            .init(text: "\(counts.waiting)\(counts.unknown > 0 ? "+?" : "") \(t.counterVerb(counts.waiting, singular: "ждёт ответа", key: "waiting_count"))",
                  color: counts.waiting > 0 ? colors.attn : colors.muted),
            counts.stalled > 0
                ? .init(text: "\(counts.stalled) \(t.counterVerb(counts.stalled, singular: "остановилась", key: "stalled_count"))", color: colors.attn)
                : .init(text: "0 \(t["stalled_count"])", color: colors.muted, hollow: true),
        ],
        theme: .init(label: t["set_theme"], choice: theme ?? "system", light: t["set_theme_light"], system: t["set_theme_auto"],
                     dark: t["set_theme_dark"], settings: t["tab_settings"]),
        accent: accent,
        opaque: opaque ? true : nil)
}

/// The bar's model from the snapshot (publishCapsules). update is the version
/// on offer, "" for none (UpdateState.offered); systemDark is the system's
/// appearance, which decides the colours when the theme follows the system.
public func capsuleModel(_ snap: Snapshot?, update: String = "", systemDark: Bool, now: Date = Date(), strings t: Strings) -> CapsuleModel {
    let s = snap ?? (try! Snapshot.decode(Data("{}".utf8)))
    let theme = s.theme == "light" || s.theme == "dark" ? s.theme : nil
    let dark = theme == "dark" || (theme == nil && systemDark)
    let accents = TerminalPalette.accents[s.accent ?? ""] ?? TerminalPalette.accents["indigo"]!
    return capsuleModel(build: s.build, fleet: s.fleet ?? "", fleets: fleetEntries(s), limits: limitsOf(s, now: now, t),
                        limitsMenu: limitsMenuOf(s, now: now, t), update: update, counts: headerCounts(s), theme: theme,
                        colors: CapsuleColors(dark: dark), accent: dark ? accents.dark : accents.light,
                        opaque: s.glass == "opaque", strings: t)
}
