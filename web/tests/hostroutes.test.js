// Where the page sends what it opens (web/js/hostroutes.js). In the fleetdeck
// window the session sheet is the window's own, drawn natively over the board:
// the page draws no #session-panel there, and tells the window when it opens a
// sheet of its own, which the window's session sheet would lie over. A browser
// tab keeps everything in the page.

import { test } from "node:test";
import assert from "node:assert/strict";
import { routesFor, announceSheet, SHEET_BINDING } from "../js/hostroutes.js";

// A window with its bindings recorded, and the page's own actions recorded.
function harness(surface) {
  const calls = [];
  const win = {
    fleetdeckOpen: (payload) => calls.push(["window open", payload]),
    [SHEET_BINDING]: (kind) => calls.push(["window sheet", kind]),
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

test("in the window the board still opens cards and documents itself", () => {
  const { calls, win, local, host } = harness("board");
  const routes = routesFor(win, host, local);
  routes.openCard("/b/T-1.md");
  routes.openDoc("/d/x.md");
  assert.deepEqual(calls, [
    ["page card", "/b/T-1.md"],
    ["page doc", "/d/x.md"],
  ]);
});

test("in a browser tab a session opens in the page's own sheet", () => {
  const { calls, win, local } = harness(null);
  routesFor(win, null, local).openSession("ab12cd34");
  assert.deepEqual(calls, [["page session", "ab12cd34"]]);
});

test("in the window a sheet of the board's own tells the window before it opens", () => {
  const { calls, win, host } = harness("board");
  const sheet = { open: (path, how) => calls.push(["page opens", path, how]), close: () => calls.push(["page closes"]) };
  const told = announceSheet(win, host, sheet, "card");
  told.open("/b/T-1.md", { doc: "x" });
  told.close();
  assert.deepEqual(calls, [["window sheet", "card"], ["page opens", "/b/T-1.md", { doc: "x" }], ["page closes"]]);
});

test("in a browser tab a sheet is left as it is, with nobody to tell", () => {
  const { win } = harness(null);
  const sheet = { open() {}, close() {} };
  assert.equal(announceSheet(win, null, sheet, "card"), sheet);
});
