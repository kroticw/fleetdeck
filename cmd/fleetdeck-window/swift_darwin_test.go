//go:build darwin

package main

import "testing"

// The window's AppKit layer is Swift (macos/Sources/FleetdeckWindowKit), linked
// in through cgo. A layer of another interface version must not be called.
func TestTheSwiftLayerIsLinkedAtTheVersionTheWindowSpeaks(t *testing.T) {
	if got := swiftLayerVersion(); got != swiftLayerWant {
		t.Fatalf("the Swift layer speaks version %d, the window %d", got, swiftLayerWant)
	}
}
