// web/js/_tests/repogroups.test.js
//
// The running sessions are grouped by the repository each works in
// (SessionView.repo), so a person sees where every session is at a glance.

import test from "node:test";
import assert from "node:assert/strict";
import { groupByRepo, goneRowHtml, foldedStripHtml, renderSessions, toggleRepoFold } from "../sessions.js";
import { installDOM, settle } from "../../tests/fake-dom.js";

globalThis.navigator ??= { language: "en" };

class MemoryStorage {
  constructor() { this.items = new Map(); }
  getItem(key) { return this.items.has(key) ? this.items.get(key) : null; }
  setItem(key, value) { this.items.set(key, String(value)); }
}

test("groups are ordered by repository, with the sessions in none last", () => {
  const groups = groupByRepo([
    { short: "a", repo: "vpn/ksh-client" },
    { short: "b" },
    { short: "c", repo: "homelab/infra" },
    { short: "d", repo: "vpn/ksh-client" },
  ]);
  assert.deepEqual(groups.map((g) => g.repo), ["homelab/infra", "vpn/ksh-client", ""]);
  assert.deepEqual(groups[1].sessions.map((s) => s.short), ["a", "d"], "the given order holds inside a group");
});

test("a stopped row names its repository", () => {
  const html = goneRowHtml({ short: "aa11", name: "n", lifecycle: "stopped", repo: "vpn/ksh-client" });
  assert.match(html, /class="srepo"[^>]*>vpn\/ksh-client</);
  assert.ok(!goneRowHtml({ short: "bb22", name: "n", lifecycle: "stopped" }).includes("srepo"),
    "no repository is no chip, not an empty one");
});

test("the folded strip keeps the groups' order and divides them", () => {
  const html = foldedStripHtml([
    { short: "aa11", name: "one", repo: "vpn/ksh-client", needs: "" },
    { short: "bb22", name: "two", repo: "homelab/infra", needs: "" },
  ], new Set());
  assert.ok(html.indexOf('data-session="bb22"') < html.indexOf('data-session="aa11"'), "homelab before vpn");
  assert.match(html, /class="sfold-sep" title="vpn\/ksh-client"/);
  assert.ok(!html.includes('sfold-sep" title="homelab/infra'), "nothing divides the first group from the count");
});

// --- the list ---

class ListSocket {
  constructor() { this.onmessage = null; listSocket = this; }
  close() {}
  push(snapshot) { this.onmessage?.({ data: JSON.stringify(snapshot) }); }
}
let listSocket = null;
globalThis.WebSocket = ListSocket;
globalThis.location = { protocol: "http:", host: "127.0.0.1:7777" };

async function list(snapshot, storage = new MemoryStorage()) {
  const dom = installDOM();
  const store = await import("../store.js");
  store.connect();
  const main = dom.element("main");
  const root = dom.element("aside");
  main.appendChild(root);
  renderSessions(root, () => {}, () => {}, { storage });
  listSocket.push(snapshot);
  await settle();
  return { root, dom };
}

const SNAP = {
  sessions: [
    { short: "aa11", name: "fleet work", lifecycle: "live", state: "working", needs: "", repo: "opensource/fleetdeck" },
    { short: "bb22", name: "client work", lifecycle: "live", state: "working", needs: "", repo: "vpn/ksh-client" },
    { short: "cc33", name: "home network", lifecycle: "live", state: "working", needs: "" },
    { short: "dd44", name: "client question", lifecycle: "live", state: "blocked", needs: "which branch?", repo: "vpn/ksh-client" },
  ],
};

test("each running session sits under its repository's head, waiting first", async () => {
  const { root, dom } = await list(SNAP);
  const html = root.innerHTML;
  const at = (s) => html.indexOf(s);
  assert.ok(at('data-repo="opensource/fleetdeck"') < at('data-short="aa11"'));
  assert.ok(at('data-short="aa11"') < at('data-repo="vpn/ksh-client"'));
  assert.ok(at('data-repo="vpn/ksh-client"') < at('data-short="dd44"'));
  assert.ok(at('data-short="dd44"') < at('data-short="bb22"'), "the waiting one leads its group");
  assert.ok(at('data-short="bb22"') < at('data-repo=""'), "no repository comes last");
  assert.ok(at('data-repo=""') < at('data-short="cc33"'));
  assert.match(html, /<button type="button" class="repo-group-head" data-repo="vpn\/ksh-client" aria-expanded="true">/);
  dom.restore();
});

test("a folded group hides its rows and still says who is waiting", async () => {
  const storage = new MemoryStorage();
  toggleRepoFold("vpn/ksh-client", storage);
  const { root, dom } = await list(SNAP, storage);
  const html = root.innerHTML;
  assert.match(html, /data-repo="vpn\/ksh-client" aria-expanded="false"/);
  assert.ok(!/<article[^>]*data-short="(dd44|bb22)"/.test(html), "the folded group's rows are not drawn");
  const head = html.slice(html.indexOf('data-repo="vpn/ksh-client"'), html.indexOf('data-repo=""'));
  assert.match(head, /sbadge-waiting[^>]*>[^<]*1</, "a folded group never hides a question");
  assert.ok(html.includes('data-short="aa11"'), "the other groups stay open");
  dom.restore();
});

test("folding again opens the group", () => {
  const storage = new MemoryStorage();
  assert.ok(toggleRepoFold("x/y", storage).has("x/y"));
  assert.ok(!toggleRepoFold("x/y", storage).has("x/y"));
});
