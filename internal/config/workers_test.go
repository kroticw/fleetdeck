package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// saveAndReload writes c, reads the file back as text, and loads it again:
// what a round trip through this package does to a configuration, and the
// bytes it left behind.
func saveAndReload(t *testing.T, c Config) (Config, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := Save(p, c); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Load(p)
	if err != nil {
		t.Fatalf("what Save wrote does not load again: %v", err)
	}
	return back, string(raw)
}

const workersShape = `board:
    path: /Users/me/obsidian/board
workers:
    model: claude-fable-5
    permission_mode: acceptEdits
    sandbox: true
`

func TestTheWorkersSectionIsReadAndWrittenBack(t *testing.T) {
	c, err := loadText(t, workersShape)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Workers{Model: "claude-fable-5", PermissionMode: "acceptEdits", Sandbox: true}
	if c.Workers != want {
		t.Fatalf("Workers = %+v, want %+v", c.Workers, want)
	}
	back, _ := saveAndReload(t, c)
	if back.Workers != want {
		t.Fatalf("round trip gave %+v, want %+v", back.Workers, want)
	}
}

// Nothing said is the defaults, and the defaults are the launcher's to apply:
// a key written into the operator's file here would freeze today's default in
// it.
func TestAConfigWithoutWorkersWritesNone(t *testing.T) {
	c, err := loadText(t, "board:\n    path: /b\n")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Workers != (Workers{}) {
		t.Fatalf("Workers = %+v, want the zero value", c.Workers)
	}
	if _, raw := saveAndReload(t, c); strings.Contains(raw, "workers") {
		t.Fatalf("a configuration without workers was written with them:\n%s", raw)
	}
}

// A mode the CLI does not know would fail every start, one card at a time;
// the configuration is refused once, at load, with the list to pick from.
func TestAnUnknownPermissionModeIsRefused(t *testing.T) {
	_, err := loadText(t, "board:\n    path: /b\nworkers:\n    permission_mode: yolo\n")
	if err == nil || !strings.Contains(err.Error(), `workers.permission_mode "yolo"`) || !strings.Contains(err.Error(), "auto") {
		t.Fatalf("want a refusal naming the key and the choices, got %v", err)
	}
}

// Effort is claude's --effort; a level it does not know would fail every
// start, so it is refused at load like a mode.
func TestTheWorkersEffortIsReadAndAnUnknownOneRefused(t *testing.T) {
	c, err := loadText(t, "board:\n    path: /b\nworkers:\n    effort: xhigh\n")
	if err != nil || c.Workers.Effort != "xhigh" {
		t.Fatalf("Workers = %+v, err %v", c.Workers, err)
	}
	_, err = loadText(t, "board:\n    path: /b\nworkers:\n    effort: huge\n")
	if err == nil || !strings.Contains(err.Error(), `workers.effort "huge"`) || !strings.Contains(err.Error(), "max") {
		t.Fatalf("want a refusal naming the key and the choices, got %v", err)
	}
}

// The look is the panel's, in its file, so every window shows the same one.
func TestTheLookIsReadAndWrittenBackAndCheckedAtLoad(t *testing.T) {
	c, err := loadText(t, "board:\n    path: /b\nui:\n    theme: dark\n    terminal_font_size: 14\n")
	if err != nil || c.UI != (UI{Theme: "dark", TerminalFontSize: 14}) {
		t.Fatalf("UI = %+v, err %v", c.UI, err)
	}
	if back, _ := saveAndReload(t, c); back.UI != c.UI {
		t.Fatalf("round trip gave %+v", back.UI)
	}
	if _, raw := saveAndReload(t, Config{BoardPath: "/b", DaemonPollInterval: 1, ServerPort: 1}); strings.Contains(raw, "ui:") {
		t.Fatalf("an unset look was written:\n%s", raw)
	}
	for _, bad := range []string{"ui:\n    theme: pink\n", "ui:\n    terminal_font_size: 99\n"} {
		if _, err := loadText(t, "board:\n    path: /b\n"+bad); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
}

// The accent, the glass and the terminals' ground are the look too: read,
// written back, and refused at load when they name nothing the page knows.
func TestTheAccentGlassAndTerminalGroundAreReadAndChecked(t *testing.T) {
	c, err := loadText(t, "board:\n    path: /b\nui:\n    accent: rose\n    glass: reduced\n    terminal_background: dark\n")
	want := UI{Accent: "rose", Glass: "reduced", TerminalBackground: "dark"}
	if err != nil || c.UI != want {
		t.Fatalf("UI = %+v, err %v", c.UI, err)
	}
	if back, _ := saveAndReload(t, c); back.UI != want {
		t.Fatalf("round trip gave %+v", back.UI)
	}
	for _, bad := range []string{"ui:\n    accent: pink\n", "ui:\n    glass: frosted\n", "ui:\n    terminal_background: light\n"} {
		if _, err := loadText(t, "board:\n    path: /b\n"+bad); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
}

// The interface language is the look too: empty follows the system.
func TestTheLanguageIsReadAndChecked(t *testing.T) {
	c, err := loadText(t, "board:\n    path: /b\nui:\n    language: ru\n")
	if err != nil || c.UI.Language != "ru" {
		t.Fatalf("UI = %+v, err %v", c.UI, err)
	}
	if back, _ := saveAndReload(t, c); back.UI.Language != "ru" {
		t.Fatalf("round trip gave %+v", back.UI)
	}
	if _, err := loadText(t, "board:\n    path: /b\nui:\n    language: de\n"); err == nil {
		t.Fatal("a language the page has no words for was accepted")
	}
}

// Each model's subscription is the operator's word for it, shown in the limits
// menu: the panel cannot learn that an account is "Max" or "ChatGPT Pro".
func TestTheLimitsLabelsAreReadAndKeptByModel(t *testing.T) {
	c, err := loadText(t, "board:\n    path: /b\nusage:\n    enabled: true\n    labels:\n        claude: подписка Max\n        codex: ChatGPT Pro\n")
	if err != nil {
		t.Fatal(err)
	}
	if c.UsageLabels["claude"] != "подписка Max" || c.UsageLabels["codex"] != "ChatGPT Pro" {
		t.Fatalf("labels = %v", c.UsageLabels)
	}
	if back, _ := saveAndReload(t, c); back.UsageLabels["codex"] != "ChatGPT Pro" {
		t.Fatalf("round trip gave %v", back.UsageLabels)
	}
}
