// web/app.css is a shared file that every frontend task appends its own block
// to, and a stylesheet fails silently: an unclosed rule earlier in the file
// swallows everything appended after it into error recovery (or, where CSS
// Nesting is supported, turns it into descendant rules of whatever was left
// open), and the page still loads, still parses, and simply stops looking the
// way it should. Nothing else in this repository would notice.
//
// So: the braces must balance, and the panel's rules must be top-level rules,
// not nested inside somebody else's.
//
// The scanner below counts braces outside comments. A brace inside a CSS string
// or a url() would fool it; there is none in this file, and the failure mode
// would be a loud false positive rather than a silent pass.

import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const css = readFileSync(new URL("../app.css", import.meta.url), "utf8");

function scan(source) {
  const stripped = source.replace(/\/\*[\s\S]*?\*\//g, "");
  const topLevel = [];
  let depth = 0;
  let deepest = 0;
  let buffer = "";
  for (const ch of stripped) {
    if (ch === "{") {
      if (depth === 0) topLevel.push(buffer.trim().replace(/\s+/g, " "));
      depth += 1;
      deepest = Math.max(deepest, depth);
      buffer = "";
    } else if (ch === "}") {
      depth -= 1;
      buffer = "";
      if (depth < 0) return { topLevel, depth, deepest };
    } else {
      buffer += ch;
    }
  }
  return { topLevel, depth, deepest };
}

test("every rule in app.css is closed", () => {
  const { depth } = scan(css);
  assert.equal(
    depth,
    0,
    depth > 0
      ? `${depth} rule(s) in web/app.css are never closed, so everything after them is dead`
      : "web/app.css closes a rule that was never opened",
  );
});

test("the card panel's rules are top-level rules", () => {
  const { topLevel } = scan(css);
  const selectors = new Set(topLevel.flatMap((rule) => rule.split(",").map((s) => s.trim())));

  // #card-panel is the overlay itself: nested, the panel stops covering the
  // board and becomes a transparent block below it.
  assert.ok(selectors.has("#card-panel"), "#card-panel is not a top-level rule in web/app.css");

  // These four carry meaning, not decoration. Without them a refusal and a
  // written-but-not-committed notice look identical, a dead session reads as an
  // ordinary one, and a link to a card that does not exist looks like one that
  // does.
  for (const selector of [".card-error", ".card-notice", ".card-session-dead", ".wikilink-missing"]) {
    assert.ok(selectors.has(selector), `${selector} is not a top-level rule in web/app.css`);
  }
});

// The card's number is the one identifier a person reads off the screen and
// says out loud, and the session's short id sits beside it in both places it
// appears. Unstyled, the two are the same line of small grey text — which is
// the one way this feature fails while looking like it works, since the panel
// would still be showing both.
test("the card's number is shaped differently from the session's short id", () => {
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const body = (selector) => {
    const match = new RegExp(`(^|\\})\\s*${selector}\\s*\\{([^}]*)\\}`, "m").exec(stripped);
    assert.ok(match, `${selector} has no rule in web/app.css`);
    return match[2];
  };

  // On the board and in the open panel. Both carry a background of their own:
  // that chip, not the colour, is what a greyscale screen and a screenshot
  // with no hover still tell apart.
  for (const selector of ["\\.knum", "\\.card-num"]) {
    assert.match(body(selector), /font-family:\s*var\(--font-mono\)/, `${selector} must be monospaced: its value gets read out character by character`);
    assert.match(body(selector), /background:\s*var\(--/, `${selector} lost the chip that separates it from the session's short id`);
  }

  // "No number" is a word, and must not be dressed as a number: a chip here
  // would read as a number too small to make out rather than as one absent.
  for (const selector of ["\\.knum-none", "\\.card-num-none"]) {
    assert.match(body(selector), /background:\s*none/, `${selector} must not wear the number's chip`);
  }

  // On the session list's button (T-042). A live row is itself drawn on
  // --surface-hover, the chip's own ground, so a chip left at that background
  // vanishes into its row and the number is back to plain monospace — measured
  // on a stand, where the two computed to the same colour in both themes.
  const background = (selector) => /background:\s*([^;]+);/.exec(body(selector))?.[1].trim();
  assert.ok(background("\\.srow \\.knum"), ".srow .knum has no background: the chip disappears into a live row");
  assert.notEqual(background("\\.srow \\.knum"), background("\\.srow"),
    "the chip on a live row wears the row's own background, so it cannot be seen");
  assert.match(body("\\.srow \\.knum-none"), /background:\s*none/,
    ".srow .knum-none must not be given the chip by the live row's rule");
});

test("the documentation section's rules are top-level rules", () => {
  const { topLevel } = scan(css);
  const selectors = new Set(topLevel.flatMap((rule) => rule.split(",").map((s) => s.trim())));

  // .docs is the section's own two-pane layout: nested, the list and the body
  // stop being side by side and the document falls below the list.
  assert.ok(selectors.has(".docs"), ".docs is not a top-level rule in web/app.css");

  // These carry meaning rather than decoration. Without them the current tab and
  // the open document are indistinguishable from the rest, and a section that is
  // empty looks exactly like one that failed.
  for (const selector of ["#tabs .tab.on", ".docs-entry.on", ".docs-empty", ".docs-error"]) {
    assert.ok(selectors.has(selector), `${selector} is not a top-level rule in web/app.css`);
  }
});

// The switcher hides a section with the hidden attribute, and `hidden` is only
// display:none from the user-agent stylesheet: any author rule outranks it.
// #board carries display:flex for its columns, so hiding it did nothing until
// this rule existed — the board stayed on screen with the documentation section
// stacked under it, which no test saw and one screenshot did.
test("hidden actually hides, whatever display a section's own rule sets", () => {
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const block = /\[hidden\]\s*\{([^}]*)\}/.exec(stripped);
  assert.ok(block, "web/app.css has no [hidden] rule, so hiding a section is at the mercy of its own display");
  assert.match(
    block[1].replace(/\s+/g, " "),
    /display\s*:\s*none\s*!important/,
    "[hidden] must force display:none, or a section with its own display stays on screen",
  );

  // The rule only matters for elements that have a display of their own. Both
  // sections do, which is exactly why the guarantee has to be unconditional.
  for (const selector of ["#board", "#docs"]) {
    assert.ok(
      new RegExp(`${selector}\\s*\\{`).test(stripped),
      `${selector} is not a top-level rule in web/app.css`,
    );
  }
});

// With nothing to update to, the update control is an empty span: the header
// repaints the button into it when the window finds a version. #header lays
// its children out with a gap, and an empty flex item still takes one, so an
// empty control left a hole in the header where the button would be.
test("an empty update control takes no room in the header", () => {
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const block = /\.update-control:empty\s*\{([^}]*)\}/.exec(stripped);
  assert.ok(block, "web/app.css has no .update-control:empty rule, so the header keeps a gap where no button is");
  assert.match(block[1], /display\s*:\s*none/, ".update-control:empty must not be displayed");
});

test("the session panel's rules are top-level rules", () => {
  const { topLevel } = scan(css);
  const selectors = new Set(topLevel.flatMap((rule) => rule.split(",").map((s) => s.trim())));

  // #session-panel is the second overlay over the same column: nested, it stops
  // covering the board and the terminal is drawn behind a kanban.
  assert.ok(selectors.has("#session-panel"), "#session-panel is not a top-level rule in web/app.css");

  // .s-error is the only place the panel says a write did not happen — that the
  // text in the box was not sent, that the screen could not be read. Unstyled it
  // is a line of body text among the terminal's own output.
  assert.ok(selectors.has(".session-panel .s-error"), ".session-panel .s-error is not a top-level rule in web/app.css");

  // The keys write into a live session and the close button writes nothing
  // anywhere; these two rules are what keeps them apart on screen. Nested, the
  // keys fall back into the header's top-right corner beside ✕ — read as one
  // row of window controls, which is the complaint this panel was fixed for.
  // .s-who names the open session in the header. Unstyled it has no ellipsis,
  // and a long session name pushes the close button off the row.
  for (const selector of [
    ".session-panel .s-keys",
    ".session-panel .s-keys-label",
    ".session-panel .s-close",
    ".session-panel .s-who",
  ]) {
    assert.ok(selectors.has(selector), `${selector} is not a top-level rule in web/app.css`);
  }
});

// The edge a person drags to resize the orchestrator column has to be seen.
//
// An invisible strip that responds to dragging is, for anyone who has not been
// told it is there, a strip that does not exist — and a browser is the only
// thing that can say whether it reads as a control, which is what the
// acceptance screenshots are for. What can be kept here is the floor: it is
// painted, it says which way it moves, and the column it sizes cannot be
// squeezed below a usable width by any percentage.
test("the resize edge is painted and says which way it moves", () => {
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const body = (selector) => {
    const match = new RegExp(`(^|\\})\\s*${selector}\\s*\\{([^}]*)\\}`, "m").exec(stripped);
    assert.ok(match, `${selector} has no rule in web/app.css`);
    return match[2];
  };

  const edge = body("\\.col-grip");
  assert.match(edge, /cursor:\s*col-resize/, "the edge does not say it can be dragged sideways");
  assert.match(edge, /background:\s*var\(--/, "the edge is not painted, so nobody can find it");

  // The pixel floor, alongside the percentage one in web/js/columnwidth.js. A
  // percentage minimum on a narrow window is a handful of pixels — "not zero"
  // and practically zero. Both resizable columns carry it now, not only the
  // orchestrator's.
  for (const selector of ["\\.col-orchestrator", "\\.col-sessions"]) {
    assert.match(body(selector), /min-width:\s*\d+px/, `${selector} lost its pixel floor`);
  }
});

// A left column's fold/unfold controls belong on its own right (the edge
// facing the centre of the screen); a right column's belong on its own
// left, mirrored. This checks the two are actually opposite values, not
// merely that both rules exist — two rules with the same justify-content
// would pass a presence check while sitting both controls on the same side.
test("a left column's controls and a right column's sit on opposite sides, not the same one", () => {
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const body = (selector) => {
    const match = new RegExp(`(^|\\})\\s*${selector}\\s*\\{([^}]*)\\}`, "m").exec(stripped);
    assert.ok(match, `${selector} has no rule in web/app.css`);
    return match[2];
  };

  assert.match(body("\\.col-size-left"), /justify-content:\s*flex-end/, "a left column's controls are not toward its centre-facing edge");
  assert.match(body("\\.col-size-right"), /justify-content:\s*flex-start/, "a right column's controls are not toward its centre-facing edge");
});

// The orchestrator column is a terminal now, and a terminal is sized by what it
// measures: the fit addon reads the width and height of the terminal's parent,
// .o-term, and divides them into cells. Two ways that goes wrong without a
// browser noticing anything. A padding on .o-term is counted as room the
// terminal does not have, so its last column or row is cut. And a box that does
// not take the height the head leaves — no flex: 1, or no min-height: 0 to let
// it shrink — hands the addon a height of its content, which for a terminal not
// yet drawn is nothing.
//
// The third is the colour. xterm.css paints the viewport black, which in the
// light theme is a black rectangle in a light column: the defect the session
// panel was fixed for once, and the column needs the same override.
test("the orchestrator's terminal takes the room the head leaves, and is painted by the theme", () => {
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const body = (selector) => {
    const match = new RegExp(`(^|\\})\\s*${selector}\\s*\\{([^}]*)\\}`, "m").exec(stripped);
    assert.ok(match, `${selector} has no rule in web/app.css`);
    return match[2];
  };

  for (const selector of ["\\.o-screen", "\\.o-term"]) {
    assert.match(body(selector), /flex:\s*1\b/, `${selector} does not take the room the head leaves`);
    assert.match(body(selector), /min-height:\s*0/, `${selector} cannot shrink below its content`);
  }
  assert.doesNotMatch(body("\\.o-term"), /padding/, ".o-term has a padding the fit addon counts as room");

  const { topLevel } = scan(css);
  const selectors = new Set(topLevel.flatMap((rule) => rule.split(",").map((s) => s.trim())));
  assert.ok(selectors.has("#orchestrator .xterm-viewport"), "the column's terminal keeps xterm's black viewport");
});

// The size shown after the type changes (web/js/liveterminal.js's showSize) is
// put over the terminal, inside the element the terminal was opened into. It
// has to stay out of the layout — a note that takes room makes the pane smaller
// and the session narrower, the very thing it is there to report — and it has
// to be placed against that element, not against whatever positioned ancestor
// happens to be further up.
test("the terminal's size note sits over the terminal, takes no room and no clicks", () => {
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const body = (selector) => {
    const match = new RegExp(`(^|\\})\\s*${selector}\\s*\\{([^}]*)\\}`, "m").exec(stripped);
    assert.ok(match, `${selector} has no rule in web/app.css`);
    return match[2];
  };

  const note = body("\\.term-size");
  assert.match(note, /position:\s*absolute/, ".term-size takes room in the pane");
  assert.match(note, /pointer-events:\s*none/, ".term-size catches clicks meant for the terminal");
  assert.match(note, /z-index:\s*\d+/, ".term-size can end up under xterm's own layers");
  for (const selector of ["\\.o-term", "\\.session-panel \\.s-term"]) {
    assert.match(body(selector), /position:\s*relative/, `${selector} does not place the note over its own terminal`);
  }
});

// Found live on the screen tab: for the moment between a bigger type and the
// refit, the terminal is wider and taller than its element. The screen tab's
// body scrolls, so it grew scrollbars, the refit measured the room the
// scrollbars left, the scrollbars went away, and the pane refitted again: two
// resizes of the session for one step, and a note showing the first, wrong
// size. The terminal's element keeps what spills out of it to itself, as the
// orchestrator column's always has.
test("a terminal's element keeps a terminal bigger than itself from scrolling what it sits in", () => {
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const body = (selector) => {
    const match = new RegExp(`(^|\\})\\s*${selector}\\s*\\{([^}]*)\\}`, "m").exec(stripped);
    assert.ok(match, `${selector} has no rule in web/app.css`);
    return match[2];
  };
  for (const selector of ["\\.o-term", "\\.session-panel \\.s-term"]) {
    assert.match(body(selector), /overflow:\s*hidden/, `${selector} lets a terminal bigger than itself scroll its parent`);
  }
});

// The font buttons (web/js/fontcontrols.js) sit in rows above a terminal: the
// column's strip of controls and the session panel's header. Neither row may
// grow because of them — a row that wraps onto a second line makes the pane
// under it shorter, and that reshapes the session. A folded column hides them
// with everything else, and a button that is off has to look off.
test("the font buttons never grow their row, go away with a folded column, and look off when they are off", () => {
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const body = (selector) => {
    const match = new RegExp(`(^|\\})\\s*${selector}\\s*\\{([^}]*)\\}`, "m").exec(stripped);
    assert.ok(match, `${selector} has no rule in web/app.css`);
    return match[2];
  };

  for (const selector of ["\\.col-size", "\\.session-panel \\.s-head"]) {
    assert.doesNotMatch(body(selector), /flex-wrap:\s*wrap/, `${selector} wraps, and a wrapped row takes height from the terminal`);
  }
  assert.match(body("\\.term-font"), /flex:\s*none/, ".term-font shrinks or wraps inside its row");
  assert.match(body('\\.col\\[data-folded="1"\\] \\.term-font'), /display:\s*none/, "a folded column still shows its font buttons");
  // Every font button is a .btn (web/js/fontcontrols.js), in the column and in
  // the session panel alike.
  assert.match(body("\\.btn:disabled"), /opacity:\s*0?\.\d+/, "a font button that is off looks on");
  // Found live: in a narrow centre the header with the buttons was wider than
  // the panel, the centre scrolled sideways and the close button went off the
  // edge. The header is a size container and gives the buttons up below the
  // width they fit in — a width that changes only with the panel's, never with
  // the session's name, so this never moves the terminal's pane on its own.
  assert.match(body("\\.session-panel \\.s-head"), /container-type:\s*inline-size/, "the panel header is no container, so nothing can give the font buttons up when it is narrow");
  assert.match(
    stripped,
    /@container\s*\(max-width:\s*\d+px\)\s*\{\s*\.session-panel \.term-font\s*\{\s*display:\s*none;?\s*\}\s*\}/,
    "a narrow panel header keeps the font buttons and pushes the close button off the edge",
  );
  // A browser sends no mousedown to a disabled button; the press has to reach
  // the group around it, which keeps the focus in the terminal.
  assert.match(body("\\.term-font button:disabled"), /pointer-events:\s*none/, "a press on a font button that is off takes the focus from the terminal");
  // The size between the buttons changes from "9 px" to "24 px"; a label
  // that changes width moves the button beside it from under the pointer.
  assert.match(body("\\.term-font-reset"), /font-variant-numeric:\s*tabular-nums/);
  assert.match(body("\\.term-font-reset"), /min-width:/, "the size label changes width, and A+ moves from under the pointer");
});

// The row of cards a session worked on sits above its terminal, and a row above
// a terminal that changes height resizes the session for everyone watching it
// (docs/engineering/live-terminal.md). So the row holds one line whatever it
// lists: it scrolls sideways instead of wrapping, and its height is fixed.
test("the session's card history is one line that never wraps", () => {
  const { topLevel } = scan(css);
  const selectors = new Set(topLevel.flatMap((rule) => rule.split(",").map((s) => s.trim())));
  for (const selector of [".session-panel .s-cards", ".session-panel .s-card", ".session-panel .s-card-archived"]) {
    assert.ok(selectors.has(selector), `${selector} is not a top-level rule in web/app.css`);
  }

  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const row = /(^|\})\s*\.session-panel \.s-cards\s*\{([^}]*)\}/m.exec(stripped);
  assert.ok(row, ".session-panel .s-cards has no rule body to check");
  assert.match(row[2], /flex:\s*none/, "the row can grow or shrink with the terminal");
  assert.match(row[2], /white-space:\s*nowrap/, "the row wraps, and a longer history makes the terminal shorter");
  assert.match(row[2], /overflow-x:\s*auto/, "a history wider than the panel cannot be scrolled to");
  assert.match(row[2], /\bheight:/, "the row's height depends on what it holds");
});

// The application's icon ships as two drawings, one per theme, and the
// stylesheet decides which is shown (web/js/icon.js says why it is not the
// page's decision). The trap is the one the palette at the top of the file
// warns about: a variant whose only rule lives inside the media query is right
// only while the system and the explicit choice agree. Someone on a light
// system who chooses dark would then read a dark page with the light drawing
// on it, and nothing anywhere would fail.
test("neither icon variant is decided inside the media query alone", () => {
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const outsideMedia = stripped.replace(/@media \(prefers-color-scheme: dark\) \{[\s\S]*?\n\}/g, "");

  assert.match(
    outsideMedia,
    /\.app-icon-dark\s*\{[^}]*display\s*:\s*none/,
    "the dark drawing must be hidden by a rule outside the media query, or it shows on a light page",
  );
  assert.match(
    outsideMedia,
    /:root\[data-theme="dark"\]\s+\.app-icon-dark\s*\{[^}]*display\s*:\s*block/,
    "an explicit dark choice must show the dark drawing even on a light system",
  );
  assert.match(
    outsideMedia,
    /:root\[data-theme="dark"\]\s+\.app-icon-light\s*\{[^}]*display\s*:\s*none/,
    "an explicit dark choice must hide the light drawing even on a light system",
  );
  assert.match(
    stripped,
    /@media \(prefers-color-scheme: dark\)[\s\S]*:root:not\(\[data-theme="light"\]\) \.app-icon-dark/,
    "a dark system with no explicit choice must show the dark drawing",
  );
});

// The bug this caught, on a live screen and not in any of the tests above:
// ".app-icon svg { display: block }" outranks ".app-icon-dark { display: none }"
// — one class and a type beats one class — so both drawings were painted side
// by side in the light theme. Nothing may set display on the drawings except
// the variant rules themselves, which all weigh the same.
test("nothing outranks the icon variants' own display rules", () => {
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  for (const [, selector, bodyText] of stripped.matchAll(/([^{}]*\.app-icon[^{}]*)\{([^}]*)\}/g)) {
    if (!/display\s*:/.test(bodyText)) continue;
    const name = selector.trim();
    assert.ok(
      name === ".app-icon" || /\.app-icon-(dark|light)$/.test(name),
      `${name} sets display on the icon and outranks the variant rules that decide which one is shown`,
    );
  }
});

// The row that fills the workspace path (web/js/setup.js's workspace step):
// the field, the button that opens the window's folder chooser, and the button
// that writes. Neither button had a single rule in this file, so a browser drew
// both of them itself — smaller and fainter than the field they stand beside,
// and carrying none of the panel's own button language.
//
// That is the lesson the folded column's unfold button above already paid for
// on a screenshot: a control that does not look like one does not exist for the
// person who needs it. It lands harder here, because the chooser is the only
// comfortable way to fill this field — the alternative is typing a path out by
// hand — and it is the first thing a person sees of this application.
//
// Whether the row reads right is a question only a browser and a pair of eyes
// can answer, which is what the acceptance screenshots are for. The floor kept
// here: both buttons are drawn, at the field's own size rather than shrunk
// below it, and exactly one of them wears the accent — the one that writes.
test("the workspace row's buttons are drawn, at the field's size, with the accent on the one that writes", () => {
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");

  // Every declaration that reaches a class, from each rule naming it: the
  // shared rule that sizes both buttons and the separate one that colours it.
  const declarations = (className) => {
    let found = "";
    for (const [, selector, bodyText] of stripped.matchAll(/([^{}]*)\{([^}]*)\}/g)) {
      if (selector.split(",").map((s) => s.trim()).includes(className)) found += bodyText;
    }
    return found;
  };

  const choose = declarations(".setup-choose");
  const create = declarations(".setup-create");
  assert.notEqual(choose, "", ".setup-choose has no rule in web/app.css, so the browser draws it and nobody can find it");
  assert.notEqual(create, "", ".setup-create has no rule in web/app.css, so the browser draws it");

  // Drawn as a button, and at the field's size: both are .btn (web/js/setup.js),
  // and the page they stand on asks the scale for its large step, a form
  // field's height and type. Which one wears the accent is setup.js's to say,
  // and web/tests/setup.test.js holds it to one.
  assert.match(declarations(".setup"), /--btn-height:\s*var\(--btn-h-lg\)/, "the setup page's buttons are not at the field's height");
  assert.match(declarations(".setup"), /--btn-font:\s*var\(--fs-sm\)/, "the setup page's buttons shrink their type below the field");
  for (const [name, rules] of [["choose", choose], ["create", create]]) {
    assert.doesNotMatch(rules, /font-size:|padding:|background:/, `the ${name} button draws itself past the button system`);
    assert.match(rules, /flex:\s*none/, `the ${name} button can be squeezed by the field beside it`);
  }
});

// The declarations of the rule whose selector list contains selector.
function ruleBody(selector) {
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  let from = 0;
  for (;;) {
    const at = stripped.indexOf(selector, from);
    if (at < 0) throw new Error(`web/app.css has no rule for ${selector}`);
    const open = stripped.indexOf("{", at);
    const tail = stripped.slice(at + selector.length, open).trim();
    if (tail === "" || tail.startsWith(",")) return stripped.slice(open + 1, stripped.indexOf("}", open));
    from = at + selector.length;
  }
}

// How many times a custom property is defined: the light palette and both dark ones.
function countDefinitions(token) {
  return (css.match(new RegExp(`${token}\\s*:`, "g")) ?? []).length;
}

// In the fleetdeck window the orchestrator and sessions columns are web views
// over glass. A background of their own would cover the glass with a flat
// panel; with reduced transparency there is no glass, and they must paint one.
test("a web view on glass or vibrancy paints no background of its own", () => {
  assert.match(ruleBody(':root[data-glass="glass"] body'), /background:\s*transparent/);
  assert.match(ruleBody(':root[data-glass="vibrancy"] body'), /background:\s*transparent/);
});

test("with reduced transparency a side surface paints its own panel, with a column's border", () => {
  const body = ruleBody(':root[data-glass="opaque"]:not([data-surface="board"]) body');
  assert.match(body, /background:\s*var\(--surface\)/);
  assert.match(body, /box-shadow:\s*inset 0 0 0 1px var\(--border\)/);
});

// Every rule for a selector, in file order: #board has more than one.
function ruleBodies(selector) {
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const bodies = [];
  for (let from = 0; ; ) {
    const at = stripped.indexOf(selector, from);
    if (at < 0) return bodies;
    const open = stripped.indexOf("{", at);
    const tail = stripped.slice(at + selector.length, open).trim();
    const head = stripped.lastIndexOf("}", at) + 1;
    const before = stripped.slice(head, at).trim();
    if ((tail === "" || tail.startsWith(",")) && (before === "" || before.endsWith(","))) {
      bodies.push(stripped.slice(open + 1, stripped.indexOf("}", open)));
    }
    from = at + selector.length;
  }
}

test("the board keeps clear of the capsules by the inset the window sends", () => {
  // Under the island's head too: the tabs, "Find card" and "+ Card" (T-226).
  assert.match(ruleBody(':root[data-surface="board"] #board'), /padding-top:\s*calc\(var\(--host-inset-top[^;]*\+\s*var\(--board-head\)\)/);
});

// The island begins where the panels do, under the window's bar, and its head
// sits inside it, not over the bar.
test("the board's island starts under the bar, its head inside it", () => {
  assert.match(ruleBody(':root[data-surface="board"] .col-center::before'), /top:\s*var\(--host-inset-top, 52px\);/);
  assert.match(ruleBody(':root[data-surface="board"] #tabs'), /top:\s*calc\(var\(--host-inset-top, 52px\) \+ 10px\)/);
  assert.equal(css.includes(':root[data-surface="board"] #tabs .tab {\n  display: none;'), false, "the tabs are shown in the window again");
});

// v0.10.0 made #board as wide as the window and kept its columns clear of the
// orchestrator panel with padding, so its scrollbar ran the full width, under
// both panels, and showed as a grey strip along the bottom of the window. With
// no room kept on the right, the last column could not be scrolled out from
// under the sessions panel either. The box that scrolls is now the open room
// between the panels, and only its margins come from the insets: the columns
// no longer run on under the sessions glass, since a scrolling box clips what
// is past its edge.
test("on the board the box that scrolls is the room between the panels", () => {
  const board = ruleBody(':root[data-surface="board"] #board');
  // The first column stays where the capsules and the sheets begin, with room
  // for the cards' shadow inside the box.
  assert.match(board, /margin-left:\s*calc\(var\(--host-inset-left[^)]*\)\s*-\s*var\(--gap-lg\)\)/);
  assert.match(board, /padding-left:\s*var\(--gap-lg\)/);
  assert.doesNotMatch(board, /padding-left:\s*var\(--host-inset-left/);
  // Its right edge is the sessions panel's left edge, folded or not, so at the
  // end of the scroll the last column is in the open, where a sheet ends.
  assert.match(board, /margin-right:\s*var\(--host-inset-content-right/);
  assert.match(board, /padding-right:\s*var\(--gap-lg\)/);
  assert.doesNotMatch(board, /--host-inset-right\b/);
});

// A trackpad or a wheel over the open room scrolls the board sideways as it
// did: the surface leaves the base rule's overflow-x alone and takes no input
// away from the box. Down its height the box does not scroll at all, its
// columns do (web/tests/board-columns-css.test.js).
test("on the board the box still scrolls sideways under a trackpad or a wheel", () => {
  const board = ruleBody(':root[data-surface="board"] #board');
  // Any overflow property but overflow-y: overflow, overflow-x, overflow-inline
  // and overflow-block all reach the sideways scrolling.
  assert.doesNotMatch(board, /overflow(?!-y\s*:)[a-z-]*\s*:/);
  assert.doesNotMatch(board, /pointer-events/);
  assert.doesNotMatch(board, /touch-action/);
});

// A thin bar, and a visible one: hiding it would take away the one sign that
// the board scrolls at all. A scrollbar-width or scrollbar-color other than
// auto makes WebKit, like Chrome, ignore ::-webkit-scrollbar altogether: the
// macOS 26 stand drew the base rule's thin bar 13 px tall with an 8px height
// asked for. The surface puts both back to auto for its height to count.
test("on the board the scrollbar is thin and never hidden", () => {
  const board = ruleBody(':root[data-surface="board"] #board');
  assert.match(board, /scrollbar-width:\s*auto/);
  assert.match(board, /scrollbar-color:\s*auto/);
  assert.match(ruleBody(':root[data-surface="board"] #board::-webkit-scrollbar'), /height:\s*8px/);
  assert.doesNotMatch(css.replace(/\/\*[\s\S]*?\*\//g, ""), /scrollbar-width:\s*none/);
});

// Everything above is the window's: a browser tab keeps the board it had.
test("in a browser tab the board scrolls as it did", () => {
  const board = ruleBodies("#board").find((body) => /overflow-x/.test(body));
  assert.ok(board, "web/app.css has no base #board rule with overflow-x");
  assert.match(board, /overflow-x:\s*auto/);
  assert.match(board, /padding:\s*var\(--gap\);/);
  assert.match(board, /scrollbar-width:\s*thin/);
  assert.doesNotMatch(board, /margin/);
  assert.match(ruleBody("#board::-webkit-scrollbar"), /height:\s*10px/);
});

// What opens over the board -- a card, a session, a document -- keeps clear of
// the sessions panel by the same inset, and a little more.
test("a sheet and the documents keep clear of the sessions panel", () => {
  assert.match(ruleBody(':root[data-surface="board"] #card-panel'), /right:\s*calc\(var\(--host-inset-content-right/);
  assert.match(ruleBody(':root[data-surface="board"] .docs'), /--host-inset-content-right/);
});

// The new card form is a window over the board: centred, about 60% of the
// room each way, and never wider or taller than the room less a margin, so a
// narrow window still shows all of it. A fixed box with all four edges and a
// size is centred by margin: auto.
test("the new card form opens centred at about 60% of the room", () => {
  // The rule of its own, not the one that sizes its buttons beside other containers.
  const form = css.match(/\n\.newcard\s*\{([^}]*)\}/)[1];
  assert.match(form, /position:\s*fixed/);
  assert.match(form, /inset:\s*0/);
  assert.match(form, /margin:\s*auto/);
  assert.match(form, /width:\s*min\(max\(\d+rem,\s*60vw\),\s*calc\(100vw - 2 \* var\(--gap-lg\)\)\)/);
  assert.match(form, /height:\s*min\(max\(\d+rem,\s*60vh\),\s*calc\(100vh - 2 \* var\(--gap-lg\)\)\)/);
});

// On the board the room is between the panels and under the capsules, not the
// whole web view: the panels are other surfaces drawn over it.
test("on the board the new card form is centred in the room between the panels", () => {
  const form = ruleBody(':root[data-surface="board"] .newcard');
  assert.match(form, /top:\s*var\(--host-inset-top/);
  assert.match(form, /left:\s*var\(--host-inset-left/);
  assert.match(form, /right:\s*var\(--host-inset-content-right/);
  assert.match(form, /bottom:\s*0/);
  assert.match(form, /--newcard-room-w:\s*calc\(100vw - var\(--host-inset-left[^)]*\) - var\(--host-inset-content-right/);
  assert.match(form, /width:\s*min\(max\(\d+rem,\s*calc\(var\(--newcard-room-w\) \* 0\.6\)\),\s*calc\(var\(--newcard-room-w\) - 2 \* var\(--gap-lg\)\)\)/);
  assert.match(form, /height:\s*min\(max\(\d+rem,\s*calc\(var\(--newcard-room-h\) \* 0\.6\)\),\s*calc\(var\(--newcard-room-h\) - 2 \* var\(--gap-lg\)\)\)/);
  // Not --host-inset-right: that is 0, the board running on under the sessions
  // glass, and a form that kept clear of it would open under the sessions panel.
  assert.doesNotMatch(form, /--host-inset-right\b/);
  assert.match(ruleBody(':root[data-surface="board"] #tabs'), /left:\s*var\(--host-inset-left/);
});

// In the window a panel's width is dragged at the panel's edge by the window.
// The page's own strip stays for a browser tab and goes in a surface, where it
// would drag a column that already fills its web view and move nothing.
test("the page's resize strip is left to a browser tab", () => {
  assert.match(ruleBody(":root[data-surface] .col-grip"), /display:\s*none/);
});

test("every glass token has a light and both dark definitions", () => {
  for (const token of ["--on-glass-muted", "--surface-on-glass", "--glass-control", "--island-shadow"]) {
    assert.equal(countDefinitions(token), 3, token);
  }
});

// The board is dimmed while a card, a document or a session is open over it.
// The stylesheet decides that from the overlays' own hidden attribute, so no
// module has to keep a second piece of state in step with three panels.
// T-091: the card sheet is a frame -- head, tabs, and a stage holding the open
// tab's pane and the author's session -- and only the pane scrolls: the session
// and the tabs stay in sight while the document is read.
test("the card sheet is a column whose pane scrolls and nothing else", () => {
  assert.match(ruleBody("#card-panel"), /display:\s*flex/);
  assert.match(ruleBody("#card-panel"), /flex-direction:\s*column/);
  assert.match(ruleBody("#card-panel"), /overflow:\s*hidden/);
  assert.match(ruleBody(".card-stage"), /min-height:\s*0/);
  assert.match(ruleBody(".card-pane"), /overflow:\s*auto/);
  assert.match(ruleBody(".card-pane"), /min-height:\s*0/);
  assert.match(ruleBody(".card-tabs"), /overflow-x:\s*auto/);
});

test("the session sits below the document or beside it, as the stage says, at the size it carries", () => {
  assert.match(ruleBody('.card-stage[data-dock="bottom"]'), /flex-direction:\s*column/);
  assert.match(ruleBody('.card-stage[data-dock="right"]'), /flex-direction:\s*row/);
  assert.match(ruleBody(".card-dock"), /var\(--card-dock-size/);
  assert.match(ruleBody('.card-dock[data-open="false"]'), /flex:\s*none/, "a folded session takes only its handle");
});

// On a narrow sheet the handle's controls wrap to a line of their own rather
// than going out past the sheet's edge (the stand's 1000 pt frames, T-091).
test("the session's handle wraps rather than cutting off its controls", () => {
  assert.match(ruleBody(".card-dock-handle"), /flex-wrap:\s*wrap/);
});

test("the dots say each author's state in the palette's own colours", () => {
  const colours = {
    waiting: "--attn",
    stalled: "--danger",
    working: "--ok",
    stopped: "--text-faint",
    orchestrator: "--accent",
  };
  for (const [state, token] of Object.entries(colours)) {
    for (const dot of [".card-tab-dot", ".card-dock-dot"]) {
      const body = ruleBody(`${dot}[data-state="${state}"]`);
      assert.match(body, new RegExp(`var\\(${token}\\)`), `${dot} ${state}`);
      assert.doesNotMatch(body, /#[0-9a-f]{3,6}\b/i, `${dot} ${state} names a colour of its own`);
    }
  }
  for (const state of ["dead", "unknown"]) {
    assert.match(ruleBody(`.card-tab-dot[data-state="${state}"]`), /background:\s*transparent/, `${state} is a hollow dot`);
  }
});

test("nothing the card sheet adds is the window's ground, and the width decides the place in the page's script, not a media query", () => {
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  for (const cls of ["card-stage", "card-pane", "card-dock", "card-tabs"]) {
    assert.doesNotMatch(stripped, new RegExp(`\\.${cls}[^{]*\\{[^}]*data-window-ground`), cls);
  }
  assert.doesNotMatch(stripped, /@media[^{]*width[^{]*\{[^@]*card-(stage|dock|tabs)/, "the place is chosen in web/js/carddock.js");
});

test("the board is dimmed under an open sheet and only then", () => {
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  assert.match(ruleBody("#sheet-scrim"), /display:\s*none/, "the scrim shows with nothing open");
  for (const panel of ["#card-panel", "#reader-panel", "#session-panel", "#review-panel"]) {
    assert.match(
      stripped,
      new RegExp(`:root\\[data-surface="board"\\] #center:has\\([^{]*${panel}:not\\(\\[hidden\\]\\)[^{]*\\) > #sheet-scrim\\s*\\{[^}]*display:\\s*block`),
      `${panel} open does not dim the board`,
    );
  }
});

// Fix round 1, item 4: the review overlay is a fourth sheet over the same
// column as the card panel, the reader and the session panel, and in the
// fleetdeck window it needs the same rounded sheet and round close button as
// the other three — the base rule alone (#card-panel, #reader-panel,
// #review-panel, further up this file) only covers a browser tab.
test("the review overlay gets the same window sheet as the card and reader panels", () => {
  assert.match(
    ruleBody(':root[data-surface="board"] #review-panel'),
    /position:\s*absolute/,
    "#review-panel is not part of the window's sheet position group",
  );
  // Every sheet's close button is a .btn .btn-icon (web/js/review.js, card.js,
  // reader.js), round in a browser tab and in the window alike.
  assert.match(ruleBody(".btn-icon"), /width:\s*var\(--btn-height\)/, "an icon button is not as wide as it is tall");
});

// The operator's first use: scrolled, the sheet's glass ended mid-diff and the
// rest ran on over the bare page. The review sheet is a frame like the card
// sheet: its head stays, its body scrolls inside it, nothing leaves it.
test("the review sheet keeps its height and scrolls its body inside it", () => {
  const own = ruleBodies("#review-panel");
  assert.ok(own.some((b) => /display:\s*flex/.test(b) && /flex-direction:\s*column/.test(b) && /overflow:\s*hidden/.test(b)), "#review-panel is not a clipped column");
  assert.doesNotMatch(ruleBody(':root[data-surface="board"] #review-panel'), /overflow/, "the window's sheet must not undo the clip");
  const body = ruleBody(".review-body");
  assert.match(body, /overflow:\s*auto/);
  assert.match(body, /min-height:\s*0/);
  assert.match(body, /flex:\s*1/);
});

// Each file is an island of its own, with a head that stays while it scrolls,
// and a line reads as something to press: lit under the pointer, its "+"
// shown there.
test("a file of the review is an island with a sticky head, and a line is lit with its + under the pointer", () => {
  const file = ruleBody(".review-file");
  assert.match(file, /border-radius:\s*var\(--radius-lg\)/);
  assert.match(file, /box-shadow:[^;]*var\(--/);
  assert.match(file, /overflow:\s*clip/, "clip, not hidden: hidden would make a scroll box and unstick the head");
  const head = ruleBody(".review-file-name");
  assert.match(head, /position:\s*sticky/);
  assert.match(head, /top:\s*0/);
  assert.match(head, /background:\s*var\(--/, "a sticky head needs a ground, or the lines show through it");
  assert.match(ruleBody(".review-line:hover"), /background/);
  assert.match(ruleBody("button.review-line-add"), /opacity:\s*0/);
  assert.match(ruleBody(".review-line:hover button.review-line-add"), /opacity:\s*1/);
  assert.match(ruleBody("button.review-line-add:focus-visible"), /opacity:\s*1/, "a keyboard still finds the +");
  assert.match(ruleBody(".review-line-picked"), /background/);
});

// The operator's size when set (web/js/review.js), the multiple until then.
const REVIEW_CODE_SIZE = /font-size:\s*var\(--review-code-size,\s*calc\(var\(--fs-sm\)\s*\*\s*([\d.]+)\)\)/;

test("the diff's rows, code and gutter are a sixth larger than the panel's small text, the + as tall as its row", () => {
  const line = ruleBody(".review-line");
  const factor = REVIEW_CODE_SIZE.exec(line);
  assert.ok(factor, ".review-line's font size is not the operator's, falling back to a multiple of --fs-sm");
  assert.ok(Number(factor[1]) >= 1.15 && Number(factor[1]) <= 1.2, `factor ${factor[1]}`);
  assert.match(line, /line-height:/);
  assert.match(line, /align-items:\s*stretch/);
  assert.match(ruleBody("button.review-line-add"), /align-self:\s*stretch/);
});

// The expand controls were small pale targets. Each strip is a band as tall
// as a diff row, in the rows' own size, its buttons the full height of it and
// lit under the pointer as a line is.
test("an expand strip is a full diff row, its buttons as tall as the row and lit under the pointer", () => {
  const strip = ruleBody(".review-expand");
  const factor = REVIEW_CODE_SIZE.exec(strip);
  assert.ok(factor, ".review-expand's font size is not the rows' size");
  assert.equal(factor[1], REVIEW_CODE_SIZE.exec(ruleBody(".review-line"))[1], "the strip is not the rows' size");
  assert.match(strip, /line-height:\s*1\.6/);
  assert.match(strip, /align-items:\s*stretch/);
  assert.doesNotMatch(strip, /padding:\s*2px/);
  const button = ruleBody(".review-expand button");
  assert.match(button, /align-self:\s*stretch/);
  assert.match(button, /padding:\s*0 var\(--gap\)/);
  assert.match(ruleBody(".review-expand button:hover:not(:disabled)"), /background-image:/);
});

// The form's buttons are .btn capsules (their look is web/tests/buttons-css
// .test.js's to pin), placed side by side at the right, and nothing in the
// review names a colour of its own: WebKit's default submit button was the
// bright blue full-width bar.
test("the review form's buttons sit side by side at the right, and the review names no colour of its own", () => {
  const bar = ruleBody(".review-form-actions");
  assert.match(bar, /display:\s*flex/);
  assert.match(bar, /justify-content:\s*flex-end/);
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
  for (const m of stripped.matchAll(/([^{}]*\.review-[^{}]*)\{([^}]*)\}/g)) {
    assert.doesNotMatch(m[2], /#[0-9a-f]{3,8}\b|rgb\(/i, `${m[1].trim()} names a colour of its own`);
  }
});

// A long diff is tens of thousands of nodes, and without this every repaint on
// the page — a terminal line in the review's own session — lays out and paints
// all of it. review.js keeps the skipped files' heights through a rebuild.
test("a diff's files off screen are skipped by the renderer", () => {
  const body = css
    .replace(/\/\*[\s\S]*?\*\//g, "")
    .match(/(?:^|\})\s*\.review-file\s*\{([^}]*)\}/)?.[1];
  assert.ok(body, "web/app.css has a .review-file rule");
  assert.match(body, /content-visibility:\s*auto/);
});

// What the panel draws while it waits (T-159) moves: the bar along a card
// being written and the ring of a session being started. For a person who
// asked the system for less motion both stand still, and still say they wait.
test("what waits moves, and stands still under reduced motion", () => {
  const plain = css.replace(/\/\*[\s\S]*?\*\//g, "");
  for (const selector of [".kcard-pending::after", ".sspin"]) {
    const escaped = selector.replace(/[.*+?^${}()|[\]\\:]/g, "\\$&");
    const own = plain.match(new RegExp(`(?:^|\\})\\s*${escaped}\\s*\\{([^}]*)\\}`))?.[1];
    assert.ok(own, `web/app.css has a ${selector} rule`);
    assert.match(own, /animation:\s*\S/, `${selector} does not move at all`);
    const blocks = [...plain.matchAll(/@media \(prefers-reduced-motion: reduce\)\s*\{((?:[^{}]*\{[^}]*\})*)\s*\}/g)];
    const block = blocks.find((m) => new RegExp(`${escaped}\\s*\\{`).test(m[1]));
    const still = block?.[1].match(new RegExp(`${escaped}\\s*\\{([^}]*)\\}`))?.[1];
    assert.ok(still, `${selector} keeps moving under reduced motion`);
    assert.match(still, /animation:\s*none/);
    // Same specificity, so the later rule wins: an override above the rule it
    // overrides is no override at all — the bar ran on for a person who asked
    // for less motion, and only a browser showed it.
    const ownAt = plain.search(new RegExp(`(?:^|\\})\\s*${escaped}\\s*\\{`));
    assert.ok(block.index > ownAt, `the reduced-motion rule for ${selector} comes before the rule it overrides`);
  }
});

// The board's failed-commit note (T-161) is a row in the centre column's flow,
// above the board: nothing about it may take it out of the flow and over the
// columns' heads, its buttons keep a margin from the edge, and a long reason
// wraps whole rather than being cut (T-178: cut, it could not be read).
test("the failed-commit note is a row of its own above the board, never drawn over it", () => {
  const plain = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const rule = (selector) => plain.match(new RegExp(`(?:^|\\})\\s*${selector.replace(/[.*+?^${}()|[\]\\:]/g, "\\$&")}\\s*\\{([^}]*)\\}`))?.[1];
  const note = rule(".commit-note");
  assert.ok(note, "web/app.css has a .commit-note rule");
  assert.doesNotMatch(note, /position:\s*(absolute|fixed)/, "the note is taken out of the flow");
  assert.match(note, /flex:\s*none/, "the note gives way to the board instead of keeping its height");
  assert.match(note, /margin:\s*\S/);
  const body = rule(".commit-note-body");
  assert.match(body, /min-width:\s*0/);
  assert.match(body, /overflow-wrap:\s*anywhere/, "a path with no spaces in it runs past the note");
  assert.doesNotMatch(plain, /\.commit-note[^{]*\{[^}]*(text-overflow:\s*ellipsis|white-space:\s*nowrap)/, "the reason is cut");
  assert.doesNotMatch(plain, /#tabs[^{]*\.commit-note/, "the note is styled as part of the tab row");
});

// In the window the board's web view runs under the toolbar and both panels:
// the note at the column's top was drawn under the capsules (T-178). There it
// stands in the room the columns have, below the toolbar.
test("in the window the failed-commit note stands below the toolbar, between the panels", () => {
  const plain = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const note = plain.match(/:root\[data-surface="board"\] \.commit-note\s*\{([^}]*)\}/)?.[1];
  assert.ok(note, "the board surface does not place the note");
  assert.match(note, /margin:\s*calc\(var\(--host-inset-top[^;]*--board-head[^;]*--host-inset-content-right[^;]*--host-inset-left/);
});

// In the window the tab row is drawn over the page, see-through: the settings,
// which scroll as a whole, scrolled up under it, and their sticky navigation
// stuck under the tabs. The scroller itself starts below the head there.
test("in the window the settings scroll below the tab row, not under it", () => {
  const plain = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const scroller = plain.match(/:root\[data-surface="board"\] #settings\s*\{([^}]*)\}/)?.[1];
  assert.ok(scroller, "the board surface does not place the settings' scroller");
  assert.match(scroller, /margin-top:\s*calc\(var\(--host-inset-top[^;]*--board-head/);
  const layout = plain.match(/:root\[data-surface="board"\] \.settings-layout\s*\{([^}]*)\}/)?.[1];
  assert.doesNotMatch(layout, /padding:\s*calc\(var\(--host-inset-top/, "the layout still pads itself down instead");
});
