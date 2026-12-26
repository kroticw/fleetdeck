# Board convention

The fleet board is a directory of markdown files, each one a "card" for one task, with YAML frontmatter at the top and free-form markdown in the body. Cards live in a git repository, and the panel commits its own edits to that repository. This page describes the file format, who is allowed to write what, and two rough edges that are worth knowing about before you rely on the board: a gap between what two different pieces of code enforce, and a small, accepted race in how the panel writes.

## An example card

```markdown
---
zone: unplanned
stage: active
progress: 20
session: a1b2c3
repo: fleetdeck
created: 2026-09-10
---

# Add a health check endpoint

## Context

The load balancer needs a lightweight endpoint to confirm the service is up.
See issue #42 for the original request.

## Log

- 2026-09-10: started, reading the existing router setup.
```

## Frontmatter fields

The fields below and their allowed values are the schema enforced by the board's validator script, `plugin/templates/board/scripts/validate_cards.py`. The Go code that the panel uses to read and write cards enforces a smaller part of this schema; see "Two different levels of strictness" further down for exactly where the two disagree.

| Field | Type | Required | Allowed values |
| --- | --- | --- | --- |
| `id` | string | yes | the card's permanent number, `T-` and at least three digits (`T-018`) |
| `zone` | string | yes | one of `urgent`, `unplanned`, `planned`, `niceToHave` |
| `stage` | string | yes | one of `new`, `active`, `review`, `done`, `blocked` |
| `progress` | integer | yes | one of `0`, `10`, `20`, `40`, `60`, `80`, `100` |
| `created` | string | yes | a date in `YYYY-MM-DD` format |
| `session` | string | required once `stage` is `active`, `review`, `done`, or `blocked` | Claude: 6 to 12 hexadecimal characters; Codex: `codex:<Fleetdeck runtime UUID>` · Junie Lite `junie:<Fleetdeck runtime UUID>` · Antigravity `antigravity:<Fleetdeck runtime UUID>` |
| `executor` | string | no for legacy cards | `claude`, `codex`, `junie` or `antigravity`; missing means `claude`; new cards always write it explicitly |
| `repo` | string | no | any string; not otherwise validated |
| `worktree` | string | no | the absolute path of the working tree the agent works in; written by the agent, read by the panel's review |
| `depends_on` | string | no | comma-separated card IDs (`T-018, T-019`) that must reach `done` before this card can be dispatched; checked for missing targets and DAG cycles |

The validator also tolerates four fields that Obsidian's own property panel can add on its own — `tags`, `aliases`, `cssclasses`, `cssclass` — without treating them as unknown. Any other field name is rejected.

### The card's number

`id` is the one identifier a person can read off the panel, say out loud, and hand back to a script to reach the same file — which is what a board's `scripts/card_path.py` resolves. It is permanent: unlike `session`, which is the short id of whichever session is working the card and changes with every run, a card's number is assigned once, when the card is created, and is what the card is referred to by afterwards.

The panel shows it wherever a card appears — on the card in its column, in the open card beside `stage` and `progress`, and on the button that opens a session's card in the session list — as a monospaced chip, which is what keeps it from being mistaken for the session's short id sitting next to it.

A number is handed out in exactly two places, and both claim it the same way — an empty marker file `.ids/T-NNN` created with `O_EXCL`: the board's `scripts/new_card.py` and the panel's new-card button. One claim rather than two independent counters: cards are started in parallel by the operator, by the orchestrator and by the sessions themselves, and "read the maximum, add one" gives one number to two cards when two of them start at once. The marker is never removed — not when a card is renamed, not when it moves to the archive — so a number can neither be released nor reused.

A card with no `id` is one created by hand past both paths, or inherited from a board older than the numbers: the validator rejects it, while the panel reads and shows it anyway, saying in words that the card has no number rather than leaving a blank where one would be. Cards created before the scheme existed are given their numbers by `scripts/backfill_ids.py`. A card whose frontmatter does not parse says nothing about its number at all — nothing is known about it.

## Updating an existing board for Antigravity

Updating Fleetdeck leaves existing board scripts in place. Before allowing Antigravity assignments, pause new assignments and run `python3 -B scripts/validate_cards.py cards` from the board root. Check that the validator found cards. Save both scripts and their checksums outside the board. Compare `scripts/new_card.py` and `scripts/validate_cards.py` with their counterparts under `plugin/templates/board/scripts` in the compatible Fleetdeck checkout. Carry local customizations forward and test both scripts on a separate board with synthetic cards for all four executors.

Replace the two scripts together during the pause and repeat the validation. Leave card identities, session keys, the archive and the ID registry intact. Enable Antigravity only after every panel using the board can read its keys.

For rollback, pause new assignments and check the cards, archive and document headers for executors and keys unsupported by the saved scripts. If any remain, keep the compatible scripts and panel until those records can be migrated safely. Otherwise restore both originals, verify their checksums and compare validation with the baseline.

## Cross-field rules

Two rules connect `stage`, `progress`, and `session` to each other, and both are enforced on both the panel's writing code and the validator script:

- Setting `stage` to `done` requires `progress` to be `100`. The panel sets both in the one write when its `stage` write moves a card to `done`: the progress goes into the same bytes as the stage, so the card is never on disk in the half state. Conversely, setting `progress` to anything but `100` while `stage` is `done` is refused with `cannot set progress to %s while stage is done: the board requires progress 100 at stage done`. The validator script enforces the same rule and reports it (in Russian, its only output language) as `при stage done значение progress обязано быть 100`.
- Setting `stage` to `active`, `review`, `done`, or `blocked` requires `session` to be non-empty — the panel refuses with `cannot set stage to %s while session is empty: the board requires a session at stage %s`. The validator script's message explains why: `при stage {stage} поле session обязано быть заполнено: оно единственное связывает карточку с сессией` ("session must be filled in at this stage: it is the only field that connects the card to a session").

## Who writes what

The board splits ownership by who is writing:

- Ordinary field edits cover five fields: `stage`, `progress`, `session`, `repo` and `depends_on`. Its write path accepts no other field name — asking it to write `zone` or `created` is refused as an unwritable field, reported as `field is not writable: <field>`. `session` accepts a Claude short id of 6 to 12 hexadecimal characters or a key of the form `codex:<Fleetdeck runtime UUID>`, `junie:<Fleetdeck runtime UUID>` or `antigravity:<Fleetdeck runtime UUID>`, and must match the card’s `executor`; emptying it is not offered. `repo` is a path from the home directory, the checkout a worker the panel starts works in; a `~/` or `$HOME/` in front is dropped. Empty is the home directory itself: `~`, `~/` and `$HOME` are written as `repo: ""`, since a bare `~` is YAML's null. A path that is absolute or climbs out of the home directory is refused, and so is one that names no folder there; the page says the refusal in its own words, by the refusal's code. `depends_on` accepts a flat comma-separated list of existing card IDs (`T-018, T-019`) and refuses self-dependencies or DAG cycles. A write may also name the value it expects the field to hold, and is then refused with `the card has moved on since this write was made` when the card holds something else: a hand dragging a card acts on a snapshot up to a second old.
- A transfer checks the previous owner and file revision, then writes `executor` and `session` together. All other fields, the log and review files stay in place. Use one YAML field per line. Fleetdeck checks the resulting owner and refuses to save an invalid mapping. Reopen the current card after a conflict. If the file was saved but the Git commit is queued or failed, retry only the commit. Do not start a second worker.
- The body of the card — its heading, its context section, and its log — belongs to the agents working on the task. The panel never edits the body.
- The `session` field is filled in by whoever starts a session for the card, before the session is told about the card: the orchestrator, or the panel when a card is dropped into the board's active column. The panel starts the session with no prompt, writes its short id into the card, sets the stage to `active`, and only then sends it one line naming the card; an agent told to work a card before its id is on it writes its own copy of the field.
- `created` and `zone` are not written by the panel after a card is started, and are not documented as belonging to the agent either. In practice they are set once, by whoever creates the card, and left alone. `repo` is set the same way, and the panel also writes it when asked from the open card.
- `worktree` belongs to the agent keeping the card: it writes the absolute path of the working tree it works in, once, when it enters it. The panel never writes it; its review reads the branch there ([local review](../engineering/local-review.md)).

## What happens around a stage write

A card's stage is written by two hands: the agent keeping it, and the operator, by dragging the card between columns or with the `stage` field in the open card. The agent edits the file itself, while the operator goes through the panel, and that is how the two are told apart: everything that reaches the panel's write route is the operator, and an agent is never sent an echo of its own write, because its write never went there.

After a stage written by hand succeeds, the panel sends the session named in the `session` field one line in the page's language: which stage it was, which it is now, and that the write was not the session's. It is a message, not a refusal: both writes succeed, and without it the agent keeps the stage the operator has just cancelled in mind and sooner or later writes it back. A session the panel could not reach does not undo the move: the panel answers with a success and says, in a line of its own, that the agent was not told.

Moving a card to `done` is the acceptance, and with it the panel tidies the session away, in exactly this order: it drops the pin, reads the session's last words off its transcript, appends a line to `archive/AGENTS-ARCHIVE.md` with them and the transcript's path, and only then stops the session — gracefully, so it can be brought back with its history. The order is enforced by code: if the words could not be read or the archive line was not written, the session keeps running and the panel names the step it stopped at. Stopping before the words are taken is the one way to lose what a session knew for good, and it is closed. The panel also says when there was nothing to stop: a session that is no longer listed is named in the report, not skipped silently.

Before an acceptance by drag the panel asks, naming the session, so that a slip of the mouse does not stop a session. The open card asks nothing: choosing `done` from a list of values takes two deliberate actions, and a question on every move would make the board awkward to use.

## How the title and links are extracted

A card's title and its `[[links]]` to other notes are read out of the body, not out of the frontmatter, and the extraction has two deliberate blind spots:

- Before looking for a title or a link, the body is scanned for fenced code blocks (opened with three backticks or three tildes) and everything inside a fence is blanked out first. A `# heading`-looking line or a `[[link]]`-looking string that only appears inside an example code block is not picked up as the card's real title or a real link. This keeps a card's title and links tied to what the card is actually about, rather than to whatever happens to appear in a quoted snippet.
- A fence that is opened but never closed blanks out everything from the opening marker to the end of the file. Anything after an unterminated fence, including a real title or a real link, is silently lost. Close every fence you open.

With the fenced regions blanked out, the title is the first line matching a level-1 markdown heading (`# ...`) anywhere in the body — normally the card template's own heading line. Every `[[...]]` reference is collected as a link; a link with a heading anchor (`[[note#heading]]`) or an alias (`[[note|alias]]`) is recorded by its bare target, `note`, with the anchor or alias stripped. The card's stored body text is always the untouched original file content — the blanking described here is only a working copy used to find the title and the links, and is never written back or shown as the card's body.

## Documents a card links to

A card's reports, research results and design documents are markdown files under a documentation directory: `docs` inside the board, or `docs` next to it, the way a fleetdeck workspace lays them out. A card links to one the way it links to another card, by name: `[[2026-09-13-card-artifacts]]`. A longer tail of the path, such as `[[reports/2026-09-13-card-artifacts]]`, is needed only when two documents share a file name.

These links are the only record of which documents belong to a card; there is no frontmatter field for them. The panel shows a card's documents as tabs of the card, next to the session that wrote the open one. A card that is already open takes up a document written and linked after it was opened, and a document rewritten under its open tab, within one poll interval (`daemon.poll_interval`) — there is no need to open the card again. A document opened from the documentation section, or from a card that does not link to it, opens in a reader over the board. Both name every card that links to the document they show, so the way back is worked out from the cards and cannot disagree with them.

A document may name the session that wrote it, in a frontmatter of its own:

```yaml
---
session: e62e1d58
---
```

The value is the session key, in the same form as a card’s `session`. The panel opens that session next to the document, so an answer to a question the document asks goes to the one who asked it. A session that rewrites someone else's document puts its own id there: answers go to whoever keeps the document now. The field is optional; a document without it falls back to the `session` of the card it was opened from, and the panel says so. Other frontmatter fields (`date`, `cards`, `prs`) are free. Checking the whole board, the validator rejects a `session` that is not a supported session key and a frontmatter that is not closed; checking one card, it leaves documents alone.

A document written as a path — `docs/reports/x.md`, in backticks or not — cannot be opened from the card, so the validator rejects it and names the link to write instead. `scripts/link_docs.py` rewrites the paths in cards written before this rule; without `--write` it only prints what it would change.

A path to a file in a task's repository, a branch, a PR and a screenshot are not documents of the board and stay text. A name two documents share opens neither of them: the panel shows it as a link that does not work rather than pick one.

## What makes a card unreadable

A card fails to parse when the file does not start with a frontmatter block at all (no `---` fence at the very top), or the frontmatter is present but is not valid YAML, the executor is unsupported, or a non-empty session does not match its executor’s key format. In each case, the card is not dropped from the board: it is kept, marked with a parse error, and shown as unreadable rather than silently disappearing. A file that cannot even be read from disk — permission denied, or deleted between listing the directory and reading the file — is handled the same way, as a card carrying an error rather than as a reason to abort scanning the rest of the board.

One broken card never hides the others: the rest of the board is scanned and reported normally. A broken card is also excluded, on both sides of a comparison, when the panel checks which cards changed stage since the last time it looked — so a half-written card cannot trigger a false "moved to blocked" or "moved to review" notification.

## Two different levels of strictness

The Go code the panel uses to read cards (`internal/board`) and the Python validator script (`plugin/templates/board/scripts/validate_cards.py`) read the same file format, but they do not check the same things. Passing one is not the same as passing the other.

| Check | Go reader (`ParseCard`) | Go writer (`SetField`) | Validator script |
| --- | --- | --- | --- |
| Unknown frontmatter field | ignored | ignored | rejected |
| `id` | read and shown; absence shown as "no number" | written once, when the card is created, and never again | required; the format, the match with the file name, the absence of duplicates and the claim in the registry are all checked |
| Required fields present | not checked | not checked | required: `zone`, `stage`, `progress`, `created` |
| `zone` is one of the four allowed values | not checked | not checked | enforced |
| `created` matches `YYYY-MM-DD` | not checked | not checked | enforced |
| `executor` is supported and `session` matches its key format | enforced (missing executor defaults to Claude) | enforced when writing session | enforced |
| `stage` is one of the five allowed values | not checked | enforced | enforced |
| `progress` is one of the seven allowed values | not checked | enforced | enforced |
| `stage: done` requires `progress: 100`, and vice versa | not checked | enforced | enforced |
| A started stage requires a non-empty `session` | not checked | enforced | enforced |
| `depends_on` IDs match `T-NNN`, exist on the board and form an acyclic DAG | format and self-edge checked; `blockedBy` computed on scan | format and full board DAG checked | format, existence and full board DAG checked |

A card the panel starts (`CreateCard`, behind the **+ card** button) is the one thing the Go code writes whole, and it is written to pass the validator script: exactly `zone` — one of the four allowed values, checked — `stage: new`, `progress: 0`, an empty `session`, an explicit `executor`, `created`, and a title. A test runs the validator script itself on such a card in each of the four zones.

The Go reader is a lenient reader and a surgical writer of three fields; it was not built to be a schema gate. The validator script is the strict gate, and it has to be run on purpose — by a person or by an agent — since nothing in the Go code calls it. A card that the panel reads without complaint can still fail the validator script, and a card that fails the validator script can still be read and have its `stage` or `progress` field updated by the panel without any warning that something else about it is malformed.

## The card-write race

The panel's write is designed to be surgical: it re-reads the file immediately before writing, changes only the one field it was asked to change, and leaves the rest of the file untouched, byte for byte. The write itself is atomic — a temporary file is written next to the original and then renamed over it — so a reader can never see a half-written card.

This narrows the race with an agent appending a line to the same card's log, but it does not close it. The panel's re-read happens some time before its rename, and that window is not zero. A log line an agent appends inside that window is silently lost, even though the file is never left in a broken state. Measured under artificial pressure, this happens at roughly one loss per two hundred iterations.

No lock was added to close this window, and that is a deliberate choice, not an oversight. The agents that append to a card do so with an ordinary file edit and take no file lock at all. A lock on the panel's side alone would guard against nothing — the agents would not be waiting on it — while looking, in the code, like protection that isn't actually there. Actually closing this race requires changing the convention on both sides: either agents stop editing cards directly and go through the panel instead, or both the panel and the agents honestly take the same lock. Either change affects how the whole fleet works, not just the panel, and neither has been made. The accepted cost is a rare lost log line, in exchange for the board staying a set of ordinary markdown files that anyone, or anything, can edit directly.

## What a failed commit means

After the panel writes a field, it commits that one file to git with a message describing the change. If that commit fails, the field has already been written to the file — the write happens first, and the commit is a separate step afterward. A commit error does not mean the edit did not take effect; it means the edit is sitting in the working tree without a matching commit. Re-applying the same edit in response to a commit error would be redundant, not corrective.

One way a commit can fail is by waiting on a commit-signing passphrase prompt with nobody there to answer it. The panel does not wait indefinitely for this: each git operation is bounded, and a commit that is still not done well past that bound fails with an error naming a signing prompt as the likely cause, rather than hanging.

A panel opened from the Dock, or relaunched by an update, is started by macOS with `PATH=/usr/bin:/bin:/usr/sbin:/sbin` and nothing else, so a signing program installed by Homebrew or anything like it is not on it. The panel therefore runs git — and `claude` — with the `PATH` of your login shell: when it starts, it runs `$SHELL -l -c` once, in the background and without a terminal, and reads the `PATH` it prints. A commit made in the first moments after start waits for that answer. A login shell that fails, or has not answered within five seconds, is not waited for again: the panel keeps the `PATH` it was started with and adds `/opt/homebrew/bin`, `/opt/homebrew/sbin`, `/usr/local/bin`, `/usr/local/sbin` and `/opt/local/bin`, those of them that exist, and says so in its log. Commits are signed exactly as your git configuration says; the panel never turns signing off.
