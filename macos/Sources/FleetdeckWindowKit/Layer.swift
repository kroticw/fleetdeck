/// The version of the C interface cmd/fleetdeck-window calls this layer
/// through (swift_darwin.h). The Go side refuses a layer of another version.
@_cdecl("fleetdeck_swift_layer_version")
public func layerVersion() -> Int32 { 1 }
