// The value types of cmd/fleetdeck-window/frame_darwin.h, declared again for the
// Swift layer with the same layout: the window passes and receives them by value.
#ifndef FLEETDECK_FRAME_TYPES_H
#define FLEETDECK_FRAME_TYPES_H

typedef struct {
  double x, y, w, h;
} fd_rect;

typedef struct {
  char kind[64];
  fd_rect r;
  int visible;
  double alpha;
} fd_overlay;

#endif
