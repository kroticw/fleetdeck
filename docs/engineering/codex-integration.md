# Codex integration measurements

Fleetdeck can launch managed Codex workers and orchestrators when enabled. The measurements below the current checks describe earlier CLI versions.

## Managed sessions and external access

On macOS with Codex CLI 0.177.4, passing `--config model_reasoning_effort=...` to `codex resume` started an in-process server. The shared daemon already held the thread, so the terminal displayed “This conversation is open in another app” while API turns could still complete. Supply effort through `config.model_reasoning_effort` on `thread/start` and `thread/resume`, including after a reconnect. Keep the TUI on ordinary resume. The opt-in `TestRuntimeLiveCleanStart` checks the prompt after startup and resume with effort set to `high`. Use a disposable profile that reaches the prompt without interactive sign-in. This check sends no model turns.

On macOS with Codex CLI 0.175.0, `TestRuntimeLiveCleanStart` exercised a separate worker and lead through registration, TUI attachment, idle status, stop and same-thread resume. `TestControlLiveFleetTools` checked registration of dynamic tools and read-only discovery. Before the first user message, the server can report that turns are unavailable. Only that specific response is treated as an empty first page.

Run `go test -count=1 -v ./scripts/codexprobe -run 'TestControlLive(SharedThread|BoardRoot|FleetTools)$'` with the disposable home, socket and working directory described in the probe tests. `TestControlLiveSharedThread` showed that both connections could rename the same thread after resume. No tested version provides the exclusive lease required for adoption. POST to the external connect route returns `409 ownership_unverified`. Desktop interoperability requires its threads to be visible through the configured server.

`TestControlLiveBoardRoot` used the separate root reported by the API in `command/exec` with implicit temp grants excluded. The command wrote a disposable card and review reply. It failed under read-only access and without the grant. Terminal launch adds `--add-dir` under the same explicit opt-in. These checks use no inference. Native tool calls and permission answers are exercised with protocol fixtures. A live model, an actual Desktop client and a write initiated by a model still require end-to-end checks.

## Chat recovery after an update

The v1 runtime handshake advertises an optional `chatVersion`. An absent field selects the old plain-text `send` method before any write. Never retry an ambiguous submission. The main window checks the saved process identity, thread, pending requests and native turns before requesting `shutdown`. It waits for the original owner to persist a stopped record and reuses its thread and operation journal. Shared development windows and test stands do not migrate processes.

Read full turn pages on a separate connection. Halve a page that exceeds 8 MiB and preserve the cursor. The mapped page also needs space for controls in the 1 MiB runtime response. A single oversized turn falls back to available local messages and tool summaries with a separate `local:` byte cursor. While the chat is open, `chat.live` reads the observer instead of loading full turns on every tick. Only chat and steering requests can use a 9 MiB runtime frame to carry 6 MiB of base64-encoded image input plus metadata. For older runtimes, the panel reads the saved thread directly with `thread/turns/list` on a disposable connection and uses the accepted turn ID to correlate the initial user message. The compatibility reader never resumes the thread or claims approvals.

The optional `chatWatch` capability enables `chat.watch` on the authenticated runtime socket. An open session feed shares one read-only subscription across its views. The runtime signals changes with empty frames, and the panel reads `chat.live` immediately. Signals may coalesce while a read is in progress. A watch carries no terminal data, takes no input lease and ends when the last view closes. Without the capability, polling remains available. The legacy active-turn check runs at a 200 ms interval plus read time and can miss short-lived intermediate states. Only provider-published reasoning summaries are shown.

## Local context fallback

When a live runtime has no context reading, Fleetdeck looks for the newest valid token count in the last 4 MiB of the thread's local journal. It reads backwards in disjoint blocks starting at 64 KiB, joining split lines before parsing them. A partial final record does not hide an earlier valid one. Reads of different journals can proceed independently. A cached reading belongs to one file identity, size and modification time.

## Environment and scope

Measured on macOS with `codex-cli 0.166.0` on 2026-11-04. Experiments used an explicitly created disposable Git repository, read-only sandbox and `on-request` approvals. No existing task was submitted, stopped or resumed. No credential file was read or copied. The normal CLI used the user's existing configuration; a disposable CWD does not isolate global plugins, hooks or MCP configuration. No hook-trust bypass was used.

The first normal CLI launch automatically started its managed local daemon. The probe itself never starts, restarts, configures or stops that daemon. A second ordinary client and a separate API connection used the same server.

## Verified control observations

- `codex app-server proxy` did not respond to newline-delimited JSON initialization within the bounded probe deadline. This does not prove the command is unusable; it proves that treating this path as a JSONL transport was not a valid test.
- Connecting to the local control Unix socket using HTTP WebSocket Upgrade returned `101 Switching Protocols`. A masked WebSocket `initialize` request returned `userAgent`, `codexHome`, `platformFamily` and `platformOs`. The probe deliberately does not print these values.
- After `initialized`, `thread/list` accepted `cwd`, `limit`, `modelProviders` and `useStateDbOnly`. A DB-only listing can be empty while a newly created thread is already readable by its ID. An empty list is not proof of the absence of a live thread.
- `thread/start` returned a native ID and an idle thread without submitting a task. Reading that ID through another connection succeeded.
- Ordinary `codex resume <id>` initially failed with `no rollout found` for that newly created, unused thread. Therefore API creation alone is not sufficient evidence that the TUI can resume it.
- A short tool-free test turn was accepted by `turn/start`, returned a native turn ID with `inProgress`, completed, and produced exactly the requested marker. After this persisted turn, ordinary `codex resume <id>` opened the history successfully without `--remote`.
- With the resumed TUI still attached, another API `turn/start` appeared in that same terminal, streamed its answer and completed. This establishes a working API/TUI connection for a persisted thread, not approval routing or exclusive ownership.
- Closing an ordinary TUI printed that running work continues and provided a resume command. TUI exit must therefore not be implemented as agent stop.

A subsequent experiment found a non-inference bootstrap: `thread/name/set` after `thread/start` created the rollout, and ordinary `codex resume` opened the still-unused thread successfully. This provides a candidate deterministic registration path without hooks or a setup turn. It still needs two-launch and recovery tests before adoption. No card task may be sent before its link is saved.

## Approval ownership and recovery

A disposable API-started turn requested approval for a harmless command while ordinary TUI was connected. The originating API connection received `item/commandExecution/requestApproval` with request ID `0`; zero is a valid request ID. The TUI showed the command as running, but no approval dialog was observed. `thread/read` reported `activeFlags: ["waitingOnApproval"]`.

Disconnecting the originating API client did not by itself complete or cancel that turn. A fresh API connection calling `thread/resume` received a replay of the pending approval. The probe cancelled it rather than approving an unexpected command representation; the turn became `interrupted`. No session-wide or persistent permission was granted.

The runtime must therefore retain and service server requests for API-issued turns. Terminal attachment alone is insufficient evidence that the user can answer them. Pending requests need their own Fleetdeck interaction and reconnection logic; cancellation and replay are verified, successful approval and user-input routing remain unverified. Correlation must use the native thread/turn/item/approval identities, not assume that a connection-local JSON-RPC ID is globally unique.

## Synthetic PTY probe

`terminalProbe` starts an explicit absolute executable with a controlling PTY and continuously drains output to a bounded memory tail. The tail reports overflow and is explicitly not a terminal screen snapshot. No live Codex invocation or terminal capture runs in ordinary tests.

The probe uses `github.com/creack/pty v1.1.24` (MIT) for portable PTY creation and resizing instead of adding handwritten Darwin ioctl code with unsafe pointers. The module/version and primary package documentation were checked; `go mod verify` passed. This experimental dependency is not a commitment to reuse the probe as the product runtime.

Tests verify child-observed initial geometry and resize, output exceeding the buffer limit without a consumer, quiet Close after resize, and absence of inherited master descriptors in a second child. Independent review found that plain `Dup` loses close-on-exec; a subprocess test reproduced the leak, and atomic `F_DUPFD_CLOEXEC` fixes it. The master is rewrapped after setting nonblocking mode so Go registers a poll descriptor and quiet reads can be interrupted. Live screen replay and panel-process survival are still outstanding.

## Read-only control probe

Run against an existing socket and an explicitly selected test repository:

```sh
go run ./scripts/codexprobe --socket /absolute/path/to/control.sock --cwd /absolute/path/to/test-repository
```

The socket can be the managed daemon's control socket. It may legitimately be a symlink created by Codex; Fleetdeck's future private runtime socket has a separate ownership policy.

The tool only initializes a connection and lists thread metadata. Output contains matching thread IDs and runtime status, never previews, instructions or RPC error bodies. Both original and canonical CWD spellings are queried because the server may retain a symlink spelling. Results are checked against the selected directory again locally. Requests and pagination are bounded. Missing sockets fail without starting a server.

The generated local JSON schemas, obtained with `codex app-server generate-json-schema`, establish the accepted parameter shapes for this CLI version. They are not copied into the repository wholesale. Thread creation, message submission and TUI attachment above were separate, manually controlled disposable-session experiments; the read-only probe does not reproduce them yet.

## Remaining stage-0 gates

- Two simultaneous launches in the same CWD with deterministic registration before the card task.
- Approval and user-input routing with API and TUI connected, including either client disconnecting.
- Untrusted hooks and effective global configuration, if registration requires hooks.
- Send-confirmation loss, interruption, verified graceful stop and resume without duplicate work.
- Dedicated PTY owner surviving HTTP-panel exit; slow-reader handling and bounded replay.
- Correct screen reconstruction after resize, prolonged disconnect and replay overflow in inline and fullscreen modes.
- Child-agent events, stale observations and recovery after runtime failure.

A successful marker response does not waive any of these gates.

## Baseline failures before implementation

On the unchanged product tree, `make test` failed in `TestStalledNeedsVocabularyMatchesInstalledCLI`: installed Claude Code `2.1.316` contains new renderings and no longer contains one recorded rendering. `make lint` reported an existing `errcheck` failure at `internal/supervisor/keeper.go:531`. These files were not changed by the probe. `make test-web` ran all 1401 declared tests successfully.

The probe's own tests verify Unix WebSocket framing, initialization, CWD filtering, withholding foreign previews, missing-socket failure and CWD symlinks. They use a local test server and do not contact a model.

## References

- [Implementation design](../superpowers/specs/2026-11-04-codex-executor-design.md)
- [Codex App Server](https://learn.chatgpt.com/docs/app-server)
- [Codex CLI reference](https://learn.chatgpt.com/docs/cli/reference)
