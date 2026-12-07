// web/js/_tests/host.test.js
//
// Run with: node --test web/js/_tests/host.test.js

import test from "node:test";
import assert from "node:assert/strict";
import { HOST_VERSION, readHost, callHost, onHostMessage, pageDuties, pageOverOpen, watchPageOver } from "../host.js";

test("a page with no host is the browser layout", () => {
  assert.equal(readHost({}), null);
});

test("a host of an unknown version is treated as no host", () => {
  assert.equal(readHost({ fleetdeckHost: { version: 2, surface: "board", glass: "glass" } }), null);
});

test("a host with an unknown surface or glass is treated as no host", () => {
  assert.equal(readHost({ fleetdeckHost: { version: HOST_VERSION, surface: "header", glass: "glass" } }), null);
  assert.equal(readHost({ fleetdeckHost: { version: HOST_VERSION, surface: "board", glass: "frosted" } }), null);
});

test("a valid host names its surface and glass", () => {
  const win = { fleetdeckHost: { version: HOST_VERSION, surface: "board", glass: "opaque" } };
  assert.deepEqual(readHost(win), { surface: "board", glass: "opaque" });
});

// Both side panels are native: no page is told to be one.
test("a host naming a side panel is treated as no host", () => {
  for (const surface of ["orchestrator", "sessions"]) {
    assert.equal(readHost({ fleetdeckHost: { version: HOST_VERSION, surface, glass: "glass" } }), null, surface);
  }
});

test("calling the window without its binding answers null, not a rejected promise", () => {
  assert.equal(callHost({}, "fleetdeckOpen", { kind: "card", path: "a.md" }), null);
});

test("calling the window passes the payload and resolves with the answer", async () => {
  const seen = [];
  const win = {
    fleetdeckOpen: (payload) => {
      seen.push(payload);
      return "ok";
    },
  };
  assert.equal(await callHost(win, "fleetdeckOpen", { kind: "doc", path: "/d.md" }), "ok");
  assert.deepEqual(seen, [{ kind: "doc", path: "/d.md" }]);
});

test("a message from the window reaches the handler; a malformed one does not", () => {
  const win = { fleetdeckHost: { version: HOST_VERSION, surface: "board", glass: "glass", receive() {} } };
  const got = [];
  const stop = onHostMessage(win, (m) => got.push(m.type));
  win.fleetdeckHost.receive({ type: "show", section: "docs" });
  win.fleetdeckHost.receive({ section: "docs" });
  win.fleetdeckHost.receive(null);
  stop();
  win.fleetdeckHost.receive({ type: "show", section: "board" });
  assert.deepEqual(got, ["show"]);
});

// The window draws the board natively over the page (NativeBoard.swift) and
// says so; a window that does not, or a browser tab, is read as before.
test("a host that draws the board natively says so, and no other does", () => {
  const native = { fleetdeckHost: { version: HOST_VERSION, surface: "board", glass: "glass", nativeBoard: true } };
  assert.deepEqual(readHost(native), { surface: "board", glass: "glass", nativeBoard: true });
  const stand = { fleetdeckHost: { ...native.fleetdeckHost, stand: true, standOpen: "newcard" } };
  assert.deepEqual(readHost(stand), { surface: "board", glass: "glass", nativeBoard: true, stand: true, open: ["newcard"] });
  const older = { fleetdeckHost: { version: HOST_VERSION, surface: "board", glass: "glass", nativeBoard: "yes" } };
  assert.deepEqual(readHost(older), { surface: "board", glass: "glass" });
});

test("under the native board the page leaves the bar, the stand reports and the stand's form to it", () => {
  const duties = pageDuties({ surface: "board", glass: "glass", nativeBoard: true, stand: true, open: ["newcard"] });
  assert.deepEqual(duties, {
    layout: true,
    theme: true,
    capsules: false,
    standReports: false,
    standNewCard: false,
    sections: true,
    pageOver: true,
  });
});

test("a window with no native board keeps the page publishing as it did", () => {
  assert.deepEqual(pageDuties({ surface: "board", glass: "glass", stand: true, open: ["newcard"] }), {
    layout: true,
    theme: true,
    capsules: true,
    standReports: true,
    standNewCard: true,
    sections: false,
    pageOver: false,
  });
  assert.equal(pageDuties({ surface: "board", glass: "glass" }).standReports, false, "a person's window reports nothing");
});

test("a browser tab tells no window anything", () => {
  assert.deepEqual(Object.values(pageDuties(null)), [false, false, false, false, false, false, false]);
});

// The page's own windows: a dialog (the domain windows) or the limits menu.
function fakeDoc(open) {
  return {
    body: {},
    querySelector: (selector) => (open.some((name) => selector.includes(name)) ? {} : null),
  };
}

test("a dialog or the limits menu open is the page over the board", () => {
  assert.equal(pageOverOpen(fakeDoc([])), false);
  assert.equal(pageOverOpen(fakeDoc([".dialog-scrim"])), true);
  assert.equal(pageOverOpen(fakeDoc([".limits-popover"])), true);
  assert.equal(pageOverOpen(null), false);
});

test("the page says when a window of its own opens over the board and when it closes, once each", () => {
  const open = [];
  let changed = null;
  const doc = { body: {}, querySelector: () => (open.length ? {} : null) };
  const win = {
    document: doc,
    MutationObserver: class {
      constructor(callback) {
        changed = callback;
      }
      observe() {}
    },
  };
  const said = [];
  watchPageOver(win, (over) => said.push(over));
  changed();
  open.push("dialog");
  changed();
  changed();
  open.pop();
  changed();
  assert.deepEqual(said, [false, true, false]);
});
