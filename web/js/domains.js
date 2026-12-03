// The two windows that make and change the operator's domains (internal/
// domains): "New domain" from the session column's head, and a domain's
// repositories from the + on its head. The session list draws the domains;
// these only change them, and the next snapshot shows the change.

import { createDialog } from "./dialog.js";
import { t } from "./i18n.js";
import { addDomainRepo, createDomain, deleteDomain, pickDirectory, removeDomainRepo, renameDomain, reposIn } from "./api.js";

function el(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

function button(className, text) {
  const node = el("button", className, text);
  node.setAttribute("type", "button");
  return node;
}

// activity counts, per repository, the sessions and cards the snapshot has
// in it: what tells a person which of fifty repositories they actually use.
export function activity(snap) {
  const counts = new Map();
  const bump = (repo, field) => {
    if (!repo) return;
    const c = counts.get(repo) ?? { sessions: 0, cards: 0 };
    c[field] += 1;
    counts.set(repo, c);
  };
  for (const s of snap?.sessions ?? []) bump(s.repo, "sessions");
  for (const c of snap?.cards ?? []) bump(String(c.repo ?? "").replace(/^~\/?/, "").replace(/\/+$/, ""), "cards");
  return counts;
}

function activityText(c) {
  if (!c) return "";
  const parts = [];
  if (c.cards) parts.push(`${t("domain_cards")}: ${c.cards}`);
  if (c.sessions) parts.push(`${t("domain_sessions")}: ${c.sessions}`);
  return parts.join(" · ");
}

// ownerOf is the domain a repository is in, by name, "" when none.
function ownerOf(domains, repo) {
  return domains.find((d) => (d.repos ?? []).includes(repo))?.name ?? "";
}

// byActivity puts the repositories a person works in first, then the rest
// by name.
export function byActivity(repos, counts) {
  const weight = (r) => (counts.get(r)?.sessions ?? 0) * 1000 + (counts.get(r)?.cards ?? 0);
  return [...repos].sort((a, b) => weight(b) - weight(a) || a.localeCompare(b));
}

// mountDomainDialogs puts both windows into doc's body and answers the two
// ways to open them. getSnap is the latest snapshot.
export function mountDomainDialogs(getSnap, doc = document) {
  const reposDialog = mountReposDialog(getSnap, doc);
  const newDialog = mountNewDialog(getSnap, doc, (name) => reposDialog.open(name));
  return { openNew: newDialog.open, openRepos: reposDialog.open };
}

function mountNewDialog(getSnap, doc, thenAddRepos) {
  const dialog = createDialog({ title: t("domain_new_title"), size: "wide" });
  dialog.element.className += " domain-dialog";

  const explain = el("p", "domain-explain", t("domain_explain"));
  const dirLabel = el("div", "domain-label", t("domain_dir"));
  const dirValue = el("code", "domain-dir", t("domain_dir_none"));
  const pick = button("btn btn-sm domain-pick", t("domain_pick"));
  const dirRow = el("div", "domain-row");
  dirRow.append(dirValue, pick);
  const nameLabel = el("label", "domain-label", t("domain_name"));
  const name = el("input", "domain-name");
  name.id = "domain-name";
  nameLabel.setAttribute("for", "domain-name");
  const reposHead = el("div", "domain-row");
  const reposTitle = el("span", "domain-label");
  const all = button("btn btn-sm domain-all", t("domain_clear_all"));
  reposHead.append(reposTitle, all);
  const search = el("input", "domain-search");
  search.setAttribute("type", "search");
  search.setAttribute("placeholder", t("domain_search"));
  search.setAttribute("aria-label", t("domain_search"));
  const list = el("div", "domain-list");
  const repos = el("div", "domain-repos");
  repos.append(reposHead, search, list);
  repos.hidden = true;
  const error = el("div", "setup-error domain-error");
  dialog.body.append(explain, dirLabel, dirRow, nameLabel, name, repos, error);

  const cancel = button("btn", t("domain_cancel"));
  const create = button("btn btn-primary domain-create", t("domain_create"));
  dialog.foot.append(cancel, create);
  doc.body.append(dialog.element);

  let dir = "";
  let found = [];
  const checked = new Set();
  let named = false;

  const draw = () => {
    const snap = getSnap();
    const counts = activity(snap);
    const q = search.value.trim().toLowerCase();
    list.replaceChildren();
    for (const repo of byActivity(found, counts)) {
      if (q && !repo.toLowerCase().includes(q)) continue;
      const owner = ownerOf(snap?.domains ?? [], repo);
      const row = el("label", "domain-choice");
      const box = el("input");
      box.setAttribute("type", "checkbox");
      box.checked = checked.has(repo);
      box.addEventListener("change", () => {
        if (box.checked) checked.add(repo);
        else checked.delete(repo);
        all.textContent = checked.size === found.length ? t("domain_clear_all") : t("domain_select_all");
      });
      const note = owner ? `${t("domain_in")} ${owner}` : activityText(counts.get(repo));
      row.append(box, el("code", "domain-choice-name", repo), el("span", "domain-choice-note", note));
      list.append(row);
    }
    if (found.length === 0) list.append(el("p", "domain-empty", t("domain_no_repos")));
    all.hidden = found.length === 0;
    search.hidden = found.length < 8;
    all.textContent = checked.size === found.length ? t("domain_clear_all") : t("domain_select_all");
  };

  pick.addEventListener("click", async () => {
    error.textContent = "";
    try {
      const chosen = await pickDirectory(t("domain_pick_prompt"));
      if (!chosen) return;
      dir = chosen;
      dirValue.textContent = `~/${dir}`;
      if (!named) name.value = dir.split("/").pop();
      found = await reposIn(dir);
      const domains = getSnap()?.domains ?? [];
      checked.clear();
      for (const r of found) if (!ownerOf(domains, r)) checked.add(r);
      reposTitle.textContent = `${t("domain_repos_in")} ~/${dir}`;
      repos.hidden = false;
      draw();
    } catch (err) {
      error.textContent = String(err?.message ?? err);
    }
  });
  name.addEventListener("input", () => { named = name.value.trim() !== ""; });
  search.addEventListener("input", draw);
  all.addEventListener("click", () => {
    if (checked.size === found.length) checked.clear();
    else for (const r of found) checked.add(r);
    draw();
  });
  cancel.addEventListener("click", () => dialog.close());
  create.addEventListener("click", async () => {
    if (create.disabled) return;
    create.disabled = true;
    error.textContent = "";
    const domainName = name.value.trim();
    try {
      await createDomain({ name: domainName, dir, repos: [...checked] });
      dialog.close();
      // A domain made with nothing in it goes on to having something put in.
      if (checked.size === 0) thenAddRepos(domainName, { name: domainName, dir, repos: [] });
    } catch (err) {
      error.textContent = String(err?.message ?? err);
    } finally {
      create.disabled = false;
    }
  });

  return {
    open() {
      dir = "";
      found = [];
      checked.clear();
      named = false;
      name.value = "";
      search.value = "";
      dirValue.textContent = t("domain_dir_none");
      repos.hidden = true;
      error.textContent = "";
      dialog.open();
    },
  };
}

function mountReposDialog(getSnap, doc) {
  const dialog = createDialog({ title: t("domain_repos_title"), size: "wide" });
  dialog.element.className += " domain-dialog";
  const nameLabel = el("label", "domain-label", t("domain_name"));
  const name = el("input", "domain-name");
  name.id = "domain-rename";
  nameLabel.setAttribute("for", "domain-rename");
  const rename = button("btn btn-sm domain-rename", t("domain_rename"));
  const nameRow = el("div", "domain-row");
  nameRow.append(name, rename);
  const currentLabel = el("div", "domain-label", t("domain_current"));
  const current = el("div", "domain-list domain-current");
  const search = el("input", "domain-search");
  search.setAttribute("type", "search");
  search.setAttribute("placeholder", t("domain_search"));
  search.setAttribute("aria-label", t("domain_search"));
  const offered = el("div", "domain-offered");
  const pick = button("btn btn-sm domain-pick", t("domain_pick_repo"));
  const error = el("div", "setup-error domain-error");
  dialog.body.append(nameLabel, nameRow, currentLabel, current, search, offered, pick, error);
  const remove = button("btn domain-delete", t("domain_delete"));
  const done = button("btn btn-primary", t("domain_done"));
  dialog.foot.append(remove, done);
  doc.body.append(dialog.element);

  // The domain as this window last knew it. A write here answers before the
  // snapshot that carries it, so the window keeps its own copy in step.
  let domain = null;
  let inDir = [];
  let confirming = false;

  const run = async (call) => {
    error.textContent = "";
    try {
      await call();
      draw();
    } catch (err) {
      error.textContent = String(err?.message ?? err);
    }
  };
  const add = (repo) => run(async () => {
    await addDomainRepo(domain.name, repo);
    domain.repos = [...domain.repos, repo].sort();
  });

  const section = (title, repos, counts, domains) => {
    if (repos.length === 0) return;
    offered.append(el("div", "domain-label", title));
    const box = el("div", "domain-list");
    for (const repo of repos) {
      const row = button("domain-choice domain-offer", "");
      const owner = ownerOf(domains, repo);
      const note = owner && owner !== domain.name ? `${t("domain_move_from")} ${owner}` : activityText(counts.get(repo));
      row.append(el("code", "domain-choice-name", repo), el("span", "domain-choice-note", note));
      row.addEventListener("click", () => add(repo));
      box.append(row);
    }
    offered.append(box);
  };

  const draw = () => {
    const snap = getSnap();
    const domains = snap?.domains ?? [];
    const counts = activity(snap);
    const q = search.value.trim().toLowerCase();
    const keep = (r) => !domain.repos.includes(r) && (!q || r.toLowerCase().includes(q));

    current.replaceChildren();
    if (domain.repos.length === 0) current.append(el("p", "domain-empty", t("domain_empty")));
    for (const repo of domain.repos) {
      const row = el("div", "domain-choice");
      const out = button("btn btn-sm domain-remove", t("domain_remove"));
      out.addEventListener("click", () => run(async () => {
        await removeDomainRepo(domain.name, repo);
        domain.repos = domain.repos.filter((r) => r !== repo);
      }));
      row.append(el("code", "domain-choice-name", repo), out);
      current.append(row);
    }

    offered.replaceChildren();
    const fromDir = byActivity(inDir.filter(keep), counts);
    section(`${t("domain_in_dir")} ~/${domain.dir}`, fromDir, counts, domains);
    const recent = byActivity([...counts.keys()].filter((r) => keep(r) && !fromDir.includes(r)), counts);
    section(t("domain_recent"), recent, counts, domains);
    remove.textContent = confirming ? t("domain_delete_confirm") : t("domain_delete");
  };

  const retitle = () => {
    dialog.window.querySelector(".dialog-title").textContent = `${t("domain_repos_title")} ${domain.name}`;
  };
  rename.addEventListener("click", () => run(async () => {
    const to = name.value.trim();
    if (to === "" || to === domain.name) return;
    await renameDomain(domain.name, to);
    domain.name = to;
    retitle();
  }));

  search.addEventListener("input", draw);
  pick.addEventListener("click", () => run(async () => {
    const repo = await pickDirectory(t("domain_pick_repo_prompt"));
    if (repo) {
      await addDomainRepo(domain.name, repo);
      domain.repos = [...domain.repos, repo].sort();
    }
  }));
  // Deleting asks twice, in the button itself: the domain's grouping is gone
  // after it, though no repository or session is touched.
  remove.addEventListener("click", () => {
    if (!confirming) {
      confirming = true;
      draw();
      return;
    }
    run(async () => {
      await deleteDomain(domain.name);
      dialog.close();
    });
  });
  done.addEventListener("click", () => dialog.close());

  return {
    async open(domainName, known) {
      const found = (getSnap()?.domains ?? []).find((d) => d.name === domainName) ?? known;
      if (!found) return;
      domain = { name: found.name, dir: found.dir ?? "", repos: [...(found.repos ?? [])] };
      confirming = false;
      search.value = "";
      inDir = [];
      name.value = domain.name;
      error.textContent = "";
      retitle();
      draw();
      dialog.open();
      if (domain.dir) {
        try {
          inDir = await reposIn(domain.dir);
          draw();
        } catch (err) {
          error.textContent = String(err?.message ?? err);
        }
      }
    },
  };
}
