#ifndef FLEETDECK_LIVETERMINAL_DARWIN_H
#define FLEETDECK_LIVETERMINAL_DARWIN_H

// The native live terminal (macos/Sources/FleetdeckWindowKit/LiveTerminal.swift),
// as the window's tests reach it on its own (LiveTerminalProbe.swift); the
// window shows it in the orchestrator's panel (nativeorchestrator_darwin.h).
//
// fd_test_live_terminal_create puts a 600 x 300 terminal into container, with
// one card ("T-1 fix") its wiki links can name, and no stream: nothing
// listens on its panel address. fd_test_live_terminal_run runs one command —
// "feed:<text>", "type:<text>", "step:<n>", "frame:<w>,<h>",
// "click:<col>,<row>" or "" — and answers the terminal's state as JSON; the
// string is the Swift layer's until the next call.
void *fd_test_live_terminal_create(void *container);
const char *fd_test_live_terminal_run(void *probe, const char *command);
void fd_test_live_terminal_destroy(void *probe);

// How many live terminals are not freed yet.
int fd_live_terminals(void);

#endif
