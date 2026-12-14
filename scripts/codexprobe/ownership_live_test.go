package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/codexruntime"
)

// A second successful resume is not a transfer of exclusive control. Both
// connections can still mutate the same disposable thread after resume.
func TestControlLiveSharedThread(t *testing.T) {
	socket, cwd := liveTarget(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	a, b := openLiveControl(ctx, t, socket), openLiveControl(ctx, t, socket)
	id := a.start(t, cwd, "Ownership probe").Thread.ID
	var r liveThreadResult
	b.call(t, "thread/resume", map[string]any{"threadId": id, "excludeTurns": true}, &r)
	if r.Thread.ID != id {
		t.Fatal("different thread")
	}
	for _, c := range []*liveControl{b, a, b} {
		c.call(t, "thread/name/set", map[string]string{"threadId": id, "name": "Shared probe"}, nil)
	}
}

func TestControlLiveBoardRoot(t *testing.T) {
	socket, cwd := liveTarget(t, false)
	board := t.TempDir()
	resolved, err := filepath.EvalSymlinks(board)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	c := openLiveControl(ctx, t, socket)
	var result struct {
		Sandbox struct {
			Type            string   `json:"type"`
			WritableRoots   []string `json:"writableRoots"`
			ExcludeSlashTmp bool     `json:"excludeSlashTmp"`
			ExcludeTmpdir   bool     `json:"excludeTmpdirEnvVar"`
		} `json:"sandbox"`
	}
	c.call(t, "thread/start", map[string]any{"cwd": cwd, "sandbox": "workspace-write", "approvalPolicy": "on-request", "config": map[string]any{"sandbox_workspace_write": map[string]any{"writable_roots": []string{resolved}}}}, &result)
	if result.Sandbox.Type != "workspaceWrite" || !slices.Contains(result.Sandbox.WritableRoots, resolved) {
		t.Fatal("effective policy does not include separate board")
	}
	// Both fixtures live in temporary directories. Exclude implicit temp
	// grants so only the explicit board root can make the write succeed.
	policy := result.Sandbox
	policy.ExcludeSlashTmp, policy.ExcludeTmpdir = true, true
	attempt := func(name string, policy any, want bool) {
		path := filepath.Join(resolved, name)
		var out struct {
			ExitCode int `json:"exitCode"`
		}
		c.call(t, "command/exec", map[string]any{"cwd": cwd, "command": []string{"/bin/sh", "-c", `printf '%s' probe > "$1"`, "test", path}, "sandboxPolicy": policy, "timeoutMs": 4000}, &out)
		body, err := os.ReadFile(path)
		if want && (out.ExitCode != 0 || err != nil || string(body) != "probe") {
			t.Fatalf("write denied for %s", name)
		}
		if !want && (out.ExitCode == 0 || !os.IsNotExist(err)) {
			t.Fatalf("unexpected access to %s", name)
		}
	}
	without := policy
	without.WritableRoots = []string{}
	attempt("no-grant.md", without, false)
	attempt("read-only.md", map[string]string{"type": "readOnly"}, false)
	attempt("T-001.md", policy, true)
	attempt("replies.md", policy, true)
}

func TestControlLiveFleetTools(t *testing.T) {
	socket, cwd := liveTarget(t, false)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	c := openLiveControl(ctx, t, socket)
	var result liveThreadResult
	c.call(t, "thread/start", map[string]any{"cwd": cwd, "dynamicTools": codexruntime.FleetTools(), "sandbox": "read-only"}, &result)
	if result.Thread.ID == "" {
		t.Fatal("no thread")
	}
	rows, err := codexruntime.Discover(ctx, socket, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ID == result.Thread.ID {
			_, err = codexruntime.ExternalHistory(ctx, socket, row.ID, "")
			if err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("missing thread")
}
