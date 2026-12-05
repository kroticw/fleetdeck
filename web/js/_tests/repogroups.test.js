// web/js/_tests/repogroups.test.js
//
// The running sessions are grouped by the repository each works in
// (SessionView.repo), so a person sees where every session is at a glance.

import test from "node:test";
import assert from "node:assert/strict";
import { groupByRepo, sessionGroups, marqueeSeconds, byOrder, moveKey, foldedStripHtml, renderSessions, toggleRepoFold } from "../sessions.js";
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

test("a stopped session sits in its repository, below the running ones, and folds away with it", async () => {
  const snap = {
    sessions: [
      { short: "aa11", name: "running", lifecycle: "live", state: "working", needs: "", repo: "vpn/ksh-client" },
      { short: "bb22", name: "stopped", lifecycle: "stopped", repo: "vpn/ksh-client" },
      { short: "cc33", name: "stopped elsewhere", lifecycle: "stopped", repo: "homelab/infra" },
    ],
  };
  let { root, dom } = await list(snap);
  let html = root.innerHTML;
  const at = (s) => html.indexOf(s);
  assert.ok(at('data-repo="vpn/ksh-client"') < at('data-short="aa11"'));
  assert.ok(at('data-short="aa11"') < at('class="sgone sgone-stopped" data-short="bb22"'), "stopped below running, in the same group");
  assert.ok(at('data-repo="homelab/infra"') < at('data-short="cc33"'), "a repository with only stopped sessions has its group");
  assert.match(html, /data-repo="homelab\/infra"[^>]*>[\s\S]*?<span class="repo-group-stopped">1 stopped<\/span>/);
  assert.ok(!/data-repo="homelab\/infra"[^>]*>[^]*?<span class="kcount">0</.test(html.slice(0, html.indexOf("cc33"))), "no running count of nothing");
  assert.ok(!html.includes(">Stopped <"), "no separate stopped section");
  dom.restore();

  const storage = new MemoryStorage();
  toggleRepoFold("homelab/infra", storage);
  ({ root, dom } = await list(snap, storage));
  html = root.innerHTML;
  assert.ok(!html.includes('data-short="cc33"'), "folding the repository puts its stopped sessions away");
  dom.restore();
});

test("a group's stopped sessions fold on their own, leaving its running ones open", async () => {
  const snap = {
    sessions: [
      { short: "aa11", name: "running", lifecycle: "live", state: "working", needs: "", repo: "vpn/ksh-client" },
      { short: "bb22", name: "stopped", lifecycle: "stopped", repo: "vpn/ksh-client" },
    ],
  };
  let { root, dom } = await list(snap);
  assert.match(root.innerHTML, /<button type="button" class="stopped-head" data-fold="stopped:vpn\/ksh-client" aria-expanded="true">/);
  dom.restore();

  const storage = new MemoryStorage();
  toggleRepoFold("stopped:vpn/ksh-client", storage);
  ({ root, dom } = await list(snap, storage));
  const html = root.innerHTML;
  assert.ok(html.includes('data-short="aa11"'), "the running session stays");
  assert.ok(!html.includes('data-short="bb22"'), "the stopped one is folded away");
  assert.match(html, /data-fold="stopped:vpn\/ksh-client" aria-expanded="false">[\s\S]*?1 stopped/, "and still counted");
  dom.restore();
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
    { short: "dd44", name: "client question", lifecycle: "live", state: "blocked", needs: "which branch?", waiting: "yes", repo: "vpn/ksh-client" },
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
  assert.match(html, /<button type="button" class="repo-group-head" data-repo="vpn\/ksh-client" aria-expanded="true"[ >]/);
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
  assert.match(head, /class="repo-group-waiting">[^<]*1</, "a folded group never hides a question");
  assert.ok(html.includes('data-short="aa11"'), "the other groups stay open");
  dom.restore();
});

// --- domains ---

const DOMAINS = [
  { name: "Homelab", dir: "homelab", repos: ["homelab/infra"] },
  { name: "VPN", dir: "vpn", repos: ["vpn/docs", "vpn/ksh-client"] },
];

test("domains come first, by name, holding their repositories; the rest stand alone", () => {
  const groups = sessionGroups([
    { short: "a", repo: "vpn/ksh-client" },
    { short: "b", repo: "opensource/fleetdeck" },
    { short: "c", repo: "vpn" },
    { short: "d" },
  ], DOMAINS);
  assert.deepEqual(groups.map((g) => g.key), ["domain:Homelab", "domain:VPN", "opensource/fleetdeck", ""]);
  const vpn = groups[1];
  assert.deepEqual(vpn.own.map((s) => s.short), ["c"], "a session in the domain's own folder belongs to the domain itself");
  assert.deepEqual(vpn.subs.map((g) => g.repo), ["vpn/ksh-client"], "only repositories with sessions get a subgroup");
  assert.deepEqual(vpn.sessions.map((s) => s.short), ["c", "a"]);
  assert.equal(groups[0].sessions.length, 0, "a domain with nothing running is still listed, to reach its +");
});

test("a domain's head carries its count, its waiting and its + button", async () => {
  const { root, dom } = await list({
    domains: DOMAINS,
    sessions: [
      { short: "dd44", name: "client question", lifecycle: "live", state: "blocked", needs: "which branch?", waiting: "yes", repo: "vpn/ksh-client" },
      { short: "ee55", name: "router", lifecycle: "live", state: "working", needs: "", repo: "vpn" },
    ],
  });
  const html = root.innerHTML;
  assert.match(html, /class="domain-group-head" data-fold="domain:VPN" aria-expanded="true"/);
  assert.match(html, /class="btn btn-icon btn-sm domain-add" data-domain="VPN"/);
  const at = (s) => html.indexOf(s);
  const own = html.indexOf('class="domain-repo-head" title="~/vpn"');
  const client = html.indexOf('class="domain-repo-head" title="~/vpn/ksh-client"');
  assert.ok(at('data-fold="domain:VPN"') < own, "the domain's own sessions come first");
  assert.ok(own < at('data-short="ee55"'), "under a head naming the domain's folder, never above every head");
  assert.ok(at('data-short="ee55"') < client);
  assert.ok(client < at('data-short="dd44"'));
  assert.match(html, /class="btn btn-icon btn-sm domain-new" aria-label="[^"]+"[^>]*><svg/, "a domain is made from the column's head, by a round icon named for a screen reader");
  dom.restore();
});

test("folding again opens the group", () => {
  const storage = new MemoryStorage();
  assert.ok(toggleRepoFold("x/y", storage).has("x/y"));
  assert.ok(!toggleRepoFold("x/y", storage).has("x/y"));
});

test("a longer overflow scrolls for longer, at a reading pace", () => {
  assert.equal(marqueeSeconds(0), 0, "a name that fits does not move");
  assert.ok(marqueeSeconds(200) > marqueeSeconds(40));
  assert.ok(marqueeSeconds(40) >= 2, "even a short scroll has time to be read at both ends");
});

// --- order by hand ---

test("a saved order comes first, the rest keep the order they came in", () => {
  const items = ["a", "b", "c", "d"].map((k) => ({ k }));
  assert.deepEqual(byOrder(items, (i) => i.k, ["c", "gone", "a"]).map((i) => i.k), ["c", "a", "b", "d"]);
  assert.deepEqual(byOrder(items, (i) => i.k, undefined).map((i) => i.k), ["a", "b", "c", "d"]);
});

test("a dropped key lands before or after the one it was dropped on", () => {
  assert.deepEqual(moveKey(["a", "b", "c"], "c", "a", false), ["c", "a", "b"]);
  assert.deepEqual(moveKey(["a", "b", "c"], "a", "c", true), ["b", "c", "a"]);
  assert.deepEqual(moveKey(["a", "b", "c"], "b", "b", true), ["a", "b", "c"], "on itself it stays");
});

test("the list follows the order a person dragged: groups, repositories in a domain, sessions in a repository", async () => {
  const storage = new MemoryStorage();
  storage.setItem("fleetdeck-session-order", JSON.stringify({
    top: ["opensource/fleetdeck", "domain:VPN"],
    subs: { "domain:VPN": ["vpn/ksh-client", "vpn/docs"] },
    sessions: { "domain:VPN/vpn/ksh-client": ["bb22", "aa11"] },
  }));
  const { root, dom } = await list({
    domains: [{ name: "VPN", dir: "vpn", repos: ["vpn/docs", "vpn/ksh-client"] }],
    sessions: [
      { short: "aa11", name: "one", lifecycle: "live", state: "working", needs: "", repo: "vpn/ksh-client" },
      { short: "bb22", name: "two", lifecycle: "live", state: "working", needs: "", repo: "vpn/ksh-client" },
      { short: "cc33", name: "docs", lifecycle: "live", state: "working", needs: "", repo: "vpn/docs" },
      { short: "dd44", name: "fleet", lifecycle: "live", state: "working", needs: "", repo: "opensource/fleetdeck" },
    ],
  }, storage);
  const html = root.innerHTML;
  const at = (s) => html.indexOf(s);
  assert.ok(at('data-repo="opensource/fleetdeck"') < at('data-fold="domain:VPN"'), "a group dragged above a domain stays there");
  assert.ok(at('title="~/vpn/ksh-client"') < at('title="~/vpn/docs"'), "repositories in a domain in the dragged order");
  assert.ok(at('data-short="bb22"') < at('data-short="aa11"'), "sessions in a repository in the dragged order");
  assert.match(html, /data-short="aa11" data-state="working" draggable="true" data-drag="session" data-drag-scope="domain:VPN\/vpn\/ksh-client" data-drag-key="aa11"/);
  assert.match(html, /class="repo-group-head" data-repo="opensource\/fleetdeck" aria-expanded="true" draggable="true" data-drag="group" data-drag-scope="top" data-drag-key="opensource\/fleetdeck"/);
  assert.match(html, /class="domain-repo-head" title="~\/vpn\/ksh-client" draggable="true" data-drag="sub" data-drag-scope="domain:VPN" data-drag-key="vpn\/ksh-client"/);
  dom.restore();
});
