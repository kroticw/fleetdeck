package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"

	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/state"
)

// Store only the launch identity and presentation, never conversation data.
// Claude and Codex workers may outlive the panel that launched them.
type sessionViews struct {
	mu    sync.Mutex
	file  string
	byKey map[string]launchView
}

type launchView struct {
	Mode     string
	Explicit bool
	PID      int
	Started  int64
}

func loadSessionViews(dir string) *sessionViews {
	v := &sessionViews{file: filepath.Join(dir, "session-views.json"), byKey: map[string]launchView{}}
	data, err := os.ReadFile(v.file)
	if err == nil {
		err = json.Unmarshal(data, &v.byKey)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("read session views: %v", err)
	}
	if v.byKey == nil {
		v.byKey = map[string]launchView{}
	}
	return v
}

func (v *sessionViews) save(key string, value launchView) {
	if v.byKey[key] == value {
		return
	}
	v.byKey[key] = value
	data, err := json.Marshal(v.byKey)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(v.file), 0700)
	}
	if err == nil {
		err = os.WriteFile(v.file+".tmp", data, 0600)
	}
	if err == nil {
		err = os.Rename(v.file+".tmp", v.file)
	}
	if err != nil {
		log.Printf("save session views: %v", err)
	}
}

func (v *sessionViews) pin(key executor.Key, mode string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.save(string(key), launchView{Mode: mode, Explicit: true})
}

func (v *sessionViews) explicit(key string) string {
	if v == nil {
		return ""
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if old, ok := v.byKey[key]; ok && old.Explicit {
		return old.Mode
	}
	return ""
}

func (v *sessionViews) mode(row state.SessionView, pref string) string {
	if v == nil {
		return pref
	}
	if row.Lifecycle != state.LifecycleLive {
		if exp := v.explicit(row.Short); exp != "" {
			return exp
		}
		return pref
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	old := v.byKey[row.Short]
	explicit := old.Explicit
	if old.Mode != "" && (old.Explicit || ((old.PID == 0 || row.PID == 0 || old.PID == row.PID) && (old.Started == 0 || row.StartedAt == 0 || old.Started == row.StartedAt))) {
		pref = old.Mode
	}
	v.save(row.Short, launchView{Mode: pref, Explicit: explicit, PID: row.PID, Started: row.StartedAt})
	return pref
}

func (v *sessionViews) wrap(a *executor.Adapter, current func() string) {
	if v == nil || a.ID == executor.Antigravity {
		return
	}
	if start := a.Start; start != nil {
		a.Start = func(ctx context.Context, q executor.StartRequest) (executor.Session, error) {
			mode := current()
			s, err := start(ctx, q)
			if err == nil && q.Role != executor.Orchestrator {
				v.mu.Lock()
				v.save(string(s.Key), launchView{Mode: mode})
				v.mu.Unlock()
			}
			return s, err
		}
	}
	if resume := a.Resume; resume != nil {
		a.Resume = func(ctx context.Context, k executor.Key) (executor.Session, error) {
			mode := current()
			s, err := resume(ctx, k)
			if err == nil {
				v.mu.Lock()
				v.save(string(k), launchView{Mode: mode})
				v.mu.Unlock()
			}
			return s, err
		}
	}
}
