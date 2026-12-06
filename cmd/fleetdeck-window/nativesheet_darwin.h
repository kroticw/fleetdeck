#ifndef FLEETDECK_NATIVESHEET_DARWIN_H
#define FLEETDECK_NATIVESHEET_DARWIN_H

// The session sheet drawn natively over the board (macos/Sources/
// FleetdeckWindowKit/NativeSessionSheet.swift), in place of the board page's
// #session-panel (web/js/session.js, requests.js): the session's head, the
// cards it worked on, its live terminal, and a Codex session's requests.
//
// fd_native_sheet_create puts the sheet for session short, named name like a
// surface (surfaceName("session", n)), into container (fd_frame_sheet), its
// terminal coloured for theme ("light", "dark", or "" for the system's). It
// reads nothing until fd_native_sheet_load gives it the panel's page address:
// it then follows the snapshot stream there, asks for the session's cards and
// opens its terminal once laid out. Its calls to the window go through
// fleetdeckSurfaceMessage as a page's do, and are never answered:
// fleetdeckOpen for a card, fleetdeckSheet "close" for its ✕. On a stand
// (on_stand non-zero) it says through fleetdeckStandReport
// {"report":"sessionSheet",...} whenever what it shows changes.
void *fd_native_sheet_create(void *container, const char *name, const char *short_id, const char *theme,
                             int on_stand);
void fd_native_sheet_load(void *sheet, const char *url);
// fd_native_sheet_receive hands the sheet one of the window's messages, as
// JSON: {"type":"theme","choice":...}.
void fd_native_sheet_receive(void *sheet, const char *json);
// fd_native_sheet_focus gives the terminal the keys, or the sheet before the
// terminal is in it (the terminal takes them once placed).
void fd_native_sheet_focus(void *sheet);
// fd_native_sheet_destroy stops the stream, the terminal and every request,
// takes the view down and releases everything fd_native_sheet_create
// allocated.
void fd_native_sheet_destroy(void *sheet);

// How many native sheets are not freed yet.
int fd_native_sheet_live(void);
// fd_test_native_sheet_run hands the sheet a snapshot as the stream would
// ("snapshot:<json>"), or nothing (""), and answers what it shows as JSON,
// for the tests; the string is the Swift layer's until the next call.
const char *fd_test_native_sheet_run(void *sheet, const char *command);

#endif
