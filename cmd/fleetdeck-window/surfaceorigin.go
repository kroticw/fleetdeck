//go:build darwin

package main

import "net/url"

// originOf is the origin of rawURL as WebKit names a frame's security origin:
// scheme://host, with :port when the URL gives one.
func originOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// acceptSurfaceMessage says whether a binding call from a panel is taken: only
// from the main frame, on the panel's own origin (the one it is posted under,
// PanelFeed.swift).
func acceptSurfaceMessage(panelURL, origin string, mainFrame bool) bool {
	want := originOf(panelURL)
	return mainFrame && want != "" && origin == want
}
