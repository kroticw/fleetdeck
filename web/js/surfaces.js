// web/js/surfaces.js — which part of the panel a web view is.
//
// In the fleetdeck window the board is the one web view (both side panels are
// native), and mounts only its own regions; it tells the window it is a panel
// page it can frame.
import { HOST_VERSION } from "./host.js";

// "build" is the check of the page's build against the panel's: in the window
// the board makes it, whose reload is the window's.
const ALL = ["header", "orchestrator", "center", "sessions", "build"];
// The brand, the fleet and the counters are the window's bar (T-226).
const BY_SURFACE = {
  board: ["center", "build"],
};

export function regionsFor(host) {
  return new Set(host ? BY_SURFACE[host.surface] : ALL);
}

export function layoutReport(host, snapshot) {
  if (!host || host.surface !== "board") return null;
  if (!snapshot || typeof snapshot.fleet !== "string") return null;
  return { version: HOST_VERSION, mode: "panel", fleet: snapshot.fleet };
}
