package executor

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// BuiltinChatCommands returns the universal console-style slash commands exposed
// in native chat across all executors, adapted to the session's capabilities.
func BuiltinChatCommands(hasModels, hasEfforts, hasPermissions, canCompact bool) []ChatCommand {
	var cmds []ChatCommand
	cmds = append(cmds,
		ChatCommand{
			Name:        "mcp",
			Description: "Show connected MCP servers, authorization status, and tool counts",
			Local:       "exec",
		},
		ChatCommand{
			Name:        "status",
			Description: "Show current session configuration, context usage, branch, and permissions",
			Local:       "exec",
		},
	)
	if hasModels {
		cmds = append(cmds, ChatCommand{
			Name:        "model",
			Description: "Choose model for this session",
			Local:       "picker:model",
			Input:       &ChatCommandInput{Hint: "<model-id>"},
		})
	}
	if hasEfforts {
		cmds = append(cmds, ChatCommand{
			Name:        "effort",
			Description: "Choose reasoning effort level",
			Local:       "picker:effort",
			Input:       &ChatCommandInput{Hint: "<low|medium|high|xhigh>"},
		})
	}
	if hasPermissions {
		cmds = append(cmds, ChatCommand{
			Name:        "permissions",
			Description: "Inspect or switch approval and tool permission policy",
			Local:       "picker:permissions",
			Input:       &ChatCommandInput{Hint: "<mode>"},
		})
	}
	if canCompact {
		cmds = append(cmds, ChatCommand{
			Name:        "compact",
			Description: "Compact conversation context window",
			Local:       "exec",
		})
	}
	cmds = append(cmds, ChatCommand{
		Name:        "clear",
		Description: "Clear local system inspection notices from the chat timeline",
		Local:       "clear",
	})
	return cmds
}

// MergeCommands combines builtin and engine-discovered commands, preserving
// builtin metadata first and appending unique engine skills/commands.
func MergeCommands(builtin, engine []ChatCommand) []ChatCommand {
	seen := make(map[string]int, len(builtin)+len(engine))
	out := make([]ChatCommand, 0, len(builtin)+len(engine))
	for _, c := range builtin {
		name := strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
		if name == "" {
			continue
		}
		c.Name = name
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = len(out)
		out = append(out, c)
	}
	for _, c := range engine {
		name := strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
		if name == "" {
			continue
		}
		c.Name = name
		if idx, ok := seen[name]; ok {
			if out[idx].Description == "" && c.Description != "" {
				out[idx].Description = c.Description
			}
			continue
		}
		seen[name] = len(out)
		out = append(out, c)
	}
	return slices.Clip(out)
}

// ReadGitBranch inspects .git/HEAD without spawning a git subprocess so status
// rendering stays non-blocking and sub-millisecond even on cold worktrees.
func ReadGitBranch(cwd string) string {
	if cwd == "" || !filepath.IsAbs(cwd) {
		return ""
	}
	dir := filepath.Clean(cwd)
	for range 8 {
		dotGit := filepath.Join(dir, ".git")
		info, err := os.Stat(dotGit)
		if err == nil {
			gitDir := dotGit
			if !info.IsDir() {
				raw, rErr := os.ReadFile(dotGit)
				if rErr != nil {
					return ""
				}
				line := strings.TrimSpace(string(raw))
				after, ok := strings.CutPrefix(line, "gitdir:")
				if !ok {
					return ""
				}
				gitDir = strings.TrimSpace(after)
				if !filepath.IsAbs(gitDir) {
					gitDir = filepath.Join(dir, gitDir)
				}
			}
			headRaw, hErr := os.ReadFile(filepath.Join(gitDir, "HEAD"))
			if hErr != nil {
				return ""
			}
			head := strings.TrimSpace(string(headRaw))
			if ref, ok := strings.CutPrefix(head, "ref:"); ok {
				ref = strings.TrimSpace(ref)
				if branch, bOk := strings.CutPrefix(ref, "refs/heads/"); bOk {
					return branch
				}
				return filepath.Base(ref)
			}
			if len(head) >= 7 {
				return head[:7]
			}
			return head
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}
