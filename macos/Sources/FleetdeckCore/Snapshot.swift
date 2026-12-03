import Foundation

/// The part of the panel's snapshot (internal/state.Snapshot, pushed on /ws) the
/// client shows. Fields it does not model are ignored.
public struct Snapshot: Decodable, Sendable {
    public var sessions: [Session]

    enum CodingKeys: String, CodingKey { case sessions }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        // Go marshals an empty slice it never filled as null.
        sessions = try c.decodeIfPresent([Session].self, forKey: .sessions) ?? []
    }

    public static func decode(_ data: Data) throws -> Snapshot {
        try JSONDecoder().decode(Snapshot.self, from: data)
    }
}

/// One daemon session as the snapshot carries it (daemon.Session plus the
/// panel's enrichments).
public struct Session: Decodable, Sendable, Identifiable, Equatable {
    public var short: String
    public var name: String?
    public var label: String?
    public var state: String?
    public var cwd: String?
    public var needs: String?
    public var lifecycle: String?
    public var dying: Bool

    public var id: String { short }

    /// What the session is called on screen: the operator's label, then the
    /// session's own name, then its short id.
    public var title: String {
        for candidate in [label, name] {
            if let candidate, !candidate.isEmpty { return candidate }
        }
        return short
    }

    enum CodingKeys: String, CodingKey {
        case short, name, label, state, cwd, needs, lifecycle, dying
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        short = try c.decode(String.self, forKey: .short)
        name = try c.decodeIfPresent(String.self, forKey: .name)
        label = try c.decodeIfPresent(String.self, forKey: .label)
        state = try c.decodeIfPresent(String.self, forKey: .state)
        cwd = try c.decodeIfPresent(String.self, forKey: .cwd)
        needs = try c.decodeIfPresent(String.self, forKey: .needs)
        lifecycle = try c.decodeIfPresent(String.self, forKey: .lifecycle)
        dying = try c.decodeIfPresent(Bool.self, forKey: .dying) ?? false
    }
}
