// web/js/hostactions.js — what the window asks of a page.
//
// The fleetdeck window drives its web views with messages through
// window.fleetdeckHost.receive (web/js/host.js). Each surface takes only the
// messages meant for it — the board, the one left, opens things and lays itself
// out around the native panels — and turns them into what the page already does
// when a person asks for the same thing.
import { onHostMessage } from "./host.js";

const ACCEPTS = {
  board: new Set(["open", "limits", "limitSources", "setTheme", "insets", "glass", "section"]),
};

// The theme the window's bar may set: ui.theme's own values, "" the system's.
const THEMES = new Set(["light", "dark", ""]);

export function wireHostActions(win, host, targets) {
  const accepts = ACCEPTS[host.surface];
  return onHostMessage(win, (message) => {
    if (!accepts.has(message.type)) return;
    switch (message.type) {
      case "open":
        if (message.kind === "card") targets.openCard(message.path);
        else if (message.kind === "doc") targets.openDoc(message.path);
        else if (message.kind === "session") targets.openSession(message.short);
        else if (message.kind === "domain") targets.openDomain(message.path ?? "");
        return;
      case "limits":
        targets.toggleLimits?.(Number.isFinite(message.left) ? { left: message.left, top: message.top } : undefined);
        return;
      case "limitSources":
        targets.openLimitSources();
        return;
      case "setTheme":
        if (THEMES.has(message.choice)) targets.setTheme(message.choice);
        return;
      case "insets":
        // right is what the board scrolls clear of (nothing: it runs on under the
        // sessions glass); contentRight is what a sheet or the documents keep
        // clear of, the sessions panel itself.
        targets.setInsets({ top: message.top, left: message.left, right: message.right, contentRight: message.contentRight });
        return;
      case "glass":
        targets.setGlass(message.glass);
        return;
      case "section":
        // The native board's tab row chose a section: Settings is the page's,
        // the board and the documents its own drawn over the page.
        if (typeof message.id === "string") targets.showSection?.(message.id);
        return;
    }
  });
}
