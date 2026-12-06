//go:build darwin

package main

import (
	"encoding/json"
	"fmt"
)

// standReportBindingName is what a page on a stand says of itself through
// (web/js/standreport.js). The board reaches it through its own binding
// (main.go); the side surfaces through the bridge, registered here.
const standReportBindingName = "fleetdeckStandReport"

// handleStandReports gives the side surfaces, on a stand only, the binding
// that puts their report in the window's log: the sessions list's scrollbar
// width, which a screenshot cannot tell apart from a few points more, and the
// grounds the sessions list lies on, which a screenshot of glass cannot tell
// from the glass.
func handleStandReports(b *bridge, onStand bool, logf func(format string, args ...any)) {
	if !onStand {
		return
	}
	b.handle(standReportBindingName, func(surface string, args json.RawMessage) (any, error) {
		// The native card sheet lies where the board page's did, and says what
		// it said under the board's line: scripts/ci-window-stand.sh and
		// scripts/standcheck read that line.
		if reportSubject(args) == "card sheet" {
			logf("%s", boardStandReportLine(args))
			return nil, nil
		}
		logf("fleetdeck-window: the %s surface reports its %s: %s", surfaceKind(surface), reportSubject(args), args)
		return nil, nil
	})
}

// reportSubjects names what a page's report is of, by the report field it
// carries; a report without one is of scrolling, as every report was first.
var reportSubjects = map[string]string{
	"grounds":      "grounds",
	"columnScroll": "column scroll",
	"controls":     "controls",
	"topband":      "top band",
	"cardSheet":    "card sheet",
	"update":       "update control",
	// The native session sheet's word on itself (NativeSessionSheet.swift):
	// scripts/ci-window-stand.sh waits for it with FLEETDECK_STAND_OPEN=session.
	"sessionSheet": "session sheet",
	// The native terminal over a card's docked session (NativeDock.swift):
	// scripts/standcheck holds its frame to the box the card sheet keeps.
	"dockTerminal": "dock terminal",
}

// reportSubject is what a page's report is of: each kind is a log line of its
// own, since scripts/ci-window-stand.sh reads the last line of each.
func reportSubject(report json.RawMessage) string {
	var kind struct {
		Report string `json:"report"`
	}
	if json.Unmarshal(report, &kind) == nil {
		if subject, ok := reportSubjects[kind.Report]; ok {
			return subject
		}
	}
	return "scrolling"
}

// boardStandReportLine is the window's log line for the board's report, the
// JSON the page sent as it sent it: scripts/ci-window-stand.sh reads its fields.
func boardStandReportLine(report json.RawMessage) string {
	return fmt.Sprintf("fleetdeck-window: the board reports its %s: %s", reportSubject(report), report)
}
