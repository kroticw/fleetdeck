package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

// The wizard, drawn natively on a panel that has no configuration yet
// (cmd/fleetdeck-window/wizard_darwin.go, wizardReportPrefix): the stand that
// starts the window with no configuration file (scripts/ci-window-stand.sh,
// wizard) holds it to its folder step, with the folder the panel proposes and
// the buttons that choose one and make the workspace.
const wizardPrefix = "fleetdeck-window: the wizard reports: "

type wizardReport struct {
	Step         string  `json:"step"`
	Title        string  `json:"title"`
	Path         string  `json:"path"`
	ChooseButton string  `json:"chooseButton"`
	CreateButton string  `json:"createButton"`
	Error        string  `json:"error"`
	Shown        bool    `json:"shown"`
	Width        float64 `json:"width"`
	Height       float64 `json:"height"`
}

// wizardCheck is what is wrong with the last wizard the log reports, held to
// the step want: on screen, with its title, no error, and -- on the folder
// step -- a folder proposed and both buttons there.
func wizardCheck(log, want string) []string {
	last := ""
	for _, line := range strings.Split(log, "\n") {
		if i := strings.Index(line, wizardPrefix); i >= 0 {
			last = line[i+len(wizardPrefix):]
		}
	}
	if last == "" {
		return []string{"the window never reported its wizard"}
	}
	var r wizardReport
	if err := json.Unmarshal([]byte(last), &r); err != nil {
		return []string{fmt.Sprintf("a wizard report that is not one: %v", err)}
	}
	var problems []string
	say := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf("the wizard "+format, args...))
	}
	if !r.Shown || r.Width <= 0 || r.Height <= 0 {
		say("is not on screen: shown %v at %vx%v", r.Shown, r.Width, r.Height)
	}
	if r.Step != want {
		say("is at the %q step, want %q", r.Step, want)
	}
	if strings.TrimSpace(r.Title) == "" {
		say("has no title")
	}
	if r.Error != "" {
		say("says %q", r.Error)
	}
	if want == "folder" {
		if strings.TrimSpace(r.Path) == "" {
			say("proposes no folder")
		}
		if strings.TrimSpace(r.ChooseButton) == "" || strings.TrimSpace(r.CreateButton) == "" {
			say("offers %q and %q, want both a chooser and a button that makes the workspace", r.ChooseButton, r.CreateButton)
		}
	}
	return problems
}
