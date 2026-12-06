#ifndef FLEETDECK_NATIVEORCHESTRATOR_DARWIN_H
#define FLEETDECK_NATIVEORCHESTRATOR_DARWIN_H

// The orchestrator's panel drawn natively (macos/Sources/FleetdeckWindowKit/
// NativeOrchestrator.swift), in place of the orchestrator surface's web view:
// the pinned session's live terminal, the update's panel over it, and why
// there is no terminal when there is none.
//
// fd_native_orchestrator_create puts the panel, named name like a surface's
// web view (surfaceName), into container, drawn in glass (glass, vibrancy or
// opaque). It reads nothing until fd_native_orchestrator_load gives it the
// panel's page address: it then follows the snapshot stream there, and says
// fleetdeckPageLoaded "panel" through fleetdeckSurfaceMessage as a page does.
// Its calls to the window go the same way; a call with an answer is answered
// with a "reply" message. On a stand (on_stand non-zero) it also says, through
// fleetdeckStandReport as the orchestrator page did, its fit and the edges
// down its terminal, and, when stand_open names a state of Check for
// Updates… (check-*), holds its update panel in that state and reports it.
void *fd_native_orchestrator_create(void *container, const char *name, const char *glass, int on_stand,
                                    const char *stand_open);
void fd_native_orchestrator_load(void *panel, const char *url);
// fd_native_orchestrator_receive hands the panel one of the window's messages,
// as JSON: {"type":"theme"|"glass"|"folded"|"fullscreen"|"focusTerminal"|
// "update"|"updateProgress"|"reply", ...}.
void fd_native_orchestrator_receive(void *panel, const char *json);
// fd_native_orchestrator_focus gives the terminal the keys, or the panel when
// it has no terminal.
void fd_native_orchestrator_focus(void *panel);
// fd_native_orchestrator_destroy stops the stream and the terminal, takes the
// view down and releases everything fd_native_orchestrator_create allocated.
void fd_native_orchestrator_destroy(void *panel);

// How many native orchestrator panels are not freed yet.
int fd_native_orchestrator_live(void);
// The panel's stand reports as laid out now, one JSON array, for the tests;
// the string is the Swift layer's until the next call.
const char *fd_test_native_orchestrator_reports(void *panel);
// fd_test_native_orchestrator_run hands the panel a snapshot as the stream
// would ("snapshot:<json>"), or nothing (""), and answers what it shows as
// JSON, for the tests; the string is the Swift layer's until the next call.
const char *fd_test_native_orchestrator_run(void *panel, const char *command);

#endif
