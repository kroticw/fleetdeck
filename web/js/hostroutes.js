// web/js/hostroutes.js — where an action from the page goes.
//
// In a browser tab every action stays in the page. In the fleetdeck window the
// sheets over the board are the window's own, drawn natively: a session's, a
// card's and a document's. Opening any of them goes to the window, and the
// page draws no #session-panel, #card-panel, #reader-panel or #review-panel
// there. The board still opens domains itself. Switching fleet goes through
// the window too, because it changes the whole window.
import { callHost } from "./host.js";

export function routesFor(win, host, local) {
  if (!host) return local;
  return {
    // The window draws the card sheet, on the tab of how.doc when given, and
    // the reader.
    openCard: (path, how) => callHost(win, "fleetdeckOpen", how?.doc ? { kind: "card", path, doc: how.doc } : { kind: "card", path }),
    openDoc: (path) => callHost(win, "fleetdeckOpen", { kind: "doc", path }),
    // The window draws the session sheet.
    openSession: (short) => callHost(win, "fleetdeckOpen", { kind: "session", short }),
    // A domain's window ("" a new domain), drawn over the whole window by the board.
    openDomain: (name) => local.openDomain(name),
    switchFleet: (name) => callHost(win, "fleetdeckSwitchFleet", name),
    openOrchestrator: () => callHost(win, "fleetdeckOpen", { kind: "orchestrator" }),
  };
}

// windowSheet is a sheet the window draws in the page's place: open hands it
// to the window (a route above), and there is nothing of the page's to close.
export function windowSheet(open) {
  return { open, close() {} };
}
