// web/js/surfaces.js — which part of the panel a web view is.
//
// In the fleetdeck window the board and the orchestrator column are two web
// views on the same address (the sessions panel is native). Each mounts only its own
// regions; the board alone tells the window it is a panel page it can frame.
import { HOST_VERSION } from "./host.js";

// "build" is the check of the page's build against the panel's: one web view
// makes it. In the window that is the board, whose reload is the window's and
// reloads both, so its reload ceiling stays in one web view's storage.
const ALL = ["header", "orchestrator", "center", "sessions", "build"];
const BY_SURFACE = {
  board: ["center", "build"],
  // The brand, the fleet and the counters are the window's bar (T-226); the
  // update's panel lies over the orchestrator's terminal.
  orchestrator: ["orchestrator", "update"],
};

export function regionsFor(host) {
  return new Set(host ? BY_SURFACE[host.surface] : ALL);
}

export function layoutReport(host, snapshot) {
  if (!host || host.surface !== "board") return null;
  if (!snapshot || typeof snapshot.fleet !== "string") return null;
  return { version: HOST_VERSION, mode: "panel", fleet: snapshot.fleet };
}
