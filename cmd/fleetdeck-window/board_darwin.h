#ifndef FLEETDECK_BOARD_DARWIN_H
#define FLEETDECK_BOARD_DARWIN_H

#include <stdint.h>

// The app, its window and the board's web view (macos/.../Board.swift). One
// board a process. fd_board_new returns with the app launched and the window
// shown. Every function but fd_board_dispatch and fd_board_terminate is called
// on the main thread.
void fd_board_new(void);
void *fd_board_window(void);
void fd_board_set_title(const char *title);
void fd_board_set_size(int width, int height);
void fd_board_navigate(const char *url);
void fd_board_set_html(const char *html);
void fd_board_init(const char *js);
void fd_board_eval(const char *js);
// fd_board_dispatch runs fleetdeckBoardDispatch(id) on the main queue.
void fd_board_dispatch(uintptr_t id);
void fd_board_run(void);
void fd_board_terminate(void);
void fd_board_destroy(void);

#endif
