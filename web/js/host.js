// web/js/host.js — the window around the page, when there is one.
//
// The fleetdeck window injects window.fleetdeckHost before the page loads and
// tells the page which part of itself to be. A page without it — a browser tab,
// or an older window — is the three-column panel it has always been.

export const HOST_VERSION = 1;

// The side panels are native: the board is the window's one page.
const SURFACES = new Set(["board"]);
const GLASSES = new Set(["glass", "vibrancy", "opaque"]);

export function readHost(win) {
  const host = win?.fleetdeckHost;
  if (!host || host.version !== HOST_VERSION) return null;
  if (!SURFACES.has(host.surface) || !GLASSES.has(host.glass)) return null;
  // nativeBoard: the window draws the board natively over this page
  // (macos/Sources/FleetdeckWindowKit/NativeBoard.swift), with the domain
  // windows, and has a Settings window of its own. The page still loads under
  // it for the layout report, the theme and the limits menu, and leaves the
  // bar's capsules and the board's stand reports to the native board.
  const native = host.nativeBoard === true ? { nativeBoard: true } : {};
  // stand only when the window says so: a CI stand (cmd/fleetdeck-window,
  // hostOnStand), never a person's window.
  if (host.stand !== true) return { surface: host.surface, glass: host.glass, ...native };
  // open: what a stand's frame is taken with open, without a press
  // (FLEETDECK_STAND_OPEN): the new card form, the fleet menu, a session, a
  // card on its document tab with the author docked below or beside it, the
  // update control in a state of Check for Updates… (check-*), or any of them.
  // Anything else asked opens nothing.
  const asked = typeof host.standOpen === "string" ? host.standOpen.split(",") : [];
  const open = asked.length > 0 && asked.every((name) => STAND_OPENS.has(name)) ? { open: asked } : {};
  return { surface: host.surface, glass: host.glass, ...native, stand: true, ...open };
}

// pageDuties is what the board page tells the window, and what it leaves to
// the native board when the window draws one over it. In a browser tab, with
// no window, it tells nothing. The page keeps the layout report and the theme:
// the frame, the native board with it, comes up on the page's word that its
// document is the panel's board, and the page is where the theme is applied
// and saved (the bar's theme segments; the snapshot the window's Settings
// write changes).
export function pageDuties(host) {
  const board = host?.surface === "board";
  const native = board && host.nativeBoard === true;
  return {
    layout: board,
    theme: board,
    // The bar's model: the native board publishes it from the same snapshot.
    capsules: board && !native,
    // The board's scrolling, its scrolled column, its top band and the new
    // card form's controls: the native board measures its own.
    standReports: board && host.stand === true && !native,
    // A stand's new card form is the native board's to open.
    standNewCard: board && !native && (host.open ?? []).includes("newcard"),
    // The tab pressed here and a window of the page's own over the board,
    // which the native board follows; and no settings tab: the window's own.
    sections: native,
    pageOver: native,
  };
}

// pageOverOpen is whether the page shows a window of its own over the board:
// a dialog (web/js/dialog.js) or the limits menu. The native board steps
// aside for it, or it would be drawn over it.
export function pageOverOpen(doc) {
  return Boolean(doc?.querySelector?.(".dialog-scrim:not([hidden]), .limits-popover:not([hidden])"));
}

// watchPageOver reports pageOverOpen once, and again whenever it changes.
export function watchPageOver(win, report) {
  const doc = win.document;
  let last = null;
  const check = () => {
    const now = pageOverOpen(doc);
    if (now === last) return;
    last = now;
    report(now);
  };
  if (typeof win.MutationObserver === "function") {
    new win.MutationObserver(check).observe(doc.body, { childList: true, subtree: true, attributes: true, attributeFilter: ["hidden"] });
  }
  check();
  return check;
}

const STAND_OPENS = new Set(["newcard", "session", "carddoc-bottom", "carddoc-right", "carddoc-rail", "carddoc-flip", "check-checking", "check-latest", "check-failed", "check-available"]);

export function callHost(win, name, payload) {
  const fn = win?.[name];
  if (typeof fn !== "function") return null;
  return Promise.resolve(fn(payload));
}

export function onHostMessage(win, handler) {
  const host = win?.fleetdeckHost;
  if (!host) return () => {};
  const previous = host.receive;
  host.receive = (message) => {
    if (message && typeof message.type === "string") handler(message);
  };
  return () => {
    host.receive = previous;
  };
}
