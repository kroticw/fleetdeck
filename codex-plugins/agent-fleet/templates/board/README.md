<!-- Standalone native-agent profile; not a Fleetdeck card template. -->

# Codex agent board

This directory stores optional Markdown cards for work delegated to native Codex subagents in a primary session.

## Files

- `cards/` contains one `YYYY-MM-DD-slug.md` file per task.
- `archive/AGENTS-ARCHIVE.md` can record completed task cards when an audit trail is needed.
- `scripts/validate_cards.py` validates the card schema.

The primary Codex agent is the only card writer. Subagents report through native collaboration messages, and the primary agent updates cards after reviewing those messages.

## Schema

| Field | Allowed values | Required |
| --- | --- | --- |
| `zone` | `urgent`, `unplanned`, `planned`, `niceToHave` | yes |
| `stage` | `new`, `active`, `review`, `done`, `blocked` | yes |
| `progress` | `0`, `10`, `20`, `40`, `60`, `80`, `100` | yes |
| `agent` | Canonical Codex task name such as `/root/api_audit` | after spawn |
| `repo` | Repository path relative to home when practical | no |
| `created` | `YYYY-MM-DD` | yes |

The board records the meaning and outcome of a task. Live agent state comes from Codex collaboration tools and is valid only while the primary session exists.

## Validation

```bash
python3 scripts/validate_cards.py
python3 scripts/validate_cards.py cards/2026-09-17-api-audit.md
```

An empty board is valid and reports that there were no cards to check.
