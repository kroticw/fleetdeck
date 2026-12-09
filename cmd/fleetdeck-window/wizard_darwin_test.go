package main

// The wizard is put up once, on the main thread, inside probeSurfacesForTest
// (surface_darwin.go), with the panel's answers handed in; the tests below
// only read what it showed.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

type wizardSessionReport struct {
	Short   string `json:"short"`
	Name    string `json:"name"`
	Current bool   `json:"current"`
	Waiting bool   `json:"waiting"`
}

type wizardReport struct {
	Report        string                `json:"report"`
	Step          string                `json:"step"`
	Fleet         string                `json:"fleet"`
	Title         string                `json:"title"`
	Path          string                `json:"path"`
	Creating      bool                  `json:"creating"`
	ChooseButton  string                `json:"chooseButton"`
	CreateButton  string                `json:"createButton"`
	Made          []string              `json:"made"`
	Message       string                `json:"message"`
	CanStart      bool                  `json:"canStart"`
	NewEnabled    bool                  `json:"newEnabled"`
	Sessions      []wizardSessionReport `json:"sessions"`
	ListNote      string                `json:"listNote"`
	Chosen        string                `json:"chosen"`
	Warning       string                `json:"warning"`
	AppointButton string                `json:"appointButton"`
	Busy          bool                  `json:"busy"`
	OpenShown     bool                  `json:"openShown"`
	SkipButton    string                `json:"skipButton"`
	Error         string                `json:"error"`
	Steps         []string              `json:"steps"`
	Status        string                `json:"status"`
	Shown         bool                  `json:"shown"`
	Width         float64               `json:"width"`
	Height        float64               `json:"height"`
}

func wizardAt(t *testing.T, step string) *wizardReport {
	t.Helper()
	text, ok := surfaceResult.wizard.states[step]
	if !ok {
		t.Fatalf("no state %q", step)
	}
	var r *wizardReport
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		t.Fatalf("%s: %v in %q", step, err, text)
	}
	return r
}

// Up over the whole window, it opens on the folder the panel proposes, with
// the chooser and the button that makes the workspace.
func TestTheWizardOpensOnTheFolderThePanelProposes(t *testing.T) {
	if r := wizardAt(t, "none"); r != nil {
		t.Fatalf("before it is put up: %+v", r)
	}
	up := wizardAt(t, "up")
	if up == nil || up.Report != "wizard" || !up.Shown || up.Width != 1512 || up.Height < 982 {
		t.Fatalf("put up: %+v, want it over the whole window", up)
	}
	r := wizardAt(t, "folder")
	if r.Step != "folder" || r.Title != "Set up fleetdeck" || r.Path != surfaceResult.wizard.home+"/fleetdeck" {
		t.Errorf("the folder step: %+v", r)
	}
	if r.ChooseButton != "Choose…" || r.CreateButton != "Create" || r.Creating {
		t.Errorf("the folder step's buttons: %+v", r)
	}
}

// The wizard keeps the title bar's band, as the window's own pages do.
func TestTheWizardKeepsTheTitleBarsBand(t *testing.T) {
	var s screensShown
	if err := json.Unmarshal([]byte(surfaceResult.wizard.band), &s); err != nil {
		t.Fatal(err)
	}
	if s.Band < 20 || s.State != nil {
		t.Errorf("with the wizard up: %+v, want the title bar's band and no state screen", s)
	}
}

// An empty path is refused before anything is asked; a folder outside home is
// refused, one inside gets the workspace inside it.
func TestTheFolderStepChecksWhatItSends(t *testing.T) {
	if r := wizardAt(t, "refused"); r.Error != "Name a folder" || r.Creating {
		t.Errorf("no folder: %+v", r)
	}
	if r := wizardAt(t, "outside"); !strings.Contains(r.Error, "is not a folder inside the home directory") {
		t.Errorf("a folder outside home: %+v", r)
	}
	if r := wizardAt(t, "chosen"); r.Error != "" || r.Path != surfaceResult.wizard.home+"/Projects/fleetdeck" {
		t.Errorf("a folder chosen: %+v, want %s/Projects/fleetdeck", r, surfaceResult.wizard.home)
	}
}

// A setup that did not go through stays on the folder step with its steps; one
// that did waits for the panel, and the panel never taking over is said.
func TestTheSetupsOutcomeIsShownStepByStep(t *testing.T) {
	r := wizardAt(t, "failed")
	if r.Step != "folder" || !reflect.DeepEqual(r.Steps, []string{"board: skipped: the folder is not empty"}) ||
		!strings.HasPrefix(r.Status, "The board could not be made.") {
		t.Errorf("a setup refused at a step: %+v", r)
	}
	if r := wizardAt(t, "noHandover"); r.Step != "folder" || r.Status != "The panel did not take over. Reload the window (⌘R)." {
		t.Errorf("no handover: %+v", r)
	}
}

// Handed over, the orchestrator step carries what the folder step made, and
// lists the fleet's running sessions: its own and the unclaimed, never another
// fleet's.
func TestTheOrchestratorStepListsTheFleetsSessions(t *testing.T) {
	r := wizardAt(t, "handedOver")
	if r.Step != "orchestrator" || r.Title != "The orchestrator" || !reflect.DeepEqual(r.Made, []string{"board: made", "docs: made"}) {
		t.Errorf("handed over: %+v", r)
	}
	if len(r.Steps) != 0 || r.Status != "" || r.ListNote != "No sessions are running." {
		t.Errorf("handed over, before any snapshot: %+v", r)
	}
	if r := wizardAt(t, "preview"); r.Message != "Read the brief" || r.CanStart || r.NewEnabled {
		t.Errorf("the preview of a panel that starts no sessions: %+v", r)
	}
	want := []wizardSessionReport{{Short: "a", Name: "lead", Current: true}, {Short: "b", Name: "b", Waiting: true}}
	if r := wizardAt(t, "sessions"); !reflect.DeepEqual(r.Sessions, want) || r.ListNote != "" || r.Warning != "" {
		t.Errorf("the sessions: %+v, want %+v", r, want)
	}
}

// A running session chosen is warned about before its button; the new session
// button stays off on a panel that starts none.
func TestAChosenSessionIsWarnedAboutBeforeItsButton(t *testing.T) {
	r := wizardAt(t, "chosenSession")
	if r.Chosen != "b" || r.Warning != "You are adding to a conversation that is already under way." || r.AppointButton != "Add the message to «b»" {
		t.Errorf("b chosen: %+v", r)
	}
	if r := wizardAt(t, "chosenCurrent"); r.Chosen != "a" || r.AppointButton != "Add the message to «lead»" {
		t.Errorf("the orchestrator chosen: %+v", r)
	}
	if r := wizardAt(t, "newRefused"); r.Busy || r.Status != "" {
		t.Errorf("a new session pressed on a panel that starts none: %+v", r)
	}
	r = wizardAt(t, "appointed")
	if !r.OpenShown || r.Busy || r.Status != "Done: the session has its message and is pinned to the orchestrator column." ||
		!reflect.DeepEqual(r.Steps, []string{"send: sent"}) {
		t.Errorf("appointed: %+v", r)
	}
}

// Skip and Open ask the window for the fleet's board: the panel's first for a
// wizard run for none, the fleet's own for one run from its orchestrator.
func TestSkipAndOpenOpenTheFleetsBoard(t *testing.T) {
	want := []string{`{"action":"open","fleet":""}`, `{"action":"open","fleet":"work"}`}
	if got := surfaceResult.wizard.said; !reflect.DeepEqual(got, want) {
		t.Fatalf("said %q, want %q", got, want)
	}
	var m wizardMessage
	if err := json.Unmarshal([]byte(want[1]), &m); err != nil || m.Action != wizardActionOpen || m.Fleet != "work" {
		t.Fatalf("%s reads as %+v, %v", want[1], m, err)
	}
	if r := wizardAt(t, "configured"); r.Step != "orchestrator" || r.Fleet != "work" || r.Title != "Оркестратор" || len(r.Made) != 0 {
		t.Errorf("the wizard of a set-up panel's fleet: %+v", r)
	}
}

// Taken down, nothing is up and nothing is left alive.
func TestNoWizardOutlivesItsPage(t *testing.T) {
	if r := wizardAt(t, "down"); r != nil {
		t.Errorf("taken down: %+v", r)
	}
	if left := surfaceResult.wizard.left; left != 0 {
		t.Errorf("%d wizards left alive after every one was taken down", left)
	}
}
