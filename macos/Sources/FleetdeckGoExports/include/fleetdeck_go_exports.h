// Functions cmd/fleetdeck-window exports to the Swift layer with //export. They
// are not defined in this package: the window's Go binary defines them, and the
// final link of that binary resolves them.
#ifndef FLEETDECK_GO_EXPORTS_H
#define FLEETDECK_GO_EXPORTS_H

#include <stdint.h>

void fleetdeckMenuReload(void);
void fleetdeckMenuCheckForUpdates(void);
void fleetdeckMenuSettings(void);
void fleetdeckWindowChanged(char *kind);
void fleetdeckNavigationEvent(int kind, uintptr_t id, char *href, long code, char *domain, int pid);
int fleetdeckBoardNavigation(char *href);
void fleetdeckSurfaceMessage(char *surface, char *message, char *origin, int mainFrame);
void fleetdeckResize(char *side, int phase, double x);
void fleetdeckCapsulePressed(char *action);
void fleetdeckBoardMessage(char *message);
void fleetdeckBoardDispatch(uintptr_t id);
void fleetdeckPanelState(char *message);
void fleetdeckStartScreen(char *message);

#endif
