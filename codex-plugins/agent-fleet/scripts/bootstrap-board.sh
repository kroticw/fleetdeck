#!/usr/bin/env bash
# Create a local Markdown board for native Codex subagent tasks.
#
# Usage:
#   bootstrap-board.sh [directory]
#
# The default is ~/.codex/agent-board.
set -euo pipefail

target="${1:-$HOME/.codex/agent-board}"
here="$(cd "$(dirname "$0")" && pwd -P)"
template="$here/../templates/board"

if [ ! -d "$template" ]; then
    printf 'board template not found: %s\n' "$template" >&2
    exit 1
fi

if [ -e "$target" ] && [ -n "$(ls -A "$target" 2>/dev/null || true)" ]; then
    printf 'directory is not empty: %s\n' "$target" >&2
    exit 1
fi

mkdir -p "$target"
python3 - "$template" "$target" <<'COPY'
from pathlib import Path
import shutil
import sys
source, target = map(Path, sys.argv[1:])
for path in source.rglob("*"):
    rel = path.relative_to(source)
    if any(p in {"__pycache__", ".DS_Store"} for p in rel.parts) or path.suffix == ".pyc":
        continue
    if path.is_symlink() or any(p.is_symlink() for p in path.parents):
        continue
    dest = target / rel
    if path.is_dir():
        dest.mkdir(parents=True, exist_ok=True)
    else:
        dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(path, dest)
COPY
chmod +x "$target/scripts/validate_cards.py" "$target/scripts/test_validate_cards.py"

python3 -B "$target/scripts/validate_cards.py"
(cd "$target/scripts" && python3 -B -m unittest test_validate_cards.py)

printf 'Codex agent board created: %s\n' "$target"
printf 'The primary agent owns card writes; subagents report through collaboration tools.\n'
