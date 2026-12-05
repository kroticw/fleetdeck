//go:build darwin

package main

// noticeScriptFor is the notice script for a web view of the glass window: the
// board shows the notice, as the window's one web view always has. The side
// panels are native and carry no build of the page's to mark.
func noticeScriptFor(surface string) string {
	if surface == "board" {
		return noticeScript
	}
	return ""
}
