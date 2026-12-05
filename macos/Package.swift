// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "Fleetdeck",
    platforms: [.macOS(.v26)],
    products: [
        // The window's AppKit layer, linked into cmd/fleetdeck-window through cgo.
        .library(name: "FleetdeckWindowKit", type: .static, targets: ["FleetdeckWindowKit"]),
        .executable(name: "fleetdeck-spike", targets: ["FleetdeckSpike"]),
    ],
    dependencies: [
        .package(url: "https://github.com/migueldeicaza/SwiftTerm", from: "1.15.0"),
    ],
    targets: [
        .target(name: "FleetdeckCore"),
        .target(name: "FleetdeckGoExports"),
        .target(name: "FleetdeckWindowKit", dependencies: ["FleetdeckCore", "FleetdeckGoExports", "SwiftTerm"]),
        .executableTarget(
            name: "FleetdeckSpike",
            dependencies: ["FleetdeckCore", "SwiftTerm"]
        ),
        .testTarget(name: "FleetdeckCoreTests", dependencies: ["FleetdeckCore", "SwiftTerm"]),
    ]
)
