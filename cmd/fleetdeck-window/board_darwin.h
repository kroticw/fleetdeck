#ifndef FLEETDECK_BOARD_DARWIN_H
#define FLEETDECK_BOARD_DARWIN_H

#include <stdint.h>

// The app and its window, with the window's wall for its content
// (macos/.../Board.swift). One window a process. fd_board_new returns with the
// app launched and the window shown. Every function but fd_board_dispatch and
// fd_board_terminate is called on the main thread.
void fd_board_new(void);
void *fd_board_window(void);
void fd_board_set_title(const char *title);
void fd_board_set_size(int width, int height);
// fd_board_dispatch runs fleetdeckBoardDispatch(id) on the main queue.
void fd_board_dispatch(uintptr_t id);
void fd_board_run(void);
void fd_board_terminate(void);
void fd_board_destroy(void);

#endif
