// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "Fleetdeck",
    platforms: [.macOS(.v26)],
    products: [
        .executable(name: "fleetdeck-spike", targets: ["FleetdeckSpike"]),
    ],
    dependencies: [
        .package(url: "https://github.com/migueldeicaza/SwiftTerm", from: "1.15.0"),
    ],
    targets: [
        .target(name: "FleetdeckCore"),
        .executableTarget(
            name: "FleetdeckSpike",
            dependencies: ["FleetdeckCore", "SwiftTerm"]
        ),
        .testTarget(name: "FleetdeckCoreTests", dependencies: ["FleetdeckCore"]),
    ]
)
