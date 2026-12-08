// web/js/_tests/hostroutes.test.js
//
// Run with: node --test web/js/_tests/hostroutes.test.js

import test from "node:test";
import assert from "node:assert/strict";
import { routesFor } from "../hostroutes.js";

function localSpy() {
  const calls = [];
  const local = new Proxy({}, { get: (_, name) => (...args) => calls.push([name, ...args]) });
  return { local, calls };
}

test("without a host every route stays in the page", () => {
  const { local, calls } = localSpy();
  const routes = routesFor({}, null, local);
  routes.openCard("a.md");
  routes.switchFleet("work");
  assert.deepEqual(calls, [["openCard", "a.md"], ["switchFleet", "work"]]);
});

test("the board switches fleet, focuses the orchestrator and opens cards through the window", () => {
  const sent = [];
  const win = { fleetdeckSwitchFleet: (name) => sent.push(name), fleetdeckOpen: (payload) => sent.push(payload) };
  const { local, calls } = localSpy();
  const routes = routesFor(win, { surface: "board", glass: "glass" }, local);
  routes.openCard("a.md");
  routes.switchFleet("home");
  routes.openOrchestrator();
  // The domain windows are the window's native board's too.
  routes.openDomain("VPN");
  assert.deepEqual(calls, []);
  assert.deepEqual(sent, [{ kind: "card", path: "a.md" }, "home", { kind: "orchestrator" }, { kind: "domain", path: "VPN" }]);
});
