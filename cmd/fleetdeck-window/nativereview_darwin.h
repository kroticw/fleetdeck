#ifndef FLEETDECK_NATIVEREVIEW_DARWIN_H
#define FLEETDECK_NATIVEREVIEW_DARWIN_H

// A card's review drawn natively over the board
// (macos/Sources/FleetdeckWindowKit/NativeReviewSheet.swift), in place of the
// board page's #review-panel (web/js/review.js): the card's branch as a diff,
// the operator's comments on its lines and the agent's answers, the rounds,
// and the card's session docked beside the diff.
//
// fd_native_review_create puts the sheet into container (fd_frame_sheet),
// named name like a surface (surfaceName("review", n)), on the review of the
// card at path; its way back opens the card on the tab of doc (a document's
// path, "" for the card's own). Its terminal is coloured for theme ("light",
// "dark", or "" for the system's). It reads nothing until fd_native_review_load
// gives it the panel's page address. Its calls to the window go through
// fleetdeckSurfaceMessage as a page's do, and are never answered:
// fleetdeckOpen for the way back (Back and Esc) and the orchestrator;
// fleetdeckSheet "close" for its ✕ and a press on the scrim.
void *fd_native_review_create(void *container, const char *name, const char *path, const char *doc,
                              const char *theme);
void fd_native_review_load(void *sheet, const char *url);
// fd_native_review_receive hands the sheet one of the window's messages, as
// JSON: {"type":"theme","choice":...}.
void fd_native_review_receive(void *sheet, const char *json);
// fd_native_review_focus gives the sheet the keys.
void fd_native_review_focus(void *sheet);
// fd_native_review_destroy stops the stream, the terminal and every request,
// takes the view down and releases everything fd_native_review_create allocated.
void fd_native_review_destroy(void *sheet);

// How many native review sheets are not freed yet.
int fd_native_review_live(void);
// fd_test_native_review_run hands the sheet a review ("review:<json>") or a
// snapshot ("snapshot:<json>") as the panel would, drags over new-side lines
// ("drag:<path>:<from>:<to>"), fails an add as a stale write does
// ("failadd:<path>:<line>:<text>"), steps the code's size ("font:<step>"),
// presses Esc ("escape", answering {"back":...}), or nothing (""), and answers
// what it shows as JSON. The string is the Swift layer's until the next call.
const char *fd_test_native_review_run(void *sheet, const char *command);

#endif
