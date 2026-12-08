import { connect, subscribe, get } from "./store.js";
import { renderSessions } from "./sessions.js";
import { renderHeader, HEADER_PARTS } from "./header.js";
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
import { renderDocs } from "./docs.js";
import { renderSession } from "./session.js";
import { renderBuildBanner, pageStorage, rememberOpenSession, takeOpenSession } from "./buildcheck.js";
import { rememberFleet, switchFleet } from "./fleet.js";
import { t, followLanguage } from "./i18n.js";
import { mountDomainDialogs } from "./domains.js";
import { setConfiguredLook, setConfiguredTheme } from "./theme.js";
import { refreshTerminalThemes } from "./liveterminal.js";
import { renderSettings } from "./settings.js";
import { setConfiguredFontSize, setFontSizeWriter } from "./terminalfont.js";
import { saveSettings } from "./api.js";

// This page is the panel in a browser tab: the header, the orchestrator, the
// board with the documents and the settings, and the sessions. The fleetdeck
// window draws all of it natively and does not load this page
// (cmd/fleetdeck-window/boardopen.go).

// This module and every one it imports have arrived. The window reads this
// once a page of the panel's has loaded, and a page loaded without it -- its
// scripts cut off by a panel restarting under it -- is asked for again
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
const cardPanel = createCardPanel(document.getElementById("card-panel"), {
  onOpenSession: (short) => openSession(short),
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
  // to the orchestrator's own terminal (web/js/carddock.js).
  toOrchestrator: () => routes.openOrchestrator(),
  // A [[link]] in the author's terminal opens a card the way a link in any
  // session's terminal does. Read when a card opens, not now: the links
  // are defined further down.
  get links() {
    return terminalLinks;
  },
});
const reader = createReader(document.getElementById("reader-panel"), {
  onOpenCard: (path) => {
    reader.close();
    reviewPanel.close();
    cardPanel.open(path);
  },
});
// The review overlay: a third overlay over the same column as the card panel
// and the reader, so only one of the three may be up at a time. The way back
// reopens the card it came from; the card's session in it is wired as the
// card's own.
const reviewPanel = createReviewPanel(document.getElementById("review-panel"), {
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

// Which session is open is written down as it changes, so a reload -- the page
// reloads itself when the panel under it is replaced -- opens it again instead
// of closing it under the operator. See buildcheck.js.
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

// Where an action goes. The domain windows (web/js/domains.js) are drawn over
// the whole tab, whichever column asked for them.
let domainDialogs = null;
const openDomain = (name) => {
  domainDialogs ??= mountDomainDialogs(get);
  if (name) domainDialogs.openRepos(name);
  else domainDialogs.openNew();
};

const routes = {
  openCard: terminalLinks.open,
  openDomain,
  openDoc: (path) => {
    closeSession();
    cardPanel.close();
    reader.open(path);
  },
  openSession,
  switchFleet: (name) => switchFleet(name, { storage }),
  // The orchestrator's terminal is a column of this page: going to it is
  // putting the keyboard in it.
  openOrchestrator: () => document.querySelector("#orchestrator .xterm-helper-textarea")?.focus(),
};

// The card control in a session row opens that session's card, through the same
// panel the board opens. Before this it opened the session instead, because it
// had no handler of its own and the click reached the row.
renderSessions(document.getElementById("sessions"), openSession, routes.openCard, { switchFleet: routes.switchFleet, openDomain: routes.openDomain });
renderHeader(document.getElementById("header"), { switchFleet: routes.switchFleet, parts: HEADER_PARTS });
renderBuildBanner(document.getElementById("build-banner"), subscribe);
// Both are built further down, after createSections has replaced the tab row's
// children — it would throw away anything put there before it — so the board
// reaches them through a closure rather than by value.
let newCard = null;
let boardMove = null;
const board = renderBoard(document.getElementById("board"), cardPanel.open, {
  onAddCard: () => newCard?.open(),
  onMove: (move, hooks) => boardMove?.(move, hooks) ?? null,
});
renderOrchestrator(document.getElementById("orchestrator"), { links: { resolve: terminalLinks.resolve, open: routes.openCard } });

// The panel's look is a setting (config ui): the theme and the terminals' type
// size come with every snapshot, and the settings section's answer applies
// them at once, before the next snapshot.
function followLook(theme, fontSize, look) {
  const themeChanged = setConfiguredTheme(theme);
  const lookChanged = setConfiguredLook(look);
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
createSections(document.getElementById("tabs"), [
  { id: "board", label: t("tab_board"), root: document.getElementById("board") },
  {
    id: "docs",
    label: t("tab_docs"),
    root: document.getElementById("docs"),
    onFirstShow: () => renderDocs(document.getElementById("docs"), { onOpenCard: cardPanel.open }),
  },
  {
    id: "settings",
    label: t("tab_settings"),
    root: document.getElementById("settings"),
    onFirstShow: () => renderSettings(document.getElementById("settings"), { onSaved: followSettings }),
  },
]);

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

connect();

// The session that was open when this page was last loaded, reopened once.
// Nothing above opens or closes a session while the module loads, so the
// stored value is still the one the previous page left.
const reopen = takeOpenSession(storage);
if (reopen) openSession(reopen);
