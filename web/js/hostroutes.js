// web/js/hostroutes.js — where an action from one surface goes.
//
// In a browser tab every action stays in the page. In the fleetdeck window the
// board still opens cards and documents itself, but a session's sheet is the
// window's own, drawn natively over the board: opening a session goes to the
// window from the board too. Switching fleet and folding a panel go through
// the window from every surface, because they change the whole window.
import { callHost } from "./host.js";

// SHEET_BINDING is how the board tells the window it opened a sheet of its
// own, which the window's session sheet would lie over (announceSheet).
export const SHEET_BINDING = "fleetdeckSheet";

export function routesFor(win, host, local) {
  if (!host) return local;
  const onBoard = host.surface === "board";
  const open = (payload, localCall) => (onBoard ? localCall() : callHost(win, "fleetdeckOpen", payload));
  return {
    openCard: (path) => open({ kind: "card", path }, () => local.openCard(path)),
    openDoc: (path) => open({ kind: "doc", path }, () => local.openDoc(path)),
    // The window draws the session sheet, whichever surface asks.
    openSession: (short) => callHost(win, "fleetdeckOpen", { kind: "session", short }),
    // A domain's window ("" a new domain), drawn over the whole window by the
    // board. The name rides in path, which the window passes on as it is.
    openDomain: (name) => open({ kind: "domain", path: name }, () => local.openDomain(name)),
    switchFleet: (name) => callHost(win, "fleetdeckSwitchFleet", name),
    fold: (side, folded) => callHost(win, "fleetdeckPanel", { side, folded }),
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
