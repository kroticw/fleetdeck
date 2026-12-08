package main

// The native Settings window is run once, on the main thread, inside
// probeSurfacesForTest (surface_darwin.go); the tests below only read what it
// found.

import (
	"encoding/json"
	"reflect"
	"testing"
)

type settingsState struct {
	Loaded       bool     `json:"loaded"`
	LoadError    string   `json:"loadError"`
	Error        string   `json:"error"`
	Section      string   `json:"section"`
	Visible      bool     `json:"visible"`
	Title        string   `json:"title"`
	ClaudeModel  string   `json:"claudeModel"`
	CodexModels  []string `json:"codexModels"`
	CodexEfforts []string `json:"codexEfforts"`
	Approval     string   `json:"approval"`
	Accent       string   `json:"accent"`
	Restart      []string `json:"restart"`
	Keys         int      `json:"keys"`
}

func settingsStep(t *testing.T, step string) settingsState {
	t.Helper()
	text := surfaceResult.settings.states[step]
	var s settingsState
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		t.Fatalf("%s: %v in %q", step, err, text)
	}
	return s
}

// Made, the window is not shown and reads nothing; given an address with no
// panel behind it, it says the settings could not be read.
func TestTheSettingsWindowSaysWhenItCannotRead(t *testing.T) {
	if s := settingsStep(t, "made"); s.Loaded || s.Visible || s.LoadError != "" {
		t.Errorf("made: %+v", s)
	}
	if s := settingsStep(t, "unread"); s.Loaded || s.LoadError == "" {
		t.Errorf("no panel: %+v, want the read's failure said", s)
	}
}

// The page as the panel answers it: every key, the choices drawn from it.
func TestTheSettingsWindowDrawsThePage(t *testing.T) {
	s := settingsStep(t, "page")
	if !s.Loaded || s.LoadError != "" || s.Keys != 32 {
		t.Fatalf("page: %+v, want all 32 keys loaded", s)
	}
	if s.ClaudeModel != "other" || s.Approval != "auto" || s.Accent != "teal" || s.Title != "Settings" {
		t.Errorf("page: %+v", s)
	}
	if !reflect.DeepEqual(s.CodexModels, []string{"", "gpt-5"}) || !reflect.DeepEqual(s.CodexEfforts, []string{"", "low", "medium"}) {
		t.Errorf("codex: models %v efforts %v", s.CodexModels, s.CodexEfforts)
	}
	if !reflect.DeepEqual(s.Restart, []string{"agent.command", "server.port"}) {
		t.Errorf("restart %v", s.Restart)
	}
	if s := settingsStep(t, "section"); s.Section != "panel" {
		t.Errorf("section %q, want panel", s.Section)
	}
}

// A write the panel does not take is said over the page, which stays.
func TestTheSettingsWindowSaysARefusedWrite(t *testing.T) {
	if s := settingsStep(t, "refused"); !s.Loaded || s.Error == "" {
		t.Errorf("refused: %+v, want the page kept and the error said", s)
	}
}

// Shown, it is on screen on the section asked for.
func TestTheSettingsWindowShowsOnTheSectionAsked(t *testing.T) {
	if s := settingsStep(t, "shown"); !s.Visible || s.Section != "look" {
		t.Errorf("shown: %+v", s)
	}
}

// Every window made is freed once taken down.
func TestTheSettingsWindowLeavesNothingAlive(t *testing.T) {
	if left := surfaceResult.settings.left; left != 0 {
		t.Errorf("%d Settings windows left alive", left)
	}
}
