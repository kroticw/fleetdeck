#ifndef FLEETDECK_NATIVEBOARD_DARWIN_H
#define FLEETDECK_NATIVEBOARD_DARWIN_H

// The board drawn natively in the window (macos/Sources/FleetdeckWindowKit/
// NativeBoard.swift, BoardViews.swift), in place of the board page's centre
// column (web/js/board.js, boardhead.js, sections.js, boardmove.js,
// newcard.js, commitnote.js, docs.js): the tab row, the columns and their
// cards, moves with their questions, the new card form, the failed commits'
// note and the documentation tab, and the domain windows (domains.js:
// "New domain" and a domain's repositories). The page still loads under it;
// the board hides while the page shows its limits menu.
//
// fd_native_board_create puts the board into container (fd_frame_board_layer),
// named name like a surface (surfaceName("nativeboard", n)), its controls
// drawn for glass ("glass", "vibrancy" or "opaque"). It reads nothing until
// fd_native_board_load gives it the panel's page address. Its calls to the
// window go through fleetdeckSurfaceMessage as a page's do: fleetdeckOpen for
// a card, fleetdeckSection for a tab pressed, fleetdeckCapsules with the bar's
// model, fleetdeckTopBand with the room above it, fleetdeckUpdateKnown once,
// and on a stand (on_stand non-zero) fleetdeckStandReport with what the board
// page reported (its scrolling, a scrolled column, its top band, the new card
// form's controls). stand_open is FLEETDECK_STAND_OPEN: "newcard" opens the form.
void *fd_native_board_create(void *container, const char *name, const char *glass, int on_stand, const char *stand_open);
void fd_native_board_load(void *board, const char *url);
// fd_native_board_receive hands the board one of the window's messages, as
// JSON: {"type":"theme"}, "glass", "section" {id}, "pageOver" {over},
// "domain" {name} (a domain's window, "" a new domain), "updateProgress",
// "reply".
void fd_native_board_receive(void *board, const char *json);
// fd_native_board_focus gives the board the keys: 0 when it is hidden and the
// page has them.
int fd_native_board_focus(void *board);
// fd_native_board_destroy stops the stream and every request, takes the view
// down and releases everything fd_native_board_create allocated.
void fd_native_board_destroy(void *board);

// How many native boards are not freed yet.
int fd_native_board_live(void);
// fd_test_native_board_run drives the board as the panel and the operator
// would and answers what it shows as JSON: "snapshot:<json>", "docs:<json>",
// "find:<query>", "fold:<stage>", "drag:<path>:<stage>", "begin:<path>:<stage>",
// "form", "section:<id>", "pageOver:<bool>", "choose:<id>", "stand",
// "domain:<name>", "domainFound:<dir>:<repo,...>", "domainInDir:<repo,...>",
// "domainCreate", "domainAdd:<repo>", "domainDelete", "key:esc", "" ;
// "report:<scrolling|topband|controls>" answers that stand report and
// "scrollTop:<stage>" a column's scroll. The string is the Swift layer's until
// the next call.
const char *fd_test_native_board_run(void *board, const char *command);

#endif
