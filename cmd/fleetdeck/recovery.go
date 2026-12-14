package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/daemon"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
	"github.com/kroticw/fleetdeck/internal/review"
)

// An absent owner and an unreachable daemon are not proof of termination.
// Only a card preview may use this fallback. Confirmation is revision-bound.
func recoverySource(s executor.Session, err error, id executor.ID, key executor.Key) (executor.Session, string, error) {
	if errors.Is(err, executor.ErrUnavailable) || (id == executor.Claude && errors.Is(err, daemon.ErrDaemonUnavailable)) {
		return executor.Session{Key: key, Executor: id, Lifecycle: "stopped", Activity: "idle"}, "unknown", nil
	}
	if err != nil {
		return s, "", err
	}
	switch s.Lifecycle {
	case "dead":
		s.Activity, s.Lifecycle = "idle", "stopped"
		return s, "dead", nil
	case "stopped":
		if s.Activity == "unknown" || s.Activity == "" {
			s.Activity = "idle"
			return s, "unknown", nil
		}
		return s, "stopped", nil
	}
	return s, "", nil
}

func transferCheckout(ctx context.Context, c board.Card, source executor.Session, d *orchestrator.Draft, standDir string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	repo, err := orchestrator.Workdir(home, c.Repo)
	if err != nil {
		// A stand may explicitly map one missing top-level project to its
		// original directory. The history profile never grants this mapping.
		if d.Recovery == "" || !filepath.IsAbs(standDir) || c.Repo != filepath.Base(standDir) || c.Worktree != "" {
			return "", err
		}
		if _, statErr := os.Lstat(filepath.Join(home, c.Repo)); !os.IsNotExist(statErr) {
			return "", err
		}
		repo = standDir
	}
	repo, err = filepath.EvalSymlinks(repo)
	if err != nil {
		return "", err
	}
	cwd := c.Worktree
	if cwd == "" {
		cwd = source.CWD
	}
	if cwd == "" && d.Recovery != "" && c.Repo != "" {
		cwd = repo
	}
	if !filepath.IsAbs(cwd) {
		return "", errors.New("no verified worktree for this session")
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", err
	}
	status, err := (review.Git{Dir: cwd}).TransferState(ctx, repo)
	if err == nil {
		d.CWD = cwd
		return status, nil
	}
	if d.Recovery == "" || cwd != repo || c.Worktree != "" || !review.IsOutsideRepository(err) {
		return "", err
	}
	// An empty or damaged .git directory also produces "not a git repository".
	for parent := cwd; ; parent = filepath.Dir(parent) {
		if _, e := os.Lstat(filepath.Join(parent, ".git")); !os.IsNotExist(e) {
			return "", err
		}
		if parent == filepath.Dir(parent) {
			break
		}
	}
	info, e := os.Stat(cwd)
	if e != nil || !info.IsDir() {
		return "", err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", err
	}
	d.CWD, d.Directory = cwd, cwd
	return fmt.Sprintf("Working directory (no Git): %s\nDirectory identity: %d/%d", cwd, stat.Dev, stat.Ino), nil
}

// Only explicitly linked notes under the fleet's configured documentation roots.
// Ambiguous note names are not safe to pick automatically.
func linkedEvidence(roots, links []string) string {
	var out strings.Builder
	seen := map[string]bool{}
	for _, link := range links[:min(32, len(links))] {
		name := strings.TrimSuffix(link, ".md") + ".md"
		if !filepath.IsLocal(name) || seen[name] {
			continue
		}
		seen[name] = true
		var excerpt string
		for _, dir := range roots {
			text := readLinkedNote(dir, name)
			if text == "" {
				continue
			}
			if excerpt != "" {
				excerpt = ""
				break
			}
			excerpt = text
		}
		if excerpt == "" {
			continue
		}
		fmt.Fprintf(&out, "\nLinked document (reference only) · %s\n%s", name, excerpt)
		if out.Len() > 8000 {
			break
		}
	}
	return out.String()
}

func readLinkedNote(dir, name string) string {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return ""
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	f, err := root.Open(name)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, 128<<10))
	if err != nil {
		return ""
	}
	text := []rune(transferText(strings.ToValidUTF8(string(data), "")))
	if len(text) > 2000 {
		return string(text[:900]) + "\n[... excerpt ...]\n" + string(text[len(text)-900:])
	}
	return string(text)
}
