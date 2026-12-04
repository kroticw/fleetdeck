// web/js/_tests/standsurfaces.test.js
//
// What the stand hears of the window's surfaces beyond the board's sideways
// scrolling (web/js/standreport.js): the board's scrolling down its height.

//
// v0.10.1 on the operator's glass: a column longer than the window made the
// whole board scroll down, and WebKit drew the classic 15 px bar for it at the
// board's right edge, which is the sessions glass's left edge. It read as a
// second, darker island behind the sessions one. The stand's board had a card
// per stage, never taller than the window, and its report said nothing of
// height.
//
// Run with: node --test web/js/_tests/standsurfaces.test.js

import test from "node:test";
import assert from "node:assert/strict";
import { boardScrollReport } from "../standreport.js";

const NO_BORDER = { borderTopWidth: "0px", borderBottomWidth: "0px", borderLeftWidth: "0px", borderRightWidth: "0px" };

// A board in the window, its columns boxes of their own with the sizes WebKit
// gives them: offsetWidth less clientWidth is the bar down a box's right side.
function tallBoard({ board = {}, overflowY = "auto", columns = [] } = {}) {
  const cols = columns.map((c) => ({ getBoundingClientRect: () => ({ right: 600 }), ...c }));
  const el = {
    scrollWidth: 800,
    clientWidth: 800,
    offsetWidth: 800,
    scrollHeight: 700,
    clientHeight: 700,
    offsetHeight: 700,
    scrollLeft: 0,
    getBoundingClientRect: () => ({ left: 0, right: 800 }),
    querySelectorAll: () => cols,
    ...board,
  };
  const styles = new Map([[el, { overflowX: "auto", overflowY, ...NO_BORDER }]]);
  for (const c of cols) styles.set(c, { ...NO_BORDER });
  const root = { clientWidth: 1000 };
  const win = {
    document: { documentElement: root },
    getComputedStyle: (node) => (node === root ? { getPropertyValue: () => "200px" } : styles.get(node)),
  };
  return { win, board: el };
}

const column = (sizes) => ({ offsetWidth: 214, clientWidth: 214, scrollHeight: 300, clientHeight: 640, ...sizes });

test("a board taller than its room reports the bar down its right edge", () => {
  const { win, board } = tallBoard({
    board: { clientWidth: 785, scrollHeight: 2400 },
    columns: [column({ scrollHeight: 2300, clientHeight: 2300 })],
  });
  const report = boardScrollReport(win, board);
  assert.equal(report.scrollHeight, 2400);
  assert.equal(report.clientHeight, 700);
  assert.equal(report.overflowY, "auto");
  assert.equal(report.scrollbarWidth, 15);
  assert.equal(report.columnScrollbarWidth, 0);
  assert.equal(report.contentTallerThanRoom, true);
});

test("a board whose columns scroll on their own reports their bars and none of its own", () => {
  const { win, board } = tallBoard({
    overflowY: "hidden",
    columns: [column({ clientWidth: 208, scrollHeight: 2000 }), column({})],
  });
  const report = boardScrollReport(win, board);
  assert.equal(report.overflowY, "hidden");
  assert.equal(report.scrollbarWidth, 0);
  assert.equal(report.columnScrollbarWidth, 6);
  assert.equal(report.contentTallerThanRoom, true);
});

test("a board that fits its room reports nothing taller than it", () => {
  const { win, board } = tallBoard({ columns: [column({}), column({})] });
  const report = boardScrollReport(win, board);
  assert.equal(report.scrollbarWidth, 0);
  assert.equal(report.columnScrollbarWidth, 0);
  assert.equal(report.contentTallerThanRoom, false);
});
