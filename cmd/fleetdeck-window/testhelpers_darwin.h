#ifndef FLEETDECK_TESTHELPERS_DARWIN_H
#define FLEETDECK_TESTHELPERS_DARWIN_H

// For the tests, which cannot use cgo themselves (testhelpers in
// macos/Sources/FleetdeckWindowKit/TestSupport.swift).
void *fd_test_board_window(double width, double height);
int fd_test_subview_count(void *view);
void fd_test_turn_run_loop(double seconds);

#endif
