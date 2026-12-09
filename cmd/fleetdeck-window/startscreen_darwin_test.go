package main

// The start screen is put up once, on the main thread, inside
// probeSurfacesForTest (surface_darwin.go); the tests below only read what it
// showed.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

type startRowReport struct {
	Name      string `json:"name"`
	Last      bool   `json:"last"`
	Sessions  int    `json:"sessions"`
	Waiting   int    `json:"waiting"`
	Deletable bool   `json:"deletable"`
}

type startReport struct {
	Report      string           `json:"report"`
	Fleets      []startRowReport `json:"fleets"`
	Offline     bool             `json:"offline"`
	NewButton   string           `json:"newButton"`
	FormOpen    bool             `json:"formOpen"`
	Name        string           `json:"name"`
	Path        string           `json:"path"`
	Error       string           `json:"error"`
	Deleting    string           `json:"deleting"`
	DeleteError string           `json:"deleteError"`
	Shown       bool             `json:"shown"`
	Width       float64          `json:"width"`
	Height      float64          `json:"height"`
}

func startAt(t *testing.T, step string) *startReport {
	t.Helper()
	text := surfaceResult.startScreen.states[step]
	var r *startReport
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		t.Fatalf("%s: %v in %q", step, err, text)
	}
	return r
}

// Up over the whole window, it lists the panel's fleets with their running
// sessions and their own questions, marks the one last shown, and offers
// every fleet but the first for deletion.
func TestTheStartScreenListsTheFleetsWithTheirCounts(t *testing.T) {
	if r := startAt(t, "none"); r != nil {
		t.Fatalf("before it is put up: %+v", r)
	}
	up := startAt(t, "up")
	if up == nil || up.Report != "startScreen" || !up.Shown || up.Width != 1512 || up.Height < 982 {
		t.Fatalf("put up: %+v, want it over the whole window", up)
	}
	if up.NewButton != "Start a fleet" || up.FormOpen || len(up.Fleets) != 0 {
		t.Errorf("before the first snapshot: %+v", up)
	}
	want := []startRowReport{
		{Name: "work", Sessions: 2, Waiting: 1},
		{Name: "home", Last: true, Sessions: 1, Deletable: true},
		{Name: "lab", Sessions: 1, Deletable: true},
	}
	if got := startAt(t, "fleets"); !reflect.DeepEqual(got.Fleets, want) || got.Offline {
		t.Errorf("the fleets: %+v, want %+v", got.Fleets, want)
	}
	if !startAt(t, "lost").Offline {
		t.Error("a lost stream does not say the panel is not answering")
	}
}

// The start screen keeps the title bar's band, as the window's own pages do,
// so the window can be dragged by it.
func TestTheStartScreenKeepsTheTitleBarsBand(t *testing.T) {
	var s screensShown
	if err := json.Unmarshal([]byte(surfaceResult.startScreen.band), &s); err != nil {
		t.Fatal(err)
	}
	if s.Band < 20 || s.State != nil {
		t.Errorf("with the start screen up: %+v, want the title bar's band and no state screen", s)
	}
}

// A row pressed asks the window for the fleet's board.
func TestAFleetPressedOpensItsBoard(t *testing.T) {
	want := []string{`{"action":"open","fleet":"home"}`}
	if got := surfaceResult.startScreen.said; !reflect.DeepEqual(got, want) {
		t.Fatalf("said %q, want %q", got, want)
	}
	var m startScreenMessage
	if err := json.Unmarshal([]byte(want[0]), &m); err != nil || m.Action != startActionOpen || m.Fleet != "home" {
		t.Fatalf("%s reads as %+v, %v", want[0], m, err)
	}
}

// The form asks for a name, then a folder; a folder chosen outside home is
// refused, one inside takes the fleet's name; "#new" opens it from the start.
func TestTheNewFleetFormChecksWhatItSends(t *testing.T) {
	if r := startAt(t, "form"); !r.FormOpen {
		t.Errorf("pressed, the form is not open: %+v", r)
	}
	if r := startAt(t, "noName"); r.Error != "Name the fleet" {
		t.Errorf("no name: %q", r.Error)
	}
	if r := startAt(t, "noPath"); r.Error != "Name a folder" {
		t.Errorf("no folder: %q", r.Error)
	}
	if r := startAt(t, "outside"); !strings.Contains(r.Error, "is not a folder inside the home directory") || r.Path != "" {
		t.Errorf("a folder outside home: %+v", r)
	}
	if r := startAt(t, "chosen"); r.Error != "" || r.Path != surfaceResult.startScreen.home+"/fleets/lab" {
		t.Errorf("a folder chosen: %+v, want %s/fleets/lab", r, surfaceResult.startScreen.home)
	}
	if r := startAt(t, "cancel"); r.FormOpen {
		t.Errorf("cancelled, the form is still open: %+v", r)
	}
	if r := startAt(t, "openNew"); r == nil || !r.FormOpen {
		t.Errorf("put up for #new: %+v, want the form open", r)
	}
}

// Delete asks first, naming the fleet; cancelled, nothing is asked of the panel.
func TestDeletingAFleetAsksFirst(t *testing.T) {
	if r := startAt(t, "delete"); r.Deleting != "lab" {
		t.Errorf("delete pressed: %+v, want the dialog on lab", r)
	}
	if r := startAt(t, "deleteCancel"); r.Deleting != "" || r.DeleteError != "" {
		t.Errorf("cancelled: %+v", r)
	}
}

// Taken down, nothing is up and nothing is left alive.
func TestNoStartScreenOutlivesItsPage(t *testing.T) {
	if r := startAt(t, "down"); r != nil {
		t.Errorf("taken down: %+v", r)
	}
	if left := surfaceResult.startScreen.left; left != 0 {
		t.Errorf("%d start screens left alive after every one was taken down", left)
	}
}
