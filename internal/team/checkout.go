package team

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/kroticw/fleetdeck/internal/userenv"
)

// Checkout takes a specific commit, never the caller's index or loose files.
// Nothing prunes a helper's branch or worktree when its session ends.
func Checkout(ctx context.Context, source, root, id string) (string, string, error) {
	if !filepath.IsAbs(source) || !filepath.IsAbs(root) || !filepath.IsLocal(id) || filepath.Base(id) != id || id == "." {
		return "", "", errors.New("invalid participant directory")
	}
	run := func(args ...string) (string, error) {
		c := exec.CommandContext(ctx, "git", args...)
		c.Dir, c.Env = source, userenv.Environ()
		out, err := c.Output()
		if err != nil {
			return "", fmt.Errorf("git %s in %s: %w", args[0], source, err)
		}
		return strings.TrimSpace(string(out)), nil
	}
	base, err := run("rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", "", err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return "", "", err
	}
	path := filepath.Join(root, id)
	_, err = run("worktree", "add", "-b", "work/participant-"+id, path, base)
	return path, base, err
}

// SameRepository permits a linked checkout while rejecting an unrelated
// worktree path supplied by a card.
func SameRepository(ctx context.Context, owner, source string) error {
	common := func(dir string) (string, error) {
		if !filepath.IsAbs(dir) {
			return "", errors.New("expected an absolute checkout path")
		}
		c := exec.CommandContext(ctx, "git", "rev-parse", "--path-format=absolute", "--git-common-dir")
		c.Dir, c.Env = dir, userenv.Environ()
		raw, err := c.Output()
		if err != nil {
			return "", err
		}
		return filepath.EvalSymlinks(strings.TrimSpace(string(raw)))
	}
	a, err := common(owner)
	if err != nil {
		return err
	}
	b, err := common(source)
	if err != nil {
		return err
	}
	if a != b {
		return errors.New("card worktree belongs to a different repository")
	}
	return nil
}
