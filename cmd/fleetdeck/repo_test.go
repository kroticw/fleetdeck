package main

import (
	"os"
	"path/filepath"
	"testing"
)

// mkdirs makes each directory under root and returns root.
func mkdirs(t *testing.T, root string, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

// gitFile writes the .git file a linked worktree has, pointing at gitdir.
func gitFile(t *testing.T, dir, gitdir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: "+gitdir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRepoOf(t *testing.T) {
	home := t.TempDir()
	mkdirs(t, home,
		"vpn/ksh-client/.git/worktrees/feat",
		"vpn/ksh-client/internal/app",
		"vpn/ksh-client/.claude/worktrees/feat",
		"opensource/fleetdeck/.git/worktrees/codex",
		".codex/worktrees/codex/fleetdeck",
		"learning/diplom",
		"homelab/infra/.git",
	)
	gitFile(t, filepath.Join(home, "vpn/ksh-client/.claude/worktrees/feat"), filepath.Join(home, "vpn/ksh-client/.git/worktrees/feat"))
	gitFile(t, filepath.Join(home, ".codex/worktrees/codex/fleetdeck"), filepath.Join(home, "opensource/fleetdeck/.git/worktrees/codex"))
	// A submodule's .git file points into its parent's modules; it is a
	// repository of its own.
	mkdirs(t, home, "homelab/infra/vendor/lib")
	gitFile(t, filepath.Join(home, "homelab/infra/vendor/lib"), "../../.git/modules/lib")

	for _, tc := range []struct{ dir, want string }{
		{"vpn/ksh-client", "vpn/ksh-client"},
		{"vpn/ksh-client/internal/app", "vpn/ksh-client"},
		{"vpn/ksh-client/.claude/worktrees/feat", "vpn/ksh-client"},
		{".codex/worktrees/codex/fleetdeck", "opensource/fleetdeck"},
		{"homelab/infra/vendor/lib", "homelab/infra/vendor/lib"},
		{"learning/diplom", "learning/diplom"},
		{"gone/since/deleted", "gone/since/deleted"},
		{"", ""},
	} {
		if got := repoOf(home, filepath.Join(home, tc.dir)); got != tc.want {
			t.Errorf("repoOf(%q) = %q, want %q", tc.dir, got, tc.want)
		}
	}
	if got := repoOf(home, "/etc"); got != "" {
		t.Errorf("a directory outside home is no repository: got %q", got)
	}
	if got := repoOf(home, ""); got != "" {
		t.Errorf("no directory is no repository: got %q", got)
	}
}

// A session works where its record says it entered a worktree, not where it
// was started; a card's repo wins over both.
func TestCollectFillsEachSessionsRepo(t *testing.T) {
	home := t.TempDir()
	mkdirs(t, home, "vpn/ksh-client/.git/worktrees/feat", "vpn/ksh-client/.claude/worktrees/feat", "work/infra/.git")
	gitFile(t, filepath.Join(home, "vpn/ksh-client/.claude/worktrees/feat"), filepath.Join(home, "vpn/ksh-client/.git/worktrees/feat"))
	previous := homeDir
	homeDir = home
	t.Cleanup(func() { homeDir = previous })

	writeJobStore(t, map[string]string{
		"wtwt0001": `{"sessionId":"` + sampleUUID + `","cwd":"` + filepath.Join(home, "vpn/ksh-client") +
			`","worktreePath":"` + filepath.Join(home, "vpn/ksh-client/.claude/worktrees/feat") + `"}`,
	})
	snap := collectWith(t, boardWith(t, "card0001"),
		`{"short":"wtwt0001","state":"working","cwd":"`+home+`"},`+
			`{"short":"card0001","state":"working","cwd":"`+filepath.Join(home, "work/infra")+`"},`+
			`{"short":"home0001","state":"working","cwd":"`+home+`"}`)

	// The card's x/y does not exist in this home: a repo a card names that is
	// not on disk (a project since moved) says nothing about where the session
	// works, so its working directory decides.
	for short, want := range map[string]string{"wtwt0001": "vpn/ksh-client", "card0001": "work/infra", "home0001": ""} {
		if got := sessionByShort(t, snap, short).Repo; got != want {
			t.Errorf("%s: repo = %q, want %q", short, got, want)
		}
	}

	mkdirs(t, home, "x/y")
	snap = collectWith(t, boardWith(t, "card0001"),
		`{"short":"card0001","state":"working","cwd":"`+filepath.Join(home, "work/infra")+`"}`)
	if got := sessionByShort(t, snap, "card0001").Repo; got != "x/y" {
		t.Errorf("a card's repo that exists wins over the working directory: got %q", got)
	}
}
