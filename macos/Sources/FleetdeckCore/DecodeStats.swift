/// Rolling cost of decoding the snapshot the panel pushes every second.
public struct DecodeStats: Sendable {
    private let window: Int
    private var samples: [Double] = []
    public private(set) var lastBytes = 0

    public init(window: Int) { self.window = window }

    public mutating func record(milliseconds: Double, bytes: Int) {
        samples.append(milliseconds)
        if samples.count > window { samples.removeFirst(samples.count - window) }
        lastBytes = bytes
    }

    public var averageMilliseconds: Double {
        samples.isEmpty ? 0 : samples.reduce(0, +) / Double(samples.count)
    }
}
