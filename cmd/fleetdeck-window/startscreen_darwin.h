#ifndef FLEETDECK_STARTSCREEN_DARWIN_H
#define FLEETDECK_STARTSCREEN_DARWIN_H

// The start screen (macos/Sources/FleetdeckWindowKit/StartScreen.swift): the
// start page drawn natively in the frame, in place of the panel's start page
// the window once loaded into the board's web view.
//
// fd_frame_show_start puts it up -- page is a startPage as JSON
// (startscreen_darwin.go) -- over the board's web view and the native board's
// layer, under the window's own state screen and the band the window is
// dragged by, which it keeps at least as tall as the title bar; it takes the
// keys. Put up again while up, it reads the panel afresh. "" takes it down.
void fd_frame_show_start(void *frame, const char *page);

// A fleet chosen, and what it shows once laid out, call fleetdeckStartScreen
// with a JSON message: {"action":"open","fleet":<name>}, or a report
// {"report":"startScreen", ...}.

// How many start screens are not freed yet.
int fd_start_screens_live(void);
// fd_test_start_screen_run gives the start screen up one command (the list is
// at testStartScreenRun in StartScreen.swift) and answers what it shows, as
// its report, or "null" with none up. The string is the Swift layer's until
// the next call.
const char *fd_test_start_screen_run(void *frame, const char *command);

#endif
