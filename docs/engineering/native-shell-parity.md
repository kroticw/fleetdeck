# Native shell: parity checklist for the window

**Phase 5d (2026-12-09): browser mode is gone.** The panel serves no pages any more: `web/` (the board, the start and setup pages, their modules, styles and node tests), `internal/server/static.go` and the web hash in `internal/buildinfo` were removed, and `GET /` answers one line of plain text. Every fact below about a browser tab, a page, `web/js/*`, xterm.js or the node tests is history, kept for the reasoning; the files it names are in git history.

**Phase 5c (2026-12-09): the window has no web view.** Every item below about the board's web view, its navigation delegate, the page-load watch (`navscreen.go`), the injected scripts (topband, page load), the board's bindings and the web content process is history: the board, the start screen, the wizard and the window's own screens are native, and the window does not link WebKit. What replaced each: the window asks the panel's API for what it shows (`boardopen.go`: board, start screen, wizard), an unanswered ask is retried three times 250 ms apart and then shown natively (`screen` in `owner.go`); the side panels' `panel` word is a ready flag (`controller.ready`); the drag band is the native board's word while the frame is up and the title bar's while a screen of the window's own is up; ⌘R with the frame down asks the panel again for the start screen or the wizard; the window's wall is `WallView`.

This page lists what `cmd/fleetdeck-window` guarantees today, so that moving its AppKit layer to Swift loses nothing silently. It was collected on 2026-12-03 from [window-and-panel.md](window-and-panel.md), [live-terminal.md](live-terminal.md) §7, [dev-app.md](dev-app.md), [release-app.md](release-app.md), the window's test names and its bridge code. It was not verified by running anything: each line is a claim to check, not a measurement.

Tags: **[Go]** — the logic is pure Go without cgo and can stay where it is; **[platform]** — AppKit or WebKit behaviour the Swift layer has to reproduce. Sources are doc sections or test names.

## 1. Panel ownership and lifecycle

- Start the panel as the window's own direct child, never through a shell: `--owner-pid <window pid>`, `--port <port of the URL>`, `--stand-socket <p>` on a stand, `--config <copy>` for a dev app (`panelArgs` in owner.go; `TestAStartedPanelIsTheStartersOwnChild`). [Go]
- The panel binary is `Contents/MacOS/fleetdeck`, beside the window binary (`TestThePanelIsLookedForBesideTheWindow`).
- The default URL is `http://127.0.0.1:7777/`; a URL with no port is refused (`TestAURLWithNoPortIsRefused`, `TestThePortOfTheWindowsURLReachesItsPanel`).
- The panel lives exactly as long as the window process: it watches the owner PID and exits within 5 s; quit, SIGTERM and SIGKILL all take it down. It refuses to start unless `getppid()` is `--owner-pid`.
- Keeper (`internal/supervisor`): poll every 2 s; a started panel has 3 s to answer; a panel dying within 10 s of its start is not restarted and the failure screen with the log tail, the log's path and a start-again button is shown; a wait over 2 s shows the elapsed time on the starting screen. The window's own screens are native (`panelstate_darwin.h`, `PanelState.swift`), in English or Russian by `ui.language` in the operator's config, the system's language when it names none or cannot be read. [Go]
- A panel already answering at the URL: owner window gone — stop it and start our own; another window still open, started from a terminal, or not a fleetdeck panel — use it as is and never stop it.
- Never find a process to stop by name: ask `lsof -nP -t -iTCP:<port> -sTCP:LISTEN` at that moment.
- A panel of another build is used as is and named by a notice (§10). The commit decides (`vcs.revision`, `vcs.modified`); with no commit, release versions (`TestWhichBuildsAreTheSame`).
- The old launch agent `~/Library/LaunchAgents/dev.fleetdeck.panel.plist` is never removed by the window; it is read with `/usr/bin/plutil` and the removal commands are shown.
- Window logs carry microseconds; start steps are timed from the process start (`TestAStartStepIsSaidWithTheTimeSinceTheProcessStarted`).

## 2. Update, handover, staging

- A tree build updates from its checkout; a release build from the releases page, only when Developer-ID signed by the same team and notarized (`updateWay` in way.go). Otherwise the Update button never appears and the refusal goes to the page. [Go]
- Update sequence (`internal/supervisor/update.go`): take the flock; ask the source; stage into `.fleetdeck-update/`; pause the old keeper; start the new window with `--handover <file> --canonical <bundle> --handover-timeout <deadline>`; the new window reports `alive`, stops the old panel, starts its own from the staged bundle, verifies its build, reports `panel`; swap bundles with `renamex_np(RENAME_SWAP)`; LaunchServices forgets the staged path and registers the canonical one, `swapped`; restart the panel from the canonical path, `done`; the old window quits; the new one opens the panel's page only now and retires the swapped-out bundle once the lock is free. [Go]
- The handover file is one line per step; a line without a trailing newline is not read.
- Both panel starts of an update are load-bearing and each logs its `from <binary path>` line; never merge them.
- The old window's deadline is 2436 ms (3 × 812 ms measured), counted from the new process's kernel start time (`TestTheHandoverDeadlineCountsFromThisProcesssStart`). [Go]
- The takeover starts in the first moments of `main`, before any UI; what it means for the window waits behind a gate that opens only once the web view exists (`TestMainOpensTheWindowGateOnlyAfterTheWebViewIsMade`). Failure before the window exists exits with 1 and shows no window; after, it closes the window.
- The new window does not request the panel's page until `done`; a reload during a handover asks for nothing.
- Re-register the installed bundle with LaunchServices after the takeover: creating the web view recreates its registration.
- A window started from inside `.fleetdeck-update/` without `--handover` has LaunchServices forget its bundle, opens the installed app by path and quits before making a window or a panel; with no installed app beside it, it shows both paths and starts no panel (staged.go). [Go]
- Leftover bundle: only the installed app's start removes it (`supervisor.RetireLeftover`), unless an update holds the lock or a process still runs from it; a dev app never does.
- Update watcher (watch.go): look every 10 min, not when the mark is fresh; back off from a refusing page; "Check for Updates…" asks now, at most once a minute; the mark file is `~/.config/fleetdeck/last-update-check` (never written by a dev app); progress goes to the page as `window.fleetdeckUpdateProgress(<json>)`. [Go]
- The Update binding is guarded by a compare-and-swap behind the page's own guard and the flock. On `done` the window terminates.

## 3. Window, close, quit

- Title `fleetdeck`, or `fleetdeck dev` for a dev app (also the app menu and Quit item). Default size 1440×900.
- The red button only hides the window (`windowShouldClose:` returns NO, `orderOut:`); process, panel and web views keep running (`TestInstallCloseToHideRefusesTheCloseAndHidesTheWindow`). [platform]
- A Dock click or reopen with no visible window brings back the same window (`TestInstallCloseToHideAppDelegateBringsTheWindowBack`). [platform]
- Quit or SIGTERM ends the process after the keeper stops; nothing may be dispatched onto a destroyed window.
- Info.plist: `CFBundleIdentifier` `dev.fleetdeck.window`, `NSHighResolutionCapable`, no `LSUIElement`; empty entitlements. `BUNDLE_ID` gives `dev.fleetdeck.stand` and `dev.fleetdeck.dev`; the release gate refuses other ids for a signed app. `LSMinimumSystemVersion` moves to 26.0 by the operator's decision of 2026-12-03.
- Every goroutine starts with a panic guard; a panic is logged to `~/Library/Logs/fleetdeck-window-panic.log` (dev: `fleetdeck-dev-window-panic.log`), capped at 1 MiB, and ends the process (`TestEveryWindowGoroutineStartsWithAPanicGuard`).

## 4. Glass frame and geometry

Geometry is pure Go (geometry.go, controller.go) [Go]. Points, origin top-left:

| Name | Value |
| --- | --- |
| `panelMargin` | 10 |
| `capsuleTop` | 10 |
| `capsuleHeight` | 32 |
| `topBarHeight` | 52 |
| `capsuleGapLeft` | 10 |
| `capsuleGapRight` | 12 |
| `boardInsetTop` | 52 |
| `boardGapLeft` | 18 |
| `foldedWidth` | 48 |
| `minPanelWidth` | 220 |
| `maxPanelShare` | 0.6 |
| `minCenterWidth` | 360 |

- Default widths: orchestrator 368, sessions 348. Panels sit under the bar with height `max(0, h − 62)`; orchestrator at X 10, sessions at `width − 10 − sw`.
- Too narrow a window narrows the panels on screen only, in proportion to their width above 220; saved widths and folded panels are untouched (`TestPanelsNarrowToGiveTheBoardItsMinimum`).
- Minimum frame width is `max(840, capsule row minimum + margins)` (about 908 with Russian labels), no wider than the screen's visible frame.
- Board insets (top 52, left = orchestrator's right edge + 18, right 0, contentRight = `width − sessions.X`) are computed when carried out, never when decided (`TestTheBoardsInsetsAreThoseOfTheFrameAsItIsNow`); a stale layout is laid out again.
- An 8 pt resize strip over each unfolded panel's inner edge; widths from 220 to 60 % of the window and no more than the room beside the other panel; the frame follows the pointer, the board hears its insets and widths are saved on release; a press on an inactive window drags at once.
- Persistence in NSUserDefaults: `glassOrchestratorWidth`, `glassSessionsWidth`, `glassOrchestratorFolded`, `glassSessionsFolded`; ≤ 0 or missing means the default; suites `dev.fleetdeck.stand.widths` and `dev.fleetdeck.dev.widths`; a stand with `FLEETDECK_STAND_FOLD` neither reads nor stores.
- Material [platform]: `NSGlassEffectView`, style Regular, corner radius 18, never Clear. Reduce Transparency or Increase Contrast, or the page's `opaque` setting, gives an opaque 18 pt view and follows the accessibility notification live (`TestThePagesOpaqueSettingRebuildsTheFrameAsReducedTransparencyDoes`). With macOS 26 as the minimum the vibrancy fallback goes away.
- View order, bottom to top: board web view, native board layer, scrim, sheet, the window's own state screen (while one is up), drag band, two panel materials, two content views (own frame, 18 pt rounded, not the glass's `contentView`, which swallows clicks), capsule row, two resize strips, the notice strip about a panel of another build (while one is up). Only the capsule row is a glass container. Frame views pass clicks through where no subview is hit (`TestAClickBetweenTheCapsulesReachesTheBoard`). [platform]
- Window: full-size content view, transparent hidden title bar, an empty unified `NSToolbar` that centres the traffic lights on the bar's line (`TestTheWindowsButtonsSitOnTheBarsLine`); restore the frame after the style change; toolbar hidden in full screen. [platform]
- Full screen adds auto-hiding menu bar and toolbar; the capsule row starts at the margin, there is no drag band, and the orchestrator surface gets `{type:"fullscreen",on}`.
- The page's theme (`light`, `dark`, `""` for system) sets `NSApp.appearance`; capsules redraw in it; the system appearance is logged only while the app has none of its own.

## 5. Top band and capsules

- The drag band is as tall as the page reports through `fleetdeckTopBand`, clamped to 0…52; a press drags the window; a double click follows `AppleActionOnDoubleClick`, then `AppleMiniaturizeOnDoubleClick`, then zoom; none in full screen. It must never take a click meant for the page (`TestTheBandIsOnlyAsTallAsThePageSays`). [platform]
- `js/topband.js` from the embedded web assets is injected into every page the board shows, with `export ` stripped.
- Capsule row [platform], model from capsulemodel.go [Go]: height 32, radius 16, centred on the buttons' line; model `version` must be 1; tabs and fleets menu (up to 32 fleets, then "all" and "add"), new-card button, theme (three segments), limits (up to 8, 4 counters), update capsule only when there is one.
- The limits menu is the capsule's own system menu, opened under it; a model with no menu opens nothing (the board page's popover, once its fallback, is not loaded in the window).
- The widest form that fits wins: full limits, then one limits capsule coloured as the worst (hot, warm, cool, stale, off), then theme as an icon; counters hide first, tabs and new-card stay whole, limits never hide.
- The row is re-placed on every width change, including resizes with no redraw, and a redraw replaces capsules rather than adding them.

## 6. Side surfaces

- The window does not load the board's page. An address that is a fleet's board (`/?fleet=<name>` on the panel's origin), asked for by the screen, a fleet switch or a link on the start page, is asked of the panel's `GET /api/snapshot?fleet=<name>` instead; the frame comes up when the answer names the fleet, and the board's web view shows the window's own wall under it. The start address (`/` naming no fleet, `#new` for the form) is asked of `GET /api/snapshot` the same way, and a panel that is set up has its start screen drawn natively over the wall (`StartScreen.swift`, `startscreen_darwin.go`): the fleets with running sessions and waiting questions, the last one marked, a new fleet with a home-limited folder chooser and the steps, deleting with a dialog; a row pressed is a fleet switch. Any other answer loads the address as a page (the wizard on a panel being set up, which answers 503); no answer is a failed load. A page of the window's own, the start screen or the wizard takes the frame down (boardopen.go, controller.go). A page of the window's own is drawn natively over the board's web view, which keeps what it had; it goes when the board's web view commits a document of the panel's, or the frame comes up. [Go]
- Both side panels are native (`NativeOrchestrator.swift`, `NativeSessions.swift`) and load no page; the web columns remain only for a browser tab. Their terminals are SwiftTerm (`LiveTerminal.swift`); xterm.js runs only in a browser tab. A panel posts its calls through `fleetdeckSurfaceMessage`.
- Surfaces are named `<kind>@<generation>`; a word from another generation is ignored; calls are accepted only from the main frame of the panel's own origin.
- Nothing is sent to a surface before its page says `panel`; then theme, glass and folded, in that order.
- Teardown: a panel is destroyed by the window, never inside a call of its own (`TestTheNativeSessionsPanelLeavesNothingBehind`).
- Navigation from the orchestrator panel (`fleetdeckNavigate`): same page — allow; same origin, other page — open in the board; http(s) elsewhere — system browser; other schemes — nowhere (navigation.go). [Go]
- `fleetdeckOpen` of a card, doc, domain or session opens it in the board and focuses the board; `orchestrator` focuses the orchestrator panel and sends `focusTerminal`.
- Fleet switch (`fleetdeckSwitchFleet`, capsule `fleet:<name>`, `fleets`, `newFleet`) drops the frame and navigates the board; `fleets` and `newFleet` open the native start screen.
- `fleetdeckPanel({side,folded})` saves widths, relays geometry and insets and tells that surface `folded`.
- Reload (⌘R, `fleetdeckReload`) with the frame up re-reads the panel in every native surface, the side panels' tries reset; with it down it asks for the page in the board's web view again.
- The board's page no longer checks the build in the window: the native surfaces are the window's build. The notice about a panel of another build is a native strip across the window's bottom, over whatever is up: the start screen, the wizard, the native board, a page of the window's own.
- Page-load supervision, for the board (with WebKit's navigation events) and each native panel (its own word only) (navscreen.go) [Go]: states `loading`, `panel`, `broken`, `leaving`; 3 tries; `navSilentWait` about 5.08 s, `pageLoadingWait` 2.856 s, retry pause 250 ms, process-loss reset 30 s; cancelled navigations are not failures; a word counts only after a commit since the last ask; after 3 tries the "did not load" page; a lost web content process reloads once, a second loss within 30 s shows the "keeps going down" page; every page the panel serves sets the marker (`TestEveryPageThePanelServesSetsTheMarker…`).

## 7. Bridge (`window.fleetdeckHost`)

- The board's bindings are synchronous calls on the main thread with JSON arguments. Surfaces post `{id,name,args}` to the `fleetdeck` handler and are answered with `window.fleetdeckHost._reply(id,ok,value)`, one call at a time in order, only to the surface that called (`TestASurfacesCallsAreAnsweredOneAtATimeInTheOrderMade`).
- An unknown binding answers `unknown binding: <name>`; the bar's model is taken only from the native board (`TestANativeOnlyBindingRefusesEveryOtherCaller`); names are sorted so the script is stable.
- No host script any more: the one page the board's web view loads is the wizard (the start page is native since phase 5b). Their scripts, in order: topband, page load — all before the first navigation.

| Binding | Surfaces | Meaning |
| --- | --- | --- |
| `fleetdeckCapsules` | native board | draw the capsule row; its theme and glass are the app's |
| `fleetdeckTopBand` | board, native board | drag band height |
| `fleetdeckOpen` | native | open in the board or focus the orchestrator |
| `fleetdeckSwitchFleet` | native | navigate the board to a fleet |
| `fleetdeckPanel` | native | fold or unfold a panel |
| `fleetdeckPageLoaded` | all | load state |
| `fleetdeckReload` | all | reload all views |
| `fleetdeckUpdate` | native | run the update |
| `fleetdeckUpdateKnown` | native | last update report |
| `fleetdeckChooseFolder` | board | `NSOpenPanel` for a folder |
| `fleetdeckReveal` | board | reveal in Finder |
| `fleetdeckStandReport` | stand | logged verbatim |

- The native sessions panel sends the sessions page's stand reports itself, through the same `fleetdeckStandReport` call, so `scripts/ci-window-stand.sh` and `scripts/standcheck` read them unchanged (`StandProbe.swift`; `TestTheNativeSessionsPanelReportsWhatTheSessionsPageDidOnAStand`). The window tells it it is on a stand when it creates it (`hostOnStand`, the fact the host script gives a page). It measures its AppKit views twice a second and sends each report that changed. **Scrolling:** the width the list's `NSScrollView` scroller takes from its clip view (an overlay scroller, forced whatever the pointing device, takes none; the legacy bar a mouse gets takes 15 pt or more), and the scroller's style. **Grounds:** every drawn view it lies in, by class, with the panel's own ground view as `body`; a hidden view paints nothing, and the scroller belongs to the scrolling report. **Fit:** each view past the panel's edges or a scroll view with a document wider than its clip view. `scrollWidth` is where its widest view ends, because a native panel never scrolls sideways. Folded, it also reports the strip's unfold button and whether the window's hit test at the button's middle reaches it. A page's computed styles, `overflow-y` and background images have no native match. Only a `CAGradientLayer` counts as an image.

- Window to a native surface, only while the frame is up and, for a side panel, once it has said `panel`: `glass`, `theme`, `folded`, `focusTerminal`, `update`, `updateProgress`, `domain`, `setTheme` (the native board saves it as `ui.theme`). Nothing is evaluated by name in the board's web view.
- The window's own screens and the notice are no web pages: their buttons call the C export `fleetdeckPanelState` with `{"action":"retry"}`, `{"action":"reload"}` or `{"action":"replace","pid":N}`, handled on the main thread after the press returns (main.go); on a stand each screen logs what it shows (`the panel state screen reports: <json>`, `the panel notice reports: <json>`).

## 8. Menu and keys [platform]

- App menu: "Check for Updates…", "Quit <title>" (⌘Q). Edit: Undo, Redo (⇧⌘Z), Cut, Copy, Paste, Select All. View: Reload (⌘R) targeting the window and reloading all three views, not the responder chain's `reload:`.
- The menu is the only route for ⌘X/C/V/A/Z/Q/R into the web views.
- No zoom items: ⌘=, ⌘⇧=, ⌘-, ⌘0 must reach the page as keydown with `metaKey`, and its `preventDefault` must hold.

## 9. Folder chooser and Finder

- `NSOpenPanel`: directories only, may create, single selection, message and prompt from the page, run modally inside the binding; returns the path or "" on cancel.
- `fleetdeckReveal` uses `activateFileViewerSelectingURLs`. `<input type=file>` uses the web view's own open panel.

## 10. Panel of another build (foreign.go) [Go]

- The notice is the window's, drawn natively from `noticeView` (foreign.go); what the panel says of itself is drawn as text, never read as markup.
- Offer "Replace with the app's panel" only for a panel the window did not start, not kept by an agent, with no or a dead owner, whose PID `lsof` found. The press carries the PID shown; the keeper re-reads build and PID and signals only while `lsof` still names it.
- The build is read at every look; a change is reported after two looks in a row; the notice goes after two missed looks.

## 11. Dev app and stands

- Dev app: `bin/fleetdeck-dev.app`, `dev.fleetdeck.dev`, default port 7778; refuses 7777, the operator's `server.port`, no operator config, `--handover`, `--canonical`; writes its config copy to `~/.config/fleetdeck/dev/<port>/config.yaml` at each start (notifications off, own port, dev-made fleets carried); logs `fleetdeck-dev.log` and `fleetdeck-dev-window.log`; stops only its own bundle's panel; never updates, registers or forgets installed bundles, or takes the update lock.
- Stands, read only when `FLEETDECK_STAND_SOCKET` is set (set but empty refuses to start): `FLEETDECK_STAND_PANEL_START_TIMEOUT`, `FLEETDECK_STAND_WINDOW_SIZE` (at least 800×500), `FLEETDECK_STAND_APPEARANCE`, `FLEETDECK_STAND_OPEN`, `FLEETDECK_STAND_FULLSCREEN=on` (in and out twice), `FLEETDECK_STAND_FOLD`; a bad value refuses start naming the variable. Stands use port 7790 and their own HOME.
- Log lines the stand checkers parse must keep their format: the board's report JSON, `surfacePageSays`, frame mode and capsule material, frame geometry, capsules, update controls, column scroll, card sheet, top band (`TestAFrameReportLineIsWhatTheStandsCheckerReads`).

## 12. Logging

- The window opens `~/Library/Logs/fleetdeck.log` and hands the descriptor to the panel, which only appends; the failure screen shows its tail and its path. The window's own log is stderr, a file only for a dev app.
- Lines that must survive: `navigation <event>, <t> after the page was asked for`; `the panel's page says "<state>" at <href>`; `asked for the panel's page at <url> (try N)`; `put up the window's page "<state>"` (`starting`, `takingOver`, `replacing`, `failed`, `pageFailed`, `processLost`); `update <step> <detail>`; keeper `panel <state…>`; surfaces logged by kind.

## Known inconsistencies in the sources

- window-and-panel.md gives `panelStartTimeout` as 330 ms in one place; owner.go and the later text say 3 s.
- A frame_darwin.c comment derives the traffic lights' 26 pt from an 8 pt margin; the margin is 10.
- Comments in menu_darwin.c and main.go still say the panel outlives the window; it does not.
- window-and-panel.md says nothing of the frame was on a screen yet; later sections record measurements on macOS 26.
- `FLEETDECK_STAND_SYSTEM` is documented for stands but read only by CI scripts.

## Coverage gaps

Not read when this list was made: the bodies of capsules_darwin.c, surface_darwin.go, nav_darwin.*, handoverstart.go, leftoverstart.go, staged.go, way.go, watch.go, update.go, startupsteps.go, windowgate.go and the stand-only files; `internal/supervisor`; `web/js/host.js`, `hostactions.js`, `surfaces.js`, `capsules.js`; the stand scripts; live-terminal.md §1–5 and §9–11; `docs/superpowers/specs/2026-09-14-liquid-glass-window-design.md`. Read them before closing the matching section.
