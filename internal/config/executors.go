package config

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kroticw/fleetdeck/internal/executor"
)

// CodexConfig is independent of Agent and Workers, which configure Claude.
// Empty model/profile/policies preserve Codex's own configuration defaults.
type CodexConfig struct {
	BoardWrite     bool     `yaml:"board_write,omitempty"`
	Enabled        bool     `yaml:"enabled,omitempty"`
	Command        []string `yaml:"command,omitempty"`
	Home           string   `yaml:"home,omitempty"`
	Profile        string   `yaml:"profile,omitempty"`
	Model          string   `yaml:"model,omitempty"`
	Sandbox        string   `yaml:"sandbox,omitempty"`
	ApprovalPolicy string   `yaml:"approval_policy,omitempty"`
	// Effort is Codex's model_reasoning_effort; the levels are each model's
	// own (model/list), so it is checked only as one line.
	Effort string `yaml:"effort,omitempty"`
}

func validateExecutors(c Config) error {
	id, err := executor.ParseID(string(c.DefaultExecutor))
	if err != nil {
		return fmt.Errorf("default_executor: %w", err)
	}
	if id == executor.Codex && !c.Codex.Enabled {
		return errors.New("default_executor codex requires executors.codex.enabled")
	}
	if id == executor.Antigravity && !c.Antigravity.Enabled {
		return errors.New("default_executor antigravity requires executors.antigravity.enabled")
	}
	if id == executor.Junie && !c.Junie.Active() {
		return errors.New("default_executor junie requires executors.junie.enabled")
	}
	if err := c.validateHelpers(); err != nil {
		return err
	}
	return c.Codex.Validate()
}

// Validate is also called by the launcher before it constructs argv.
func (c CodexConfig) Validate() error {
	if c.Home != "" && (!filepath.IsAbs(c.Home) || strings.ContainsRune(c.Home, 0)) {
		return errors.New("executors.codex.home must be an absolute path")
	}
	for _, arg := range c.Command {
		if strings.TrimSpace(arg) == "" || strings.ContainsRune(arg, 0) {
			return errors.New("executors.codex.command contains an empty or invalid argument")
		}
	}
	if len(c.Command) > 0 && !filepath.IsAbs(c.Command[0]) {
		return errors.New("executors.codex.command must start with an absolute executable path")
	}
	if c.Sandbox != "" && !slices.Contains([]string{"read-only", "workspace-write", "danger-full-access"}, c.Sandbox) {
		return errors.New("executors.codex.sandbox must be read-only, workspace-write or danger-full-access")
	}
	// These are the TUI's --ask-for-approval values in the supported CLI.
	if c.ApprovalPolicy != "" && !slices.Contains([]string{"on-request", "never"}, c.ApprovalPolicy) {
		return errors.New("executors.codex.approval_policy must be on-request or never")
	}
	for _, v := range []string{c.Profile, c.Model, c.Effort} {
		if strings.ContainsAny(v, "\x00\r\n") {
			return errors.New("executors.codex profile, model and effort must be single-line values")
		}
	}
	return nil
}

// A nil switch preserves pre-settings installations with Junie available.
type JunieConfig struct {
	Enabled *bool  `yaml:"enabled,omitempty"`
	Model   string `yaml:"model,omitempty"`
	Effort  string `yaml:"effort,omitempty"`
}

func (c JunieConfig) Active() bool { return c.Enabled == nil || *c.Enabled }

type ModelChoice struct {
	Model  string `yaml:"model,omitempty"`
	Effort string `yaml:"effort,omitempty"`
}

type AntigravityConfig struct {
	Enabled bool   `yaml:"enabled"`
	Model   string `yaml:"model,omitempty"`
}

type Helpers struct {
	Antigravity struct {
		Model string `yaml:"model,omitempty"`
	} `yaml:"antigravity,omitempty"`
	Allowed []string `yaml:"allowed,omitempty"`
	Claude  struct {
		Model          string `yaml:"model,omitempty"`
		Effort         string `yaml:"effort,omitempty"`
		PermissionMode string `yaml:"permission_mode,omitempty"`
		Sandbox        *bool  `yaml:"sandbox,omitempty"`
	} `yaml:"claude,omitempty"`
	Codex struct {
		Model          string `yaml:"model,omitempty"`
		Effort         string `yaml:"effort,omitempty"`
		Sandbox        string `yaml:"sandbox,omitempty"`
		ApprovalPolicy string `yaml:"approval_policy,omitempty"`
	} `yaml:"codex,omitempty"`
	Junie struct {
		Model  string `yaml:"model,omitempty"`
		Effort string `yaml:"effort,omitempty"`
		Trust  string `yaml:"trust,omitempty"`
	} `yaml:"junie,omitempty"`
}

// Only model and effort inherit the corresponding worker's settings.
func (c Config) ClaudeHelper() Workers {
	h := c.Helpers.Claude
	return Workers{Model: cmp.Or(h.Model, c.Workers.Model), Effort: cmp.Or(h.Effort, c.Workers.Effort), PermissionMode: h.PermissionMode, Sandbox: h.Sandbox == nil || *h.Sandbox}
}
func (c Config) CodexHelper() CodexConfig {
	h := c.Helpers.Codex
	v := c.Codex
	v.BoardWrite = false
	v.Model, v.Effort = cmp.Or(h.Model, v.Model), cmp.Or(h.Effort, v.Effort)
	v.Sandbox, v.ApprovalPolicy = cmp.Or(h.Sandbox, "workspace-write"), cmp.Or(h.ApprovalPolicy, "on-request")
	return v
}
func (c Config) JunieHelperTrust() string { return cmp.Or(c.Helpers.Junie.Trust, "empty") }

func (c Config) validateHelpers() error {
	if !slices.Contains([]string{"ask", "empty", "all"}, c.JunieHelperTrust()) {
		return errors.New("helpers.junie.trust must be ask, empty or all")
	}
	for i, id := range c.Helpers.Allowed {
		if _, err := executor.ParseID(id); err != nil || id == "" || slices.Contains(c.Helpers.Allowed[:i], id) {
			return fmt.Errorf("invalid or duplicate helper %q", id)
		}
	}
	h := c.Helpers.Claude
	if h.PermissionMode != "" && !slices.Contains(PermissionModes, h.PermissionMode) {
		return errors.New("invalid helpers.claude.permission_mode")
	}
	if h.Effort != "" && !slices.Contains(Efforts, h.Effort) {
		return errors.New("invalid helpers.claude.effort")
	}
	for _, v := range []ModelChoice{{Model: c.Antigravity.Model}, {Model: c.Helpers.Antigravity.Model}, {c.Junie.Model, c.Junie.Effort}, {c.Helpers.Junie.Model, c.Helpers.Junie.Effort}, {h.Model, h.Effort}} {
		if strings.ContainsAny(v.Model+v.Effort, "\x00\r\n") || strings.HasPrefix(v.Model, "-") || strings.HasPrefix(v.Effort, "-") {
			return errors.New("invalid model or effort")
		}
	}
	if err := c.CodexHelper().Validate(); err != nil {
		return fmt.Errorf("helpers: %w", err)
	}
	return nil
}
