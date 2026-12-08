#ifndef FLEETDECK_PANELSTATE_DARWIN_H
#define FLEETDECK_PANELSTATE_DARWIN_H

// The window's own screens (macos/Sources/FleetdeckWindowKit/PanelState.swift),
// drawn natively in the frame in place of the HTML pages the window once put
// into the board's web view.
//
// fd_frame_show_state puts one of the window's own pages up -- page is an
// ownPage as JSON (owner.go) -- over the board's web view and the native
// board's layer, under the band the window is dragged by, which it keeps at
// least as tall as the title bar; it takes the keys. "" takes it down.
void fd_frame_show_state(void *frame, const char *page);
// fd_frame_show_notice puts the notice about a panel of another build -- a
// noticeView as JSON (foreign.go) -- across the window's bottom, over
// everything else; "" takes it down.
void fd_frame_show_notice(void *frame, const char *notice);

// A press on either's button, and what either shows once laid out, call
// fleetdeckPanelState with a JSON message: {"action":"retry"},
// {"action":"reload"}, {"action":"replace","pid":N}, or a report
// {"report":"panelState"|"panelNotice", ...}.

// How many screens and notices are not freed yet.
int fd_panel_screens_live(void);
// fd_test_panel_screens_run presses the state screen's button ("press:state"),
// the notice's ("press:notice"), or nothing (""), and answers what both show
// as JSON: {"state":<report>|null,"notice":<report>|null,"band":<height>}. The
// string is the Swift layer's until the next call.
const char *fd_test_panel_screens_run(void *frame, const char *command);

#endif
