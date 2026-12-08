// Where the page sends what it opens (web/js/hostroutes.js). In the fleetdeck
// window the session sheet is the window's own, drawn natively over the board:
// the page draws no #session-panel there, and tells the window when it opens a
// sheet of its own, which the window's session sheet would lie over. A browser
// tab keeps everything in the page.

import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { routesFor, windowSheet } from "../js/hostroutes.js";

// A window with its bindings recorded, and the page's own actions recorded.
function harness(surface) {
  const calls = [];
  const win = {
    fleetdeckOpen: (payload) => calls.push(["window open", payload]),
  };
  const local = {
    openCard: (path) => calls.push(["page card", path]),
    openDoc: (path) => calls.push(["page doc", path]),
    openSession: (short) => calls.push(["page session", short]),
    openDomain: (name) => calls.push(["page domain", name]),
  };
  return { calls, win, local, host: surface ? { surface } : null };
}

test("in the window the board opens a session in the window's sheet, never its own", () => {
  const { calls, win, local, host } = harness("board");
  routesFor(win, host, local).openSession("ab12cd34");
  assert.deepEqual(calls, [["window open", { kind: "session", short: "ab12cd34" }]]);
});

// The card sheet and the reader are the window's too: the board hands a card,
// on the tab of a document when its review's way back names one, and a
// document to the window, and never opens either itself.
test("in the window the board opens cards and documents in the window's sheets", () => {
  const { calls, win, local, host } = harness("board");
  const routes = routesFor(win, host, local);
  routes.openCard("/b/T-1.md");
  routes.openCard("/b/T-1.md", { doc: "/d/r.md" });
  routes.openDoc("/d/x.md");
  assert.deepEqual(calls, [
    ["window open", { kind: "card", path: "/b/T-1.md" }],
    ["window open", { kind: "card", path: "/b/T-1.md", doc: "/d/r.md" }],
    ["window open", { kind: "doc", path: "/d/x.md" }],
  ]);
});

// The domain windows and the settings are the window's own: the board page
// hands them over and draws neither.
test("in the window the board hands domains and settings to the window", () => {
  const { calls, win, local, host } = harness("board");
  const routes = routesFor(win, host, local);
  routes.openDomain("VPN");
  routes.openDomain("");
  routes.openSettings("panel");
  assert.deepEqual(calls, [
    ["window open", { kind: "domain", path: "VPN" }],
    ["window open", { kind: "domain", path: "" }],
    ["window open", { kind: "settings", path: "panel" }],
  ]);
});

test("in a browser tab the domain windows stay in the page", () => {
  const { calls, win, local } = harness(null);
  routesFor(win, null, local).openDomain("VPN");
  assert.deepEqual(calls, [["page domain", "VPN"]]);
});

test("in a browser tab cards and documents stay in the page", () => {
  const { calls, win, local } = harness(null);
  const routes = routesFor(win, null, local);
  routes.openCard("/b/T-1.md");
  routes.openDoc("/d/x.md");
  assert.deepEqual(calls, [
    ["page card", "/b/T-1.md"],
    ["page doc", "/d/x.md"],
  ]);
});

// In the window the page draws no card sheet and no reader: what stands in
// their place hands the open to the window and has nothing to close.
test("a sheet the window draws opens through the window and closes nothing of the page's", () => {
  const { calls, win, local, host } = harness("board");
  const routes = routesFor(win, host, local);
  const card = windowSheet((path, how) => routes.openCard(path, how));
  card.open("/b/T-1.md", { doc: "report" });
  card.close();
  assert.deepEqual(calls, [["window open", { kind: "card", path: "/b/T-1.md", doc: "report" }]]);
});

test("in a browser tab a session opens in the page's own sheet", () => {
  const { calls, win, local } = harness(null);
  routesFor(win, null, local).openSession("ab12cd34");
  assert.deepEqual(calls, [["page session", "ab12cd34"]]);
});

// main.js cannot be imported in a test (it connects a socket as it loads), so
// its wiring is read as text: in the window the page builds neither the card
// panel nor the reader, and hands both to the window; a browser tab builds
// its own.
test("in the window the page builds neither the card sheet nor the reader", () => {
  const main = readFileSync(new URL("../js/main.js", import.meta.url), "utf8");
  assert.match(main, /host\s*\?\s*windowSheet\(\(path, how\) => routes\.openCard\(path, how\)\)\s*:\s*createCardPanel\(/);
  assert.match(main, /host\s*\?\s*windowSheet\(\(path\) => routes\.openDoc\(path\)\)\s*:\s*createReader\(/);
  // Nor the review: the window draws it, and nothing tells it the page opened one.
  assert.match(main, /reviewPanel = !center \|\| host\s*\?\s*noOverlay\s*:\s*createReviewPanel\(/);
  assert.doesNotMatch(main, /fleetdeckDockTerminal|nativeTerminal/);
  // Nor does it report a card sheet of its own on a stand: the window's does.
  assert.doesNotMatch(main, /watchCardSheetOnStand\(/);
});
