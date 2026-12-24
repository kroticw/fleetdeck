# Limitations

What fleetdeck does not do, and what it touches on the machine it runs on.

## macOS only

The app needs macOS 26 or later: its window is drawn with the system's own glass, which older systems do not have. The panel and the statusline reporter run on older systems on their own.

Two things shell out to macOS tools with no fallback: reading the Anthropic OAuth token from the Keychain, through the `security` command, and showing notification banners, through `osascript`. Neither has a cross-platform equivalent in this codebase.

## The local daemon only

fleetdeck talks to the Claude Code daemon over its Unix control socket on the same machine. There is no remote or networked mode.

## The board needs git and python3

The board's history is a git repository, and the card validator agents run is a Python script. On a Mac without the Command Line Tools, `/usr/bin/git` and `/usr/bin/python3` are stubs that offer to install them.

The board is made without either. The panel then cannot commit its card writes, and agents cannot validate their cards. `xcode-select --install` provides both.

## What it reads under your home directory

Three things, and nothing else:

- the Keychain item holding the Claude Code OAuth credentials;
- markdown files under the configured board path, and the git repository containing them;
- the session transcript files Claude Code writes.

## Where credentials go

The OAuth token read from the Keychain is sent to exactly one host, `api.anthropic.com`. It is never logged, never written to disk, and never passed to a browser.

## A banner is not confirmed delivery

`osascript`'s exit code is the only signal fleetdeck has, and a zero exit means the command ran — not that a banner appeared. macOS drops notifications silently when permission is denied or a Focus mode is on, and `osascript` still exits zero.

Nothing here checks on-screen delivery, because that would mean reading an undocumented private database. A banner that never appeared is therefore not an error fleetdeck can report. The panel's own counters do not depend on any of this, and are what to trust for whether something is waiting.

## Inline styles, for one library

The panel's Content-Security-Policy is `'self'` everywhere except `style-src`, which also carries `'unsafe-inline'`.

The vendored xterm.js builds `<style>` elements at runtime and fills them with the terminal's measured cell size and theme colours, and that version has no nonce option. Without the keyword the terminal draws in a proportional font with no colour.

`script-src` and `default-src` stay `'self'`, so what this allows is an injected appearance, not injected behaviour. See the comment on `contentSecurityPolicy` in `internal/server/static.go`.

## A frozen session and a slow one look the same

A session frozen inside a tool call — `ssh` asking about a host key nobody will see, a network call with no timeout, an MCP call that never returns — cannot say so, and the daemon goes on describing it as working. Nothing outside the session tells a step that will never finish from a step that is merely slow: not the daemon's flags, not the process, not the transcript.

What the panel can establish is how long the session has owed its next move and said nothing. Past sixteen minutes it stops repeating the daemon's "no question outstanding" and shows that it does not know whether anyone is waiting, naming the tool call only when the transcript shows one. Claude Code writes some calls to the transcript only once they return, so for those the panel can say that the session is not answering, but not what it is inside. It does not raise a banner of its own for this; the silence notification still does, after `notify.silence_after`.

## Pasting images into Codex

With the Codex terminal focused, press ⌘V or Ctrl+V to paste a clipboard image (PNG, JPEG or TIFF). Fleetdeck sends Ctrl+V to the local CLI, which reads the image itself. If the clipboard also offers plain text or a file URL, the terminal keeps its usual paste behavior. Copy the image itself for an image-only paste.

## External threads and transfers

The Codex sessions window reads the selected `CODEX_HOME` through App Server and falls back to local history when the socket is unavailable. Set `FLEETDECK_CODEX_HISTORY_HOME` to an absolute path to include a second profile’s saved local history for reading only. This leaves the launch profile unchanged. Local history excludes archived threads, subagents and tool output. With Codex CLI 0.175.0 two clients could still modify the same thread after `thread/resume`. Browsing provides no input or stop controls. Connecting for writes is blocked until exclusive ownership can be guaranteed.

The Antigravity terminal runs an isolated `agy --no-server` process. The first `--prompt-interactive` instruction refers to a private task file outside the checkout. Fleetdeck removes the file after 15 minutes or when the process exits, whichever comes first. Reading it may require permission. Resume uses only the saved conversation ID. Fleetdeck checks the conversation and model through a process-local [status line](https://antigravity.google/docs/cli/statusline/). If status goes stale, activity becomes unknown and automatic delivery and transfers are blocked. Do not open the conversation independently in a second client. Background Antigravity helpers use ACP.

Antigravity chat uses the [Agent Client Protocol](https://antigravity.google/docs/cli/acp/) in a separate process per conversation. Closing the card leaves an open question pending while the panel runs. Quitting the app ends the process. Resume and inspect history after a restart. Interrupted questions and their options remain in your private history. Reply with a new message. An interrupted approval cannot be answered retroactively. Explicitly ask for another attempt if necessary. Fleetdeck supports text fields and single choices. Unsupported forms are refused. Existing `agy` permissions still apply.

Change helper permissions and Antigravity and Junie settings in the window that started the panel. The panel checks the client connection with `/usr/sbin/lsof`. For Claude Code, Junie and Antigravity commands it also checks that the calling process belongs to the assigned session. If the check fails, the panel refuses the request. Codex uses native session tools.

Card transfers share the approved text with the chosen Claude Code, Codex, Junie or Antigravity session. Check it for secrets and omissions. Claude turns cannot be interrupted from the transfer form. Git projects require a verified checkout. When recovering a session in its original non-Git folder, confirm the directory separately. The panel checks the directory identity again before assignment. It cannot detect individual file changes there. A stand with `-stand-socket` may set `FLEETDECK_STAND_RECOVERY_DIR` to one absolute directory to resolve a missing top-level project with the same name.

Automatic recovery uses recent conversation excerpts and a bounded selection of Markdown notes linked from the card under the fleet’s documentation roots. Manual import reads up to the last 4 MiB and keeps up to 12 visible messages from JSONL or an excerpt from plain text. Review the text for private data. A manual confirmation of shutdown is your own check and cannot detect a writer on another machine.
