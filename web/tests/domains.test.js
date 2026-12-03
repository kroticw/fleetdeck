// The windows that make and change domains (web/js/domains.js).

import test from "node:test";
import assert from "node:assert/strict";

import { installDOM, fireEvent, settle } from "./fake-dom.js";
import { activity, byActivity, mountDomainDialogs } from "../js/domains.js";

globalThis.navigator ??= { language: "en" };

test("activity counts sessions and cards per repository, whatever way a card spells it", () => {
  const counts = activity({
    sessions: [{ repo: "vpn/a" }, { repo: "vpn/a" }, {}],
    cards: [{ repo: "~/vpn/a/" }, { repo: "vpn/b" }, { repo: "" }],
  });
  assert.deepEqual(counts.get("vpn/a"), { sessions: 2, cards: 1 });
  assert.deepEqual(counts.get("vpn/b"), { sessions: 0, cards: 1 });
  assert.equal(counts.size, 2);
});

test("the repositories a person works in come first", () => {
  const counts = new Map([["z", { sessions: 1, cards: 0 }], ["m", { sessions: 0, cards: 30 }]]);
  assert.deepEqual(byActivity(["a", "m", "z", "b"], counts), ["z", "m", "a", "b"]);
});

test("a domain's window lists its repositories, offers the rest and adds one on a press", async () => {
  const dom = installDOM();
  const calls = [];
  globalThis.fetch = async (url, init = {}) => {
    calls.push({ url, method: init.method ?? "GET", body: init.body });
    if (url.startsWith("/api/repos")) return { status: 200, json: async () => ({ repos: ["vpn/a", "vpn/b"] }) };
    return { status: 204, json: async () => null };
  };
  const snap = {
    domains: [{ name: "VPN", dir: "vpn", repos: ["vpn/a"] }, { name: "Home", repos: ["home/x"] }],
    sessions: [{ repo: "home/x" }],
    cards: [],
  };
  const { openRepos } = mountDomainDialogs(() => snap, dom.document);
  await openRepos("VPN");
  await settle();

  const text = dom.document.body.textContent;
  assert.ok(text.includes("vpn/a"), "the domain's own repository is listed");
  assert.ok(text.includes("vpn/b"), "the folder's other repository is offered");
  assert.ok(text.includes("move from Home"), "a repository of another domain is offered as a move");

  const offer = [...dom.document.body.querySelectorAll(".domain-offer")].find((b) => b.textContent.includes("vpn/b"));
  fireEvent(offer, "click");
  await settle();
  const add = calls.find((c) => c.method === "POST");
  assert.equal(add.url, "/api/domains/VPN/repos");
  assert.deepEqual(JSON.parse(add.body), { repo: "vpn/b" });

  const name = dom.document.body.querySelector(".domain-name");
  assert.equal(name.value, "VPN", "the name field starts on the domain's name");
  name.value = "Network";
  fireEvent(dom.document.body.querySelector(".domain-rename"), "click");
  await settle();
  const rename = calls.find((c) => c.method === "PATCH");
  assert.equal(rename.url, "/api/domains/VPN");
  assert.deepEqual(JSON.parse(rename.body), { name: "Network" });
  assert.ok(dom.document.body.textContent.includes("Repositories of Network"), "the title follows the new name");
  dom.restore();
});
