package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/kroticw/fleetdeck/internal/codex"
	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/config"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/userenv"
)

// runtimeCommand is `fleetdeck runtime --key K --state-dir D`: the process
// that owns one Codex session apart from any panel or window. Everything else
// comes from the record the panel saved; the arguments carry no secrets or
// task text, and it never opens the panel's HTTP port.
func runtimeCommand(args []string) error {
	fs := flag.NewFlagSet("runtime", flag.ContinueOnError)
	key := fs.String("key", "", "runtime key codex:<uuid>")
	stateDir := fs.String("state-dir", "", "private runtime state directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *key == "" || *stateDir == "" || fs.NArg() != 0 {
		return errors.New("usage: fleetdeck runtime --key codex:<uuid> --state-dir <directory>")
	}
	store, err := codexruntime.OpenStore(*stateDir)
	if err != nil {
		return err
	}
	record, err := store.Read(*key)
	_ = store.Close()
	if err != nil {
		return err
	}
	userenv.Start()
	spec, err := runtimeService(record, *stateDir)
	if err != nil {
		return err
	}
	// Detached from any terminal; a hangup is not a reason to stop.
	signal.Ignore(syscall.SIGHUP)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	return codexruntime.Serve(ctx, spec)
}

// codexHome is the CODEX_HOME the runtimes run under: the configured one,
// else the environment's, else Codex's own default.
func codexHome(c config.CodexConfig, environ []string) (string, error) {
	if c.Home != "" {
		return c.Home, nil
	}
	if home := envValue(environ, "CODEX_HOME"); home != "" {
		return home, nil
	}
	user, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(user, ".codex"), nil
}

// codexService maps the Codex settings onto one runtime. The same CODEX_HOME
// serves the daemon, its control socket and the TUI.
func codexService(c config.CodexConfig, stateDir string, key executor.Key, environ []string) (codexruntime.ServiceSpec, error) {
	if !c.Enabled {
		return codexruntime.ServiceSpec{}, executor.ErrUnavailable
	}
	if err := c.Validate(); err != nil {
		return codexruntime.ServiceSpec{}, err
	}
	home, err := codexHome(c, environ)
	if err != nil {
		return codexruntime.ServiceSpec{}, err
	}
	env := append(slices.DeleteFunc(slices.Clone(environ), func(e string) bool { return strings.HasPrefix(e, "CODEX_HOME=") }), "CODEX_HOME="+home)
	executable := ""
	if len(c.Command) == 0 {
		found, err := exec.LookPath("codex")
		if err != nil {
			return codexruntime.ServiceSpec{}, fmt.Errorf("find codex: %w", err)
		}
		if executable, err = filepath.Abs(found); err != nil {
			return codexruntime.ServiceSpec{}, err
		}
	}
	thread := map[string]any{}
	for name, value := range map[string]string{"model": c.Model, "sandbox": c.Sandbox, "approvalPolicy": c.ApprovalPolicy} {
		if value != "" {
			thread[name] = value
		}
	}
	if c.Effort != "" {
		// The shared server supplies this default to API and terminal turns.
		thread["config"] = map[string]any{"model_reasoning_effort": c.Effort}
	}
	return codexruntime.ServiceSpec{
		SaveLaunch: func(r *codexruntime.Record) { snapshotLaunch(r, c) },
		StateDir:   stateDir, Key: key, Cols: 120, Rows: 40, Thread: thread,
		NativeSocket: filepath.Join(home, "app-server-control", "app-server-control.sock"),
		EnsureNative: func(ctx context.Context) error {
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			argv := codexDaemonArgv(c, executable)
			cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
			cmd.Env = env
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("codex app-server daemon start: %w", err)
			}
			return nil
		},
		Launch: func(threadID string) ([]string, []string, error) {
			launch, err := codex.BuildLaunch(c, executable, threadID, env)
			return launch.Argv, launch.Env, err
		},
	}, nil
}

// codexDaemonArgv starts Codex's own local daemon; the command is idempotent.
func codexDaemonArgv(c config.CodexConfig, executable string) []string {
	base := slices.Clone(c.Command)
	if len(base) == 0 {
		base = []string{executable}
	}
	return append(base, "app-server", "daemon", "start")
}

func envValue(environ []string, key string) string {
	for _, entry := range slices.Backward(environ) {
		if v, ok := strings.CutPrefix(entry, key+"="); ok {
			return v
		}
	}
	return ""
}

// grantBoard applies the same additional root to both clients. Never infer a
// writable parent from a common prefix of the board and the repository.
func grantBoard(spec *codexruntime.ServiceSpec, board string) error {
	if spec.Thread["sandbox"] != "workspace-write" || !filepath.IsAbs(board) || filepath.Clean(board) == "/" {
		return errors.New("board write requires a scoped workspace")
	}
	resolved, err := filepath.EvalSymlinks(board)
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if root, e := filepath.EvalSymlinks(home); e == nil {
		home = root
	}
	if resolved != board || resolved == home || strings.HasPrefix(home, resolved+"/") {
		return errors.New("board must be a canonical directory below the home or workspace")
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return errors.New("board directory unavailable")
	}
	conf, _ := spec.Thread["config"].(map[string]any)
	if conf == nil {
		conf = map[string]any{}
		spec.Thread["config"] = conf
	}
	conf["sandbox_workspace_write"] = map[string]any{"writable_roots": []string{resolved}}
	launch := spec.Launch
	spec.Launch = func(id string) ([]string, []string, error) {
		argv, env, err := launch(id)
		if err != nil {
			return nil, nil, err
		}
		return slices.Insert(argv, len(argv)-2, "--add-dir", resolved), env, nil
	}
	return nil
}

func snapshotLaunch(r *codexruntime.Record, c config.CodexConfig) {
	r.SavedLaunch = true
	r.Profile, r.Model, r.Effort = c.Profile, c.Model, c.Effort
	r.Sandbox, r.ApprovalPolicy, r.BoardWrite = c.Sandbox, c.ApprovalPolicy, c.BoardWrite
}

func resumeLaunch(r codexruntime.Record, c config.CodexConfig) config.CodexConfig {
	if r.SavedLaunch {
		c.Profile, c.Model, c.Effort = r.Profile, r.Model, r.Effort
		c.Sandbox, c.ApprovalPolicy = r.Sandbox, r.ApprovalPolicy
		c.BoardWrite = r.BoardWrite && c.BoardWrite
	}
	return c
}

// Verify the same executable, launch settings and board grant before retiring
// a legacy runtime as the replacement will check on startup.
func runtimeService(record codexruntime.Record, stateDir string) (codexruntime.ServiceSpec, error) {
	path := record.ConfigPath
	if path == "" {
		path = config.DefaultPath()
	}
	cfg, err := config.Load(path)
	if err != nil {
		return codexruntime.ServiceSpec{}, err
	}
	if record.Role == executor.Helper {
		cfg.Codex = cfg.CodexHelper()
	}
	cfg.Codex = resumeLaunch(record, cfg.Codex)
	spec, err := codexService(cfg.Codex, stateDir, record.Key, userenv.Environ())
	if err != nil {
		return codexruntime.ServiceSpec{}, err
	}
	if cfg.Codex.BoardWrite && cfg.Codex.Sandbox == "workspace-write" && record.Board != "" {
		allowed := false
		for _, f := range cfg.FleetList() {
			if f.BoardPath == "" {
				continue
			}
			path, e := filepath.EvalSymlinks(f.BoardPath)
			if e == nil && path == record.Board {
				allowed = true
				break
			}
		}
		if !allowed {
			return codexruntime.ServiceSpec{}, errors.New("board is no longer configured for this runtime")
		}
		if err := grantBoard(&spec, record.Board); err != nil {
			return codexruntime.ServiceSpec{}, err
		}
	}

	return spec, nil
}
