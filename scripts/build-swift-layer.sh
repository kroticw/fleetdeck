#!/bin/sh
# build-swift-layer.sh builds the window's AppKit layer (macos/, product
# FleetdeckWindowKit) into one universal static library at $1, for
# cmd/fleetdeck-window's cgo to link (swift_darwin.go).
#
#   $1 the library to write
#   $2 architectures, space separated (arm64 x86_64)
#
# Each architecture is built on its own and joined by lipo: built for both at
# once, the SwiftPM of Xcode 26.6 (CI's runner, 2026-12-03) made the product an
# object file instead of a library.
#
# Each architecture's objects are then merged into one with ld -r. The go
# command refuses to link any Mach-O object with an __LLVM segment
# (cmd/go/internal/work/security.go, checkLinkerObjectRegion), and SwiftPM's
# native build system, Xcode 26.6's default, writes __LLVM,__swift_modhash into
# every object of a whole-module build. ld -r drops that segment and keeps
# every symbol, as Swift 6.4's default build system does itself.
set -eu

# One build at a time: make test runs packages side by side, several of whose
# tests call make targets that build this layer, and two swift builds of
# different architectures in the one macos/.build took each other's objects
# (an x86_64 slice made of arm64 objects).
if [ -z "${FLEETDECK_SWIFT_LAYER_LOCKED:-}" ]; then
	mkdir -p macos/.build
	FLEETDECK_SWIFT_LAYER_LOCKED=1 exec lockf -k macos/.build/swift-layer.lock "$0" "$@"
fi

out=$1
arches=$2
work=$(mktemp -d "${TMPDIR:-/tmp}/swift-layer.XXXXXX")
trap 'rm -rf "$work"' EXIT

# SwiftTerm declares an older system than the layer does, so its objects ask
# for Swift's back-deployment libraries; they are merged in here, from the
# toolchain that built them, so the go linker needs no path into Xcode.
compat="$(dirname "$(dirname "$(xcrun --find swiftc)")")/lib/swift/macosx"

slices=
for arch in $arches; do
	# A build directory per architecture: in one, each architecture's build
	# undid the other's, and SwiftTerm was compiled afresh on every make.
	scratch="macos/.build/layer-$arch"
	swift build --package-path macos --scratch-path "$scratch" -c release --product FleetdeckWindowKit --arch "$arch"
	lib="$(swift build --package-path macos --scratch-path "$scratch" -c release --arch "$arch" --show-bin-path)/libFleetdeckWindowKit.a"
	# Every back-deployment library the toolchain has: which ones the objects
	# ask for depends on the Xcode (26.6 also wants Concurrency), and ld -r
	# takes from an archive only what something refers to.
	# The library is loaded whole rather than unpacked: two modules may each have
	# a file of the same name, and ar -x keeps only the last of the two objects.
	# With no loose object to read it from, ld needs the platform: the minimum is
	# macos/Package.swift's.
	# shellcheck disable=SC2086 # the glob is meant to expand
	xcrun ld -r -arch "$arch" -platform_version macos 26.0 "$(xcrun --show-sdk-version)" -o "$work/$arch.o" -force_load "$lib" "$compat"/libswiftCompatibility*.a
	xcrun libtool -static -o "$work/$arch.a" "$work/$arch.o"
	if otool -l "$work/$arch.a" | grep -q 'segname __LLVM'; then
		echo "build-swift-layer: the $arch library still carries an __LLVM segment, which go refuses to link" >&2
		exit 1
	fi
	slices="$slices $work/$arch.a"
done

mkdir -p "$(dirname "$out")"
# shellcheck disable=SC2086 # one path per architecture, none with spaces
lipo -create -output "$out" $slices
