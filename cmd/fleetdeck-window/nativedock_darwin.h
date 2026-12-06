#ifndef FLEETDECK_NATIVEDOCK_DARWIN_H
#define FLEETDECK_NATIVEDOCK_DARWIN_H

// The terminal of a card's docked session drawn natively
// (macos/Sources/FleetdeckWindowKit/NativeDock.swift), in place of the xterm
// web/js/carddock.js makes in a browser tab. Only a card's review docks its
// session this way now (the card sheet is native, nativecard_darwin.h); the
// review around it stays the board's page: the page keeps the terminal's box and says where it is
// (fleetdeckDockTerminal), and the window lays the frame's dock view over it
// (fd_frame_place_dock).
//
// fd_native_dock_create makes the dock for session short, named name like a
// surface (surfaceName("dock", n)), in container (fd_frame_dock), its
// terminal coloured for theme ("light", "dark", or "" for the system's); board
// is the view the keys go back to when the dock is taken down holding them. It
// reads nothing until fd_native_dock_load gives it the panel's page address,
// and attaches nothing until fd_native_dock_attach says to (non-zero): then
// its terminal is made, fills the dock view and attaches once laid out; 0 lets
// it go. Its calls to the window go through fleetdeckSurfaceMessage as a
// page's do: fleetdeckOpen for a card a wiki link names, fleetdeckDockAttached
// once its terminal has attached. On a stand (on_stand non-zero) it says
// through fleetdeckStandReport {"report":"dockTerminal",...} its terminal's
// frame in the board page's CSS px whenever it changes.
void *fd_native_dock_create(void *container, void *board, const char *name, const char *short_id, const char *theme,
                            int on_stand);
void fd_native_dock_load(void *dock, const char *url);
void fd_native_dock_attach(void *dock, int attached);
// fd_native_dock_receive hands the dock one of the window's messages, as JSON:
// {"type":"theme","choice":...}.
void fd_native_dock_receive(void *dock, const char *json);
// fd_native_dock_focus gives the terminal the keys, if there is one.
void fd_native_dock_focus(void *dock);
// fd_native_dock_destroy stops the stream and the terminal, gives the board
// the keys if the terminal had them, takes the view down and releases
// everything fd_native_dock_create allocated.
void fd_native_dock_destroy(void *dock);

// How many native docks are not freed yet.
int fd_native_dock_live(void);
// fd_test_native_dock_run answers what the dock shows as JSON, for the tests:
// whether it has a terminal, in the window, with the keys, and the terminal's
// frame in the window; the string is the Swift layer's until the next call.
const char *fd_test_native_dock_run(void *dock);

#endif
