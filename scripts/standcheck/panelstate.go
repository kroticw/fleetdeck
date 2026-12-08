package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

// The window's own page, drawn natively while the panel's page is not up
// (cmd/fleetdeck-window/panelstate_darwin.go, panelStateReportPrefix): the
// stand that makes the panel fail to start (scripts/ci-window-stand.sh,
// failed) holds the failure screen to what the person needs from it.
const panelStatePrefix = "fleetdeck-window: the panel state screen reports: "

type panelStateReport struct {
	State         string  `json:"state"`
	Heading       string  `json:"heading"`
	Text          string  `json:"text"`
	Button        string  `json:"button"`
	ButtonEnabled bool    `json:"buttonEnabled"`
	LogPath       string  `json:"logPath"`
	Shown         bool    `json:"shown"`
	Width         float64 `json:"width"`
	Height        float64 `json:"height"`
}

// panelStateCheck is what is wrong with the last state screen the log reports,
// held to the state want: shown over the window with a heading; a failed start
// says why, what the panel last wrote and where its log is, and offers to
// start it again.
func panelStateCheck(log, want string) []string {
	last := ""
	for _, line := range strings.Split(log, "\n") {
		if i := strings.Index(line, panelStatePrefix); i >= 0 {
			last = line[i+len(panelStatePrefix):]
		}
	}
	if last == "" {
		return []string{fmt.Sprintf("the window never reported its state screen, which %s shows", want)}
	}
	var r panelStateReport
	if err := json.Unmarshal([]byte(last), &r); err != nil {
		return []string{fmt.Sprintf("a state screen report that is not one: %v", err)}
	}
	var problems []string
	say := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf("the state screen "+format, args...))
	}
	if r.State != want {
		say("shows %q, want %q", r.State, want)
	}
	if !r.Shown || r.Width <= 0 || r.Height <= 0 {
		say("is not on screen: shown %v at %vx%v", r.Shown, r.Width, r.Height)
	}
	if strings.TrimSpace(r.Heading) == "" {
		say("has no heading")
	}
	if want != "failed" {
		return problems
	}
	// The heading, why, the log's head line, its tail and its path.
	if lines := strings.Count(r.Text, "\n") + 1; lines < 5 {
		say("says %d lines, want why the start failed, the log's tail and its path: %q", lines, r.Text)
	}
	if r.LogPath == "" || !strings.Contains(r.Text, r.LogPath) {
		say("does not name the panel's log: %q", r.LogPath)
	}
	if r.Button == "" || !r.ButtonEnabled {
		say("offers no way to start the panel again: button %q, enabled %v", r.Button, r.ButtonEnabled)
	}
	return problems
}
