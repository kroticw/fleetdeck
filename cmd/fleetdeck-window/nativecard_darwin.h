#ifndef FLEETDECK_NATIVECARD_DARWIN_H
#define FLEETDECK_NATIVECARD_DARWIN_H

// The card sheet and the document reader drawn natively over the board
// (macos/Sources/FleetdeckWindowKit/NativeCardSheet.swift), in place of the
// board page's #card-panel (web/js/card.js) and #reader-panel (reader.js): a
// card's fields, documents, body and backlinks, a tab per document it links
// with the author's session docked beside it, and a document read on its own.
//
// fd_native_card_create puts a sheet into container (fd_frame_sheet), named
// name like a surface (surfaceName("card", n) or surfaceName("reader", n)):
// kind "card" opens the card at path, on the tab of doc (a link name or a
// document's path, "" for the card's own); kind "doc" opens the reader on the
// document at path. Its terminal is coloured for theme ("light", "dark", or ""
// for the system's). It reads nothing until fd_native_card_load gives it the
// panel's page address. Its calls to the window go through
// fleetdeckSurfaceMessage as a page's do, and are never answered:
// fleetdeckOpen for a session, a document, a card, the orchestrator or the
// review; fleetdeckSheet "close" for its ✕, Esc and a press on the scrim. On a
// stand (on_stand non-zero) it says through fleetdeckStandReport
// {"report":"cardSheet",...} what the board page's card sheet said, and takes
// the place stand_open names (carddoc-bottom, -right, -rail, -flip).
void *fd_native_card_create(void *container, const char *name, const char *kind, const char *path, const char *doc,
                            const char *theme, int on_stand, const char *stand_open);
void fd_native_card_load(void *sheet, const char *url);
// fd_native_card_receive hands the sheet one of the window's messages, as
// JSON: {"type":"theme","choice":...}.
void fd_native_card_receive(void *sheet, const char *json);
// fd_native_card_focus gives the sheet the keys.
void fd_native_card_focus(void *sheet);
// fd_native_card_destroy stops the stream, the terminal and every request,
// takes the view down and releases everything fd_native_card_create allocated.
void fd_native_card_destroy(void *sheet);

// How many native card sheets and readers are not freed yet.
int fd_native_card_live(void);
// fd_test_native_card_run hands the sheet a snapshot ("snapshot:<json>") or a
// documentation list ("docs:<json>") as the panel would, picks a tab
// ("pick:<key>"), or nothing (""), and answers what it shows as JSON;
// "report" answers its stand report. The string
// is the Swift layer's until the next call.
const char *fd_test_native_card_run(void *sheet, const char *command);

#endif
