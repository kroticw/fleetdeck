// Session list column.
//
// Renders every session the daemon knows about, split into three states that
// must never be conflated (internal/daemon/types.go, Session.Waiting /
// Session.Stalled):
//
//   - Waiting:  a person must answer before the session can move. Sorted to
//     the top and given a strong highlight — the point of the panel is that
//     these cannot be missed.
//   - Stalled:  stopped for a reason no answer fixes (usage limit, login,
//     API error, rate limit), or stopped with only a bare flag and no words.
//     Gets its own quiet marker. Never sorted to the top with Waiting, never
//     styled the same as Waiting — the whole point of the split is that
//     "needs a person right now" and "stopped on its own" are different
//     situations.
//   - Neither: running normally.
//
// There is no `id`/`status`/`title` field on a session (see snapshot.go /
// daemon/types.go) — `short` is the identity used for onSelect, `needs` /
// `state` / `tempo` / `dying` decide Waiting/Stalled, and `detail` is the
// only field that still explains a flags-only Stalled session.
import { subscribe } from "./store.js";
import { t } from "./i18n.js";
import { envelopeText, incomingMessage, incomingText } from "./envelope.js";
import { setSessionLabel, resumeSession } from "./api.js";
import { createStalledTracker } from "./header.js";
import { SESSIONS_KEYS } from "./columnwidth.js";
import { mountColumnResize } from "./columnresize.js";
import { isMultiFleet, groupSessions, switchFleet } from "./fleet.js";
import { pageStorage } from "./buildcheck.js";
import { isLive, isResumable } from "./lifecycle.js";
import { sessionMarks } from "./initials.js";
import { isWaiting, isWaitingUnknown, isLeftUnanswered } from "./needs.js";
import { cardNumberHTML } from "./cardnumber.js";
import { capture, play, reducedMotion, viewportOf } from "./flip.js";
import { mountDomainDialogs } from "./domains.js";

// The text explaining *why* a session isn't moving. Where needs has words, they
// are the words that matter. Where it has none -- a flags-only Stalled session,
// or a session whose source never spoke at all -- detail is the only field left
// that can say anything, and it is shown instead.
//
// fallBackToDetail is the caller's decision, not a fresh check here (see
// rowHtml): a flag-only stall not yet counted by the tracker must not show
// detail either, or the row would carry a "why it stopped" reason for a stop the
// badge itself does not yet claim happened.
//
// A detail that is a message sent to the session is not a reason at all: it is
// somebody else's words, which the daemon leaves there until the session speaks
// (see envelope.js, incomingMessage). The row shows it as incoming instead.
function reasonText(s, fallBackToDetail) {
  if (fallBackToDetail && !s.needs) return incomingMessage(s.detail) ? "" : s.detail || "";
  return s.needs || "";
}

function escapeHtml(value) {
  return String(value ?? "")
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#39;");
}

// silentFor is nanoseconds since the session last said anything -- its last own line
// in the transcript, not the last line anyone wrote there (internal/transcript.Voice).
// Zero is not "silent for zero time" — it means no transcript exists yet, so
// nothing has been measured. That must render as unknown, never as "0m" or
// as if the session were freshly active.
function silentLabel(silentForNs) {
  if (!silentForNs) return t("silent_unmeasured");
  const seconds = silentForNs / 1e9;
  if (seconds < 60) return `${Math.max(1, Math.round(seconds))}s`;
  const minutes = seconds / 60;
  if (minutes < 60) return `${Math.floor(minutes)}m`;
  const hours = minutes / 60;
  if (hours < 24) return `${Math.floor(hours)}h`;
  const days = hours / 24;
  return `${Math.floor(days)}d`;
}

// Context occupancy bar. ctx may be entirely absent (Go omitempty) — that
// renders as unknown, never as a 0% bar, which would falsely claim the
// session's context is empty. No `percent` field exists on the wire; it is
// computed here from tokens/window.
//
// No inline style="..." anywhere (CSP is style-src 'self', which silently
// drops inline styles with no visible error). The percentage travels as a
// data-pct attribute; callers must apply it via .style.width after the
// markup lands in the DOM (see applyContextWidths below).
function contextBarHtml(ctx) {
  if (!ctx || !ctx.window || ctx.window <= 0) {
    return `<div class="ctx ctx-unknown">${escapeHtml(t("context"))}: ${escapeHtml(t("context_unknown"))}</div>`;
  }
  const pct = (ctx.tokens / ctx.window) * 100;
  const rounded = Math.round(pct);
  const clamped = Math.max(0, Math.min(rounded, 100));
  const level = rounded >= 80 ? "hot" : rounded >= 50 ? "warm" : "cool";
  // <abbr> rather than <span>: the tilde IS an abbreviation, and marking it as
  // one is what makes its expansion available to a screen reader instead of
  // only to a mouse. The tilde stays — it is the honest difference between a
  // measured value and one estimated from the transcript, and dropping it would
  // pass an estimate off as a reading.
  const mark = ctx.estimated
    ? ` <abbr class="est" title="${escapeHtml(t("estimated"))}">~</abbr>`
    : "";
  // The label is text in the row, not a tooltip. A bare "56%" beside a session
  // is honest and unreadable: nothing on screen said what was measured, and a
  // number whose unit is only reachable by hovering is not reachable for
  // someone who does not hover. It is the same word the unknown state already
  // used — which meant the label appeared exactly where there was nothing to
  // label, and vanished where there was.
  return `
    <div class="ctx ctx-${level}">
      <span class="ctx-label">${escapeHtml(t("context"))}</span>
      <span class="ctx-track"><i class="ctx-fill" data-pct="${clamped}"></i></span>
      <span class="ctx-pct">${rounded}%${mark}</span>
    </div>`;
}

// CSP-safe width application: direct CSSOM property assignment is not
// affected by style-src, unlike a style="" attribute or .style.cssText.
function applyContextWidths(root) {
  for (const fill of root.querySelectorAll(".ctx-fill[data-pct]")) {
    fill.style.width = `${fill.dataset.pct}%`;
  }
}

// stalledNow is the row's own Stalled verdict, already decided by the same
// createStalledTracker the header's counter shares -- see the header.js
// import above and renderSessions' own use of it below. Never recomputed
// here from needs.js's isStalled(s) directly: that per-instant check is what put a
// "Stalled" badge on a session's very first blocked tick, several times an
// hour, for as long as its conversation with the orchestrator ran -- the
// header's own counter, watching the same session through the same
// tracker, said "0 stalled" in the same screenshot. Omitting stalledNow
// (every existing caller that is not testing the badge itself) reads as
// false, matching a session that has not been through the tracker at all.
// The not-known badge has two causes and says which. A source that never reports
// whether anyone is waiting gets "not reported". A session that has owed its next move,
// silent, past the limit gets "not answering" -- and the call's name instead, when the
// transcript shows the call it is inside. That is the one fact the panel has about it,
// stated as a fact, never as a guess about why; and a call is named only when it is on
// disk, because Claude Code writes some calls only once they return, and naming one
// nobody can see would be a precise lie. Both causes are the same verdict and the same
// badge class, so every counter that reads isWaitingUnknown treats them alike.
function unknownBadge(s) {
  if (isLeftUnanswered(s)) {
    const hint = escapeHtml(t("waiting_unanswered_hint"));
    if (s.inCall) {
      const label = `${t("waiting_in_call")} ${s.inCall.tool}`;
      return `<span class="sbadge sbadge-unknown sbadge-unanswered sbadge-incall" title="${hint}">${escapeHtml(label)}</span>`;
    }
    return `<span class="sbadge sbadge-unknown sbadge-unanswered" title="${hint}">${escapeHtml(t("waiting_unanswered"))}</span>`;
  }
  return `<span class="sbadge sbadge-unknown" title="${escapeHtml(t("waiting_unknown_hint"))}">${escapeHtml(t("waiting_unknown"))}</span>`;
}

// How long a start may take before its row says it is taking longer than
// usual. A start from the board is 1.5 to 3.3 seconds when nothing is wrong
// (T-159, measured over the board's own history).
export const STARTING_SLOW_MS = 5000;

// The resume control's icon: a play triangle, in the text's colour. Its words
// are the button's accessible name and title.
const RESUME_ICON = `<svg width="12" height="12" viewBox="0 0 12 12" aria-hidden="true"><path d="M3.5 2.2v7.6L9.8 6z" fill="currentColor"></path></svg>`;

// The new-domain control's icon: a folder with a plus, so it does not read as
// the + on a domain's head, which adds a repository.
const DOMAIN_NEW_ICON = `<svg width="15" height="15" viewBox="0 0 16 16" aria-hidden="true"><path d="M1.75 4.25h4.5l1.5 1.5h6.5v7.5H1.75z" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linejoin="round"></path><path d="M8 7.5v4M6 9.5h4" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"></path></svg>`;

// marqueeSeconds is how long a name that overflows its line by shift pixels
// takes to scroll to its end and back: 40 px a second each way, plus a pause
// at both ends (fd-marquee's flat stretches) to read what is there.
export function marqueeSeconds(shift) {
  if (shift <= 1) return 0;
  return Math.round(((shift / 40) * 2 + 1.6) * 10) / 10;
}

// The names that scroll on hover when they do not fit: a session's, a
// repository's and a domain's.
const MARQUEE_NAMES = ".sname, .repo-group-name, .domain-group-name";

// How long a click on a session's name waits for a second one before it
// opens the session: macOS's default double-click interval is about this.
const DOUBLE_CLICK_MS = 300;

// startingBadge is the ring and the word a start is drawn with, on a row of
// its own or on the session's once the daemon lists it.
function startingBadge() {
  return `<span class="sbadge sbadge-starting" role="status"><i class="sspin" aria-hidden="true"></i>${escapeHtml(t("session_starting"))}</span>`;
}

function startingSlowHtml(starting) {
  return starting?.slow ? `<div class="sstarting-slow">${escapeHtml(t("session_starting_slow"))}</div>` : "";
}

// startingRowHtml is a start the daemon lists nothing for yet: the card it is
// for, by number and title, and the ring. No data-short — there is no session
// behind it to open.
export function startingRowHtml(start, card, slow) {
  const name = card ? [card.id, card.title].filter(Boolean).join(" ") : String(start.card).split("/").pop();
  return `
    <article class="srow srow-starting" data-start="${escapeHtml(start.card)}">
      <div class="srow-head">
        <span class="sname">${escapeHtml(name)}</span>
        ${startingBadge()}
      </div>
      ${startingSlowHtml({ slow })}
    </article>`;
}

// sessionFlipKeys is how flip.js follows the list's rows from one drawing to
// the next: a session by its short id, a start by its card. One group for the
// whole list: a session that rose to the top changed its place in it.
export const sessionFlipKeys = {
  keyOf: (n) => n.dataset?.short || (n.dataset?.start ? `start:${n.dataset.start}` : ""),
  groupOf: () => "sessions",
};

// The words a row says its state in, by the state its dot is drawn in.
const STATE_WORDS = {
  waiting: "dock_state_waiting",
  stalled: "dock_state_stalled",
  starting: "session_state_starting",
  idle: "session_state_idle",
  working: "dock_state_working",
};

// The control that opens a session's card, in its row's head: the number and
// an arrow. The word "card" is its accessible name and its title rather than
// on screen, which keeps a row short; the full path stays in the title.
function cardButtonHtml(s) {
  return s.cardPath
    ? `<button type="button" class="scard" data-card="${escapeHtml(s.cardPath)}" aria-label="${escapeHtml(t("open_card"))} ${escapeHtml(s.cardId ?? "")}" title="${escapeHtml(t("open_card_hint"))}: ${escapeHtml(s.cardPath)}">${cardNumberHTML(s.cardId)} &#8599;</button>`
    : "";
}

export function rowHtml(s, stalledNow, starting, drag = "") {
  const waiting = isWaiting(s);
  const stalled = Boolean(stalledNow);
  // A source that never said whether anyone is waiting. This gets a marker of its
  // own and none of the waiting row's emphasis: nobody established that a person
  // is needed here, so it must not shout -- but drawing nothing at all would say
  // the panel looked and found nobody, which is the claim this whole change exists
  // to stop making. The same distinction .ctx-unknown already makes for the context
  // estimate: not known is shown, never rendered as zero.
  const unknown = isWaitingUnknown(s);
  const classes = ["srow"];
  if (waiting) classes.push("srow-waiting");
  if (stalled) classes.push("srow-stalled");

  // At most one badge, the most specific thing that can honestly be said: a definite
  // question first; then a session left unanswered; then a stop that needs no answer;
  // then "not reported". A session a source never reports on can also be flag-only
  // stalled, and stalled says more than "not reported", so it wins there. A session
  // left unanswered is the other way round: a frozen session was seen holding state
  // "blocked" throughout, so the stall tracker counts it too, and a bare flag -- with
  // the last message sent to it standing in as the reason -- says less than the move it
  // has owed for sixteen minutes. A stall in words never gets here: words make waiting
  // "no", not unknown.
  const leftUnanswered = unknown && isLeftUnanswered(s);
  // A question outranks a start: it needs a person, and a start does not.
  const badge = waiting
    ? `<span class="sbadge sbadge-waiting">${escapeHtml(t("waiting"))}</span>`
    : starting
      ? startingBadge()
      : leftUnanswered
      ? unknownBadge(s)
      : stalled
        ? `<span class="sbadge sbadge-stalled">${escapeHtml(t("stalled"))}</span>`
        : unknown
          ? unknownBadge(s)
          : "";

  // The reason is clipped to a few lines by the stylesheet, with the whole of
  // it in title. A reason can be a paragraph as often as a phrase, and an
  // unclipped one pushes every session below it off the screen. Clipping in
  // CSS rather than by substring keeps the cut at the column's real width and
  // keeps the text itself intact -- spec 3.1 wants a session's own words carried
  // verbatim because a person has to read them, so they have to stay reachable
  // here rather than only in the daemon.
  const raw = waiting || stalled || unknown ? reasonText(s, stalled || unknown) : "";
  // The envelope comes off, and nothing else does. What a session says about
  // why it stopped is carried verbatim (spec 3.1) because a person decides from
  // its exact words whether they are being called — so this is NOT rendered as
  // markdown, unlike a conversation step. Stripping the tag is not a paraphrase:
  // every word that was inside it is still here, in order.
  //
  // The title keeps the text exactly as the daemon wrote it, envelope included,
  // so nothing is out of reach.
  const reason = envelopeText(raw);
  const reasonHtml = reason
    ? `<div class="sreason" title="${escapeHtml(raw)}">${escapeHtml(reason)}</div>`
    : "";

  // Where the row would have shown detail and detail is a message sent to the
  // session, the message is still worth seeing — it may be exactly what the
  // session has not answered — but as what it is: signed as incoming, with its
  // sender, on a line of its own and never in the reason's place.
  const letter = (stalled || unknown) && !s.needs ? incomingMessage(s.detail) : null;
  const incomingHtml = letter
    ? `<div class="sincoming" title="${escapeHtml(s.detail)}">${escapeHtml(incomingText(letter))}</div>`
    : "";

  // label is the operator's own name for the session (internal/config's
  // session_labels, written through PATCH /api/sessions/{id}/label) and
  // wins when set; name is whatever the daemon itself reports; short is
  // what is left when neither exists — never blank, never invented.
  const name = s.label || s.name || s.short || "";
  // A button, because it does something. It used to be a <div> with no handler:
  // a click on it bubbled to the row and opened the SESSION, while its tooltip
  // showed the path to a CARD. That is worse than unreachable — it promised one
  // action and performed another, and only because the absence of code was
  // masked by the parent's behaviour. Nothing in the file said so; only
  // pressing it did.
  //
  const cardHtml = cardButtonHtml(s);

  const costHtml =
    s.costUSD !== undefined && s.costUSD !== null
      ? `<span class="scost">$${s.costUSD.toFixed(2)}</span>`
      : "";

  // The name is renamed the way Finder renames a file: a double click on it,
  // or Enter while it has the focus (renderSessions). A single click on it
  // still opens the session, once it is clear no second click is coming. It
  // carries the session's own transcript UUID: the write route is keyed on
  // that, never on the short id (see api.js's setSessionLabel). A session
  // without one has nothing to write a label against and is not renamable.
  const nameAttrs = s.sessionId
    ? ` data-session-id="${escapeHtml(s.sessionId)}" tabindex="0" title="${escapeHtml(`${name} — ${t("rename_hint")}`)}"`
    : "";

  // The state as the dot's colour and as a word the operator reads: waiting
  // and stalled first, then a start, then what the daemon says it is doing.
  const rowState = waiting ? "waiting" : stalled ? "stalled" : starting ? "starting" : s.state === "idle" ? "idle" : "working";

  return `
    <article class="${classes.join(" ")}" data-short="${escapeHtml(s.short)}" data-state="${rowState}"${drag}>
      <div class="srow-head">
        <span class="sname"${nameAttrs}>${escapeHtml(name)}</span>
        ${badge}
        ${cardHtml}
        ${costHtml}
      </div>
      <div class="smeta">
        <span class="sstate">${escapeHtml(t(STATE_WORDS[rowState]))}</span>
        <span class="ssilent">${escapeHtml(silentLabel(s.silentFor))}</span>
        ${contextBarHtml(s.context)}
      </div>
      ${startingSlowHtml(starting)}
      ${reasonHtml}
      ${incomingHtml}
    </article>`;
}

// A session that is no longer running, drawn as itself.
//
// Deliberately not rowHtml with a third state bolted on. Half of what a row
// shows is a live reading — a context bar, a silence measurement, a "why it
// stopped" reason, a Waiting or Stalled badge — and none of that means
// anything about a session that is not running: the readings are frozen at
// the moment it went away, and the badges are about a person being needed
// now. Showing them stale is how a stopped session ends up looking like a
// working one that hung.
//
// It carries the class `sgone` and NOT `srow`, which is what keeps it out of
// the click handler that opens a session's terminal (see renderSessions):
// there is no terminal to attach to. The card button inside it still works,
// because that opens a file rather than a session.
// state is what this row knows about a resume the operator started: {busy} while
// one is in flight, {error} once one has failed. Both are the column's own,
// held outside the snapshot — nothing about a press the operator made comes
// back from the daemon, and a row rebuilt by the next poll two seconds later
// would otherwise forget both.
export function goneRowHtml(s, state = {}) {
  const resumable = isResumable(s);
  const classes = ["sgone"];
  classes.push(resumable ? "sgone-stopped" : "sgone-dead");

  const badge = resumable
    ? `<span class="sbadge sbadge-stopped">${escapeHtml(t("stopped_badge"))}</span>`
    : `<span class="sbadge sbadge-gone">${escapeHtml(t("gone_badge"))}</span>`;

  const name = s.label || s.name || s.short || "";

  // The last state the session recorded, said as the last one. It arrives in
  // its own field (internal/state's LastState) rather than in `state`,
  // precisely so that nothing reads it as a reading of now.
  const last = s.lastState
    ? `<span class="sstate">${escapeHtml(t("last_state"))}: ${escapeHtml(s.lastState)}</span>`
    : "";

  // Why it cannot be resumed, for a dead one: the working directory it was
  // started in is gone, which on this machine is nearly always a deleted
  // worktree. Naming the directory is the difference between a person
  // knowing what happened and guessing.
  const why = !resumable && s.cwd
    ? `<div class="sreason" title="${escapeHtml(s.cwd)}">${escapeHtml(t("gone_no_cwd"))}: ${escapeHtml(s.cwd)}</div>`
    : "";

  // What a person can actually do about it, as a control rather than as a
  // sentence. This row used to print the command to type in a terminal
  // instead, because the panel could not resume a session itself; now it can,
  // and two ways to do one thing in a column this narrow is one too many.
  //
  // It is drawn as a button and nothing else on this row is, which is the
  // lesson the fold control paid for in web/app.css: a control that does not
  // look like a control does not exist for the person who needs it. The
  // converse is the obligation here — the badge, the last state and the
  // reason beside it are text, and none of them may end up looking pressable.
  //
  // Disabled while a resume is in flight, with the label saying so. The call
  // does not return until the session is up or has failed to come up, which
  // on a long history is the better part of a minute; a button that looks
  // untouched for that long invites a second press, and a second press is how
  // one resume becomes two.
  const how = resumable
    ? `<div class="sresume">
        <button type="button" class="btn btn-icon btn-sm sresume-btn" data-short="${escapeHtml(s.short)}"${state.busy ? " disabled" : ""} aria-label="${escapeHtml(state.busy ? t("resume_working") : t("resume"))}" title="${escapeHtml(state.busy ? t("resume_working") : t("resume_hint"))}">${RESUME_ICON}</button>
      </div>`
    : "";

  // Why the last attempt did not work, in the words it failed in — the
  // daemon's, or the panel's own about a session that cannot come back.
  //
  // It stays until something changes it: another attempt, or the session
  // actually coming back. Deliberately not the one-render-and-gone treatment
  // the name editor's failure gets above — a render happens on every poll,
  // which is every two seconds, and an error shown for one of them is an
  // error the operator sees only if they happen to be looking at that moment.
  const failure = state.error
    ? `<div class="sresume-error" title="${escapeHtml(state.error)}">${escapeHtml(t("resume_failed"))}: ${escapeHtml(state.error)}</div>`
    : "";

  return `
    <article class="${classes.join(" ")}" data-short="${escapeHtml(s.short)}">
      <div class="srow-head">
        <span class="sname" title="${escapeHtml(name)}">${escapeHtml(name)}</span>
        ${badge}
        ${cardButtonHtml(s)}
      </div>
      <div class="smeta">
        ${last}
      </div>
      ${why}
      ${how}
      ${failure}
    </article>`;
}

// groupByRepo splits sessions by the repository each works in (repo, a path
// from home). The groups keep one order whatever the sessions are doing --
// alphabetical, the sessions in no repository last -- so a group never moves
// under a person's eyes; inside a group the given order holds.
export function groupByRepo(sessions) {
  const groups = new Map();
  for (const s of sessions) {
    const repo = s.repo ?? "";
    if (!groups.has(repo)) groups.set(repo, []);
    groups.get(repo).push(s);
  }
  return [...groups.keys()]
    .sort((a, b) => (a === "") - (b === "") || a.localeCompare(b))
    .map((repo) => ({ repo, sessions: groups.get(repo) }));
}

// The repositories a person folded, kept by the browser across reloads, the
// way the board keeps its folded columns. A storage that throws folds nothing.
const REPO_FOLD_KEY = "fleetdeck-session-repos-folded";

export function foldedRepos(storage) {
  try {
    const kept = storage?.getItem(REPO_FOLD_KEY);
    if (kept) return new Set(JSON.parse(kept));
  } catch {
    // Nothing folded.
  }
  return new Set();
}

export function toggleRepoFold(repo, storage) {
  const folded = foldedRepos(storage);
  if (folded.has(repo)) folded.delete(repo);
  else folded.add(repo);
  try {
    storage?.setItem(REPO_FOLD_KEY, JSON.stringify([...folded]));
  } catch {
    // Folded for this render only.
  }
  return folded;
}

// The order a person dragged things into: the column's top-level groups
// (top, by group key), the repositories inside each domain (subs, by domain
// key) and the running sessions inside each group (sessions, by group key).
// Kept by the browser like the folds; anything never dragged keeps the
// column's own order, after what was.
const ORDER_KEY = "fleetdeck-session-order";

export function readOrder(storage) {
  try {
    const kept = JSON.parse(storage?.getItem(ORDER_KEY) ?? "{}");
    return { top: kept.top ?? [], subs: kept.subs ?? {}, sessions: kept.sessions ?? {} };
  } catch {
    return { top: [], subs: {}, sessions: {} };
  }
}

function saveOrder(storage, order) {
  try {
    storage?.setItem(ORDER_KEY, JSON.stringify(order));
  } catch {
    // Kept for this render only.
  }
}

// byOrder puts the items saved names first, in that order, and the rest after
// them in the order they came in. A saved key with no item is passed over.
export function byOrder(items, keyOf, saved = []) {
  const rank = new Map((saved ?? []).map((k, i) => [k, i]));
  const placed = items.filter((it) => rank.has(keyOf(it))).sort((a, b) => rank.get(keyOf(a)) - rank.get(keyOf(b)));
  return [...placed, ...items.filter((it) => !rank.has(keyOf(it)))];
}

// moveKey is keys with key taken out and put back before target, or after it.
export function moveKey(keys, key, target, after) {
  if (key === target) return keys;
  const rest = keys.filter((k) => k !== key);
  const at = rest.indexOf(target);
  if (at < 0) return keys;
  rest.splice(after ? at + 1 : at, 0, key);
  return rest;
}

// sessionOrder is a group's running sessions as the column lists them: in
// the order a person dragged them into, the rest after them waiting first.
function sessionOrder(list, key, order) {
  return byOrder(waitingFirst(list.filter(isLive)), (s) => s.short, order.sessions[key]);
}

// dragAttrs marks an element a person can drag within its scope: the list of
// its siblings it can be reordered among.
function dragAttrs(kind, scope, key) {
  return ` draggable="true" data-drag="${kind}" data-drag-scope="${escapeHtml(scope)}" data-drag-key="${escapeHtml(key)}"`;
}

// The page's local storage, or undefined where reading it throws.
function localStore() {
  try {
    return globalThis.localStorage;
  } catch {
    return undefined;
  }
}

// repoName is a repository as its group head says it: the folder in bold, the
// path to it quiet in front.
function repoNameHtml(repo) {
  if (!repo) return escapeHtml(t("repo_none"));
  const cut = repo.lastIndexOf("/") + 1;
  return `<span class="repo-group-dir">${escapeHtml(repo.slice(0, cut))}</span>${escapeHtml(repo.slice(cut))}`;
}

// sessionGroups is the column's top-level groups. The operator's domains come
// first, in their own order (by name), each listed even with nothing running
// so its + stays in reach; a domain holds the sessions in its own folder and
// a subgroup per repository of it that has sessions. Every other session
// stands under its repository (groupByRepo). key is what a group folds by.
export function sessionGroups(sessions, domains = []) {
  const owner = new Map();
  for (const d of domains) {
    for (const repo of d.repos ?? []) owner.set(repo, d);
    if (d.dir) owner.set(d.dir, d);
  }
  const taken = new Map(domains.map((d) => [d, []]));
  const loose = [];
  for (const s of sessions) {
    const d = owner.get(s.repo ?? "");
    (d ? taken.get(d) : loose).push(s);
  }
  const groups = domains.map((d) => {
    const list = taken.get(d);
    const own = list.filter((s) => d.dir && s.repo === d.dir);
    const subs = groupByRepo(list.filter((s) => !own.includes(s)));
    return { kind: "domain", key: `domain:${d.name}`, domain: d, own, subs, sessions: [...own, ...subs.flatMap((g) => g.sessions)] };
  });
  return groups.concat(groupByRepo(loose).map((g) => ({ kind: "repo", key: g.repo, ...g })));
}

// countsHtml is what a head says about its sessions: how many are running,
// how many of those wait for an answer, and how many have stopped.
function countsHtml(list) {
  const live = list.filter(isLive);
  const waiting = live.filter(isWaiting).length;
  const stopped = list.length - live.length;
  // Separate spans, each said only when it is not nothing: a "0" beside
  // "7 stopped" read as "07 stopped". Not .sbadge-waiting, which the row's own
  // tint makes redundant and the stylesheet hides — a head has no tint.
  return `<span class="group-counts">`
    + (live.length ? `<span class="kcount">${live.length}</span>` : "")
    + (waiting ? `<span class="repo-group-waiting">${escapeHtml(t("waiting"))} ${waiting}</span>` : "")
    + (stopped ? `<span class="repo-group-stopped">${stopped} ${escapeHtml(t("repo_stopped"))}</span>` : "")
    + `</span>`;
}

// groupsHtml draws sessions under their groups' heads: in each, the running
// ones and then the stopped ones (draw), so folding a repository puts its
// stopped sessions away with it. A head is a button that folds its group; a
// folded group still counts the sessions in it that wait for an answer, so
// folding never hides a question.
// orderedGroups is sessionGroups in the order a person dragged them into, the
// repositories inside each domain too.
function orderedGroups(sessions, domains, order) {
  return byOrder(sessionGroups(sessions, domains), (g) => g.key, order.top)
    .map((g) => (g.kind === "domain" ? { ...g, subs: byOrder(g.subs, (s) => s.repo, order.subs[g.key]) } : g));
}

function groupsHtml(sessions, domains, folded, draw, order) {
  return orderedGroups(sessions, domains, order).map((g) => {
    const open = !folded.has(g.key);
    if (g.kind === "repo") {
      return `<button type="button" class="repo-group-head" data-repo="${escapeHtml(g.repo)}" aria-expanded="${open}"${dragAttrs("group", "top", g.key)}>`
        + `<span class="repo-group-chev" aria-hidden="true"></span>`
        + `<span class="repo-group-name" title="${escapeHtml(g.repo ? `~/${g.repo}` : t("repo_none"))}">${repoNameHtml(g.repo)}</span>`
        + `${countsHtml(g.sessions)}</button>`
        + (open ? draw(g.sessions, g.key) : "");
    }
    const name = g.domain.name;
    // Every session in a domain sits under a head: its repository's, or, for
    // those in the domain's own folder, the folder's.
    // The folder's own head stays first and is not dragged; a repository's is.
    const subHead = (repo, list, drag = "") => `<div class="domain-repo-head" title="~/${escapeHtml(repo)}"${drag}>`
      + `<span class="repo-group-name">${repoNameHtml(repo)}</span>${countsHtml(list)}</div>`;
    const body = open
      ? (g.own.length ? subHead(g.domain.dir, g.own) + draw(g.own, g.key) : "")
        + g.subs.map((sub) => subHead(sub.repo, sub.sessions, dragAttrs("sub", g.key, sub.repo)) + draw(sub.sessions, `${g.key}/${sub.repo}`)).join("")
      : "";
    return `<section class="domain-group"><div class="domain-group-bar">`
      + `<button type="button" class="domain-group-head" data-fold="${escapeHtml(g.key)}" aria-expanded="${open}"${dragAttrs("group", "top", g.key)}>`
      + `<span class="repo-group-chev" aria-hidden="true"></span>`
      + `<span class="domain-group-name">${escapeHtml(name)}</span>`
      + `${countsHtml(g.sessions)}</button>`
      + `<button type="button" class="btn btn-icon btn-sm domain-add" data-domain="${escapeHtml(name)}" aria-label="${escapeHtml(t("domain_add"))}" title="${escapeHtml(t("domain_add"))}">+</button>`
      + `</div>${body}</section>`;
  }).join("");
}

// Waiting sessions float to the top; everything else (stalled and running)
// keeps its relative order. Stalled must NOT be promoted here — conflating it
// with Waiting throws away the distinction the whole task exists to draw.
function waitingFirst(sessions) {
  const waitingRows = [];
  const otherRows = [];
  for (const s of sessions) {
    (isWaiting(s) ? waitingRows : otherRows).push(s);
  }
  return [...waitingRows, ...otherRows];
}

// fleetOtherHtml is another fleet in this fleet's column: one line, never its
// sessions' rows, saying how many sessions it has and how many of them wait
// for an answer — so a question there is seen from here — and switching to
// that fleet when pressed.
function fleetOtherHtml({ name, sessions }) {
  // Its running sessions, not every session it has ever had: this line is
  // how busy that fleet is right now, and counting its stopped ones would
  // make a fleet nobody has touched in a week look like the busiest one on
  // the machine.
  const running = sessions.filter(isLive);
  const waiting = running.filter(isWaiting).length;
  const waitingHtml = waiting
    ? `<span class="fleet-other-waiting">${escapeHtml(t("fleet_waiting"))}: ${waiting}</span>`
    : "";
  return `<button type="button" class="fleet-other" data-fleet="${escapeHtml(name)}">`
    + `<span class="fleet-other-name">${escapeHtml(name)}</span>`
    + `<span class="fleet-other-count">${escapeHtml(t("fleet_sessions"))}: ${running.length}</span>`
    + `${waitingHtml}</button>`;
}

// The column's own name, shown in every state including the empty and error
// ones: the other two columns name themselves through what they show (the
// board's tab, the orchestrator's open session), and this one otherwise
// named nothing at all — the specific gap a live run's screenshot found.
const HEAD = `<div class="slist-head">${escapeHtml(t("sessions_title"))}</div>`;

// The head with how many of the column's sessions are live, as the design's
// "Sessions · 4 live" (T-226): the counters are the window's bar now.
function headHtml(live) {
  return `<div class="slist-head">${escapeHtml(t("sessions_title"))} <span class="slist-live">${live} ${escapeHtml(t("sessions_live"))}</span>`
    + `<button type="button" class="btn btn-icon btn-sm domain-new" aria-label="${escapeHtml(t("domain_new_title"))}" title="${escapeHtml(t("domain_new_hint"))}">${DOMAIN_NEW_ICON}</button></div>`;
}

// The same fold/unfold strip as the orchestrator column's own — same
// classes (web/app.css's .col-size rules act on them for whichever column
// carries them), same i18n keys, same mechanism — mirrored, not copied: this
// column sits at the window's RIGHT edge, not the left, so the strip carries
// col-size-right instead of col-size-left (puts the controls on this
// column's own left, toward the centre, not pinned against the window's
// outer edge) and the glyphs are swapped from the orchestrator's own —
// folding this column sends it right, toward its own edge, so that arrow
// points right; unfolding brings it back left, toward the centre. Getting
// either backwards is exactly the defect the operator found when this
// column first reused the orchestrator's controls unmirrored: an arrow
// pointing the wrong way, and a strip pinned against the window's edge
// instead of reachable from the centre.
//
// Built as markup rather than as DOM nodes the way orchestrator.js builds
// its own: this column's entire content is markup, replaced wholesale on
// every snapshot (see setBody in renderSessions), and a node parked here
// would be destroyed the moment the next snapshot arrived, folded or not —
// innerHTML replaces every child, not only the ones a caller put there. The
// drag grip that resizes this column is real DOM regardless, and is the
// literal same code the orchestrator's own grip runs, given side: "right":
// see web/js/columnresize.js's own note.
function sizeControlsHtml() {
  const unfoldLabel = escapeHtml(t("column_unfold"));
  const foldLabel = escapeHtml(t("column_fold"));
  return `<div class="col-size col-size-right">
    <button type="button" class="col-size-btn col-size-unfold" aria-label="${unfoldLabel}" title="${unfoldLabel}">«</button>
    <button type="button" class="col-size-btn col-size-fold" aria-label="${foldLabel}" title="${foldLabel}">»</button>
  </div>`;
}

// The column folded away, which is the only part of it a person can see once
// they have put it aside.
//
// It used to be the fold strip and nothing else: one button, and empty dark
// space for the rest of the column's height. Folding freed the space and cost
// the whole fleet — to learn who was in it you unfolded again, which is the
// one thing folding was supposed to save you.
//
// So the strip carries the running sessions, one mark each, in the same order
// the open column lists them: whoever is waiting for a person first. Each mark
// is two letters taken from that session's own name (web/js/initials.js, which
// is where the difficulty of that lives) and coloured by the same three states
// the open column badges — waiting, stalled, working.
//
// Only the running ones. This machine's fleet has twenty-odd stopped sessions
// against a handful of live ones, and marking those here would bury the ones
// that are actually working under the ones that are not.
//
// Every mark is a button and presses like the row it stands for: it opens that
// session. The lesson in web/app.css's own fold control runs both ways — what
// can be pressed must look like it — so these are drawn as controls, and the
// count above them, which does nothing, is drawn as text.
// A null list means the panel does not know — it is connecting, or the daemon
// is not answering. That is not the same fact as an empty fleet, and a strip
// that showed "0" in that state would be reporting a quiet fleet when what is
// actually happening is that nobody has been asked.
export function foldedStripHtml(sessions, stalledNow, domains = [], order = readOrder(undefined)) {
  if (sessions == null) {
    return `<div class="sfold"><div class="sfold-count sfold-unknown" title="${escapeHtml(t("folded_unknown"))}">—</div></div>`;
  }

  // In the open column's order: by domain and repository, waiting first inside
  // each unless dragged otherwise, with a divider where one group's marks end
  // and the next one's begin.
  const live = (list, key) => sessionOrder(list, key, order);
  const groups = orderedGroups(sessions.filter(isLive), domains, order)
    .map((g) => ({
      title: g.kind === "domain" ? g.domain.name : g.repo || t("repo_none"),
      list: g.kind === "domain"
        ? [...live(g.own, g.key), ...g.subs.flatMap((sub) => live(sub.sessions, `${g.key}/${sub.repo}`))]
        : live(g.sessions, g.key),
    }))
    .filter((g) => g.list.length > 0);
  const running = groups.flatMap((g) => g.list);
  const firstOf = new Map(groups.slice(1).map((g) => [g.list[0].short, g.title]));
  const marks = sessionMarks(running);

  const countLabel = escapeHtml(t("folded_running"));
  const head = `<div class="sfold-count" title="${countLabel}">${running.length}</div>`;

  const items = running.map((s) => {
    const sep = firstOf.has(s.short)
      ? `<span class="sfold-sep" title="${escapeHtml(firstOf.get(s.short))}"></span>`
      : "";
    const waiting = isWaiting(s);
    const stalled = !waiting && stalledNow?.has?.(s.short);
    const classes = ["sfold-mark"];
    if (waiting) classes.push("sfold-waiting");
    else if (stalled) classes.push("sfold-stalled");

    // The whole name, plus the state in words. The mark is two letters and
    // cannot say more than that on its own; this is where the rest of it is,
    // and it is what makes two sessions whose marks look alike still tellable
    // apart without unfolding anything.
    const name = s.label || s.name || s.short || "";
    const state = waiting ? ` — ${t("waiting")}` : stalled ? ` — ${t("stalled")}` : "";

    return `${sep}<button type="button" class="${classes.join(" ")}" data-session="${escapeHtml(s.short)}" title="${escapeHtml(name + state)}">${escapeHtml(marks.get(s.short) ?? "")}</button>`;
  }).join("");

  return `<div class="sfold">${head}${items}</div>`;
}

// onOpenCard is optional: without it the card control is not offered at all,
// because a control that cannot do what it says is the defect this replaced.
// `now` defaults to the real clock; a test overrides it to prove the tracker
// keeps counting BLOCKED_SETTLE_MS while this column is folded, which real
// elapsed time cannot practically stand in for.
//
// Returns the resize handle (see web/js/columnresize.js) — main.js has no
// use for it, but a test does: this column's whole content is a markup
// string, and the fold/unfold buttons inside it are unaddressable to
// web/tests/fake-dom.js (its innerHTML is stored, never parsed — see its
// own header comment), so a test drives the fold/unfold the buttons would
// otherwise trigger by calling resize.width.fold()/.unfold() directly, the
// same call a click makes in a real browser.
export function renderSessions(
  root,
  onSelect,
  onOpenCard,
  {
    now = Date.now,
    switchFleet: goFleet = (name) => switchFleet(name, { storage: pageStorage() }),
    storage = localStore(),
    openDomain,
  } = {},
) {
  // Another fleet's line switches to it. Delegated and attached once, like the
  // header's menu, rather than on each line after every render: the column's
  // markup is replaced whole on every snapshot. options.switchFleet replaces the
  // switch; the fleetdeck window passes its own, since a switch there changes
  // all three of its web views.
  root.addEventListener("click", (event) => {
    const line = event.target?.closest?.(".fleet-other");
    if (line) goFleet(line.dataset.fleet);
  });

  // Set while one row's name is being edited in place. This column, unlike
  // the orchestrator's, rebuilds its whole innerHTML on every snapshot — so
  // the only way an <input> mid-edit survives a push arriving under the
  // operator's fingers is to skip the rebuild entirely for as long as the
  // edit lasts. The two most recent arguments are kept so the skipped
  // render can be run once editing ends, instead of waiting out however
  // long is left on the next poll.
  let editingShort = null;
  let lastSnap = null;
  let lastConnected = false;

  // One tracker per renderSessions() call, outside render: it holds
  // since-timestamps across snapshots (the same shape header.js's own
  // instance does), not something a single render may rebuild. Two
  // independent instances -- this one and the header's -- fed the same
  // sessions on every snapshot (both push through the same store.js
  // broadcast) settle on identical per-session answers; a single shared
  // instance would need this column and the header wired together across
  // a third file, which the two-instance shape avoids.
  const stalledTracker = createStalledTracker();

  // The same resize/fold mechanism as the orchestrator column's own
  // (web/js/columnresize.js), reading and writing its own storage entries
  // (SESSIONS_KEYS, not ORCHESTRATOR_KEYS) so folding or resizing this
  // column never touches the orchestrator's remembered state, or the other
  // way round. One instance for the column's lifetime, like stalledTracker
  // above: width and fold are state that persists across snapshots, not
  // something a single render may rebuild.
  //
  // render() is unconditional below — every snapshot reaches it regardless
  // of whether this column is currently folded, the same as it always was.
  // Folding is purely what web/app.css does with a [data-folded] attribute
  // on `root` once painted here; it never gates render() itself, so
  // stalledTracker.update() keeps running, and settling, while the column is
  // folded. A version that skipped rendering — and so skipped feeding the
  // tracker — while folded would silently stop the clock on a flag-only
  // stall the moment the column was put aside, and restart it from zero on
  // unfold: the exact header-says-X/row-says-Y mismatch this file's own
  // stalledNow was built to end, reappearing between two points in time
  // instead of between two places on screen. See sessions.test.js for the
  // mutation that proves it.
  const resize = mountColumnResize(root, SESSIONS_KEYS, { side: "right" });
  // Painted once, now: root has no content yet, but width/folded are root's
  // own style and dataset, untouched by every render() below rewriting its
  // children — the same reason the orchestrator column paints once at its
  // own first build rather than on every draw().
  resize.paint();

  // Shown once, on the next render after a save fails — a silent
  // console.error would never reach the operator, who does not have
  // devtools open, and this column has no other error slot a per-row write
  // failure could route through. Read and cleared by render() itself, so a
  // later, successful edit does not leave a stale failure on screen.
  let labelError = "";

  // What the operator has asked this column to do, which no snapshot knows
  // about: which sessions have a resume in flight, and which ones had one
  // fail. Both are keyed by short id and both survive the re-render every
  // poll performs, because the whole DOM of this column is rewritten every
  // two seconds and anything held in it would not.
  const resuming = new Set();
  const resumeErrors = new Map();

  // The windows that make and change domains. main.js hands them to the page
  // holding the board, so they are drawn over the whole window; alone, this
  // column builds its own on the first press, in this page's body.
  let dialogs = null;
  const openDomainWindow = openDomain ?? ((name) => {
    dialogs ??= mountDomainDialogs(() => lastSnap);
    if (name) dialogs.openRepos(name);
    else dialogs.openNew();
  });

  // setBody is the one place root.innerHTML is written. The fold/unfold
  // strip goes first in every state (matching the orchestrator's own: it is
  // the one control that must stay reachable however the rest of the column
  // reads) and its buttons are rewired every time, the same as every other
  // interactive element in this column — see the querySelectorAll loops
  // below, which do the same for rows, the card link and the edit pencil.
  // foldedHtml is the strip's own content, written on every render alongside
  // the body and hidden by the stylesheet whenever the column is open — the
  // same way the fold and unfold buttons are each hidden in the state they do
  // not belong to. Rendering it unconditionally is what keeps the folded view
  // current: this column is rewritten wholesale on every snapshot, and asking
  // "are we folded right now" here would put a second answer to that question
  // next to the one the stylesheet already has.
  //
  // The same markup as last written is not written again: a snapshot arrives
  // once a second, and a rewrite between a press and its release replaces the
  // row under the pointer, so the click never happens (T-226). Answers whether
  // it wrote; the caller wires the new nodes only then.
  let written = null;
  const setBody = (bodyHtml, foldedHtml = "") => {
    const html = sizeControlsHtml() + foldedHtml + bodyHtml;
    if (html === written) return false;
    written = html;
    // The column scrolls on its own: a row is seen through it.
    const flip = { ...sessionFlipKeys, clipOf: () => root.getBoundingClientRect() };
    const rows = () => [...root.querySelectorAll(".srow")];
    const before = capture(rows(), flip);
    root.innerHTML = html;
    play(before, rows(), { ...flip, viewport: viewportOf(), reduced: reducedMotion() });
    root.querySelector(".col-size-unfold")?.addEventListener("click", () => resize.width.unfold());
    root.querySelector(".col-size-fold")?.addEventListener("click", () => resize.width.fold());
    for (const mark of root.querySelectorAll(".sfold-mark")) {
      mark.addEventListener("click", () => onSelect(mark.dataset.session));
    }
    return true;
  };

  // A press in the column holds the snapshots back until it is let go, so the
  // node pressed is the node released and the click happens. Held at most
  // HOLD_MS, for a release that never reaches this page.
  const HOLD_MS = 2000;
  let held = null;
  const release = () => {
    if (held === null) return;
    clearTimeout(held);
    held = null;
    // A drag starts with a pointercancel, and the drag holds the column itself.
    if (editingShort === null && !dragging) render(lastSnap, lastConnected);
  };
  root.addEventListener("pointerdown", () => {
    clearTimeout(held);
    held = setTimeout(release, HOLD_MS);
  });
  // Let go on a renamable name, the hold lasts a double click longer: a
  // rewrite between its two clicks would replace the name, and the double
  // click would never reach it.
  root.ownerDocument?.addEventListener?.("pointerup", (event) => {
    if (event.target?.closest?.(".sname[data-session-id]")) setTimeout(release, DOUBLE_CLICK_MS);
    else release();
  });
  root.ownerDocument?.addEventListener?.("pointercancel", release);

  const render = (snap, connected) => {
    // Before the first successful connection, or after a dropped/unparseable
    // frame, snapshot is null and connected is false — render a neutral
    // connecting state rather than dereferencing a snapshot that isn't there.
    if (!snap || !connected) {
      setBody(`${HEAD}<div class="sempty">${escapeHtml(t("connecting"))}</div>`, foldedStripHtml(null));
      return;
    }

    if (snap.daemonError) {
      setBody(`${HEAD}<div class="sempty sempty-error">${escapeHtml(t("daemon_down"))}</div>`, foldedStripHtml(null));
      return;
    }

    // Go's zero slice serializes as JSON null, so sessions may be absent
    // even on a real, connected snapshot.
    const all = snap.sessions ?? [];

    // This column is the fleet's task list, and the orchestrator is not one of
    // the tasks: it has a column of its own, where its conversation lives. So
    // it is left out here rather than shown twice — the same session in two
    // columns was the operator's own complaint. While nothing is pinned there
    // is no orchestrator to leave out, and this is simply every session.
    const pinned = snap.orchestratorSession ?? "";
    const withoutPinned = (list) => (pinned ? list.filter((s) => s.short !== pinned) : list);

    // With several fleets the column is this fleet's tasks, then the sessions
    // no fleet claims, then one line per other fleet (see fleet.js).
    const multi = isMultiFleet(snap);
    const groups = multi ? groupSessions(snap) : null;
    const scope = multi ? groups.own : all;
    const sessions = withoutPinned(scope);
    const unclaimed = multi ? groups.unclaimed : [];
    const others = multi ? groups.others : [];

    // The sessions that are no longer running sit in their repository's
    // group, below its running ones (see draw below), so they fold away with it.
    const running = sessions.filter(isLive);
    const gone = [...sessions, ...unclaimed].filter((s) => !isLive(s));

    // The sessions the panel is starting for cards (snapshot.starting). One the
    // daemon already lists, linked to its card, is said on that session's row;
    // the rest are rows of their own at the top, until the daemon lists them.
    const startOf = new Map((snap.starting ?? []).map((start) => [
      start.card,
      { slow: now() - Date.parse(start.since) > STARTING_SLOW_MS },
    ]));
    const listedCards = new Set(all.filter(isLive).map((s) => s.cardPath).filter(Boolean));
    const startsHtml = (snap.starting ?? [])
      .filter((start) => !listedCards.has(start.card))
      .map((start) => startingRowHtml(start, (snap.cards ?? []).find((c) => c.path === start.card), startOf.get(start.card).slow))
      .join("");

    // "Every session there is, is the orchestrator" and "there are no
    // sessions" are different facts, and a person reading an empty column
    // needs to know which one they are looking at.
    const emptyHtml = running.length === 0 && gone.length === 0 && !startsHtml
      ? `<div class="sempty">${escapeHtml(scope.length === 0 ? t("no_sessions") : t("only_orchestrator"))}</div>`
      : "";
    if (sessions.length === 0 && unclaimed.length === 0 && others.length === 0) {
      setBody(HEAD + emptyHtml + startsHtml, foldedStripHtml([], new Set()));
      return;
    }

    const ordered = waitingFirst(running);
    const orderedUnclaimed = waitingFirst(unclaimed.filter(isLive));

    // Fed `all`, not the pinned-out `sessions`: the tracker's own per-session
    // answer must match what header.js's identically-fed instance would say
    // for the same session, and excluding the pinned orchestrator session
    // here (it is never rendered as a row in this column) would only cost
    // that one session's own tracked state for no benefit.
    //
    // The sessions that are not running are filtered out first, and that is
    // the same filter header.js's counter applies through fleet.js's
    // headerSessions — so the two instances still agree. A stall is a
    // session that has stopped making progress and needs something; one that
    // is not running has already stopped, for good, and cannot be unstuck by
    // anyone.
    const stalledNow = new Set(stalledTracker.update(all.filter(isLive), now()).map((s) => s.short));

    const errorHtml = labelError ? `<div class="sname-edit-error">${escapeHtml(labelError)}</div>` : "";
    labelError = ""; // shown once; a later render must not keep repeating it
    // Never `ordered.map(rowHtml)`: Array.prototype.map passes (element,
    // index, array) to its callback, and rowHtml's own second parameter
    // would then receive the row's numeric index -- truthy for every row
    // but the first, badging almost the whole list as Stalled regardless of
    // stalledNow. The arrow below is required, not stylistic.
    // scope, when given, lets each row be dragged among the others of its group.
    const rows = (list, scope) => list.map((s) => rowHtml(s, stalledNow.has(s.short), s.cardPath ? startOf.get(s.cardPath) : undefined, scope === undefined ? "" : dragAttrs("session", scope, s.short))).join("");
    const folded = foldedRepos(storage);
    const order = readOrder(storage);
    // Domains group this fleet's own sessions; the unclaimed ones, a list of
    // their own, stand by repository.
    const domains = snap.domains ?? [];
    // A group's rows: the running ones, waiting first, then the stopped ones,
    // newest first as the collector lists them. Every ordering and badge of a
    // running row is about work in progress, so a stopped session never sits
    // among them; it sits below them in its own repository, which is what
    // lets folding the repository put it away.
    // The stopped ones have a head of their own, which folds them alone and
    // leaves the running ones in view; key names the group they are in.
    const draw = (list, key) => {
      const stopped = list.filter((s) => !isLive(s));
      const fold = `stopped:${key}`;
      const open = !folded.has(fold);
      const stoppedHtml = stopped.length
        ? `<button type="button" class="stopped-head" data-fold="${escapeHtml(fold)}" aria-expanded="${open}">`
          + `<span class="repo-group-chev" aria-hidden="true"></span>${stopped.length} ${escapeHtml(t("repo_stopped"))}</button>`
          + (open ? stopped.map((s) => goneRowHtml(s, { busy: resuming.has(s.short), error: resumeErrors.get(s.short) })).join("") : "")
        : "";
      return rows(sessionOrder(list, key, order), key) + stoppedHtml;
    };
    const unclaimedHtml = unclaimed.length
      ? `<div class="fleet-group-head">${escapeHtml(t("fleet_none"))}</div>${groupsHtml(unclaimed, [], folded, draw, order)}`
      : "";

    // A job store that could not be read is said out loud rather than shown
    // as an empty group: no stopped sessions and no way to tell whether
    // there are any look identical, and only one of the two is good news.
    const jobsErrorHtml = snap.jobsError
      ? `<div class="fleet-group-head sgone-error" title="${escapeHtml(snap.jobsError)}">${escapeHtml(t("stopped_unknown"))}</div>`
      : "";
    // A failure is about a row that is still there. Once the session has come
    // back it is drawn by rowHtml instead, and keeping its old error would
    // have it reappear the next time that session stops — as a report of
    // something that happened hours ago.
    for (const short of resumeErrors.keys()) {
      if (!gone.some((s) => s.short === short)) resumeErrors.delete(short);
    }


    // The strip stands for the same sessions the column's own rows do: this
    // fleet's, and the ones no fleet claims, which the open column lists
    // together below them. Not `all` — that would put another fleet's sessions
    // on a strip whose open form does not list them, and not the other fleets'
    // summary lines either, which are not sessions at all.
    // Unchanged, the nodes on screen are the ones already wired below.
    const wrote = setBody(
      headHtml(running.length + orderedUnclaimed.length) + errorHtml + emptyHtml + startsHtml + groupsHtml(sessions, domains, folded, draw, order) + unclaimedHtml + jobsErrorHtml + others.map(fleetOtherHtml).join(""),
      foldedStripHtml([...sessions, ...unclaimed], stalledNow, domains, order),
    );
    if (!wrote) return;
    applyContextWidths(root);

    for (const el of root.querySelectorAll(".repo-group-head, .domain-group-head, .stopped-head")) {
      el.addEventListener("click", () => {
        toggleRepoFold(el.dataset.fold ?? el.dataset.repo, storage);
        render(lastSnap, lastConnected);
      });
    }
    root.querySelector(".domain-new")?.addEventListener("click", () => openDomainWindow(""));
    for (const el of root.querySelectorAll(".domain-add")) {
      el.addEventListener("click", () => openDomainWindow(el.dataset.domain));
    }
    for (const el of root.querySelectorAll(".srow")) {
      // A start's own row has no session behind it yet, and opens nothing.
      if (!el.dataset.short) continue;
      // A click on a renamable name may be the first of a double click, so it
      // opens the session only once no second one has come; anywhere else on
      // the row opens it at once.
      let pending = null;
      el.addEventListener("click", (event) => {
        clearTimeout(pending);
        if (event.target?.closest?.(".sname[data-session-id]")) pending = setTimeout(() => onSelect(el.dataset.short), DOUBLE_CLICK_MS);
        else onSelect(el.dataset.short);
      });
      const nameEl = el.querySelector(".sname[data-session-id]");
      const rename = (event) => {
        event.stopPropagation();
        clearTimeout(pending);
        const session = [...ordered, ...orderedUnclaimed].find((s) => s.short === el.dataset.short);
        if (session) startEditing(el, session);
      };
      nameEl?.addEventListener("dblclick", rename);
      nameEl?.addEventListener("keydown", (event) => {
        if (event.key === "Enter") rename(event);
      });
    }
    for (const el of root.querySelectorAll(".scard")) {
      el.addEventListener("click", (event) => {
        // Stopped here, or the row's own handler runs next and opens the
        // session — which is precisely what this control used to do by
        // accident.
        event.stopPropagation();
        onOpenCard?.(el.dataset.card);
      });
    }

    for (const btn of root.querySelectorAll(".sresume-btn")) {
      btn.addEventListener("click", (event) => {
        // The row this sits in is not a .srow and binds no click of its own,
        // so nothing would run after this today. Stopped all the same: the
        // card button next to it learned this the hard way, and a row that
        // grows a handler later must not turn the resume into two actions.
        event.stopPropagation();
        startResume(btn.dataset.short);
      });
    }

  };

  // startResume presses the button once and reports what came of it.
  //
  // The whole of it is guarded by `resuming`, which is why that set exists
  // rather than the button's own disabled attribute being the guard: the
  // column rewrites its DOM on every poll, so the element the operator
  // pressed is gone two seconds later and its disabled state with it. The
  // press is idempotent on this side either way — a second one while the
  // first is in flight is dropped, because two dispatches for one session is
  // how one resume becomes two workers.
  const startResume = async (short) => {
    if (!short || resuming.has(short)) return;
    resuming.add(short);
    // The previous failure goes at the start of the new attempt, not at its
    // end: leaving it on screen beside a button that now says "Resuming…"
    // would be the panel reporting a past failure and a present attempt as
    // one state.
    resumeErrors.delete(short);
    render(lastSnap, lastConnected);
    try {
      await resumeSession(short);
    } catch (err) {
      // Whatever the server said, verbatim. It is the daemon's own words for
      // a worker that crashed, or the panel's own for a session that cannot
      // come back at all, and neither survives being summarised.
      resumeErrors.set(short, err.message);
    } finally {
      resuming.delete(short);
      render(lastSnap, lastConnected);
    }
  };

  // startEditingLabel's own three rules, restated for a row built from a
  // markup string rather than DOM nodes: the field is pre-filled with the
  // label alone (never the name/short fallback that is merely displayed),
  // the fallback becomes the placeholder, Enter and losing focus both save,
  // Esc alone discards, and an empty save is the reset to name-then-short —
  // it needs no special case here because the fallback chain in rowHtml
  // already reads an absent label as absence, not as blank text.
  const startEditing = (row, session) => {
    editingShort = session.short;
    const nameSpan = row.querySelector(".sname");
    const input = document.createElement("input");
    input.type = "text";
    input.className = "sname-input";
    input.value = session.label ?? "";
    input.placeholder = session.name || session.short;
    nameSpan.parentNode.insertBefore(input, nameSpan);
    nameSpan.remove();
    input.focus();

    let settled = false;
    const finish = async (save) => {
      if (settled) return; // Enter's own save must not also run as the blur it causes
      settled = true;
      editingShort = null;
      if (save) {
        try {
          const next = input.value.trim();
          await setSessionLabel(session.sessionId, next);
          // Reflected on the resolved session object itself, not only sent:
          // the render this triggers reads from lastSnap, whose session
          // objects are these same ones, so the row shows the new name at
          // once rather than waiting out a poll — and the very next real
          // snapshot replaces this object graph wholesale regardless (see
          // store.js), so nothing here is a value this module goes on
          // believing past that.
          session.label = next;
          labelError = "";
        } catch (err) {
          labelError = `${t("label_save_failed")}: ${err.message}`;
        }
      }
      // The field was put into the row by hand: the markup on screen is no
      // longer the markup last written, whatever the next render draws.
      written = null;
      render(lastSnap, lastConnected);
    };

    input.addEventListener("keydown", (e) => {
      if (e.key === "Enter") {
        e.preventDefault();
        finish(true);
      } else if (e.key === "Escape") {
        e.preventDefault();
        finish(false);
      }
    });
    input.addEventListener("blur", () => finish(true));
  };

  // A name that does not fit scrolls to its end and back while the pointer is
  // on it, once. The column is rewritten as snapshots arrive, which would
  // replace the scrolling name mid-way, so snapshots wait until it is done.
  let marquee = null;
  const stopMarquee = () => {
    if (!marquee) return;
    marquee.classList.remove("marquee");
    marquee = null;
    if (editingShort === null && held === null) render(lastSnap, lastConnected);
  };
  root.addEventListener("mouseover", (event) => {
    const name = event.target?.closest?.(MARQUEE_NAMES);
    if (!name || name === marquee || reducedMotion()) return;
    stopMarquee();
    const seconds = marqueeSeconds(name.scrollWidth - name.clientWidth);
    if (!seconds) return;
    name.style.setProperty("--marquee-shift", `-${name.scrollWidth - name.clientWidth}px`);
    name.style.setProperty("--marquee-time", `${seconds}s`);
    name.classList.add("marquee");
    marquee = name;
    name.addEventListener("animationend", stopMarquee, { once: true });
    // However the animation ends, or if it never does, the column is held no
    // longer than it lasts.
    setTimeout(() => { if (marquee === name) stopMarquee(); }, seconds * 1000 + 500);
  });
  root.addEventListener("mouseout", (event) => {
    if (marquee && !marquee.contains(event.relatedTarget)) stopMarquee();
  });

  // Dragging a session, a repository or a domain reorders it among its own
  // siblings — those with the same data-drag and data-drag-scope — and only
  // there. Delegated, since the column's markup is rewritten; and snapshots
  // wait while a drag is under way, or the rewrite would drop what is held.
  let dragging = null;
  let dropMark = null;
  const draggable = (event) => event.target?.closest?.("[data-drag-key]");
  const sameList = (el) => el && dragging && el.dataset.drag === dragging.kind && el.dataset.dragScope === dragging.scope;
  const clearMark = () => {
    dropMark?.classList.remove("drop-before", "drop-after");
    dropMark = null;
  };
  root.addEventListener("dragstart", (event) => {
    const el = draggable(event);
    if (!el) return;
    dragging = { kind: el.dataset.drag, scope: el.dataset.dragScope, key: el.dataset.dragKey };
    event.dataTransfer?.setData?.("text/plain", dragging.key);
    if (event.dataTransfer) event.dataTransfer.effectAllowed = "move";
    el.classList.add("dragging");
  });
  root.addEventListener("dragover", (event) => {
    const el = draggable(event);
    if (!sameList(el)) return;
    event.preventDefault();
    const box = el.getBoundingClientRect();
    const after = event.clientY > box.top + box.height / 2;
    if (dropMark !== el) clearMark();
    dropMark = el;
    el.classList.toggle("drop-after", after);
    el.classList.toggle("drop-before", !after);
  });
  root.addEventListener("drop", (event) => {
    const el = draggable(event);
    if (!sameList(el)) return;
    event.preventDefault();
    const after = el.classList.contains("drop-after");
    const keys = [...root.querySelectorAll("[data-drag-key]")].filter(sameList).map((n) => n.dataset.dragKey);
    const next = moveKey(keys, dragging.key, el.dataset.dragKey, after);
    const order = readOrder(storage);
    if (dragging.kind === "group") order.top = next;
    else if (dragging.kind === "sub") order.subs[dragging.scope] = next;
    else order.sessions[dragging.scope] = next;
    saveOrder(storage, order);
  });
  root.addEventListener("dragend", () => {
    clearMark();
    dragging = null;
    render(lastSnap, lastConnected);
  });

  subscribe((snap, connected) => {
    lastSnap = snap;
    lastConnected = connected;
    if (editingShort !== null || held !== null || marquee || dragging) return;
    render(snap, connected);
  });

  return resize;
}
