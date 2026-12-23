package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/config"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/server"
)

func settingsFixture(t *testing.T) (*settingsStore, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte("# mine\nboard:\n    path: /b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	cfg.OrchestratorSession = "pinned"
	c := NewCollector(cfg, deadDaemon(t), nil, t.TempDir())
	return &settingsStore{o: runOpts{configPath: p, standSocket: filepath.Join(t.TempDir(), "none.sock")}, collector: c}, p
}

// A write reaches the file and the live configuration at once; what the
// panel keeps in memory per fleet stays.
func TestSettingsAreWrittenAndAppliedAtOnce(t *testing.T) {
	s, p := settingsFixture(t)
	_, err := s.write(context.Background(), map[string]any{
		"workers.effort": "xhigh", "executors.codex.enabled": true, "default_executor": "codex",
		"ui.terminal_font_size": float64(14), "notify.silence_after": "45m", "agent.command": []any{"/opt/claude", "--x"},
		"ui.accent": "violet", "ui.glass": "opaque", "ui.terminal_background": "dark", "ui.language": "ru",
	})
	if err != nil {
		t.Fatal(err)
	}
	live := s.collector.Config()
	if live.UI.Accent != "violet" || live.UI.Glass != "opaque" || live.UI.TerminalBackground != "dark" || live.UI.Language != "ru" {
		t.Fatalf("look = %+v", live.UI)
	}
	if live.Workers.Effort != "xhigh" || !live.Codex.Enabled || live.DefaultExecutor != executor.Codex || live.UI.TerminalFontSize != 14 ||
		live.Notify.SilenceAfter != 45*time.Minute || len(live.Agent.Command) != 2 || live.OrchestratorSession != "pinned" {
		t.Fatalf("live = %+v", live)
	}
	raw, _ := os.ReadFile(p)
	if !strings.HasPrefix(string(raw), "# mine") || !strings.Contains(string(raw), "effort: xhigh") {
		t.Fatalf("file:\n%s", raw)
	}
	page, err := s.page(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	v := page.(settingsPage).Values
	if v["workers.effort"] != "xhigh" || v["notify.silence_after"] != "45m" || v["daemon.poll_interval"] != "2s" {
		t.Fatalf("values = %v", v)
	}
}

func TestSettingsRefuseUnknownKeysAndBadValues(t *testing.T) {
	s, p := settingsFixture(t)
	before, _ := os.ReadFile(p)
	for _, bad := range []map[string]any{
		{"board.path": "/elsewhere"},
		{"workers.effort": "huge"},
		{"workers.sandbox": "yes"},
		{"server.port": 1.5},
	} {
		if _, err := s.write(context.Background(), bad); !errors.Is(err, server.ErrBadSettings) {
			t.Fatalf("%v: err = %v", bad, err)
		}
	}
	if after, _ := os.ReadFile(p); string(after) != string(before) {
		t.Fatalf("a refused write changed the file:\n%s", after)
	}
}

func TestDurationsReadAsTheyAreWritten(t *testing.T) {
	for d, want := range map[time.Duration]string{2 * time.Second: "2s", 10 * time.Second: "10s", 30 * time.Minute: "30m", 90 * time.Minute: "1h30m", time.Hour: "1h"} {
		if got := durationText(d); got != want {
			t.Errorf("%s = %q, want %q", d, got, want)
		}
	}
}

// The subscription labels are written from the settings page, one key per
// model, and an emptied field takes its label out of the file.
func TestTheLimitsLabelsAreWrittenFromTheSettingsPage(t *testing.T) {
	s, p := settingsFixture(t)
	if _, err := s.write(context.Background(), map[string]any{"usage.labels.claude": "подписка Max", "usage.labels.codex": "ChatGPT Pro"}); err != nil {
		t.Fatal(err)
	}
	if live := s.collector.Config(); live.UsageLabels["claude"] != "подписка Max" || live.UsageLabels["codex"] != "ChatGPT Pro" {
		t.Fatalf("labels = %v", live.UsageLabels)
	}
	page, err := s.page(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if v := page.(settingsPage).Values; v["usage.labels.claude"] != "подписка Max" {
		t.Fatalf("page values = %v", v["usage.labels.claude"])
	}
	if _, err := s.write(context.Background(), map[string]any{"usage.labels.codex": ""}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(p)
	if strings.Contains(string(raw), "codex: ChatGPT Pro") || !strings.Contains(string(raw), "claude: подписка Max") {
		t.Fatalf("file:\n%s", raw)
	}
}

func TestIndependentHelperOptions(t *testing.T) {
	store, path := settingsFixture(t)
	_, err := store.write(t.Context(), map[string]any{
		"workers.model": "sonnet", "workers.effort": "max", "workers.sandbox": false,
		"executors.codex.enabled": true, "executors.codex.model": "model-a", "executors.codex.effort": "high", "executors.codex.sandbox": "danger-full-access", "executors.codex.approval_policy": "never",
		"executors.junie.enabled": true, "executors.junie.model": "other", "default_executor": "junie", "helpers.allowed": []any{"junie", "codex"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	a, b := cfg.ClaudeHelper(), cfg.CodexHelper()
	if !a.Sandbox || a.Model != "sonnet" || a.Effort != "max" || b.Model != "model-a" || b.Effort != "high" || b.BoardWrite || b.Sandbox != "workspace-write" || b.ApprovalPolicy != "on-request" || cfg.Helpers.Junie.Model != "" {
		t.Fatal(a, b, cfg.Helpers)
	}
	_, err = store.write(t.Context(), map[string]any{"helpers.codex.model": "model-b", "helpers.codex.effort": "low", "helpers.claude.model": "opus", "helpers.claude.sandbox": false, "helpers.junie.model": "junie-lite", "helpers.junie.effort": "high"})
	if err != nil {
		t.Fatal(err)
	}
	cfg = store.collector.Config()
	if cfg.CodexHelper().Model != "model-b" || cfg.Codex.Model != "model-a" || cfg.ClaudeHelper().Model != "opus" || cfg.ClaudeHelper().Sandbox || cfg.Helpers.Junie.Model != "junie-lite" || len(cfg.Helpers.Allowed) != 2 {
		t.Fatal("helper settings lost")
	}
	for _, v := range []map[string]any{{"executors.junie.enabled": false}, {"helpers.allowed": []any{"unknown"}}, {"helpers.claude.effort": "bad"}} {
		if _, err = store.write(t.Context(), v); err == nil {
			t.Fatal("accepted", v)
		}
	}
}

func TestJunieHelperTrustRoundTrip(t *testing.T) {
	store, _ := settingsFixture(t)
	if got := settingValues(store.collector.Config())["helpers.junie.trust"]; got != "empty" {
		t.Fatal(got)
	}
	for _, mode := range []string{"ask", "all", "empty"} {
		p, err := store.write(t.Context(), map[string]any{"helpers.junie.trust": mode})
		if err != nil || p.(settingsPage).Values["helpers.junie.trust"] != mode {
			t.Fatal(mode, err)
		}
	}
	if _, err := store.write(t.Context(), map[string]any{"helpers.junie.trust": "unknown"}); !errors.Is(err, server.ErrBadSettings) {
		t.Fatal(err)
	}
}

func TestAntigravityOptInAndModelSettings(t *testing.T) {
	s, p := settingsFixture(t)
	if s.collector.Config().Antigravity.Enabled {
		t.Fatal("enabled on upgrade")
	}
	if _, err := s.write(t.Context(), map[string]any{"default_executor": "antigravity"}); err == nil {
		t.Fatal("disabled default accepted")
	}
	_, err := s.write(t.Context(), map[string]any{"default_executor": "antigravity", "executors.antigravity.enabled": true, "executors.antigravity.model": "primary", "helpers.antigravity.model": "secondary"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(p)
	if err != nil || c.DefaultExecutor != executor.Antigravity || !c.Antigravity.Enabled || c.Antigravity.Model != "primary" || c.Helpers.Antigravity.Model != "secondary" {
		t.Fatalf("settings lost: %v %v", c.Antigravity, err)
	}
}

func TestExecutorViewPreference(t *testing.T) {
	s, path := settingsFixture(t)
	const key = "ui.executor_view"
	if got := settingValues(s.collector.Config())[key]; got != "terminal" {
		t.Fatalf("profile without preference opens %v", got)
	}
	for _, want := range []string{"chat", "terminal"} {
		if _, err := s.write(t.Context(), map[string]any{key: want}); err != nil {
			t.Fatal(err)
		}
		reloaded, err := config.Load(path)
		if err != nil || settingValues(reloaded)[key] != want || settingValues(s.collector.Config())[key] != want {
			t.Fatalf("preference %s lost: %v", want, err)
		}
	}
	if _, err := s.write(t.Context(), map[string]any{key: "invalid"}); !errors.Is(err, server.ErrBadSettings) {
		t.Fatal(err)
	}
}
