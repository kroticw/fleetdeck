package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

// The start screen, drawn natively while no fleet's board is up
// (cmd/fleetdeck-window/startscreen_darwin.go, startScreenReportPrefix): the
// stand that opens the window on / (scripts/ci-window-stand.sh, start) holds
// it to listing the panel's fleets with their counts and offering a new one.
const startPrefix = "fleetdeck-window: the start screen reports: "

type startFleet struct {
	Name      string `json:"name"`
	Sessions  int    `json:"sessions"`
	Waiting   int    `json:"waiting"`
	Deletable bool   `json:"deletable"`
}

type startReport struct {
	Fleets    []startFleet `json:"fleets"`
	Offline   bool         `json:"offline"`
	NewButton string       `json:"newButton"`
	Shown     bool         `json:"shown"`
	Width     float64      `json:"width"`
	Height    float64      `json:"height"`
}

// startCheck is what is wrong with the last start screen the log reports,
// held to listing the fleets want, in order: on screen, the panel answering,
// every fleet but the first deletable, the sessions running counted -- the
// stand's daemon has sessions no fleet's board claims, which every fleet
// counts -- and the new fleet button there.
func startCheck(log string, want []string) []string {
	last := ""
	for _, line := range strings.Split(log, "\n") {
		if i := strings.Index(line, startPrefix); i >= 0 {
			last = line[i+len(startPrefix):]
		}
	}
	if last == "" {
		return []string{"the window never reported its start screen"}
	}
	var r startReport
	if err := json.Unmarshal([]byte(last), &r); err != nil {
		return []string{fmt.Sprintf("a start screen report that is not one: %v", err)}
	}
	var problems []string
	say := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf("the start screen "+format, args...))
	}
	if !r.Shown || r.Width <= 0 || r.Height <= 0 {
		say("is not on screen: shown %v at %vx%v", r.Shown, r.Width, r.Height)
	}
	if r.Offline {
		say("says the panel is not answering")
	}
	if strings.TrimSpace(r.NewButton) == "" {
		say("offers no new fleet")
	}
	names := make([]string, len(r.Fleets))
	for i, f := range r.Fleets {
		names[i] = f.Name
		if f.Deletable != (i > 0) {
			say("offers %s for deletion: %v", f.Name, f.Deletable)
		}
		if f.Sessions <= 0 || f.Waiting < 0 {
			say("counts %d sessions running and %d waiting in %s, want the stand's sessions", f.Sessions, f.Waiting, f.Name)
		}
	}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		say("lists %q, want %q", names, want)
	}
	return problems
}
