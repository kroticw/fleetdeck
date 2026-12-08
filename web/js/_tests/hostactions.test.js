// web/js/_tests/hostactions.test.js
//
// Run with: node --test web/js/_tests/hostactions.test.js

import test from "node:test";
import assert from "node:assert/strict";
import { wireHostActions } from "../hostactions.js";

const TARGETS = [
  "openCard",
  "openDoc",
  "openSession",
  "openDomain",
  "showSection",
  "toggleNewCard",
  "toggleLimits",
  "openLimitSources",
  "cycleTheme",
  "setTheme",
  "setInsets",
  "setGlass",
  "setTitlebar",
  "openReview",
];

// The panels are under the window's bar (T-226): no page has the title bar's
// buttons over it, and none takes a word about them.
test("no surface takes the title bar any more", () => {
  const { send, calls } = setup("board");
  send({ type: "titlebar", inset: 79, center: 18 });
  assert.deepEqual(calls, []);
});

function setup(surface) {
  const calls = [];
  const win = {
    fleetdeckHost: { version: 1, surface, glass: "glass", receive() {} },
    fleetdeckTheme: (choice) => calls.push(["report", choice]),
  };
  const record = (name) => (...args) => {
    calls.push([name, ...args]);
    return "dark";
  };
  const targets = Object.fromEntries(TARGETS.map((name) => [name, record(name)]));
  wireHostActions(win, { surface, glass: "glass" }, targets);
  return { send: (message) => win.fleetdeckHost.receive(message), calls };
}

test("the board opens what the window asks it to open", () => {
  const { send, calls } = setup("board");
  send({ type: "open", kind: "card", path: "cards/T-1.md" });
  send({ type: "open", kind: "doc", path: "/docs/r.md" });
  send({ type: "open", kind: "session", short: "abc12345" });
  assert.deepEqual(calls, [["openCard", "cards/T-1.md"], ["openDoc", "/docs/r.md"], ["openSession", "abc12345"]]);
});

// The domain windows are the native board's in the window: the page opens none.
test("the board opens no domain window for the window", () => {
  const { send, calls } = setup("board");
  send({ type: "open", kind: "domain", path: "VPN" });
  assert.deepEqual(calls, []);
});

// The review is the window's own sheet now: the board opens none for it.
test("the board opens no review for the window", () => {
  const { send, calls } = setup("board");
  send({ type: "open", kind: "review", path: "cards/T-1.md", doc: "/docs/r.md" });
  assert.deepEqual(calls, []);
});

// The theme is a setting (web/js/settings.js): the window has no capsule to
// cycle it from any more, and a stray message changes nothing.
test("the board no longer cycles the theme for the window", () => {
  const { send, calls } = setup("board");
  send({ type: "cycleTheme" });
  assert.deepEqual(calls, []);
});

test("the board keeps clear of the panels by the insets the window sends", () => {
  const { send, calls } = setup("board");
  send({ type: "insets", top: 52, left: 396, right: 0, contentRight: 358 });
  assert.deepEqual(calls, [["setInsets", { top: 52, left: 396, right: 0, contentRight: 358 }]]);
});

// The tabs and the new card button are the board's own head now (T-226): the
// window sends neither, and a stray one changes nothing.
test("the board takes no tab or new card from the window", () => {
  const { send, calls } = setup("board");
  send({ type: "show", section: "docs" });
  send({ type: "newCard" });
  assert.deepEqual(calls, []);
});

// The bar's limits capsule says where it is, and the menu opens under it.
test("the board opens the limits menu where the capsule is", () => {
  const { send, calls } = setup("board");
  send({ type: "limits", left: 221.5, top: 42 });
  send({ type: "limits" });
  assert.deepEqual(calls, [["toggleLimits", { left: 221.5, top: 42 }], ["toggleLimits", undefined]]);
});

// "Sources…" in the bar's system menu of limits opens the window's own
// Settings: the page is not asked for its settings section.
test("the board opens no settings for the bar's menu", () => {
  const { send, calls } = setup("board");
  send({ type: "limitSources" });
  assert.deepEqual(calls, []);
});

// The bar's theme segments: the board saves the choice, "" for the system's.
test("the board sets the theme the bar chose", () => {
  const { send, calls } = setup("board");
  send({ type: "setTheme", choice: "dark" });
  send({ type: "setTheme", choice: "" });
  send({ type: "setTheme", choice: "sepia" });
  assert.deepEqual(calls, [["setTheme", "dark"], ["setTheme", ""]]);
});

// The orchestrator's panel is native: the update press, its theme, its fold,
// its terminal's focus and full screen go to it, never to the board's page.
test("the board takes none of what the orchestrator page took", () => {
  const { send, calls } = setup("board");
  for (const type of ["update", "theme", "folded", "focusTerminal", "fullscreen"]) send({ type, choice: "dark", folded: true, on: true });
  assert.deepEqual(calls, []);
});

test("a glass message reaches the board as a plain value", () => {
  const { send, calls } = setup("board");
  send({ type: "glass", glass: "opaque" });
  assert.deepEqual(calls, [["setGlass", "opaque"]]);
});

test("an unknown message is skipped", () => {
  const { send, calls } = setup("board");
  send({ type: "teleport" });
  assert.deepEqual(calls, []);
});

// No native terminal lies over a box of the page's any more: a word about one
// is nobody's.
test("the board takes no word about a dock's terminal", () => {
  const { send, calls } = setup("board");
  send({ type: "dockAttached", short: "ab12cd34" });
  assert.deepEqual(calls, []);
});

// The native board's tab row chose a section: the page under it follows.
test("the board shows the section the native board's tab row chose", () => {
  const { send, calls } = setup("board");
  send({ type: "section", id: "docs" });
  send({ type: "section" });
  assert.deepEqual(calls, [["showSection", "docs"]]);
});
