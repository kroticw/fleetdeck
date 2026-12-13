package main

import (
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/config"
	"github.com/kroticw/fleetdeck/internal/executor"
)

const runtimeTestThread = "01a1a6d4-90a4-70f3-9130-a59ec873d0ba"

func TestCodexServiceUsesConfiguredHomeAndOrdinaryResume(t *testing.T) {
	home := filepath.Join(t.TempDir(), "codex-home")
	c := config.CodexConfig{Enabled: true, Command: []string{"/opt/codex-wrapper"}, Home: home, Model: "gpt-test", Sandbox: "read-only", ApprovalPolicy: "on-request", Effort: "high"}
	spec, err := codexService(c, "/state", "codex:"+runtimeTestThread, []string{"PATH=/usr/bin", "CODEX_HOME=/real/home"})
	if err != nil {
		t.Fatal(err)
	}
	if spec.NativeSocket != filepath.Join(home, "app-server-control", "app-server-control.sock") {
		t.Fatalf("native socket outside the configured home: %s", spec.NativeSocket)
	}
	// Effort is a per-turn setting in the app-server; a thread takes it as
	// the config key every turn on it starts from.
	if spec.Thread["model"] != "gpt-test" || spec.Thread["sandbox"] != "read-only" || spec.Thread["approvalPolicy"] != "on-request" ||
		!reflect.DeepEqual(spec.Thread["config"], map[string]any{"model_reasoning_effort": "high"}) {
		t.Fatalf("thread params: %v", spec.Thread)
	}
	argv, env, err := spec.Launch(runtimeTestThread)
	if err != nil {
		t.Fatal(err)
	}
	if argv[0] != "/opt/codex-wrapper" || !slices.Equal(argv[len(argv)-2:], []string{"resume", runtimeTestThread}) || slices.Contains(argv, "--remote") {
		t.Fatalf("argv: %v", argv)
	}
	if !slices.Contains(env, "CODEX_HOME="+home) || slices.Contains(env, "CODEX_HOME=/real/home") {
		t.Fatalf("env does not isolate CODEX_HOME: %v", env)
	}
	if got := codexDaemonArgv(c, ""); !slices.Equal(got, []string{"/opt/codex-wrapper", "app-server", "daemon", "start"}) {
		t.Fatalf("daemon argv: %v", got)
	}
}

func TestCodexServiceRefusesDisabledCodex(t *testing.T) {
	if _, err := codexService(config.CodexConfig{}, "/state", "codex:"+runtimeTestThread, nil); !errors.Is(err, executor.ErrUnavailable) {
		t.Fatalf("disabled Codex: %v", err)
	}
}

func TestRuntimeCommandNeedsKeyAndStateDir(t *testing.T) {
	if err := runtimeCommand([]string{"--key", "codex:" + runtimeTestThread}); err == nil {
		t.Fatal("runtime started without a state directory")
	}
	if err := runtimeCommand([]string{"--state-dir", t.TempDir()}); err == nil {
		t.Fatal("runtime started without a key")
	}
}

func TestWorkspaceBoardAccess(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := config.CodexConfig{Enabled: true, Sandbox: "workspace-write", Command: []string{"/test/codex"}}
	s, err := codexService(c, "/state", "codex:"+runtimeTestThread, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = grantBoard(&s, root); err != nil {
		t.Fatal(err)
	}
	argv, _, err := s.Launch(runtimeTestThread)
	if err != nil || !slices.Contains(argv, "--add-dir") || !slices.Contains(argv, root) || s.Thread["config"] == nil {
		t.Fatalf("%v %v %v", argv, s.Thread, err)
	}
	c.Sandbox = "read-only"
	s, err = codexService(c, "/state", "codex:"+runtimeTestThread, nil)
	if err != nil {
		t.Fatal(err)
	}
	if grantBoard(&s, root) == nil {
		t.Fatal("expanded read-only policy")
	}
}

func TestResumeKeepsModelAndDoesNotWidenBoardAccess(t *testing.T) {
	initial := config.CodexConfig{Model: "first", Profile: "initial", Sandbox: "workspace-write", ApprovalPolicy: "on-request", Effort: "high"}
	var r codexruntime.Record
	snapshotLaunch(&r, initial)
	next := config.CodexConfig{Enabled: true, Model: "other", Sandbox: "danger-full-access", ApprovalPolicy: "never", BoardWrite: true}
	got := resumeLaunch(r, next)
	if !got.Enabled || got.Model != "first" || got.Profile != "initial" || got.BoardWrite || got.Sandbox != "workspace-write" || got.ApprovalPolicy != "on-request" || got.Effort != "high" {
		t.Fatalf("resume inherited changed defaults: %+v", got)
	}
}
