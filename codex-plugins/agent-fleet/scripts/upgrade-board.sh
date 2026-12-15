#!/usr/bin/env bash
# Compare a standalone native-agent board without modifying operator files.
# Usage: upgrade-board.sh [directory]
set -euo pipefail
target="${1:-$HOME/.codex/agent-board}"
here="$(cd "$(dirname "$0")" && pwd -P)"
python3 - "$here/../templates/board" "$target" <<'COMPARE'
from pathlib import Path
import sys
source, target = map(Path, sys.argv[1:])
marker = target / "board-profile"
if (target.is_symlink() or not marker.is_file() or marker.is_symlink()
        or marker.read_text() != "native-agent-board-v1\n"):
    sys.exit("Unknown board profile; no files changed. Fleetdeck boards use their own tooling.")
differences = 0
for path in sorted(source.rglob("*")):
    rel = path.relative_to(source)
    if any(p in {"__pycache__", ".DS_Store"} for p in rel.parts) or path.suffix == ".pyc":
        continue
    if path.is_symlink() or any(p.is_symlink() for p in path.parents) or not path.is_file():
        continue
    dest = target / rel
    if dest.is_symlink() or any(p.is_symlink() for p in dest.parents):
        print(f"symlink, left unchanged: {rel}")
        differences += 1
    elif not dest.is_file() or dest.read_bytes() != path.read_bytes():
        print(f"missing or different, left unchanged: {rel}")
        differences += 1
print(f"Comparison complete: {differences} differences; no files changed.")
COMPARE
