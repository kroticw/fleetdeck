package main

import (
	"strings"
	"testing"
)

// A failure screen as the window reports it (PanelState.swift).
const failedScreen = `{"button":"Start again","buttonEnabled":true,"heading":"The panel did not start","logPath":"/h/Library/Logs/fleetdeck.log",` +
	`"report":"panelState","shown":true,"state":"failed","width":1000,"height":732,` +
	`"text":"The panel did not start\nThe window tried to start the panel at http://127.0.0.1:7871/: the panel ended: exit status 1\nThe last thing the panel wrote to its log:\nfleetdeck: unknown field\nThe whole log: /h/Library/Logs/fleetdeck.log"}`

func TestTheFailureScreenHoldsWhenItSaysEverything(t *testing.T) {
	log := "2026/12/08 fleetdeck-window: panel failed\n2026/12/08 " + panelStatePrefix + failedScreen + "\n"
	if got := panelStateCheck(log, "failed"); len(got) != 0 {
		t.Fatalf("a whole failure screen: %q", got)
	}
}

func TestTheFailureScreenFailsWhatItLacks(t *testing.T) {
	for name, c := range map[string]struct{ from, to, want string }{
		"no retry":     {`"buttonEnabled":true`, `"buttonEnabled":false`, "no way to start"},
		"no log path":  {`"logPath":"/h/Library/Logs/fleetdeck.log"`, `"logPath":""`, "does not name the panel's log"},
		"not shown":    {`"shown":true`, `"shown":false`, "not on screen"},
		"another page": {`"state":"failed"`, `"state":"starting"`, `shows "starting"`},
		"no heading":   {`"heading":"The panel did not start"`, `"heading":""`, "no heading"},
	} {
		log := panelStatePrefix + strings.Replace(failedScreen, c.from, c.to, 1)
		got := strings.Join(panelStateCheck(log, "failed"), "; ")
		if !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if got := panelStateCheck("nothing", "failed"); len(got) != 1 || !strings.Contains(got[0], "never reported") {
		t.Errorf("no report: %q", got)
	}
}
