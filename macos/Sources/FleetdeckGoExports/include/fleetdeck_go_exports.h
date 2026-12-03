// Functions cmd/fleetdeck-window exports to the Swift layer with //export. They
// are not defined in this package: the window's Go binary defines them, and the
// final link of that binary resolves them.
#ifndef FLEETDECK_GO_EXPORTS_H
#define FLEETDECK_GO_EXPORTS_H

void fleetdeckMenuReload(void);
void fleetdeckMenuCheckForUpdates(void);
void fleetdeckWindowChanged(char *kind);

#endif
