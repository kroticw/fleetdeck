//go:build darwin

package main

/*
// The layer is built by `make swift-layer` (a universal static library, so each
// architecture's go build takes its own slice). /usr/lib/swift is searched under
// the SDK the linker is given, where the Swift runtime's stubs live; at run time
// the runtime is the system's own.
#cgo LDFLAGS: -L${SRCDIR}/../../macos/.build/layer -lFleetdeckWindowKit -L/usr/lib/swift -Wl,-rpath,/usr/lib/swift
#include "swift_darwin.h"
*/
import "C"

// swiftLayerWant is the interface version of swift_darwin.h this window speaks.
const swiftLayerWant = 1

func swiftLayerVersion() int { return int(C.fleetdeck_swift_layer_version()) }
