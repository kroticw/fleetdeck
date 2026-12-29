# Getting started

This page walks through installing fleetdeck, opening the panel, creating a first board card, and connecting it to a running Claude Code session. The last section, about the `session` field, describes the design as it exists today and is the part worth reading carefully.

## Installing the app from a release

Every release on the [releases page](https://github.com/kroticw/fleetdeck/releases) carries `fleetdeck-<version>-macos.dmg`: a disk image holding the fleetdeck app, one download for Apple silicon and Intel Macs, with the release's version in Finder's Get Info. It needs Claude Code on the same Mac, since the app starts sessions with `claude`, and git and python3 for the board — see "What the machine needs" under [First launch](#first-launch-choosing-the-workspace).

From v0.3.0 the app is signed with an Apple Developer ID certificate and notarized by Apple, and the disk image carries a signature and a ticket of its own. macOS opens both with a double click and says nothing: there is no warning to dismiss and nothing to allow in System Settings.

There are two steps:

1. Download the `.dmg` and double-click it. A window opens with the app on the left and a shortcut to Applications on the right.
2. Drag the app onto that shortcut.

Then open fleetdeck from Applications, and the app's setup wizard takes over — see [First launch](#first-launch-choosing-the-workspace).

The drag is not a formality, and the window is laid out to make it the obvious move. An app opened straight out of its download runs from a temporary copy macOS makes at a random path, and first-run setup would record that path in Claude Code's settings as the statusline command — a path that stops existing the moment the app quits.

The release also carries `fleetdeck-<version>-macos.zip`, holding the same app. That is what an installed fleetdeck downloads for itself when you press Update, and it is there for anyone who would rather unpack an archive — in which case dragging the app into Applications before opening it is yours to remember.

**Releases before v0.3.0 are not signed**, and macOS will not open one until you make an exception for it. If you have an older one, download the current release instead; that is quicker than the exception and leaves nothing behind in Privacy & Security. Should you want the older one anyway: open it from Applications, and when macOS says it could not verify the app is free of malware, press **Done** — not **Move to Trash**, which is the highlighted button. Then open System Settings, choose **Privacy & Security**, scroll to **Security**, and press the **Open Anyway** button on the line about fleetdeck. It appears only after the refusal and, according to [Apple](https://support.apple.com/guide/mac-help/mh40616/mac), stays for about an hour. The warning comes back with a button that opens the app; Apple's instructions say macOS then asks for your login password.

## Installing the binary

Build from source with `make build`, which puts two binaries in `bin/`:

- `fleetdeck` — the panel, and the `init` command described below;
- `fleetdeck-status` — the statusline reporter Claude Code runs for every session.

Keep the two together. `fleetdeck init` looks for `fleetdeck-status` in the directory it is run from and records that path in Claude Code's settings, so copying one binary somewhere without the other leaves `init` refusing to wire the statusline. `go install` works the same way as long as both packages are installed, since both land in the same `bin` directory:

```bash
go install github.com/kroticw/fleetdeck/cmd/fleetdeck@latest
go install github.com/kroticw/fleetdeck/cmd/fleetdeck-status@latest
```

`make window-app` builds the fleetdeck app, `bin/fleetdeck.app`: a native window around the panel, with the panel itself inside the bundle beside the window. The app starts the panel on its own — see [The app and the panel](#the-app-and-the-panel). Open it from Finder, or with `open bin/fleetdeck.app`.

A third way exists for the one case those two do not cover: something outside this repository that references a fixed path directly, rather than wherever a build happened to land — Claude Code's `statusLine.command` composed with another statusline tool, for one. `make install` builds both binaries fresh and writes them to `INSTALLDIR` (default `~/.local/bin`), replacing whatever already sits there under those two names and printing each binary's own sha256 so the replacement is verifiable rather than assumed.

## First launch: choosing the workspace

The first time the panel starts on a machine with no configuration file, the app shows a setup wizard instead of the board. The wizard asks for one folder, the workspace, and proposes `~/fleetdeck`. A Choose… button opens the system's folder chooser, and the workspace is made in a `fleetdeck` folder inside the chosen one. Before anything is written, the wizard says what will be written outside that folder. Create makes two directories in the workspace:

- `board` — an empty board made from the board template this repository carries (`plugin/templates/board`): a `cards` directory with no cards in it, `README.md`, `archive/AGENTS-ARCHIVE.md`, and the board's scripts in `scripts/` with their tests: the card validator, card creation with a number, lookup of a card by its number, and number backfill for older cards. It is a git repository of its own, on `master`, with no commit yet: a signed commit would ask for a passphrase, and the panel has nobody to ask.
- `docs` — an empty directory, which the Docs tab reads.

Outside the workspace it then does what `fleetdeck init` does (below): it writes the configuration file naming both directories, wires Claude Code's statusline, and lets Claude Code sessions write in the workspace. Every step's outcome is shown, and a refused step is shown with its reason. As soon as the configuration and the board exist, the page becomes the panel, the app does not restart it, and the page goes on to the orchestrator (below) with those outcomes still on screen. When the folder cannot be made, the page stays, and another folder can be chosen.

A panel that has a configuration file never shows this page. A board that already exists elsewhere, with its own git history, is not moved and not changed: the configuration goes on naming it.

A new board has no cards, and that is not an error: what makes a directory a board is its `cards` subdirectory. A `board.path` whose directory has no `cards` subdirectory is still reported as the wrong directory.

**What the machine needs.** The board's history needs `git`, and the validator that agents run needs `python3`. On a Mac without the Command Line Tools neither exists: `/usr/bin/git` and `/usr/bin/python3` are stubs that offer to install the tools. The board is made anyway. Without git, the panel writes a card field and says it could not commit it. Installing the Command Line Tools (`xcode-select --install`) provides both.

## Chat with an executor

Claude Code, Codex, Junie and Antigravity workers start in **Terminal** by default. Choose **Settings → Appearance → Executor session view → Native chat** to use chat. A new worker or a stopped session you resume uses the saved choice. A running session keeps its view when you close and reopen it from Sessions, a card or review. The orchestrator panel and external read-only sessions are unchanged.

Antigravity starts the first assignment in the selected interface. In the terminal use Ctrl+O (letter O) to expand an attachment. Use ⌘0 (zero) to reset the font. Check any trust or permission requests in the session. If delivery is unconfirmed, inspect the conversation before taking further action. Fleetdeck never repeats the initial assignment on resume.

Open a live worker from Sessions, a card or its review. Chat shows the conversation. Expand the task brief to read the original assignment. Select a reply to copy part of it, or use the copy button for the whole reply. Scroll up to pause following new text. The down arrow returns to the latest message. For a long Codex session, choose **Load earlier messages** at the top of the chat to read older turns.

Chat, cards and documents support italic and strikethrough text, block quotes, nested lists and basic syntax highlighting in fenced code. Switching to Terminal keeps the chat stream open. Text appears as the executor delivers it. Older Codex processes may only supply completed replies and reject images until the main application is updated and the session resumes on the new version.

When Codex reports an interrupted or failed turn, Fleetdeck saves the unfinished assistant message locally alongside the session state. It appears as **Interrupted** after reopening the conversation. Only text already received can be recovered. The saved fragment excludes attachments, tool output and reasoning. It is never sent as another prompt.

In Junie chats, the reply label shows the session’s current model, including on earlier replies. If the session has no model information, it says **Junie**.

In native chat, select an option or enter a supported free-form answer, then press **Reply**. Permissions have separate decisions. When Junie asks whether to trust a project, check the folder and choose **Do not trust** or **Trust for this session**. Fleetdeck sends no decision until you choose. For operations requiring a terminal, including Claude Code approvals, choose Terminal before starting the session. A failed or interrupted request is never retried automatically.

Select a tool row with a disclosure arrow to inspect its details. When available, the session supplies filtered arguments and results on demand. Fleetdeck keeps these details in memory, so they may become unavailable after a restart. Local command results such as `/mcp` and `/status` stay at their original position in the conversation until cleared or the panel exits.

Press Enter to send or Shift+Enter for a new line. During a reply, an empty composer shows **Stop**. With a draft, **Queue** appears and the arrow returns if the executor supports immediate follow-ups. Press Esc in the composer to dismiss suggestions first or interrupt a reply without losing the draft. Enter and the arrow send immediately when supported. Codex and Claude receive a follow-up during the current turn. Junie and Antigravity cancel that turn before submitting the new request. Use Option+Enter or **Queue** to wait until the reply finishes. In Antigravity, type `/` to filter the commands the current session advertises. Use the arrow keys and Enter to choose one, add arguments if needed, then press Enter to run it. Escape dismisses the menu. Selecting a model affects only this conversation. The label changes after Antigravity confirms the selection.

When the session supports images, use the paperclip or paste with ⌘V. You can send an image alone or with text. Attach up to four PNG or JPEG files, 6 MiB total and 16 megapixels per image. Clipboard TIFF images are converted to PNG. Remove an image with its × button. Fleetdeck keeps small previews in memory while the chat is open. Its journal stores only the image count. The agent receives the image. Check the conversation before retrying an uncertain delivery.

To continue a stopped session, type a message and press Enter or the send arrow. Fleetdeck resumes the same conversation before delivering the message. Typing alone leaves the session stopped. If startup fails, the draft and attachments stay in the composer. To open a terminal without sending a message, click **Resume** in the card chat header. These actions require a resumable session.

The input border highlights the focused chat. During a turn, the status line shows the current action and elapsed time. Tool groups and available summaries for that turn open automatically and collapse when it finishes. Click a group to inspect it again. Text appears as the executor supplies it. A complete reply sent in one update appears all at once.

Chat keeps an accepted message visible while the history catches up. Reconnecting replays recent updates without sending your message again. Expand a group of actions to inspect commands, file changes and results when available. Older Codex processes use a separate read-only connection for history. If a turn exceeds the size limit, the local journal can still show messages and action summaries.

After an update, the main window restarts older managed Codex runtimes when they are idle and have no pending questions or approvals. The conversation and card link stay intact. Stopped sessions use the new version on resume. While waiting for an upgrade, use plain text.

## Appointing the orchestrator

Enable Codex in [configuration](configuration.md) to use it alongside Claude Code. Set models separately for card workers and helpers. In the wizard choose a new Claude Code session, a new Codex session or a free session. Check the brief path and first message. The panel writes the brief, prepares the session without a task, pins it to the selected fleet and sends the message. Check the step results. If delivery is uncertain, inspect the target terminal first.

Use the switch button in the orchestrator column to replace the lead. Workers retain their cards. The panel waits for the current turn to finish by default. Answer Codex approvals and questions in the column. When Fleetdeck can identify an active Codex turn, a separate confirmation lets you interrupt it. Saved changes remain in place.

Review and edit the transfer text before confirming. Open recent replies to add excerpts. For Claude Code, join lines in the editor before confirming so the terminal can submit the message in one turn. History stays in the previous session. Review a new summary if the source changes. After a failure reopen the transfer and refresh its status. If delivery is uncertain, check the target terminal before continuing manually. The panel never automatically resends uncertain deliveries.

Open **Codex sessions** in the sessions header. **External** lists CLI and Desktop threads from the selected profile. When an additional history profile is connected, its threads carry a **Desktop / CLI** label. **Fleetdeck** lists threads that the panel manages, including past sessions. When there are no external threads the panel opens Fleetdeck first. The first matching session opens automatically. Search by name, directory or preview text. Earlier messages load one page at a time. Both tabs are [read only](limitations.md).

The Limits menu shows each Codex window independently. A dash means the account did not report that window. New Codex terminals advertise true color, even when the process that opened the panel inherited `NO_COLOR`.

## Running `fleetdeck init`

`fleetdeck init` does from a terminal what the setup wizard does. It prints one line per step, including the steps it refused and why:

- **The configuration file**, `~/.config/fleetdeck/config.yaml`, is written only when there is no file there, and only after the board it names exists: a configuration naming a board that could not be made would point the panel at nothing. An existing configuration is read and left exactly as it is, comments included — it is hand-written YAML, and rewriting it from a struct would drop every comment and every ordering its author chose. The output says `(kept)` when that happens.
- **The workspace**, on a machine with no configuration, is `--workspace <path>` or `~/fleetdeck`: the board and the docs described above, both recorded in the new configuration (`board.path` and `docs.paths`). `--board <path>` makes a board alone instead, with no docs; the two flags cannot be combined. With an existing configuration, the board it names is made from the template only when its directory is absent or empty. A directory that already holds files is left untouched.
- **The statusline** is wired by setting `statusLine` in `~/.claude/settings.json` — that one key, with every other setting left alone. Two things stop this step. A `statusLine` that already runs something else is refused unless you pass `--force`, since replacing a statusline you configured yourself is not this command's decision. A `fleetdeck-status` that is not next to the `fleetdeck` binary is refused outright: writing a path that does not work would break the status line of every Claude Code session on the machine.
- **The permissions**: the workspace — or the board alone, when there is no workspace — is added to `permissions.additionalDirectories` in `~/.claude/settings.json`. An agent keeps its card on the board, outside its own working directory, and without this entry every card write is a permission prompt. A directory that is already listed, or that lies inside a listed one, is left as it is; an entry may start with `~/`.

Earlier versions of `init` also wrote a launch agent that started the panel at login. The app starts the panel now, and an agent left in place would start a second one at every login. When `init` finds an agent an earlier `init` wrote, it says so and prints the two commands that remove it; it runs neither — see [The app and the panel](#the-app-and-the-panel).

A refused step does not stop the others, and the command exits non-zero when anything was skipped, naming what it found and what it would have written. Running `init` a second time changes no file: every step reports `(kept)`.

Two cases end in a refusal rather than an edit, both for the same reason — `init` does not rewrite a configuration file it did not create. A configuration that names no `board.path` is left for you to fill in; a `--board` or `--workspace` that puts the board somewhere other than the configured board is refused rather than silently ignored.

## Adding a second fleet

A fleet is a board, its documentation and its orchestrator. The first one is the workspace the first launch or `fleetdeck init` makes. Another one is added from the start page — **Start a fleet**, a name and a folder — or from a terminal:

```bash
fleetdeck init --fleet clining --workspace ~/clining-fleet
```

Both do the same thing: they make the workspace — a board and docs, as above — add the fleet to `fleets` in the configuration only once its board exists, and let Claude Code sessions write in the new folder. `--board <path>` makes a board alone instead. A name or a board another fleet already has is refused before anything is made; running the same command again keeps what the first run added.

A fleet made from the start page is served at once: the panel that made it adds it to what it runs, and the fleet is on the start page and in the header's menu, with how many of its sessions wait for an answer. Nothing already running is restarted. If the running panel cannot take the fleet — most often because the configuration was edited by hand and now disagrees with what the panel serves — the report says so in its `panel` step, and the fleet is not called made; restarting the panel reads the file again.

Every fleet but the first has **Delete fleet** beside it on the start page. After you confirm, the panel stops the sessions that belong to that fleet alone (a session another fleet's board also names keeps running), takes the fleet out of the configuration and the running panel, and removes its folder — the board and the documentation inside it — from the disk. Documentation configured outside that folder is left where it is, and the start page names it. The deletion is refused, and changes nothing, when the fleet is the first one, when its folder is your home directory or holds it, when another fleet uses a directory inside it, or when it has running sessions and the panel cannot stop them (a stand given no claude of its own).

A fleet added with `fleetdeck init --fleet` from a terminal is written by another process, and the running panel does not read the configuration again: it shows that fleet after it is restarted.

Appoint the new fleet's orchestrator from its own tab: the wizard opened from a fleet's orchestrator column writes that fleet's working order and pins that fleet's orchestrator. See [Several fleets](configuration.md#several-fleets) for what the fleets share and how a session comes to be in one.

## The start page

The application opens on the start page: the fleets, what waits in each, and the way to a new one. Choosing one opens the panel on it; the fleet you worked in last time is marked.

The board in the window is one fleet's. The fleet's name in the header opens a menu that switches fleets, goes back to the start page, and starts a new one; switching closes any terminal the window had open for the fleet being left and touches nothing in that fleet.

A machine with no configuration file at all has no panel yet, so it has no start page either: it opens the setup wizard instead — see [First launch](#first-launch-choosing-the-workspace).

## The app and the panel

The fleetdeck app starts the panel itself, and the panel lives exactly as long as the app. When the app opens, it looks at the panel's address. A panel that already answers there and was started from a terminal is shown as it is, and so is the panel of another fleetdeck window that is still open. If such a panel is not the app's own build, the window says so in a strip along the bottom of the page: the panel's build, the app's, and where the panel was started from; the build in the header is then marked as the panel's. A panel started from a terminal can be replaced with the app's own from there. A panel kept by the launch agent of an earlier `init` is not replaced — the agent would only start it again — and the strip shows the two commands that remove the agent (the same ones as below). A panel whose window is gone — one left behind by an older app that did not stop its panel, or by an app that ended some way its panel did not notice — is stopped, and the window says so while it starts its own. When nothing answers, the app starts the panel it carries, sends both of the panel's output streams to `~/Library/Logs/fleetdeck.log`, and opens it as soon as it answers.

While the app is open, a panel it started that stops is started again. One that stops within ten seconds of starting is not: a panel that dies at once dies at once again. The window then says the panel did not start, shows the last lines of its log, and has a button to start it again. The same page appears when the panel runs but does not answer at the address the app looks at within a third of a second — most often a `server.port` in the configuration other than 7777; the window's `--url` flag must then name the same port.

Closing the window with the red button only hides it: the app and its panel keep running, notifications keep coming, and clicking the app in the Dock brings the window back as it was. Quitting the app with Cmd+Q stops the panel with it, and so does the app ending any other way, a crash or `kill -9` included: the panel watches the app's process, notices at once that it has ended, and shuts down, which takes at most five seconds. Opening the app again starts a fresh panel. A panel started from a terminal does not belong to any app and runs until it is stopped. To stop it, stop the process that listens on its port:

```bash
kill $(lsof -t -iTCP:7777 -sTCP:LISTEN)
```

A panel that cannot take its port says what holds it: another fleetdeck panel, by its commit and the path of its binary; something that is not fleetdeck; or something that took the connection and did not answer within a second.

A launch agent written by an earlier `init` would start a second panel at every login, before the app does. Remove it with the two commands `init` prints:

```bash
launchctl bootout gui/$(id -u)/dev.fleetdeck.panel
rm ~/Library/LaunchAgents/dev.fleetdeck.panel.plist
```

`bootout` is the current spelling; `launchctl unload` still works but is listed under legacy subcommands in `man launchctl`.

## Updating the app

When a version newer than the installed one is out, an Update button appears in the app, with the version beside it, in a panel over the top of the orchestrator's terminal. While there is nothing to update to, there is no button at all: its appearing is the notice. The button is only ever in the app: a browser tab has nothing to run an update with.

The app finds out about a new version by itself while it is open. Every six hours it asks GitHub which release is newest — one small request, at most four a day however long the window stays open. It keeps the answer, so starting the app again neither asks again nor loses what was found. When GitHub cannot be reached, the app claims nothing: it shows no button if it did not already know of a newer version, and does not hide one it already knew of. It asks again a few minutes later, so once the network is back the button appears by itself. When GitHub answers but not with a version — it is overloaded, rate-limits the request, or the newest release has a tag the app cannot read — the app asks again less and less often, ten minutes after the first such answer and up to every six hours, until GitHub answers properly; **Check for Updates…** asks at once whatever the pause.

To find out sooner than that — a release came out an hour ago — choose **Check for Updates…** in the app menu (the bold **fleetdeck** menu, above Quit). The app asks GitHub at once, and the answer appears in the same panel over the top of the orchestrator's terminal: "Checking for updates…", then either the version found with its Update button, or that nothing newer is out, or why GitHub gave no answer. The last two go away by themselves after ten seconds. A check counts as the app's own question, so the next one by itself is six hours later. Choosing it again within a minute of the last question asks nothing new and shows that question's answer again.

What the button does depends on how the app got onto your Mac. An app built from a git checkout brings that checkout forward; an app installed from a release downloads the next release. A build that can do neither does not look for new versions and shows no button.

### An app built from a checkout

Pressing the button brings the checkout forward and hands over to the new build:

1. The checkout is fetched and fast-forwarded to its remote's `master`. A checkout on another branch, with uncommitted edits to tracked files, or with commits of its own is left exactly as it is, and the button says why.
2. The new app is built into `.fleetdeck-update/` beside the installed `fleetdeck.app` — never over it.
3. The new version's window opens, stops the running panel, starts its own from the new build, and checks that the panel answers with the build it expects. Only then does it put the new `fleetdeck.app` in place of the old one, in one step: there is no moment with nothing at that path. It starts its panel again from there, and the old window closes.

A step that takes longer than two seconds shows how long it has taken. A second press while an update runs does nothing, and a second window or a terminal cannot start another update of the same checkout alongside it. If you have typed a message and not sent it, the first press asks whether to update anyway: the page reloads into the new version at the end.

If the new version's panel does not start, or answers with another build, nothing is replaced: the installed app stays, its panel is started again, and the button says what went wrong. The version an update replaces stays in `.fleetdeck-update/` until the next update.

### An app installed from a release

Pressing the button downloads the newest release and installs it over this one:

1. GitHub's releases page is asked which release is newest. If it is the one you are running, or an older one, nothing is downloaded and the button says so.
2. The archive is downloaded beside the installed `fleetdeck.app` — never over it.
3. **It is checked before anything moves.** The app that came down must be whole, signed with an Apple Developer ID, signed by the same Apple team as the app you are running, and notarized by Apple. An app that fails any of those is deleted and not installed, and the button says which check it failed.
4. From there it is the same handover as above: the new version's window opens, takes the panel over, proves its panel answers, and only then puts itself in place of the old app.

The check in step 3 is the point of doing this inside the app at all. Without it, a program that downloads an archive and puts it over the running app is a way to hand you anything at all.

There are three things the button cannot do, and it says so rather than trying:

- **An app you built yourself** with `make window-app`, without a checkout written into it, is signed by nobody. There is no release that corresponds to it, so there is nothing to update it to — build it again from your checkout.
- **An app built from a checkout without its commit written in** — `go build -buildvcs=false`, or a copy of the sources outside git — cannot tell a newer commit from its own, so updating could take it backwards. Build it again with `make window-app` from your clone.
- **A binary run outside an app bundle** — `go run`, or the executable on its own — has no app to replace.

## Opening the panel

The panel listens on `http://127.0.0.1:7777` — the loopback interface only, on the port `server.port` sets (see [`configuration.md`](configuration.md)). Open the fleetdeck app to have it started for you, or run `fleetdeck` in a terminal.

The panel serves the fleetdeck app and nothing else. Since browser mode was removed, there is no board to open in a browser: `GET /` answers with one line of plain text saying so, and any other path that is not an API route is a 404. If you kept a bookmark to the panel's address, use the app instead.

The routes the app uses are callable directly too — `GET /api/snapshot` for the state of the whole fleet, `GET /ws` for a live stream of it, `GET /api/sessions/{id}/pty` for a live two-way terminal on one session (a WebSocket whose geometry is given as `?cols=&rows=`), `GET /api/docs` and `GET /api/docs/content` for the directories `docs.paths` names, and the routes that resume a session and move a card. A page on another site may not call them: a request carrying an `Origin` that is not the panel's own loopback address is refused with 403, and a request body that is not `application/json` with 415. The terminal socket carries no request body, so it has a check of its own in place of the second one: its first message must be the panel's terminal token, which `GET /api/terminal-token` hands out with no CORS headers, so no page on any other origin can read it. The token is new with every start of the panel, and the app reads it again for every terminal it opens.

In Claude Code, copy an image, focus the live terminal and press Ctrl+V. Claude Code reads the clipboard and inserts `[Image #N]` into the prompt. In Codex, use ⌘V or Ctrl+V with an [image-only clipboard](limitations.md#pasting-images-into-codex). Both shortcuts work in the card, session sheet and orchestrator.

Answer Codex questions directly in the terminal. If a request only appears in Fleetdeck, click **Codex requests** (the speech bubble with a question mark) in the terminal header. The answers open above the terminal. Click the same button to collapse them.

The orchestrator column shows the whole conversation with the pinned session: its answers, and what you wrote to it. A message typed while the session was thinking takes its place in the thread at the moment you pressed Enter, not the moment the session got round to reading it. Your own lines are signed "operator" and marked with a bar down the side; a message that arrived from another session is signed with the sender's name and the time; everything else is the session speaking.

In the fleetdeck app on macOS 26 the board fills the window, and the orchestrator and sessions columns are glass panels over it; the tabs, the new card button, the theme and the limits sit in glass capsules between them. A card, a session or a document opens as a sheet over the board. A panel is made wider or narrower by dragging its inner edge, where the pointer turns into the resize cursor; it stays between 220 points and 60% of the window. In a narrow window the limits become one capsule of text and then the theme becomes an icon, the panels narrow on screen but not below 220 points while keeping the width you set, and the window does not get narrower than room for all of this. The fold button folds the panel itself. The app remembers both the width and the fold across launches.

Drag the right edge of any expanded board column to resize it. Each stage keeps its own width across launches. Folding and reopening the done column restores its width.

The expanded `done` column shows the last 15 cards moved there. Click **Older** to show the rest and click again to hide them. Each group lists the highest card number first. Searching temporarily reveals matches even in a folded column. Clearing the search restores the previous view.

Fleetdeck uses the board's Git history at launch and tracks moves as they happen while the panel is running. Cards completed in one commit share a rank, with higher numbers first. If fewer than 15 transitions are known, the highest numbered remaining cards fill the available places.

The type in a live terminal — the orchestrator column's and the session panel's — is resized from the keyboard while the terminal has the focus: Cmd+= (or Cmd+Shift+=) makes it bigger, Cmd+- smaller, Cmd+0 brings back the 12 px it starts at. It goes from 9 to 24 px, and each of the two places remembers its own size across launches. A bigger type in the same pane leaves fewer columns, and the columns are the session's own: every change reshapes the session for everyone attached to it, a `claude attach` in Terminal.app included, just as dragging the column's edge does. So the new size is shown over the terminal for a moment — the type's and the session's, as in "14 px · session 69 × 25" — and at either end of the range the same note says that it is the limit.

The same three steps are buttons too: A−, the current size, and A+. In the orchestrator column they sit in the strip at its top, beside the fold button; in the session panel, in its header beside the session's name. The size between them is the button that brings back 12 px. Each does exactly what its key does, and the button that cannot do anything at the current size is greyed out: A− at 9 px, A+ at 24 px, the size at 12 px. Pressing one leaves the keyboard focus in the terminal. When the session panel is too narrow to hold them beside the session's name and the close button, its header leaves them out; the keys still work there.

A session in the list is two lines: its name with its card and cost, then its state with how full its context is. Double-click a session's name to rename it, as in Finder, or press Enter while the name has the focus; Enter or clicking elsewhere saves, Esc gives up, and an empty name goes back to the session's own. A single click on the name opens the session, a moment later. A name too long for its line scrolls to its end and back while the pointer is on it, unless the system is set to reduce motion; so do repository and domain names. Drag a session, a repository's head inside a domain, or a domain's or a repository's head in the list to put it elsewhere among its own kind; a line shows where it will land. The app keeps the order, and anything never dragged follows in the list's own order. A stopped session is resumed by the round play button at its row's end.

The running sessions in the session list are grouped by the repository each works in, named as a path from your home directory, such as `vpn/ksh-client`. A session's repository is its card's `repo` field when the card has one and that directory exists; otherwise it is the git repository around the worktree the session entered, or around the directory it started in. A worktree counts as the repository it was made from, so a session in `<repo>/.claude/worktrees/<name>` is listed with `<repo>`. Sessions in no repository, such as one started in the home directory, come last, under "No repository"; the other groups are in alphabetical order, which does not change when a session starts waiting. Pressing a group's head folds it, and a folded group still shows how many of its sessions are waiting. The app remembers folded groups. Stopped sessions sit in their repository's group, below its running ones, under a head of their own that folds them alone and leaves the running ones in view; folding the group puts them away too, and the group's head counts them apart from the running ones. The folded column puts a divider between repositories.

Repositories of one subject can be put together in a domain. The “New domain” button with a folder and plus sign stays in the header even when there are no sessions. Click it, choose the domain's folder (optional), name the domain — by default after the folder — and tick which of the git repositories found in the folder belong to it; the ones you work in most come first, and one already in another domain is not ticked. A domain made with no repositories goes straight on to adding them. Domains are listed first in the session list, by name, each with its sessions together: those working in the domain's own folder (for example a card whose `repo` is `freshman` when the domain's folder is `freshman`) at the top, then one small head per repository. A domain with nothing running stays in the list. The + on a domain's head opens its repositories: remove one, add one from the domain's folder, from recent work or from any folder, rename the domain or delete it. Both windows open in the middle of the window, over the board. A repository is in one domain at a time, so adding it to another moves it. Nothing joins a domain by itself: a repository cloned into its folder later is added by hand. Domains are kept in `domains.json` beside the configuration file.

The session list opens the view selected when the worker started or resumed. In a Claude Code terminal, press Ctrl+O to toggle the detailed transcript. The card history above the session includes finished and archived cards, oldest first. Select a card still on the board to open it. Archived cards have a dashed outline and cannot be opened.

Next to the name in the header is the version of the running panel. An app from a release shows its release, such as `v0.2.0`. A build from a checkout shows `dev` and the commit it was built from, so it never passes for a release. An asterisk means the build came from a tree with changes not yet committed. Hover over it for the version, the full commit, when that commit was made, when the binary was built, and the path of the binary — which is how to tell which of several installs is the one answering on the port.

The app stays open while the panel under it is rebuilt and restarted: it reconnects to the new panel by itself, within a few seconds of the panel answering again.

The window's View menu has Reload, on Cmd+R, for reloading the board by hand.

To check that it is up:

```bash
curl http://127.0.0.1:7777/api/snapshot
```

## Creating a first card

The panel starts a card: the **+** button in the head of the board's new column takes a title, a zone and, optionally, the repository the card's worker will work in (`repo`, a folder from the home directory, which the open card can change later; left empty, the worker works in the home directory itself, and a repo that names no folder there is refused with what was typed kept), and writes a card in stage `new` at progress `0`, named from the title — a Russian title gets a file name in latin letters — and records it in the board's git history. That is all it writes; the rest of the card is written by whoever takes the task on. An existing card is never overwritten: a second card with the same title on the same day gets a `-2` file. When the card reaches the board but its commit does not happen, the panel says so and does not offer to create it again.

The form opens as a window in the middle of the board. It also takes a description, written under the card's task heading, and attachments: screenshots pasted into the form, files dropped on it or chosen with **Attach…**. Attachments are saved in the board's `attachments/<card number>/` directory and listed in the card, where images are shown as pictures. The repository field suggests the repositories already named on the board, and on macOS **Choose…** picks the folder in the Finder. A worker started for the card is named after the card's number and title.

A card is moved between the board's columns by dragging it. The write names the stage the card was drawn in and is refused when the card has moved on since, so a hand does not put back a stage the card's own agent has just changed. A card whose session is alive is moved only after the panel asks, since the agent goes on writing the card it thinks it keeps. A card with no session dropped into `active` is offered one: the panel starts a session with no prompt in the repository the card's `repo` field names, with the [worker settings](configuration.md#worker-sessions), writes its short id into the card, sets the stage to `active`, and only then sends it one line naming the card. Dropped into `review`, `blocked` or `done` without a session, it is refused in the board's own words. When you move a card that has a session, by dragging it or in the open card, the panel tells that session its stage was changed by hand. Moving it to `done` accepts it: after asking, the panel drops the session's pin, records its last answer in the board's archive and stops it ([what happens around a stage write](board-convention.md#what-happens-around-a-stage-write)).

A card does not need the panel either: it is a markdown file with YAML frontmatter, following the convention described in [`board-convention.md`](board-convention.md). Copy the template card, fill in the frontmatter, and describe the task in the body.

## Linking a card to a session

For Antigravity, sign in with `agy`, check `agy models` and verify that `agy acp --help` works. Enable Antigravity manually under Settings → Executors. Pick a model for new workers and optionally a separate helper model. Grant helper access separately on each card. Antigravity cannot coordinate a fleet.

Open the session from the card or session list. The chat shows messages, tool activity and errors. Use the requests panel to answer questions and approve individual actions. Interrupt cancels a turn. Stop ends the worker process. Resume loads the same conversation without sending the assignment again.

For Junie Lite, install Junie CLI and sign in with a JetBrains account. Check that `junie list-models` offers `junie-lite`. In Settings → Executors choose Card workers or Helpers. Both Junie roles default to Lite independently. Switching to a different model in Settings requires confirmation. Fleetdeck refuses to launch an unavailable model and preserves the selected model and effort on resume. Open the terminal to answer project trust, permission and task questions. If delivery is uncertain, check the terminal before resending. Closing the panel stops its Junie processes. Resume uses the session ID reported by the CLI. Fleetdeck stores the prompt and answer journal in the private `junie` directory beside its configuration. Set the card’s `worktree` for local review. Existing boards need a validator that accepts `executor: junie` and `junie:` session keys.

Choose Claude Code, Codex, Junie Lite or Antigravity from the Executor menu between Progress and Repository. Changing an unassigned `new` card updates only `executor` without starting a session. For an `active`, `review` or `blocked` card with a linked `session`, choosing another executor opens a transfer preview. Check the recipient, worktree, log and open comments. Complete the decisions, constraints and next step. Confirmation sends exactly the reviewed text. A `done` card keeps its history.

For a previous session that is stopped, missing or unreachable, review the draft from the task, log, linked documents and recent conversation. **Add transcript** imports an excerpt from a local JSONL, TXT or Markdown file into the editor. Only the text you review and confirm is sent. If the panel cannot verify the old session’s status, check that it and its background tasks have stopped before ticking the confirmation. For a Git project, the panel verifies the checkout. For recovery in the original folder outside Git, confirm the full path separately. The new worker can modify files there. If the folder is missing or another worker uses it, check the card and the previous session before trying again.

If the author’s session is unavailable, “Write to the orchestrator” closes the card and expands the orchestrator column. If the pinned session has stopped, click “Bring it back” to resume it. Type in the terminal. The button itself sends nothing.

## Working with helpers

In **Settings → Executors → Helpers**, choose the default helpers. The initial list is empty. The panel copies your selection when creating a new card. Existing permissions stay unchanged. Use the helper buttons on each card to change its list. Claude Code and Codex helpers inherit the corresponding worker model and effort until overridden. Permissions are independent. Claude Code starts sandboxed, Codex asks before writing outside the workspace and Junie uses its own permission prompts. Calling another provider uses that provider’s own account and limits. Removing permission prevents new calls and leaves existing work untouched.

Under **Helpers → Junie → Project trust**, the default grants trust only for a fresh empty directory created for this helper. Junie still checks Git projects and resumed sessions. **All helper folders** also loads repository-provided configuration, hooks and tools. Use it only for trusted repositories. Fleetdeck uses `--trust-project` for one process, leaves the worker’s trust decisions alone and does not change command approvals.

The assigned session owns the card, checks each result and integrates selected changes. In a Git project each helper gets a separate branch and worktree at the owner’s current commit. For home or a directory outside Git each helper gets a separate empty folder. The panel copies no source files into it. Commit any changes a helper needs before calling it. Helpers can request the current task, log and linked document paths. A worktree isolates checkouts while sharing the repository and the local user’s permissions.

Each row shows the subtask and its outcome. Select **Details** for the full text. If a launch failed before a session was created, fix the cause and use **Retry**. Use **Terminal** to open a running session even after an error, or resume a stopped session with its history. The folder opens the worktree. **Stop** ends that helper without removing its changes or stopping other participants. The panel keeps permissions and results in `participants/participants.json` beside the configuration. Worktrees remain under `participants/trees`. Inspect a session marked **Check session** before retrying.

Open **Terminal** on a helper and use **Back to card**, the close button, Escape or the dimmed background to return to the card without stopping the session. Closing a helper opened from the session list returns to the board. If Junie switches sessions during startup, check the terminal for the task. **Send task** resubmits the original message to the same running process only after you click. Fleetdeck never resends automatically.

New managed Codex workers use `team_delegate` and `team_result`. Their helpers only receive `team_context`. Claude Code, Junie and Antigravity use the `fleetdeck team` command supplied with the dispatch message. It waits for the response and prints the job identifier for reconnecting with `wait`. A sandbox may require confirmation for a local panel connection. Helpers should begin their final answer with `FLEETDECK_RESULT` or `FLEETDECK_FAILED` and a space. If the session is idle with no reported result, ask it to return the answer in that format. An existing session may need a new dispatch to acquire new tools.

## Reviewing a session's branch

A card with a session has a review button in its head, an icon whose tooltip says **review**. It opens the diff of the branch the session works on, beside the session itself, so you can read the code and talk to the agent at once. Leave a comment on any line of the diff; comments stay drafts until you press **send to the session**. Sending freezes the round at the branch's current commit and tells the session, in one line, where the comments are and where to answer. The agent answers each comment in the board's `reviews/T-NNN/replies.md`, and the answers appear under the comments. A round that did not reach the session can be sent again from the review.

A cross-review stays in **Review** until you press **Forward to lead** on a round. The lead receives the verdict, summary and inline findings for that round with instructions to wait for separate authorization before editing files or committing. This message can start an agent turn. It does not change the agent’s permissions. **Forward again** sends another copy, including for older rounds that Fleetdeck may have forwarded automatically.

The diff is read in the working tree the card's `worktree` field names, which the agent writes when it enters one; without it, in the matching Codex runtime directory or the directory recorded by Claude Code, Junie or Antigravity. You can attach comments to committed lines in the diff. Fleetdeck lists uncommitted changes separately. A Codex cross-reviewer can inspect those changes and report findings outside the displayed lines. **card** and Escape go back to the card, and the code size has its own A−/A+. The comments live under the board's `reviews/` directory, kept out of git. [Local review](../engineering/local-review.md) has the details.

## Why `session` is the only connecting field

fleetdeck's design keeps three sources of truth, and it never merges them and never lets one stand in for another:

- The daemon's control socket knows a session's life: whether it is running, waiting, or gone, and what its screen currently shows.
- The session transcript knows what a session did: its steps, its questions, its answers so far.
- The board files, kept in git, know what a task means: its stage, its progress, its log, and how it links to other work.

Exactly one field ties these together: `session`, written on a board card. Nothing else crosses between the three sources. In particular, a session's state is never copied into the card. It lives in the daemon and is read from there, every time it is needed, rather than written into the card once and left to go stale.

This matters because the moment session state gets copied into a card as a second record, the fleet has two answers to the same question — one live, in the daemon, and one frozen, on the card — and those two answers start to disagree the instant the session's real state changes. The card would then need a mechanism to keep itself in sync with the daemon, which is exactly the kind of second source of truth this design avoids by keeping the connection to a single field. A card is not a place to store what a session is doing. It is a place to store what a session is for, and the one field that says which session that is.
