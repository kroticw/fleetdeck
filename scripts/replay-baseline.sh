#!/bin/bash
# One isolated run. Keep raw samples separate so the same checkout can be
# measured again without appending to or overwriting a previous series.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
# Hooks and parent shells can point Git at a different checkout.
git_names=$(git rev-parse --local-env-vars)
while IFS= read -r name; do
    unset "$name"
done <<< "$git_names"
out=$(mktemp -d "${TMPDIR:-/tmp}/fleetdeck-replay.XXXXXXXX")
printf 'Replay results: %s\n' "$out"
{
    git rev-parse HEAD
    git status --porcelain
    uname -ms
    go version
    swift --version
} > "$out/build.txt"

# Compile before sampling. The Swift fixture consumer is opt-in, and these
# settings are scoped to commands that expect them.
swift build --package-path macos --configuration release -Xswiftc -enable-testing --build-tests > "$out/build.log" 2>&1 || {
    tail -40 "$out/build.log" >&2
    exit 1
}
FLEETDECK_REPLAY_DIR="$out" go test -p 1 -count=1 -v -run '^TestReplay' \
    ./internal/board ./internal/codex ./internal/server > "$out/events.log" 2>&1 || {
    tail -30 "$out/events.log" >&2
    exit 1
}
FLEETDECK_REPLAY_DIR="$out" swift test --package-path macos --configuration release -Xswiftc -enable-testing \
    --skip-build --no-parallel --filter 'replayBoardModels|replayTerminalStream' > "$out/swift.log" 2>&1 || {
    tail -30 "$out/swift.log" >&2
    exit 1
}
go test -p 1 -run '^$' -bench '^Benchmark(BoardScan|CachedBoardScan|DoneHistory|FleetView|RolloutTail)$' \
    -benchmem -count=5 ./internal/board ./internal/server ./internal/codex | tee "$out/go.log"

# Both test runners can exit successfully for an empty filter.
for name in bridge board; do
    grep -F "$name events=100 " "$out/events.log"
done
for profile in regular large; do
    for operation in decode board; do
        grep -F "replay $profile.$operation n=100 " "$out/swift.log" | cut -d' ' -f1-6
    done
done
for size in 80x24 120x40 180x60; do
    grep -F "replay $size batches=100 " "$out/swift.log"
    for operation in viewport input; do
        grep -F "replay $size.$operation n=100 " "$out/swift.log" | cut -d' ' -f1-6
    done
done
for name in BoardScan/{regular,large,missing} CachedBoardScan/{regular,large} DoneHistory/{regular,large}/cold={true,false} \
            DoneHistory/unversioned FleetView/{regular,large}/{full,heads,unknown} \
            RolloutTail/{cached,changed,no-count,ten-changed}; do
    awk -v key="Benchmark$name" '
        { sub(/-[0-9]+$/, "", $1) }
        $1 == key && $2 > 0 && /ns\/op/ && /allocs\/op/ { n++ }
        END { if (n != 5) {print "missing series:",key > "/dev/stderr"; exit 1} }
    ' "$out/go.log"
done
printf 'Verified replay results: %s\n' "$out"
