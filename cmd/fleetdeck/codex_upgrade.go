package main

import (
	"context"
	"errors"
	"log"
	"os"
	"time"

	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/config"
	"github.com/kroticw/fleetdeck/internal/executor"
)

func (o runOpts) canUpgradeCodex(cfg config.Config) bool {
	return o.owner > 0 && !o.shareSessions && o.standSocket == "" && o.configPath == config.DefaultPath() && cfg.Codex.Enabled
}

func sameUpgradeTarget(old, current codexruntime.Record) bool {
	return old.Lifecycle == "live" && current.Lifecycle == "live" && current.ThreadID != "" && current.ThreadID == old.ThreadID &&
		current.Key == old.Key && current.Nonce == old.Nonce && current.PID == old.PID && current.ProcessStartedAt == old.ProcessStartedAt &&
		(current.ConfigPath == "" || current.ConfigPath == config.DefaultPath())
}

// Watch only the processes present at startup. A stopped session is upgraded
// on explicit resume. Never reopen a replacement or retry a failed launch.
func (o runOpts) upgradeCodex(ctx context.Context, configNow func() config.Config) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	spec := codexruntime.StartSpec{StateDir: o.runtimeDir(), Command: []string{exe}, ConfigPath: o.configPath}
	store, err := codexruntime.OpenStore(spec.StateDir)
	if err != nil {
		return
	}
	pending, err := store.List()
	_ = store.Close()
	if err != nil {
		return
	}
	for len(pending) > 0 {
		deferred := pending[:0]
		for _, r := range pending {
			if ctx.Err() != nil || !o.canUpgradeCodex(configNow()) {
				return
			}
			if !sameUpgradeTarget(r, r) {
				continue
			}
			if o.tryUpgrade(ctx, r, spec) {
				deferred = append(deferred, r)
			}
		}
		pending = deferred
		if len(pending) == 0 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

// Return true only while waiting for a safe opportunity.
func (o runOpts) tryUpgrade(ctx context.Context, r codexruntime.Record, spec codexruntime.StartSpec) bool {
	if !o.transfers.Gate.TryRLock() {
		return true
	}
	defer o.transfers.Gate.RUnlock()
	if o.transferBlocks(string(r.Key)) {
		return false
	}
	client, err := codexruntime.Connect(ctx, spec.StateDir, r.Key)
	if err != nil || client.ChatVersion != 0 || !sameUpgradeTarget(r, client.Record) {
		return false
	}
	dir, err := os.Stat(client.Record.CWD)
	if err != nil || !dir.IsDir() {
		return false
	}
	if _, err = runtimeService(client.Record, spec.StateDir); err != nil {
		log.Printf("Codex runtime upgrade skipped: launch validation failed (%T)", err)
		return false
	}
	_, err = client.UpgradeIdle(ctx, spec)
	if errors.Is(err, executor.ErrConflict) {
		return true
	}
	if err != nil {
		log.Printf("Codex runtime upgrade failed (%T), check session before resuming", err)
		return false
	}
	log.Print("Codex runtime upgraded with its original thread")
	o.bridge.notifySessionChanged(r.Key)
	return false
}
