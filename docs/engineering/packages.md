# Packages

What each package is for, and what it is deliberately not allowed to do. This is a map for whoever changes the code; the packages' own doc comments hold the detail.

Like the rest of `docs/engineering/`, this page is English only.

## The panel's own packages

- **`internal/board`** reads and writes Markdown cards. Ordinary field updates and the dedicated `TransferOwner` operation share a write lock. Transfers compare the previous pair and file revision before replacing both identity fields. The collector reuses successfully parsed cards between polls. It checks directory entries, file identity, permissions, size and change times each pass, then rereads the whole board on the first pass after 30 seconds. Watch events invalidate paths before the refresh delay. A lost watch or an overflow invalidates the board. Direct scans for writes, review and ownership checks bypass this cache. For completion order, a matching loose branch ref or detached HEAD avoids spawning Git on an unchanged poll. Other layouts use Git to resolve the tip. A change outside the first-parent chain triggers a fresh replay. Uncommitted moves are still evaluated on every scan.
- **`internal/executor`** defines adapter contracts, rich chat and tool-diff schemas, provider keys and session roles. **`internal/acp`** implements the shared Agent Client Protocol v1 engine (tool diff extraction, grouped `configOptions` and read-only permission enforcement) used by **`internal/antigravity`** (`agy acp` and interactive PTY) and **`internal/junie`** (`junie --acp=true` and interactive PTY). **`internal/clauderaw`** hosts bidirectional `stream-json` Claude Code chat sessions alongside **`internal/daemon`** PTY sessions. **`internal/codex`** adapts managed Codex sessions, while **`internal/codexruntime`** owns a TUI, the native App Server connection (`turn/steer`, streaming deltas, structured tool items) and private IPC.
- **`internal/chathub`** provides sequenced WebSocket event fan-out with a 256-event ring buffer, per-session follow-up queues (`SessionQueue` with auto-pause on errors or pending approvals), and cached worktree file search for `@file` autocomplete.
- **`internal/mcpbridge`** implements the stdio JSON-RPC 2.0 MCP server (`fleetdeck mcp`) and the panel's private `0600` Unix domain socket hub authenticating per-session capability grants (`orchestrator`, `worker`, `helper`/`reviewer`) passed exclusively via environment variables.
- **`internal/team`** manages per-card `Card Team` v2 permissions, specialized participant roles (`implementer`, `tester`, `reviewer`, `researcher`), multi-turn `@handle` Team Bus messages, parallel and autonomous-hop budgets, isolated Git worktree diff/integration, and safe auto-pruning on card acceptance.
- **`internal/buildinfo`** — says which build of the panel is running: its version, the binary's path, the commit it was built from, and when. It rides on every snapshot, which is how the app tells which panel answers it.
- **`internal/config`** — loads and saves the YAML configuration described in [configuration.md](../en/configuration.md). A missing file is a set of defaults, not a failure. A malformed file is a failure.
- **`internal/daemon`** — a client for the daemon's Unix control socket: discovery, ownership and security checks on the socket and the control-key file, and the `ping`, `list`, `reply` and `attach` operations. `SendFirst` hands a session just started its first message: it waits for the attach header to stop saying `booting`, sends, and reports the message delivered only once the session's record echoes it, since the daemon acknowledges a reply that a booting session then loses. Read [the protocol](../protocol/daemon-control-socket.md) before changing anything here.
- **`internal/domains`** — the operator's domains: named sets of repositories, made by hand, under which the session list groups its repository groups. A repository is in one domain at a time. The panel owns the file, `domains.json` beside the configuration, and writes it whole; it also offers the repositories inside a folder to choose from.
- **`internal/fleet`** — resolves which fleet a page, a card or a session belongs to. A session's fleet is derived, never stored; see [multiple-fleets.md](multiple-fleets.md).
- **`internal/orchestrator`** coordinates appointment, dispatch and reviewed ownership changes. It journals the operation before each external effect and uses injected executor and persistence functions.
- **`internal/notify`** — shows macOS banners through `osascript`. The decision to notify belongs to the panel, not the browser: the panel knows the state, and a banner must not depend on whether a tab happens to be open.
- **`internal/server`** — exposes the snapshot over HTTP and WebSocket, and accepts the four writes the panel performs: text into a session, keys into a session, one field of one card, and a statusline reporter's report. It also starts a card, hands a card to a session of its own (`POST /api/sessions`), and for a panel with no configuration it serves the setup surface (`NewSetup`) instead of all of that. It performs no I/O of its own beyond the connection it is answering: every source it needs arrives as a function in a `Deps` struct, which `cmd/fleetdeck` fills in.
- **`internal/state`** — holds the snapshot type the panel renders from, and the rules for which state transitions are worth a banner. It performs no I/O either: every source reaches it as a plain value, so the rules are testable without a daemon, a board directory or a network.
- **`internal/review`** — the local review of a session's branch: reading its diff with git in the session's working tree, keeping the operator's comments and rounds in `reviews/T-NNN/comments.json` on the board under a revision that refuses a stale write, re-placing a comment on the code it was left on as the branch moves, and reading the agent's answers from `replies.md`. See [local-review.md](local-review.md).
- **`internal/transcript`** — reads session transcripts from the tail: locating a session's `.jsonl` file and an estimate of context-window occupancy for when the statusline reporter is not installed. It also reads a session's last answer (`LastWords`) for the archive entry written when its card is accepted. It is the source for what a session *did*; it never reports what a session is doing now.
- **`internal/usage`** — reads account rate-limit windows from the Anthropic OAuth usage endpoint. See [limitations](../en/limitations.md) for where the token goes.
- **`internal/version`** — the build version, injected at link time by `make build` and `make verify-ldflags`. That package's own tests are how the injection is verified.
- **`internal/workspace`** — makes a workspace: `board`, a git repository laid out from the board template, and `docs`. A board appears whole or not at all, and a board directory that already holds files is never touched. See [workspace.md](workspace.md).
- **`plugin/templates`** — carries the board template (`plugin/templates/board`) into the binary, so a new board gets the same validator, README and archive without a checkout of this repository.

## `internal/supervisor`

This is the package that keeps the panel up to date and running without a terminal, and the one most worth reading before touching. Its parts:

- **Finding its tools.** It locates git, go and make by absolute path, and runs make in an environment that carries go to its recipes. An app started from the Dock has no PATH of its own.
- **Moving the source tree.** It fast-forwards the checkout, and refuses in words to touch a tree on another branch, with edits, or with commits of its own.
- **Starting the panel.** The panel becomes the window's own direct child, in a session of its own, so the window's signals do not reach it.
- **Taking a held port.** It stops a panel holding the port only when that panel answers as a fleetdeck panel. One update runs at a time.
- **The keeper**, which is what makes the app the panel's owner. It uses a panel already answering — one started from a terminal, or one belonging to another open window. It replaces a panel whose window is gone. It starts one when none answers, and starts it again when it dies, unless it died within ten seconds of starting. When it will not start, the keeper says why and shows the end of the panel's log.
- **Handing over on update.** An update builds the app to the side. The new version's window takes the panel over, stops whoever holds the port, and swaps its bundle into place in one system call once its panel answers with its own build.

No cgo, so it is tested on every CI leg. See [window-and-panel.md](window-and-panel.md) for the traps behind all of this.

## The binaries

- **`cmd/fleetdeck`** — the panel: it assembles every package above into one program, polls the daemon, watches the board, fires the banners the settings leave switched on, and serves the whole view on `127.0.0.1`. The poll loop handles timed refreshes, write notifications and board watches with a single pending signal. Adding and removing a fleet still wait for a synchronous refresh. WebSocket heartbeats and commit queue notifications run independently.
- **`cmd/fleetdeck-window`** — the native window around the panel, and the app bundle's executable: its logic is Go, its AppKit layer Swift (`macos/Sources/FleetdeckWindowKit`, linked through cgo behind the `*_darwin.h` headers). See [window-and-panel.md](window-and-panel.md).
- **`cmd/fleetdeck-status`** — the statusline reporter. Claude Code runs it for every session: it prints the status line and, best effort, forwards the same data to the local panel over HTTP, which has no other way to get it.

## Chat delivery

The session WebSocket uses one shared producer per open session. Provider notifications wake the producer. Periodic reads cover changes made in external terminals. The broker assigns sequence numbers before fan-out and replays recent frames. On reconnect the client receives a fresh page to cover time without a subscriber. Missing sequence numbers or incompatible UTF-8 byte offsets invalidate the cursor. The client never retries a submission to repair a stream.

Each live frame can carry structured Fleetdeck entries and a subset of AG-UI events. Appended text uses a message ID and UTF-8 offset. Tool lifecycle events accompany the structured rows with their redacted details. The native client uses Swift AI SDK's message reducer for growing text. It keeps accepted input until an echo is visible, matching operation IDs first. Positional journal fallback consumes newly observed user rows once per accepted submission. Local journal rows alone cannot prove delivery.

## Dependencies

`internal/daemon` and `internal/transcript` are standard-library-only. `internal/config` and `internal/board` also depend on `gopkg.in/yaml.v3`, and `internal/board` additionally on `fsnotify`. `internal/server` is the one package that knows about a web server: it depends on `github.com/coder/websocket` on top of the standard library and `internal/board`, `internal/daemon` and `internal/state`.

The panel uses the AG-UI Go event types from `github.com/ag-ui-protocol/ag-ui/sdks/community/go`. The native client links the `AI` product of `zaidmukaddam/swift-ai-sdk` for local stream assembly. The provider adapters retain responsibility for model access and permissions.
