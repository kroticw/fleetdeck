import Foundation

// The native board's docs tab (web/js/docs.js, docsort.js) and the folder the
// new card form picks (internal/server/pickdir.go): the rules, kept apart from
// AppKit.

// --- the order of the list ------------------------------------------------------------

/// How the list is ordered: grouped by the card a document belongs to, or one
/// list by date; newest or oldest first. Remembered under the page's key.
public struct DocsSort: Equatable, Sendable {
    public enum By: String, Sendable { case task, date }

    public var by: By
    public var newestFirst: Bool

    public init(by: By = .task, newestFirst: Bool = true) {
        self.by = by
        self.newestFirst = newestFirst
    }

    public static let key = "fleetdeck-docs-sort"

    /// "task:new" by default (readSort).
    public static func read(_ defaults: UserDefaults = .standard) -> DocsSort {
        let parts = (defaults.string(forKey: key) ?? "").split(separator: ":", omittingEmptySubsequences: false).map(String.init)
        return DocsSort(by: parts.first == "date" ? .date : .task, newestFirst: parts.count < 2 || parts[1] != "old")
    }

    public func write(_ defaults: UserDefaults = .standard) {
        defaults.set("\(by.rawValue):\(newestFirst ? "new" : "old")", forKey: Self.key)
    }
}

/// A group of the list: a card's documents, or (card nil) those of no card.
public struct DocGroup: Equatable, Sendable {
    public var card: Card?
    public var items: [Doc]
}

/// docs in sort's order (docGroups). By task each card is a group, ordered by
/// the document it shows first, and the documents of no card come last; by
/// date one group with no card. Equal dates keep the server's order; a
/// document with no date sorts as the oldest.
public func docGroups(_ docs: [Doc], cardOf: (Doc) -> Card?, sort: DocsSort) -> [DocGroup] {
    let before: (Doc, Doc) -> Bool = { a, b in
        let x = a.created ?? "", y = b.created ?? ""
        return sort.newestFirst ? x > y : x < y
    }
    func ordered(_ list: [Doc]) -> [Doc] {
        list.enumerated().sorted { a, b in
            before(a.element, b.element) || (!before(b.element, a.element) && a.offset < b.offset)
        }.map(\.element)
    }
    if sort.by == .date { return [DocGroup(card: nil, items: ordered(docs))] }
    var groups: [DocGroup] = []
    var index: [String: Int] = [:]
    var loose: [Doc] = []
    for doc in docs {
        guard let card = cardOf(doc), let path = card.path else {
            loose.append(doc)
            continue
        }
        if let i = index[path] {
            groups[i].items.append(doc)
        } else {
            index[path] = groups.count
            groups.append(DocGroup(card: card, items: [doc]))
        }
    }
    groups = groups.map { DocGroup(card: $0.card, items: ordered($0.items)) }
    groups = groups.enumerated().sorted { a, b in
        before(a.element.items[0], b.element.items[0]) || (!before(b.element.items[0], a.element.items[0]) && a.offset < b.offset)
    }.map(\.element)
    if !loose.isEmpty { groups.append(DocGroup(card: nil, items: ordered(loose))) }
    return groups
}

/// The documents whose title holds needle, any case; all of them for none.
public func filterDocs(_ docs: [Doc], _ needle: String) -> [Doc] {
    let n = needle.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    return n.isEmpty ? docs : docs.filter { $0.title.lowercased().contains(n) }
}

/// A document's day and month as the list shows it, "05.11"; "" for none.
public func shortDate(_ iso: String?, timeZone: TimeZone = .current) -> String {
    guard let iso, !iso.isEmpty else { return "" }
    let parser = ISO8601DateFormatter()
    parser.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    var when = parser.date(from: iso)
    if when == nil {
        parser.formatOptions = [.withInternetDateTime]
        when = parser.date(from: iso)
    }
    guard let when else { return "" }
    var calendar = Calendar(identifier: .gregorian)
    calendar.timeZone = timeZone
    let parts = calendar.dateComponents([.day, .month], from: when)
    return String(format: "%02d.%02d", parts.day ?? 0, parts.month ?? 0)
}

// --- the folder the form picks ---------------------------------------------------------

/// Why a picked folder cannot be a card's repo, in the server's words.
public struct RepoPickRefusal: Error, Equatable, Sendable {
    public let text: String
}

/// The repo a card holds for a folder the operator picked: its path under
/// home, as the server's folder dialog answers it (ChooseFolder, then
/// board.NormalizeRepo). Home itself and anything outside it are refused.
public func repoFromFolder(_ folder: String, home: String) throws(RepoPickRefusal) -> String {
    let clean = { (p: String) -> String in
        let s = URL(fileURLWithPath: p).standardizedFileURL.path
        return s.count > 1 && s.hasSuffix("/") ? String(s.dropLast()) : s
    }
    let path = clean(folder), root = clean(home)
    guard path != root, path.hasPrefix(root == "/" ? "/" : root + "/") else {
        throw RepoPickRefusal(text: "\(folder) is not a folder inside the home directory \(home)")
    }
    let rel = String(path.dropFirst(root == "/" ? 1 : root.count + 1))
    if rel.hasPrefix("~") || rel.hasPrefix("$") || rel.unicodeScalars.contains(where: { CharacterSet.controlCharacters.contains($0) })
        || rel.split(separator: "/").contains("..") {
        throw RepoPickRefusal(text: "repo \"\(rel)\" must be a path inside the home directory, e.g. src/fleetdeck")
    }
    return rel
}
