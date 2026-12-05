import Foundation

// Two letters standing in for a session on the folded strip: a port of
// web/js/initials.js. The project prefix before the last ":" goes, the mark is
// the initials of the first two words, and a mark two sessions would share is
// moved along the name, decided by short id so it never changes with order.

private nonisolated(unsafe) let wordPattern = try! Regex(#"[\p{L}\p{N}]+"#)

private func allWords(_ text: String) -> [String] {
    text.matches(of: wordPattern).map { String(text[$0.range]) }
}

private func words(_ name: String) -> [String] {
    let all = allWords(name)
    let lettered = all.filter { $0.first?.isLetter == true }
    return lettered.isEmpty ? all : lettered
}

private func displayName(_ s: Session) -> String {
    for candidate in [s.label, s.name] {
        if let candidate, !candidate.isEmpty { return candidate }
    }
    return ""
}

private func distinguishing(_ name: String) -> String {
    guard let cut = name.lastIndex(of: ":") else { return name }
    let tail = String(name[name.index(after: cut)...])
    return allWords(tail).isEmpty ? name : tail
}

private func markFrom(_ name: String, _ alt: Int) -> String {
    let parts = words(distinguishing(name))
    guard let head = parts.first, let firstChar = head.first else { return "" }
    let first = String(firstChar).uppercased()
    if parts.count == 1 {
        if alt > 0 { return "" }
        let rest = head.dropFirst().first
        return rest.map { first + String($0).uppercased() } ?? first
    }
    guard alt + 1 < parts.count, let second = parts[alt + 1].first else { return "" }
    return first + String(second).uppercased()
}

/// The mark of a session known only by its short id.
func fromShort(_ short: String) -> String {
    short.isEmpty ? "??" : String(short.prefix(2)).uppercased()
}

public func sessionMark(_ s: Session) -> String {
    let mark = markFrom(displayName(s), 0)
    return mark.isEmpty ? fromShort(s.short) : mark
}

/// sessionMarks gives every session a mark no other in the list has, by short id.
public func sessionMarks(_ sessions: [Session]) -> [String: String] {
    var groups: [String: [Session]] = [:]
    var plainOrder: [String] = []
    for s in sessions {
        let plain = sessionMark(s)
        if groups[plain] == nil { plainOrder.append(plain) }
        groups[plain, default: []].append(s)
    }
    var out: [String: String] = [:]
    var taken = Set<String>()
    for plain in plainOrder where groups[plain]!.count == 1 {
        out[groups[plain]![0].short] = plain
        taken.insert(plain)
    }
    for plain in plainOrder where groups[plain]!.count > 1 {
        for s in groups[plain]!.sorted(by: { $0.short < $1.short }) {
            let name = displayName(s)
            var mark = ""
            for alt in 0..<8 where mark.isEmpty {
                let candidate = markFrom(name, alt)
                if !candidate.isEmpty && !taken.contains(candidate) { mark = candidate }
            }
            if mark.isEmpty { mark = fromShort(s.short) }
            out[s.short] = mark
            taken.insert(mark)
        }
    }
    return out
}
