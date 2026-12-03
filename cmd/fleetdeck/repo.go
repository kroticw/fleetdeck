package main

import (
	"os"
	"path/filepath"
	"strings"
)

// homeDir is the directory a session's repository is named from. A variable,
// like jobStoreDir, so a test can point it at a home it built.
var homeDir = func() string {
	home, _ := os.UserHomeDir()
	return home
}()

// domainsPath is the domains file (internal/domains) beside configPath.
func domainsPath(configPath string) string {
	if abs, err := filepath.Abs(configPath); err == nil {
		configPath = abs
	}
	return filepath.Join(filepath.Dir(configPath), "domains.json")
}

// repoOf names the repository dir belongs to as a path from home: the
// nearest directory up from dir that holds a .git, or, when that .git is a
// linked worktree's file, the repository the worktree was made from — so a
// session in <repo>/.claude/worktrees/<name>, or anywhere else a worktree was
// put, is grouped with its repository. A dir with no repository above it is
// named as it is. Home itself, and anything outside it, is no repository.
func repoOf(home, dir string) string {
	if home == "" || dir == "" {
		return ""
	}
	rel, err := filepath.Rel(home, dir)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return ""
	}
	// dir is under home, so walking up reaches it.
	for d := filepath.Join(home, rel); d != filepath.Clean(home); d = filepath.Dir(d) {
		info, err := os.Lstat(filepath.Join(d, ".git"))
		if err != nil {
			continue
		}
		root := d
		if !info.IsDir() {
			root = worktreeSource(d)
		}
		if r, err := filepath.Rel(home, root); err == nil && r != "." && filepath.IsLocal(r) {
			return r
		}
		return ""
	}
	return rel
}

// worktreeSource is the repository a linked worktree at dir was made from,
// read from its .git file ("gitdir: <repo>/.git/worktrees/<name>"). Any other
// .git file — a submodule's — makes dir a repository of its own.
func worktreeSource(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, ".git"))
	if err != nil {
		return dir
	}
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
	if !ok {
		return dir
	}
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(dir, gitdir)
	}
	sep := string(filepath.Separator)
	if i := strings.LastIndex(gitdir, sep+".git"+sep+"worktrees"+sep); i >= 0 {
		return gitdir[:i]
	}
	return dir
}

// repoFor is repoOf through the collector's cache: a session's directory is
// walked once, not on every poll.
// shortcut: entries are never evicted or refreshed, so a repository created
// above a session's directory after the panel saw it is not picked up until
// the panel restarts; key the cache by session lifetime if that ever matters.
func (c *Collector) repoFor(dir string) string {
	c.repoMu.Lock()
	defer c.repoMu.Unlock()
	if repo, ok := c.repoCache[dir]; ok {
		return repo
	}
	if c.repoCache == nil {
		c.repoCache = map[string]string{}
	}
	repo := repoOf(homeDir, dir)
	c.repoCache[dir] = repo
	return repo
}
