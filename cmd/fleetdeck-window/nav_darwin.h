#ifndef FLEETDECK_NAV_DARWIN_H
#define FLEETDECK_NAV_DARWIN_H

// fleetdeck_observe_navigation sets a navigation delegate on webView, the
// board's WKWebView -- the one Board.swift made, which the glass frame keeps
// under its panels -- and reports every navigation event to Go
// (fleetdeckNavigationEvent in nav_darwin.go). It returns 0, and sets nothing,
// when webView is not a WKWebView. Board.swift sets no navigation delegate of
// its own, but setting one changes what WebKit does by itself: a page whose web
// content process went away is no longer reloaded, and the window asks for it
// again (navscreen.go). The side surfaces' delegates report the same way, as
// the surface they serve (macos/Sources/FleetdeckWindowKit/Surface.swift).
int fleetdeck_observe_navigation(void *webView);

#endif
