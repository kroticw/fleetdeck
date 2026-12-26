# fleetdeck

[Русская версия](README.ru.md)

Manage Claude Code, Codex, Junie Lite and Antigravity sessions, their shared Markdown board and project notes in one window.

![The fleetdeck panel: an orchestrator's terminal, the board, and the session list](docs/images/panel-en.png)

## What it is

Run more than two or three background sessions and you start losing them. One stops to ask something and nobody notices for an hour. Reading what another is doing means squinting at a terminal full of spinners.

Choose Claude Code, Codex, Junie Lite or Antigravity for each new card or as the fleet orchestrator, and switch any session live between unified native Chat (streaming deltas, structured tool diffs, follow-up queue, mid-turn steering, attachments, and `/`, `@`, `[[` autocomplete) and its PTY Terminal. Cards can declare `depends_on` DAG prerequisites for parallel dispatch, and each card's lead worker can coordinate a multi-turn Card Team (`implementer`, `tester`, `reviewer`, `researcher`) over a shared `@handle` Team Bus with role-scoped MCP tools (`fleetdeck mcp`), worktree diff/integration, and cross-model code review. [Getting started](docs/en/getting-started.md) covers the workflow.

One panel serves several fleets, switched the way an IDE switches projects.

The app requires macOS 26 or later. It uses local services. External Codex threads are available for reading when the configured App Server exposes them. See [limitations](docs/en/limitations.md).

## The app

![The fleetdeck app: the same panel in a native window](docs/images/app-en.png)

`fleetdeck.app` is the same panel in a native window. It starts the panel, and starts it again if it stops. It also updates itself from the Update button in its header: a build from a checkout brings that checkout forward, and one installed from a release downloads the next release — after checking that what came down is signed by the same Apple team and notarized by Apple.

## Install

From a release — [the latest one](https://github.com/kroticw/fleetdeck/releases/latest) carries `fleetdeck-<version>-macos.dmg`:

1. Open it. A window comes up with the app on the left and a shortcut to Applications on the right; drag the app onto the shortcut. Opened straight out of Downloads instead, it records a temporary path in Claude Code's settings.
2. Open it from Applications. The setup page takes over from there.

The release also carries `fleetdeck-<version>-macos.zip` with the same app — that is what an installed copy downloads when you press Update.

From v0.3.0 the app is signed with an Apple Developer ID and notarized, and the disk image carries a signature and a ticket of its own, so macOS asks nothing. Releases before that are unsigned, and macOS will not open one without an exception — [getting started](docs/en/getting-started.md#installing-the-app-from-a-release) walks through it.

From source, with Go 1.27:

```sh
make build            # the binaries, into bin/
./bin/fleetdeck init  # workspace, empty board, Claude Code's statusline
make window-app       # bin/fleetdeck.app
```

To put the app somewhere other than `bin/`, run `make fleetdeck` instead of `make window-app`. It asks where `fleetdeck.app` goes — the checkout's `bin/` (the default, taken on Enter), `~/Applications/`, or a directory you type — and builds it there. A build already in that directory is replaced, so running it again after `git pull` with the same answer updates the app.

`init` looks for the statusline reporter beside the panel binary, so keep the two together. A panel with no configuration asks for a folder and makes the board itself, which makes `init` optional. [Getting started](docs/en/getting-started.md) has the whole flow.

## Codex plugin

From the repository root, run `codex plugin marketplace add "$PWD"` and `codex plugin add agent-fleet@fleetdeck`. Start a new session to load the skills. The native Codex orchestration and card workflows live in `codex-plugins/agent-fleet`. The app continues to embed its existing board template from `plugin/templates`.

## Build and test

```sh
make build     # every binary under cmd/* into bin/
make test      # go test ./... -race -count=1
make lint      # go vet, gofmt -l, golangci-lint run
```

`make test` runs the Go tests and, through them, the board's Python tests, so it needs `python3` and fails in words when it is missing.

On macOS the window's AppKit layer is Swift (`macos/`), so building or testing the window needs Xcode with its Swift toolchain; the Makefile builds that layer first. `make test-native` runs its Swift tests.

## Documentation

- [Getting started](docs/en/getting-started.md) — installing, first launch, and linking a card to a session.
- [Configuration](docs/en/configuration.md) — every key, its default, and what a wrong value does.
- [Board convention](docs/en/board-convention.md) — the card format and who writes which field.
- [Orchestrating a fleet](docs/en/orchestrator.md) — the working order for the session that runs the others.
- [Limitations](docs/en/limitations.md) — what fleetdeck does not do, and what it reads on your machine.
- [Packages](docs/engineering/packages.md) — what each Go package is for.
- [`docs/engineering/`](docs/engineering) — field notes for whoever changes the code.

## License

Apache 2.0 — see [LICENSE](LICENSE).
