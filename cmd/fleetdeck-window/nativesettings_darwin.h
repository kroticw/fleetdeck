#ifndef FLEETDECK_NATIVESETTINGS_DARWIN_H
#define FLEETDECK_NATIVESETTINGS_DARWIN_H

// The panel's settings in a window of their own
// (macos/Sources/FleetdeckWindowKit/NativeSettings.swift), in place of the
// board page's settings section (web/js/settings.js): every key the section
// offers, written at once to PATCH /api/settings and drawn again from the
// panel's answer. The app menu's Settings… (Cmd+,) and the limits menu's
// Sources… open it; Esc and Cmd+W close it, and it is opened again where it
// was. It calls nothing of the window's: the panel's next snapshot carries
// what changed to the board and the native panels.
//
// fd_native_settings_create makes the window, not shown. It reads nothing
// until fd_native_settings_load gives it the panel's address (any page of the
// panel: settings are no fleet's); a new address reads the settings again.
void *fd_native_settings_create(void);
void fd_native_settings_load(void *settings, const char *url);
// fd_native_settings_show brings the window to the front with the keys, on
// section ("executors", "notify", "panel", "look"; "" where it was).
void fd_native_settings_show(void *settings, const char *section);
// fd_native_settings_destroy stops every request, closes the window and
// releases everything fd_native_settings_create allocated.
void fd_native_settings_destroy(void *settings);

// How many native Settings windows are not freed yet.
int fd_native_settings_live(void);
// fd_test_native_settings_run hands the window a settings page as the panel
// would answer it ("page:<json>"), a section to show without bringing the
// window up ("section:<id>"), a write as a control makes it
// ("write:<json object>", sent to the address loaded), or nothing (""), and
// answers what it shows as JSON. The string is the Swift layer's until the
// next call.
const char *fd_test_native_settings_run(void *settings, const char *command);

#endif
