#ifndef FLEETDECK_NATIVESESSIONS_DARWIN_H
#define FLEETDECK_NATIVESESSIONS_DARWIN_H

// The sessions panel drawn natively (macos/Sources/FleetdeckWindowKit/
// NativeSessions.swift), in place of the sessions surface's web view.
//
// fd_native_sessions_create puts the panel, named name like a surface's web
// view (surfaceName), into container, drawn in glass (glass, vibrancy or
// opaque). It reads nothing until fd_native_sessions_load gives it the panel's
// page address: it then follows the snapshot stream there, and says
// fleetdeckPageLoaded "panel" through fleetdeckSurfaceMessage as a page does.
// Its calls to the window go the same way and are never answered.
void *fd_native_sessions_create(void *container, const char *name, const char *glass);
void fd_native_sessions_load(void *panel, const char *url);
// fd_native_sessions_receive hands the panel one of the window's messages, as
// JSON: {"type":"theme"|"glass"|"folded", ...}.
void fd_native_sessions_receive(void *panel, const char *json);
void fd_native_sessions_focus(void *panel);
// fd_native_sessions_destroy stops the stream, takes the view down and
// releases everything fd_native_sessions_create allocated.
void fd_native_sessions_destroy(void *panel);

// How many native panels are not freed yet: the tests' measure of a panel
// that leaves nothing behind.
int fd_native_sessions_live(void);

#endif
