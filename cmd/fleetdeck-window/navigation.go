//go:build darwin

package main

import "net/url"

// navDecision is what a native surface's way to an address comes to (spec
// 6.7): its own page, the window's to open, or the system browser's. The zero
// value goes nowhere.
type navDecision struct {
	Allow    bool
	Board    string
	External string
}

// navigationDecision keeps a surface on its own page. panelURL is the panel's
// address, pageURL the surface's page on it, target where the page is going.
// Another address of the panel -- the wizard, another fleet, the start -- is
// the window's to open (boardopen.go); another site opens in the browser;
// anything that is not http or https goes nowhere.
func navigationDecision(panelURL, pageURL, target string) navDecision {
	t, err := url.Parse(target)
	if err != nil || (t.Scheme != "http" && t.Scheme != "https") {
		return navDecision{}
	}
	panel, err := url.Parse(panelURL)
	if err != nil {
		return navDecision{}
	}
	if t.Scheme != panel.Scheme || t.Host != panel.Host {
		return navDecision{External: target}
	}
	own, err := url.Parse(pageURL)
	if err == nil && t.Path == own.Path && t.RawQuery == own.RawQuery {
		return navDecision{Allow: true}
	}
	return navDecision{Board: target}
}
