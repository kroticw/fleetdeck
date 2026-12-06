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
  "dockAttached",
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
  send({ type: "open", kind: "domain", path: "VPN" });
  assert.deepEqual(calls, [["openCard", "cards/T-1.md"], ["openDoc", "/docs/r.md"], ["openSession", "abc12345"], ["openDomain", "VPN"]]);
});

// The review is still the board's: the native card sheet's review icon asks
// the window, which closes the sheet and has the board open the review on the
// tab it was pressed on.
test("the board opens a card's review the window asks for, on its tab", () => {
  const { send, calls } = setup("board");
  send({ type: "open", kind: "review", path: "cards/T-1.md", doc: "/docs/r.md" });
  send({ type: "open", kind: "review", path: "cards/T-2.md" });
  assert.deepEqual(calls, [
    ["openReview", "cards/T-1.md", { doc: "/docs/r.md" }],
    ["openReview", "cards/T-2.md", {}],
  ]);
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

// "Sources…" in the bar's system menu of limits opens the settings they come
// from, on the board.
test("the board opens the limits' sources the bar's menu asks for", () => {
  const { send, calls } = setup("board");
  send({ type: "limitSources" });
  assert.deepEqual(calls, [["openLimitSources"]]);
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

// The native terminal over a card's session place has attached: the board says
// so on the place (web/js/carddock.js markDockAttached).
test("the board hears that a dock's native terminal attached", () => {
  const { send, calls } = setup("board");
  send({ type: "dockAttached", short: "ab12cd34" });
  send({ type: "dockAttached" });
  assert.deepEqual(calls, [["dockAttached", "ab12cd34"]]);
});
