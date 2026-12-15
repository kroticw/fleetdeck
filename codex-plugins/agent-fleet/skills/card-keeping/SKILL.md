---
name: card-keeping
description: Maintain an operator-provided Fleetdeck card or an explicitly requested standalone native-agent board. Preserve the board's schema, session identity and operator acceptance; the primary session is the sole writer.
---

# Card Keeping

The card is the operator's durable view of the work. Read the entire card, its task and board instructions before acting. Follow the user's card contract over bundled examples. The primary session alone writes its card; subagents return evidence through collaboration messages.

## Existing Fleetdeck card

A Fleetdeck card represents a persistent executor session. Its `session` and `executor` identify that session; a native subagent name such as `/root/audit` is not a session ID. Never replace one with the other.

Before **every write**, re-read the whole card. Use a targeted patch, never regenerate the file. Unless the operator explicitly grants broader ownership, change only `stage`, `progress`, `worktree` and entries under the existing `## Лог` heading. Preserve `id`, `session`, task text, heading spelling and all other fields. Set `worktree` only to the actual absolute checkout path used for this task.

- Start with `stage: active`, `progress: 10`.
- Use only 10 (started), 20 (working), 40 (draft handed over), 60 (iterating on comments), 80 (nearly done). Progress records the actual milestone, not elapsed time.
- Add one dated log line per useful finding or decision. State evidence, validation limits and remaining work so the operator need not read the session.
- If an external dependency prevents progress, set `stage: blocked`; the last log line names the dependency and who can resolve it. Do not mark blocked merely because work remains.
- On handoff set `stage: review`; the last log line identifies the result (branch, PR or document as a `[[wikilink]]`) and the operator's next action.
- `stage: done` and `progress: 100` belong exclusively to the operator, even after a merge or release.

Never commit the board as part of project work. Keep secrets and sensitive personal information out of logs. Validate with the **existing board's** validator when available; do not install a bundled validator over it. Fix only this task's owned fields and report unrelated errors separately.

## Standalone native-agent board

The bundled `templates/board` is an optional legacy native-agent profile, not the Fleetdeck schema. Create it only when the user explicitly asks for a separate board. Its `agent` field may store a native task name; it cannot store or resume a persistent session. Do not create extra cards merely because a subagent was spawned.

Use the existing board's lifecycle and acceptance owner. Do not infer authority to accept or archive work. The bootstrap helper refuses nonempty targets and does not create a Git repository. The upgrade helper only compares known-profile boards and never overwrites custom scripts. Neither helper migrates a live Fleetdeck board.
