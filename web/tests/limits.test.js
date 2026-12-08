// The limits block (variant B): a capsule naming each provider with its worst
// window, and a menu with every window of every provider. Two providers'
// limits are never one number.

import { test, beforeEach, afterEach } from "node:test";
import assert from "node:assert/strict";

import { installDOM } from "./fake-dom.js";

let dom;
let header;

beforeEach(async () => {
  dom = installDOM();
  header = await import("../js/header.js");
});

afterEach(() => dom.restore());

const now = Date.parse("2026-11-05T12:00:00Z");
const claude = { fiveHour: { utilization: 13, resetsAt: "2026-11-05T14:00:00Z" }, sevenDay: { utilization: 51, resetsAt: "2026-11-09T00:00:00Z" }, fetchedAt: "2026-11-05T11:59:30Z" };
const codex = { fiveHour: { utilization: 20, resetsAt: "2026-11-05T15:00:00Z" }, sevenDay: { utilization: 64, resetsAt: "2026-11-10T00:00:00Z" }, fetchedAt: "2026-11-05T11:59:00Z" };

test("limits: each provider is summarised by its worst window", () => {
  const providers = header.providerLimits({ limits: claude, codexLimits: codex }, now);
  assert.deepEqual(
    providers.map((p) => [p.name, p.pct, p.level]),
    [
      ["Claude", 51, "cool"],
      ["Codex", 64, "warm"],
    ],
  );
  assert.deepEqual(providers[1].windows.map((w) => w.pct), [20, 64]);
});

test("limits: without Codex limits only Claude is listed, and without any a dash", () => {
  assert.deepEqual(header.providerLimits({ limits: claude }, now).map((p) => p.name), ["Claude"]);
  const none = header.providerLimits({}, now);
  assert.equal(none.length, 1);
  assert.equal(none[0].pct, null);
});

test("limits: an old Codex reading is stale whatever Claude's error says", () => {
  const old = header.providerLimits({ limits: claude, codexLimits: { ...codex, fetchedAt: "2026-11-05T11:00:00Z" } }, now);
  assert.equal(old[1].level, "stale");
  const fresh = header.providerLimits({ limits: claude, usageError: "keychain", codexLimits: codex }, now);
  assert.equal(fresh[0].level, "stale");
  assert.equal(fresh[1].level, "warm");
});

// A row of capsules cannot grow with the models: the window's capsule names the
// busiest, and its menu lists them all (web/tests/limitslist.test.js).
test("limits: the window capsule carries the busiest provider", () => {
  assert.deepEqual(
    header.limitsOf({ limits: claude, codexLimits: codex }, now).map((l) => [l.label, l.pct]),
    [["Codex", 64]],
  );
});

test("limits: the button names both providers and the menu shows every window", () => {
  const snap = { limits: claude, codexLimits: codex };
  const button = header.limitsButtonHTML(snap, now, false);
  assert.match(button, /Claude 51%/);
  assert.match(button, /Codex 64%/);
  assert.match(button, /aria-expanded="false"/);
  // The label is what VoiceOver reads instead of the content: it carries the values.
  assert.match(button, /aria-label="[^"]*Claude 51%, Codex 64%"/);
  const table = header.limitsTableHTML(snap, now);
  for (const pct of ["13%", "51%", "20%", "64%"]) assert.match(table, new RegExp(pct));
});

// The bar's limits menu is the window's own (T-226): a system menu over every
// panel, built from the same models, windows and words as the page's table.
test("limits: the window's menu is every model, busiest first, with its windows", () => {
  const menu = header.limitsMenuOf({ limits: claude, codexLimits: codex }, now);
  assert.deepEqual(menu.models.map((m) => m.name), ["Codex", "Claude"], "the busiest first");
  const [codexModel] = menu.models;
  assert.equal(codexModel.level, "warm");
  assert.match(codexModel.kind, /5 h and a week/);
  assert.deepEqual(codexModel.rows.map((r) => [r.title, r.text, r.pct, r.level]), [
    ["5 hours", "20%", 20, "cool"],
    ["7 days", "64%", 64, "warm"],
  ]);
  assert.match(codexModel.rows[0].note, /^resets in /);
  assert.match(menu.updated, /^updated Codex: .* · Claude: /);
});

test("limits: a window with no number is a dash in the window's menu", () => {
  const menu = header.limitsMenuOf({}, now);
  assert.deepEqual(menu.models.map((m) => m.name), ["Claude"]);
  assert.deepEqual(menu.models[0].rows.map((r) => [r.text, r.pct, r.note]), [["—", null, ""], ["—", null, ""]]);
});
