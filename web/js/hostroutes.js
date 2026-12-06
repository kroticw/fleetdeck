// web/js/hostroutes.js — where an action from the page goes.
//
// In a browser tab every action stays in the page. In the fleetdeck window the
// board still opens cards, documents and domains itself, but a session's sheet
// is the window's own, drawn natively over the board: opening a session goes to
// the window. Switching fleet goes through the window too, because it changes
// the whole window.
import { callHost } from "./host.js";

// SHEET_BINDING is how the board tells the window it opened a sheet of its
// own, which the window's session sheet would lie over (announceSheet).
export const SHEET_BINDING = "fleetdeckSheet";

export function routesFor(win, host, local) {
  if (!host) return local;
  return {
    openCard: (path) => local.openCard(path),
    openDoc: (path) => local.openDoc(path),
    // The window draws the session sheet.
    openSession: (short) => callHost(win, "fleetdeckOpen", { kind: "session", short }),
    // A domain's window ("" a new domain), drawn over the whole window by the board.
    openDomain: (name) => local.openDomain(name),
    switchFleet: (name) => callHost(win, "fleetdeckSwitchFleet", name),
    openOrchestrator: () => callHost(win, "fleetdeckOpen", { kind: "orchestrator" }),
  };
}

// announceSheet is sheet (the card panel, the reader, the review panel) with
// an open that, in the window, first tells the window which sheet opened: the
// window's session sheet lies over the board, and goes for it. In a browser
// tab there is nothing to tell, and sheet is returned as it is.
export function announceSheet(win, host, sheet, kind) {
  if (!host) return sheet;
  return {
    ...sheet,
    open: (...args) => {
      callHost(win, SHEET_BINDING, kind);
      return sheet.open(...args);
    },
  };
}
