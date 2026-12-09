#ifndef FLEETDECK_WIZARD_DARWIN_H
#define FLEETDECK_WIZARD_DARWIN_H

// The wizard (macos/Sources/FleetdeckWindowKit/Wizard.swift): the setup page
// drawn natively in the frame, in place of the panel's setup page the window
// once loaded into its web view.
//
// fd_frame_show_wizard puts it up -- page is a wizardPage as JSON
// (wizard_darwin.go) -- on the window's wall, under the window's own state
// screen and the band the window is dragged by, which it keeps at least as
// tall as the title bar; it takes the keys. It asks the panel which step it is
// at. Put up again while up, it asks afresh. "" takes it down.
void fd_frame_show_wizard(void *frame, const char *page);

// Open and Skip, and what it shows once laid out, call fleetdeckWizard with a
// JSON message: {"action":"open","fleet":<name>}, or a report
// {"report":"wizard", ...}.

// How many wizards are not freed yet.
int fd_wizards_live(void);
// fd_test_wizard_run gives the wizard up one command (the list is at
// testWizardRun in Wizard.swift) and answers what it shows, as its report, or
// "null" with none up. The string is the Swift layer's until the next call.
const char *fd_test_wizard_run(void *frame, const char *command);

#endif
