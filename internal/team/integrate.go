package team

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/userenv"
)

var ErrIntegrationConflict = errors.New("participant changes conflict with lead worktree")

// DiffSummary holds git status, additions/deletions, and unified diff of an
// isolated participant worktree relative to its base commit.
type DiffSummary struct {
	Worktree  string   `json:"worktree"`
	Base      string   `json:"base"`
	Files     []string `json:"files,omitempty"`
	Additions int      `json:"additions"`
	Deletions int      `json:"deletions"`
	Diff      string   `json:"diff"`
	Truncated bool     `json:"truncated,omitempty"`
	Clean     bool     `json:"clean"`
}

func runGit(ctx context.Context, dir string, stdin []byte, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = userenv.Environ()
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", args[0], msg)
	}
	return out.String(), nil
}

// InspectWorktreeDiff reads both committed and uncommitted changes (including
// untracked files via temporary intent-to-add inspection or porcelain status)
// in worktree against base. It leaves worktree clean of index mutations unless
// stageUntracked is requested internally during patch generation.
func InspectWorktreeDiff(ctx context.Context, worktree, base, relPath string) (DiffSummary, error) {
	if worktree == "" || !filepath.IsAbs(worktree) {
		return DiffSummary{}, errors.New("participant has no git worktree")
	}
	if _, err := os.Stat(worktree); err != nil {
		return DiffSummary{}, err
	}
	if base == "" {
		head, err := runGit(ctx, worktree, nil, "rev-parse", "--verify", "HEAD^{commit}")
		if err != nil {
			return DiffSummary{}, err
		}
		base = strings.TrimSpace(head)
	}
	if relPath != "" && (!filepath.IsLocal(relPath) || strings.HasPrefix(relPath, "..")) {
		return DiffSummary{}, errors.New("invalid relative file filter")
	}

	statusOut, err := runGit(ctx, worktree, nil, "status", "--porcelain")
	if err != nil {
		return DiffSummary{}, err
	}
	diffArgs := []string{"diff", "--binary", base}
	if relPath != "" {
		diffArgs = append(diffArgs, "--", relPath)
	}
	rawDiff, err := buildPatchWithUntracked(ctx, worktree, base, relPath)
	if err != nil {
		// Fall back to tracked diff against base.
		rawDiff, err = runGit(ctx, worktree, nil, diffArgs...)
		if err != nil {
			return DiffSummary{}, err
		}
	}

	var files []string
	nameArgs := []string{"diff", "--name-only", base}
	if relPath != "" {
		nameArgs = append(nameArgs, "--", relPath)
	}
	if names, nErr := runGit(ctx, worktree, nil, nameArgs...); nErr == nil {
		for line := range strings.SplitSeq(strings.TrimSpace(names), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				files = append(files, line)
			}
		}
	}
	for line := range strings.SplitSeq(strings.TrimRight(statusOut, "\n"), "\n") {
		if strings.HasPrefix(line, "?? ") {
			p := strings.TrimSpace(line[3:])
			if (relPath == "" || p == relPath || strings.HasPrefix(p, relPath+"/")) && p != "" {
				files = append(files, p)
			}
		}
	}

	_, add, del, _ := executor.SummarizeDiff(rawDiff)
	truncated := false
	displayDiff := executor.RedactSecrets(rawDiff)
	if len(displayDiff) > 128<<10 {
		displayDiff = displayDiff[:128<<10]
		truncated = true
	}
	clean := strings.TrimSpace(statusOut) == "" && strings.TrimSpace(rawDiff) == ""
	return DiffSummary{
		Worktree:  worktree,
		Base:      base,
		Files:     files,
		Additions: add,
		Deletions: del,
		Diff:      displayDiff,
		Truncated: truncated,
		Clean:     clean,
	}, nil
}

// buildPatchWithUntracked produces a complete git patch from base including any
// untracked files in worktree by using a temporary GIT_INDEX_FILE so the
// participant's real index is never mutated.
func buildPatchWithUntracked(ctx context.Context, worktree, base, relPath string) (string, error) {
	gitDirRaw, err := runGit(ctx, worktree, nil, "rev-parse", "--git-dir")
	if err != nil {
		return "", err
	}
	gitDir := strings.TrimSpace(gitDirRaw)
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(worktree, gitDir)
	}
	tmpIdx, err := os.CreateTemp("", "fdteam-idx-*")
	if err != nil {
		return "", err
	}
	tmpIdxPath := tmpIdx.Name()
	_ = tmpIdx.Close()
	defer func() { _ = os.Remove(tmpIdxPath) }()

	realIdx := filepath.Join(gitDir, "index")
	if data, rErr := os.ReadFile(realIdx); rErr == nil {
		if wErr := os.WriteFile(tmpIdxPath, data, 0600); wErr != nil {
			return "", wErr
		}
	} else {
		_ = os.Remove(tmpIdxPath)
	}

	env := append(userenv.Environ(), "GIT_INDEX_FILE="+tmpIdxPath)
	runTmp := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = worktree
		cmd.Env = env
		var out, errBuf bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &errBuf
		if cErr := cmd.Run(); cErr != nil {
			return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(errBuf.String()))
		}
		return out.String(), nil
	}
	if _, err := runTmp("add", "-A"); err != nil {
		return "", err
	}
	diffArgs := []string{"diff", "--cached", "--binary", base}
	if relPath != "" {
		diffArgs = append(diffArgs, "--", relPath)
	}
	return runTmp(diffArgs...)
}

// IntegrateWorktree dry-run checks and integrates a participant's changes into
// targetDir (the lead worker's checkout) without committing the card or pushing.
func IntegrateWorktree(ctx context.Context, targetDir, participantDir, base, strategy string) (DiffSummary, error) {
	if err := SameRepository(ctx, targetDir, participantDir); err != nil {
		return DiffSummary{}, err
	}
	summary, err := InspectWorktreeDiff(ctx, participantDir, base, "")
	if err != nil {
		return DiffSummary{}, err
	}
	if summary.Clean {
		return summary, nil
	}
	if strategy == "cherry-pick" {
		revsRaw, err := runGit(ctx, participantDir, nil, "rev-list", "--reverse", base+"..HEAD")
		if err != nil {
			return summary, err
		}
		revs := strings.Fields(revsRaw)
		if len(revs) == 0 {
			return summary, errors.New("participant has no commits to cherry-pick; use apply strategy for uncommitted changes")
		}
		args := append([]string{"cherry-pick", "--no-commit"}, revs...)
		if _, err := runGit(ctx, targetDir, nil, args...); err != nil {
			_, _ = runGit(ctx, targetDir, nil, "cherry-pick", "--abort")
			return summary, fmt.Errorf("%w: %v", ErrIntegrationConflict, err)
		}
		return summary, nil
	}

	patch, err := buildPatchWithUntracked(ctx, participantDir, base, "")
	if err != nil {
		return summary, err
	}
	if strings.TrimSpace(patch) == "" {
		return summary, nil
	}
	patchBytes := []byte(patch)
	// Dry-run conflict check before touching any file in Lead's worktree.
	if _, err := runGit(ctx, targetDir, patchBytes, "apply", "--check", "--3way"); err != nil {
		return summary, fmt.Errorf("%w: %v", ErrIntegrationConflict, err)
	}
	if _, err := runGit(ctx, targetDir, patchBytes, "apply", "--3way"); err != nil {
		return summary, fmt.Errorf("%w: %v", ErrIntegrationConflict, err)
	}
	return summary, nil
}

// PruneWorktree removes a clean or already-integrated participant worktree and
// deletes its work/participant-<id> branch. Dirty unintegrated worktrees are
// preserved unless force is explicitly true.
func PruneWorktree(ctx context.Context, job Job, force bool) (pruned bool, keptDirty bool, err error) {
	if job.Worktree == "" || job.Pruned {
		return false, false, nil
	}
	if _, statErr := os.Stat(job.Worktree); errors.Is(statErr, os.ErrNotExist) {
		return true, false, nil
	}
	// Non-git scratch folder created for home-directory text tasks.
	if job.Base == "" {
		entries, rErr := os.ReadDir(job.Worktree)
		if rErr == nil && (len(entries) == 0 || force || job.Integrated) {
			_ = os.RemoveAll(job.Worktree)
			return true, false, nil
		}
		return false, true, nil
	}
	if !force && !job.Integrated {
		diff, dErr := InspectWorktreeDiff(ctx, job.Worktree, job.Base, "")
		if dErr != nil || !diff.Clean {
			return false, true, nil
		}
	}
	commonDir, cErr := runGit(ctx, job.Worktree, nil, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if cErr != nil {
		return false, false, cErr
	}
	repoGitDir := strings.TrimSpace(commonDir)
	removeArgs := []string{"--git-dir=" + repoGitDir, "worktree", "remove", "--force", job.Worktree}
	cmd := exec.CommandContext(ctx, "git", removeArgs...)
	cmd.Env = userenv.Environ()
	if out, rErr := cmd.CombinedOutput(); rErr != nil {
		return false, false, fmt.Errorf("git worktree remove: %s", strings.TrimSpace(string(out)))
	}
	branch := "work/participant-" + job.ID
	delCmd := exec.CommandContext(ctx, "git", "--git-dir="+repoGitDir, "branch", "-D", branch)
	delCmd.Env = userenv.Environ()
	_ = delCmd.Run()
	return true, false, nil
}
