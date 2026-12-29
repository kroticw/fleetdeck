package main

import (
	"testing"

	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/config"
)

func TestUpgradeOnlyMainWindow(t *testing.T) {
	cfg := config.Default()
	cfg.Codex.Enabled = true
	o := runOpts{owner: 42, configPath: config.DefaultPath()}
	if !o.canUpgradeCodex(cfg) {
		t.Fatal("missing main upgrade")
	}
	for _, change := range []func(*runOpts){
		func(o *runOpts) { o.shareSessions = true },
		func(o *runOpts) { o.owner = 0 },
		func(o *runOpts) { o.standSocket = "stand" },
		func(o *runOpts) { o.configPath = "dev/config.yaml" },
	} {
		clone := o
		change(&clone)
		if clone.canUpgradeCodex(cfg) {
			t.Fatal("upgrade outside main window")
		}
	}
	cfg.Codex.Enabled = false
	if o.canUpgradeCodex(cfg) {
		t.Fatal("disabled Codex")
	}
}

func TestUpgradeOnlyOriginalLiveRuntime(t *testing.T) {
	old := codexruntime.Record{PID: 10, Nonce: "first", ThreadID: "original", Key: "codex:123", Lifecycle: "live", CWD: t.TempDir()}
	if !sameUpgradeTarget(old, old) {
		t.Fatal("idle retry should be eligible")
	}
	for _, change := range []func(*codexruntime.Record){
		func(r *codexruntime.Record) { r.Lifecycle = "stopped" },
		func(r *codexruntime.Record) { r.Nonce = "replacement" },
		func(r *codexruntime.Record) { r.ThreadID = "other" },
		func(r *codexruntime.Record) { r.ConfigPath = "dev/config.yaml" },
	} {
		next := old
		change(&next)
		if sameUpgradeTarget(old, next) {
			t.Fatal("replacement, stopped or foreign runtime")
		}
	}
}
