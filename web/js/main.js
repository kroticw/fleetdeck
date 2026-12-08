import { connect, subscribe, get } from "./store.js";
import { renderSessions } from "./sessions.js";
import { renderHeader, HEADER_PARTS, limitsOf, limitsMenuOf, createStalledTracker, headerCounts } from "./header.js";
import { renderBoard } from "./board.js";
import { renderOrchestrator } from "./orchestrator.js";
import { createCardPanel, cardPathForLink } from "./card.js";
import { createReader } from "./reader.js";
import { createReviewPanel } from "./review.js";
import { createSections } from "./sections.js";
import { createNewCard } from "./newcard.js";
import { mountBoardHead } from "./boardhead.js";
import { renderCommitNote } from "./commitnote.js";
import { createBoardMove } from "./boardmove.js";
import { probeColumnScroll, watchBoardScroll, watchTopBandOnStand } from "./standreport.js";
import { STAND_UPDATE, initialState, onProgress, offerOf, UPDATE_BINDING, KNOWN_BINDING, PROGRESS_FUNCTION } from "./update.js";
import { watchControls } from "./standcontrols.js";
import { renderDocs } from "./docs.js";
import { renderSession } from "./session.js";
import { renderBuildBanner, pageStorage, rememberOpenSession, takeOpenSession } from "./buildcheck.js";
import { rememberFleet, switchFleet, fleetEntries } from "./fleet.js";
import { isWaiting } from "./needs.js";
import { t, followLanguage } from "./i18n.js";
import { readHost, callHost, watchPageOver, pageDuties } from "./host.js";
import { regionsFor, layoutReport } from "./surfaces.js";
import { wireHostActions } from "./hostactions.js";
import { routesFor, windowSheet } from "./hostroutes.js";
import { mountDomainDialogs } from "./domains.js";
import { currentTheme, initTheme, setConfiguredLook, setConfiguredTheme } from "./theme.js";
import { refreshTerminalThemes } from "./liveterminal.js";
import { renderSettings } from "./settings.js";
import { setConfiguredFontSize, setFontSizeWriter } from "./terminalfont.js";
import { saveSettings } from "./api.js";
import { capsuleModel } from "./capsules.js";
import { createLimitsPopover } from "./limitsmenu.js";

// In the fleetdeck window this page is the board, the one web view, and mounts
// only its own part of the panel (surfaces.js): both side panels are native.
const host = readHost(window);
const regions = regionsFor(host);
// The glass shown is the window's (it knows the macOS and the accessibility
// settings), unless the look asks for none: then the page is opaque wherever
// it runs.
let windowGlass = host?.glass;
function showGlass() {
  if (!host) return;
  const level = document.documentElement.getAttribute("data-glass-level");
  document.documentElement.dataset.glass = level === "opaque" ? "opaque" : windowGlass;
}
if (host) {
  document.documentElement.dataset.surface = host.surface;
  showGlass();
}
// In the window the board is drawn natively over this page (web/js/host.js):
// the page keeps the settings and the domain windows, and leaves the bar, the
// board's stand reports and its tab row's own controls to the native board.
const duties = pageDuties(host);
if (host?.nativeBoard) document.documentElement.dataset.nativeBoard = "true";
const center = regions.has("center");
const kept = {
  header: regions.has("header"),
  orchestrator: regions.has("orchestrator"),
  sessions: regions.has("sessions"),
  tabs: center,
  board: center,
  docs: center,
};
for (const [id, keep] of Object.entries(kept)) {
  if (!keep) document.getElementById(id)?.remove();
}
document.getElementById("center").hidden = !center;

let layoutReported = false;
subscribe((snap) => {
  const report = layoutReport(host, snap);
  if (!report || layoutReported) return;
  layoutReported = true;
  callHost(window, "fleetdeckLayout", report);
  // The theme the board opened on, so the window's look and the other surfaces
  // match an explicit choice before anyone cycles it.
  callHost(window, "fleetdeckTheme", currentTheme() ?? "auto");
});

// This module and every one it imports have arrived. The window reads this
// once the page has loaded, and a page loaded without it -- its scripts cut off
// by a panel restarting under it -- is asked for again
// (cmd/fleetdeck-window/owner.go, pageLoadScript).
// Asked of globalThis: the tests import this module with no document at all.
if (globalThis.document?.documentElement) document.documentElement.dataset.fleetdeckPage = "running";

subscribe((snap, connected) => {
  document.title = connected ? `fleetdeck (${snap?.sessions?.length ?? 0})` : "fleetdeck — offline";
});

// Which fleet this panel is showing, written down for the start page to mark
// on its list next launch. Taken from the snapshot rather than the address:
// an address with no fleet is served the first one, and the snapshot is the
// only place that says which one that turned out to be.
// Written once, not on every snapshot. Which fleet a tab shows is decided by
// its address and never changes while the page lives, so writing it each
// second would be a storage write a second in every open tab — and with two
// tabs on two fleets the key would flip between them, making the start page's
// mark whichever tab ticked last rather than where the operator was.
let fleetRemembered = false;
subscribe((snap) => {
  const fleet = snap?.fleet ?? "";
  if (!fleet || fleetRemembered) return;
  fleetRemembered = true;
  rememberFleet(fleet);
});

const sessionPanel = document.getElementById("session-panel");
// The card panel and the document reader are two overlays over the same column,
// and each opens the other: a card lists its documents, and a document names the
// cards linking to it. Only one of them may be up, so each closes before the
// other opens. The same holds for the session panel a card jumps to:
// openSession closes the card panel before it opens the session.
//
// Only where the board is: a side surface has neither overlay to open. In the
// window both are the window's own, drawn natively over the board
// (windowSheet): the page draws neither, and hands every card and document to
// the window.
const noOverlay = { open() {}, close() {} };
const cardPanel = !center
  ? noOverlay
  : host
  ? windowSheet((path, how) => routes.openCard(path, how))
  : createCardPanel(document.getElementById("card-panel"), {
      onOpenSession: (short) => showSession(short),
      // Only a document the card does not link: its own open on their tabs.
      onOpenDoc: (path) => {
        cardPanel.close();
        reader.open(path);
      },
      onOpenReview: (path, how) => {
        cardPanel.close();
        reviewPanel.open(path, how);
      },
      // A document the orchestrator wrote, or one whose session is gone, sends
      // to the orchestrator's own terminal (web/js/carddock.js): through the
      // window in the fleetdeck window, in the page in a browser tab.
      toOrchestrator: () => routes.openOrchestrator(),
      // A [[link]] in the author's terminal opens a card the way a link in any
      // session's terminal does. Read when a card opens, not now: the links
      // are defined further down.
      get links() {
        return terminalLinks;
      },
    });
const reader = !center
  ? noOverlay
  : host
  ? windowSheet((path) => routes.openDoc(path))
  : createReader(document.getElementById("reader-panel"), {
      onOpenCard: (path) => {
        reader.close();
        reviewPanel.close();
        cardPanel.open(path);
      },
    });
// The review overlay: a third overlay over the same column as the card panel
// and the reader, so only one of the three may be up at a time. The way back
// reopens the card it came from; the card's session in it is wired as the
// card's own. In the window the review is the window's own sheet
// (NativeReviewSheet.swift), opened from its card sheet: the page draws none.
const reviewPanel = !center || host
  ? noOverlay
  : createReviewPanel(document.getElementById("review-panel"), {
      onBack: (path, how) => {
        reviewPanel.close();
        cardPanel.open(path, how);
      },
      toOrchestrator: () => routes.openOrchestrator(),
      get links() {
        return terminalLinks;
      },
    });

// Exactly one session panel at a time, and its stop function held here.
//
// Opening a second session without stopping the first would leave the first
// still polling a session nobody is looking at — the panel is a page that
// stays open for hours, so a leak here is not academic.
let stopSession = null;

// Which session is open is written down as it changes, so a reload -- the
// window reloads the page by itself when the panel under it is replaced --
// opens it again instead of closing it under the operator. See buildcheck.js.
const storage = pageStorage();

function closeSession() {
  if (stopSession) stopSession();
  stopSession = null;
  sessionPanel.hidden = true;
  sessionPanel.replaceChildren();
  rememberOpenSession(storage, "");
}

// A [[link]] a session prints into a live terminal opens the card it names,
// through the same panel the board opens and by the same rule a card's own
// links follow. The session panel goes first: the two panels are overlays over
// the same column, and only one of them may be up.
const terminalLinks = {
  resolve: (name) => cardPathForLink(get()?.cards, name),
  open: (path) => {
    closeSession();
    reader.close();
    reviewPanel.close();
    cardPanel.open(path);
  },
};

function openSession(short) {
  closeSession();
  // The session panel and the card panel are two overlays over the same column,
  // and the card panel is opened from the board underneath. Only one of them may
  // be up, or they cover each other in whichever order they happened to open.
  cardPanel.close();
  reader.close();
  reviewPanel.close();
  // A card in the session's history opens the way a [[link]] in its terminal
  // does: the session panel goes, the card panel comes up.
  stopSession = renderSession(sessionPanel, short, closeSession, { links: terminalLinks, onOpenCard: terminalLinks.open });
  rememberOpenSession(storage, short);
}

// Where an action goes (web/js/hostroutes.js): in a browser tab, here; in the
// fleetdeck window a side surface hands opening to the board through the window,
// and every surface switches fleet and folds its panel through it.
// The domain windows (web/js/domains.js) are drawn by the page that holds the
// board, over the whole tab, whichever column asked for them; in the window
// they are the native board's (routesFor).
let domainDialogs = null;
const openDomain = (name) => {
  domainDialogs ??= mountDomainDialogs(get);
  if (name) domainDialogs.openRepos(name);
  else domainDialogs.openNew();
};

const routes = routesFor(window, host, {
  openCard: terminalLinks.open,
  openDomain,
  openDoc: (path) => {
    closeSession();
    cardPanel.close();
    reader.open(path);
  },
  openSession,
  switchFleet: (name) => switchFleet(name, { storage }),
  // In a browser tab the orchestrator's terminal is a column of this page:
  // going to it is putting the keyboard in it.
  openOrchestrator: () => document.querySelector("#orchestrator .xterm-helper-textarea")?.focus(),
});

// In the window the orchestrator's pinned session is its own panel, always on
// screen, so opening it focuses that panel instead of a second copy in a sheet.
function showSession(short) {
  if (host && short === get()?.orchestratorSession) routes.openOrchestrator();
  else routes.openSession(short);
}

// The card control in a session row opens that session's card, through the same
// panel the board opens. Before this it opened the session instead, because it
// had no handler of its own and the click reached the row.
if (regions.has("sessions")) {
  renderSessions(document.getElementById("sessions"), showSession, routes.openCard, { switchFleet: routes.switchFleet, openDomain: routes.openDomain });
}
// In the window the brand, the fleet and the counters are its bar (T-226), and
// the update's panel is the native orchestrator panel's: the board draws none
// of the header.
if (regions.has("header")) {
  renderHeader(document.getElementById("header"), { switchFleet: routes.switchFleet, parts: HEADER_PARTS });
} else {
  initTheme();
}
// The remembered look is on the page now; the glass follows it.
showGlass();
// One web view checks the build: in the window, the board. Its reload is the
// window's, which reloads all three, and its reload ceiling stays in one place.
if (regions.has("build")) renderBuildBanner(document.getElementById("build-banner"), subscribe);
// Both are built further down, after createSections has replaced the tab row's
// children — it would throw away anything put there before it — so the board
// reaches them through a closure rather than by value.
let newCard = null;
let boardMove = null;
let board = null;
if (regions.has("center")) {
  board = renderBoard(document.getElementById("board"), cardPanel.open, {
    onAddCard: () => newCard?.open(),
    onMove: (move, hooks) => boardMove?.(move, hooks) ?? null,
  });
}
if (regions.has("orchestrator")) {
  renderOrchestrator(document.getElementById("orchestrator"), { links: { resolve: terminalLinks.resolve, open: routes.openCard } });
}

// The panel's look is a setting (config ui): the theme and the terminals' type
// size come with every snapshot, and the settings section's answer applies
// them at once, before the next snapshot. The board tells the window, whose
// own appearance and other surfaces follow the theme.
function followLook(theme, fontSize, look) {
  const themeChanged = setConfiguredTheme(theme);
  if (themeChanged && host?.surface === "board") {
    callHost(window, "fleetdeckTheme", currentTheme() ?? "auto");
    publishCapsules();
  }
  const lookChanged = setConfiguredLook(look);
  if (lookChanged) {
    showGlass();
    if (host?.surface === "board") publishCapsules();
  }
  if (themeChanged || lookChanged) refreshTerminalThemes();
  setConfiguredFontSize(fontSize);
}
function followSettings(page) {
  const v = page.values;
  followLook(v["ui.theme"], v["ui.terminal_font_size"], { accent: v["ui.accent"], glass: v["ui.glass"], terminalBackground: v["ui.terminal_background"] });
  followLanguage(v["ui.language"] ?? "");
}
subscribe((snap) => {
  if (!snap) return;
  followLook(snap.theme ?? "", snap.terminalFontSize ?? 0, { accent: snap.accent, glass: snap.glass, terminalBackground: snap.terminalBackground });
  followLanguage(snap.language ?? "");
});
// A step at a terminal (A−/A+, Cmd+=) is the panel's size: written once the
// steps stop, so a run of presses is one write.
let fontWrite = null;
setFontSizeWriter((size) => {
  clearTimeout(fontWrite);
  fontWrite = setTimeout(() => {
    saveSettings({ "ui.terminal_font_size": size }).catch((err) => console.error("fleetdeck: the terminal size was not saved:", err));
  }, 400);
});

// The centre column's two sections.
//
// Neither panel is closed when a section is switched, and does not need to be:
// both are absolute overlays over the whole column, tab bar included, so while
// one is up the switcher cannot be reached — checked in a browser, not deduced.
// The way out of a panel is its own close button. If the overlays are ever moved
// to cover only the section area, a section switch has to close them, or a
// terminal ends up drawn over the documentation.
//
// The documentation section is built on its first
// show rather than here: it fetches when it is built, and a panel with no
// documentation directories configured would otherwise ask for them — and take
// the server's 404 — before the operator had opened that section at all.
let sections = null;
// The settings section once built: the limits menu opens one of its sections.
let settingsView = null;
if (regions.has("center")) {
  sections = createSections(
    document.getElementById("tabs"),
    [
    { id: "board", label: t("tab_board"), root: document.getElementById("board") },
    {
      id: "docs",
      label: t("tab_docs"),
      root: document.getElementById("docs"),
      onFirstShow: () => renderDocs(document.getElementById("docs"), { onOpenCard: cardPanel.open }),
    },
    // Under the native board the settings are the window's own Settings window.
    ...(duties.sections
      ? []
      : [
          {
            id: "settings",
            label: t("tab_settings"),
            root: document.getElementById("settings"),
            onFirstShow: () => {
              settingsView = renderSettings(document.getElementById("settings"), { onSaved: followSettings });
            },
          },
        ]),
    ],
    // The native board follows the tabs pressed here, shown with the settings.
    { onShow: duties.sections ? (id) => callHost(window, "fleetdeckSection", id) : undefined },
  );

  // After the tabs, not before: createSections replaces the row's children.
  // The board island's head: "Find card" and "+ Card" beside the tabs (T-226).
  mountBoardHead(document.getElementById("tabs"), {
    onFind: (query) => board?.find(query),
    onNewCard: () => newCard?.open(),
  });
  // The form and the move dialogs both hang off the tab row rather than off
  // #board, which every snapshot replaces whole.
  newCard = createNewCard(document.getElementById("tabs"), { creating: board?.creating });
  boardMove = createBoardMove(document.getElementById("tabs"));
  // The board's commits that failed after their writes answered (T-161): a row
  // of the centre column above the board.
  renderCommitNote(document.getElementById("center"), { before: document.getElementById("board") });
  // A stand's frame with the form open (web/js/host.js, open).
  // The native board opens its own on a stand.
  if (duties.standNewCard) newCard.open();
}

// The window's bar (web/js/capsules.js), handed over by the board whenever
// what it shows changes: the fleet, the limits, the counters, an update, the
// theme.
let capsulesSent = "";
// The board's own count of stalled sessions: the tracker holds when each
// stall began, so it lives as long as the page.
const barStalls = createStalledTracker();
// The version on offer, for the bar's update capsule. The press goes to the
// native orchestrator panel, which shows the update's progress
// (cmd/fleetdeck-window, capsuleAction); the board only follows what the window
// finds.
let barUpdate = initialState();
if (host?.surface === "board" && typeof window[UPDATE_BINDING] === "function") {
  const took = (report) => {
    barUpdate = onProgress(barUpdate, report ?? {}, Date.now());
    publishCapsules();
  };
  window[PROGRESS_FUNCTION] = took;
  // A stand's frame of a version found: the bar's update capsule is what shows
  // it (scripts/standcheck, barUpdateProblems).
  const standOffer = STAND_UPDATE[host.open?.find((name) => Object.hasOwn(STAND_UPDATE, name))];
  if (standOffer) took(standOffer);
  if (typeof window[KNOWN_BINDING] === "function") {
    Promise.resolve(window[KNOWN_BINDING]()).then((report) => {
      if (report?.step === "available") took(report);
    }, () => {});
  }
}
function publishCapsules() {
  // The native board publishes the bar's model from the same snapshot.
  if (!duties.capsules) return;
  const style = getComputedStyle(document.documentElement);
  const token = (name) => style.getPropertyValue(name).trim();
  const colors = {
    cool: token("--ok"),
    warm: token("--attn"),
    hot: token("--danger"),
    stale: token("--text-muted"),
    off: token("--text-faint"),
    attn: token("--attn"),
    muted: token("--text-muted"),
  };
  // The accent the window tints the fleet's dot and the update with, and the
  // operator's "no transparency", which the window takes for its own frame too.
  const accent = token("--accent");
  const snap = get() ?? {};
  const now = Date.now();
  const counts = headerCounts(snap, barStalls.update(snap.sessions ?? [], now));
  const model = capsuleModel({
    build: snap.build,
    fleet: snap.fleet ?? "",
    fleets: fleetEntries(snap, isWaiting),
    limits: limitsOf(snap, now),
    limitsMenu: limitsMenuOf(snap, now),
    update: offerOf(barUpdate),
    counts: { waiting: counts.waiting.length, stalled: counts.stalled.length, unknown: counts.unknown.length },
    theme: currentTheme(),
    t,
    colors,
    accent: /^#[0-9a-f]{6}$/i.test(accent) ? accent : undefined,
    opaque: document.documentElement.dataset.glassLevel === "opaque",
  });
  const json = JSON.stringify(model);
  if (json === capsulesSent) return;
  capsulesSent = json;
  callHost(window, "fleetdeckCapsules", model);
}
subscribe(publishCapsules);

// What the fleetdeck window asks of this surface (web/js/hostactions.js). Wired
// while the module runs, before the page's load event: the window sends nothing
// until that event says the page is up, and by then this is listening.
if (host) {
  const page = document.documentElement;
  // On a CI stand only: the board's scrolling, in the window's log. The native
  // board says its own (NativeBoard.swift).
  const boardEl = duties.standReports ? document.getElementById("board") : null;
  const reportBoardScroll = boardEl ? watchBoardScroll(window, boardEl, (report) => callHost(window, "fleetdeckStandReport", report)) : null;
  // And whether a scrolled column keeps its place while the panel's snapshots come in.
  if (boardEl) probeColumnScroll(window, boardEl, (report) => callHost(window, "fleetdeckStandReport", report), subscribe);
  // And what stands in the way of the band the window is dragged by, with a
  // sheet open and without one (T-079).
  if (boardEl) watchTopBandOnStand(window, document.getElementById("center"), (report) => callHost(window, "fleetdeckStandReport", report));
  // Where a card sheet keeps its document and the author's session (T-091)
  // the window's native card sheet reports itself (NativeCardSheet.swift).
  // And how the capsules the page draws read in the window's material: the
  // board's new card form (web/js/standcontrols.js).
  if (duties.standReports) watchControls(window, host.surface, (report) => callHost(window, "fleetdeckStandReport", report));
  // A window of the page's own over the board: the native board steps aside.
  if (duties.pageOver) watchPageOver(window, (over) => callHost(window, "fleetdeckPageOver", over));
  // The window's limits capsule opens this menu: the header's table, under
  // the capsule row, kept current with each snapshot while it is open.
  // Its Sources button: the settings' panel section, where the limits are
  // switched on -- the window's own Settings window under the native board.
  const openLimitSources = duties.sections
    ? () => routes.openSettings("panel")
    : () => {
        sections?.show("settings");
        settingsView?.showSection("panel");
      };
  const limitsPopover = host.surface === "board" ? createLimitsPopover(document, get, undefined, openLimitSources) : null;
  if (limitsPopover) subscribe(() => limitsPopover.refresh());
  wireHostActions(window, host, {
    openCard: (path) => terminalLinks.open(path),
    openDoc: (path) => {
      closeSession();
      cardPanel.close();
      reader.open(path);
    },
    openSession: showSession,
    toggleLimits: (at) => limitsPopover?.toggle(at),
    // The bar's theme segments: applied at once, as the settings section's
    // answer is, and saved as ui.theme ("" the system's).
    setTheme: (choice) => {
      if (setConfiguredTheme(choice)) {
        callHost(window, "fleetdeckTheme", currentTheme() ?? "auto");
        refreshTerminalThemes();
      }
      publishCapsules();
      saveSettings({ "ui.theme": choice }).catch((err) => console.error("fleetdeck: saving the theme failed:", err));
    },
    setInsets: (insets) => {
      const names = { top: "top", left: "left", right: "right", contentRight: "content-right" };
      for (const [key, name] of Object.entries(names)) page.style.setProperty(`--host-inset-${name}`, `${insets[key]}px`);
      reportBoardScroll?.();
    },
    setGlass: (glass) => {
      windowGlass = glass;
      showGlass();
    },
    // The native board's tab row chose a section.
    showSection: (id) => sections?.show(id),
  });
}

connect();

// The session that was open when this page was last loaded, reopened once.
// Nothing above opens or closes a session while the module loads, so the
// stored value is still the one the previous page left. Only the board shows
// sessions; a side surface leaves the stored value to it. In the window the
// session sheet is the window's, and outlives a reload of this page by itself.
const reopen = regions.has("center") && !host ? takeOpenSession(storage) : "";
if (reopen) openSession(reopen);

// A stand told to take the frame with a session open (FLEETDECK_STAND_OPEN, and
// web/js/host.js): the board opens the first session the panel lists, as soon as
// a snapshot names one and once only. Not the orchestrator's pinned session --
// in the window that one is a panel of its own and opens no sheet -- because the
// sheet is the point: over the dimmed board it is what took v0.12.0's drag band
// down to nothing, and no stand had opened one (T-079). The window draws the
// sheet natively now: the board asks it to, as every session the board opens.
if (center && host?.open?.includes("session")) {
  let opened = false;
  let stop = null;
  stop = subscribe((snap) => {
    if (opened) return;
    const first = (snap?.sessions ?? []).find((s) => s.short && s.short !== snap.orchestratorSession);
    if (!first) return;
    opened = true;
    routes.openSession(first.short);
    stop?.();
  });
  if (opened) stop();
}

// A stand told to take the frame with a card's document open and the author's
// session docked (FLEETDECK_STAND_OPEN=carddoc-bottom or carddoc-right, T-091):
// the board opens the first card that names a session and links anything, on
// its first link's tab. The card sheet is the window's, and takes the place
// the stand asked for itself (NativeCardSheet.swift, StandCardDoc), without
// storing it: carddoc-rail is the session folded beside the document;
// carddoc-flip opens it beside and, once its terminal has attached, moves it
// below, the way the operator did when Claude Code stayed drawn across part of
// the place (T-091's dev build).
const standDock = ["bottom", "right", "rail", "flip"].find((place) => host?.open?.includes(`carddoc-${place}`));
if (center && standDock) {
  let opened = false;
  let stop = null;
  stop = subscribe((snap) => {
    if (opened) return;
    const card = (snap?.cards ?? []).find((c) => c.session && (c.links ?? []).length > 0);
    if (!card) return;
    opened = true;
    cardPanel.open(card.path, { doc: card.links[0] });
    stop?.();
  });
  if (opened) stop();
}
