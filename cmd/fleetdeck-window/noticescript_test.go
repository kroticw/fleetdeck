//go:build darwin

package main

import "testing"

func TestOnlyTheBoardIsGivenTheNoticeScript(t *testing.T) {
	if noticeScriptFor("board") != noticeScript {
		t.Fatal("the board keeps the notice as it is")
	}
	for _, side := range sideSurfaces {
		if noticeScriptFor(side) != "" {
			t.Fatalf("the %s panel is native: it has no page to mark", side)
		}
	}
	b := newBridge()
	if got := len(surfaceScripts("board", "http://127.0.0.1:7777/", glassModeGlass, b)); got != 3 {
		t.Fatalf("board scripts = %d, want the host, page load and notice scripts", got)
	}
}
