// Package mcpbridge exposes role-scoped Fleetdeck orchestration, Card Team, and
// cross-review tools over a local MCP stdio bridge backed by an authenticated
// panel Unix domain socket.
package mcpbridge

import (
	"encoding/json"

	"github.com/kroticw/fleetdeck/internal/acp"
	"github.com/kroticw/fleetdeck/internal/executor"
)

// EnvSocket and EnvGrant pass connection credentials to `fleetdeck mcp` via
// environment variables so secret grant tokens never appear in process argv.
const (
	EnvSocket = "FLEETDECK_MCP_SOCKET"
	EnvGrant  = "FLEETDECK_MCP_GRANT"
)

// Grant binds one revocable capability token to an exact fleet, role, card, and session.
type Grant struct {
	Token      string        `json:"token"`
	Fleet      string        `json:"fleet"`
	BoardDir   string        `json:"boardDir"`
	CardID     string        `json:"cardId,omitempty"`
	JobID      string        `json:"jobId,omitempty"`
	Handle     string        `json:"handle,omitempty"`
	SessionKey string        `json:"sessionKey"`
	Role       executor.Role `json:"role"`
	AgentRole  string        `json:"agentRole,omitempty"`
}

// ToolDef is an MCP tool descriptor returned by tools/list.
type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// Binding produces engine-specific MCP configurations without leaking the
// secret grant token into command-line arguments.
type Binding struct {
	Exe        string
	SocketPath string
	GrantToken string
}

func (b Binding) ACPServer() acp.MCPServer {
	return acp.MCPServer{
		Name:    "fleetdeck",
		Command: b.Exe,
		Args:    []string{"mcp", "--socket", b.SocketPath},
		Env: []acp.EnvVar{
			{Name: EnvGrant, Value: b.GrantToken},
		},
	}
}

func (b Binding) ClaudeConfigJSON() (string, error) {
	payload := map[string]any{
		"mcpServers": map[string]any{
			"fleetdeck": map[string]any{
				"command": b.Exe,
				"args":    []string{"mcp", "--socket", b.SocketPath},
				"env": map[string]string{
					EnvGrant: b.GrantToken,
				},
			},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func (b Binding) CodexConfigMap() map[string]any {
	return map[string]any{
		"command": b.Exe,
		"args":    []string{"mcp", "--socket", b.SocketPath},
		"env": map[string]string{
			EnvGrant: b.GrantToken,
		},
	}
}

// AllowedTool checks whether a grant permits calling a given MCP tool.
func AllowedTool(g Grant, name string) bool {
	for _, t := range ToolsForGrant(g) {
		if t.Name == name {
			return true
		}
	}
	// Accept legacy aliases for backward compatibility with prompts.
	switch g.Role {
	case executor.Worker:
		return name == "team_delegate" || name == "team_result"
	case executor.Helper:
		return name == "team_context"
	}
	return false
}

// ToolsForGrant returns the exact set of MCP tools exposed to this session's role.
func ToolsForGrant(g Grant) []ToolDef {
	switch g.Role {
	case executor.Orchestrator:
		return orchestratorTools()
	case executor.Worker:
		return workerTools()
	case executor.Helper:
		return participantTools(g.AgentRole)
	default:
		return nil
	}
}

func schemaObj(props map[string]any, required ...string) map[string]any {
	if props == nil {
		props = map[string]any{}
	}
	req := make([]string, 0, len(required))
	req = append(req, required...)
	return map[string]any{
		"type":                 "object",
		"properties":           props,
		"required":             req,
		"additionalProperties": false,
	}
}

func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func enumProp(desc string, values ...string) map[string]any {
	return map[string]any{"type": "string", "description": desc, "enum": values}
}

func strArrayProp(desc string) map[string]any {
	return map[string]any{
		"type":        "array",
		"description": desc,
		"items":       map[string]any{"type": "string"},
	}
}

func orchestratorTools() []ToolDef {
	executors := []string{"claude", "codex", "junie", "antigravity"}
	return []ToolDef{
		{
			Name:        "fleet_status",
			Description: "List this fleet's board cards, stages, assigned executors, active sessions, dependency blockers, and review status.",
			InputSchema: schemaObj(nil),
		},
		{
			Name:        "fleet_read_card",
			Description: "Read a card's full metadata, Markdown body, dependency state, and active Card Team summary.",
			InputSchema: schemaObj(map[string]any{
				"id": strProp("Board card ID (for example T-042)."),
			}, "id"),
		},
		{
			Name:        "fleet_create_card",
			Description: "Create a new card on this fleet's board with an assigned executor and optional depends_on card IDs.",
			InputSchema: schemaObj(map[string]any{
				"title":       strProp("Concise card title."),
				"zone":        strProp("Target board zone."),
				"repo":        strProp("Repository path relative to home directory."),
				"description": strProp("Card specification and acceptance criteria."),
				"executor":    enumProp("Assigned worker executor.", executors...),
				"depends_on":  strArrayProp("Optional card IDs that must reach done before this card can start."),
			}, "title", "zone", "repo", "description", "executor"),
		},
		{
			Name:        "fleet_set_dependencies",
			Description: "Replace a card's depends_on list after validating that the board dependency graph remains acyclic.",
			InputSchema: schemaObj(map[string]any{
				"id":         strProp("Target card ID."),
				"depends_on": strArrayProp("Card IDs this card depends on (empty array clears dependencies)."),
			}, "id", "depends_on"),
		},
		{
			Name:        "fleet_dispatch",
			Description: "Dispatch one or more unblocked new cards to their assigned executors in parallel.",
			InputSchema: schemaObj(map[string]any{
				"id":  strProp("Single card ID to dispatch."),
				"ids": strArrayProp("Multiple card IDs to dispatch concurrently."),
			}),
		},
		{
			Name:        "fleet_message_worker",
			Description: "Send a message or mid-turn steer instruction to a card's active lead worker session.",
			InputSchema: schemaObj(map[string]any{
				"card_id": strProp("Card ID owning the active worker session."),
				"text":    strProp("Instruction or question for the worker."),
			}, "card_id", "text"),
		},
		{
			Name:        "fleet_request_review",
			Description: "Spawn an isolated read-only cross-model reviewer on a card's current diff.",
			InputSchema: schemaObj(map[string]any{
				"card_id":  strProp("Card ID to review."),
				"provider": enumProp("Executor to run the review.", executors...),
				"focus":    strProp("Optional review focus or checklist."),
			}, "card_id", "provider"),
		},
	}
}

func workerTools() []ToolDef {
	executors := []string{"claude", "codex", "junie", "antigravity"}
	roles := []string{"implementer", "tester", "reviewer", "researcher"}
	return []ToolDef{
		{
			Name:        "team_spawn",
			Description: "Spawn a specialized Card Team participant in an isolated workspace (read-only for reviewer/researcher). Subject to operator-enabled executors and parallel budget.",
			InputSchema: schemaObj(map[string]any{
				"provider": enumProp("Participant executor.", executors...),
				"role":     enumProp("Participant role (defaults to implementer).", roles...),
				"handle":   strProp("Optional short @handle (for example impl-api or rev-sec)."),
				"task":     strProp("Clear, self-contained task brief for the participant."),
			}, "provider", "task"),
		},
		{
			Name:        "team_send",
			Description: "Send a follow-up message on the Card Team Bus to @handle, @team, or @operator.",
			InputSchema: schemaObj(map[string]any{
				"to":   strProp("Recipient handle (@handle, @team, or @operator)."),
				"text": strProp("Message body."),
			}, "to", "text"),
		},
		{
			Name:        "team_status",
			Description: "Read current status, diff stats, worktree paths, and recent Team Bus messages for one or all participants on this card.",
			InputSchema: schemaObj(map[string]any{
				"id": strProp("Optional participant job ID or @handle."),
			}),
		},
		{
			Name:        "team_diff",
			Description: "Inspect git status and unified diff of a participant's isolated worktree relative to its base commit without modifying your checkout.",
			InputSchema: schemaObj(map[string]any{
				"id":   strProp("Participant job ID or @handle."),
				"path": strProp("Optional relative file path filter."),
			}, "id"),
		},
		{
			Name:        "team_integrate",
			Description: "Check for conflicts and apply or cherry-pick a participant's isolated worktree changes into your working tree without committing the card.",
			InputSchema: schemaObj(map[string]any{
				"id":       strProp("Participant job ID or @handle."),
				"strategy": enumProp("Integration mode (apply brings working-tree + committed diff as unstaged/staged changes; cherry-pick replays commits).", "apply", "cherry-pick"),
			}, "id"),
		},
		{
			Name:        "team_stop",
			Description: "Stop a running participant session on this card.",
			InputSchema: schemaObj(map[string]any{
				"id": strProp("Participant job ID or @handle."),
			}, "id"),
		},
		{
			Name:        "team_request_review",
			Description: "Spawn a read-only cross-model reviewer on your current worktree diff.",
			InputSchema: schemaObj(map[string]any{
				"provider": enumProp("Reviewer executor.", executors...),
				"focus":    strProp("Optional review focus."),
			}, "provider"),
		},
	}
}

func participantTools(agentRole string) []ToolDef {
	tools := []ToolDef{
		{
			Name:        "peer_context",
			Description: "Read the card specification, linked docs, your assigned role/task, and recent Team Bus messages addressed to you or @team.",
			InputSchema: schemaObj(nil),
		},
		{
			Name:        "peer_ask",
			Description: "Send a question on the Card Team Bus to @lead or @operator.",
			InputSchema: schemaObj(map[string]any{
				"to":       enumProp("Question recipient.", "@lead", "@operator"),
				"question": strProp("Concise question."),
			}, "to", "question"),
		},
		{
			Name:        "peer_report",
			Description: "Report structured completion or failure back to @lead on the Card Team Bus.",
			InputSchema: schemaObj(map[string]any{
				"status":  enumProp("Outcome status.", "completed", "failed"),
				"summary": strProp("Findings, changed paths, or failure reason."),
			}, "status", "summary"),
		},
	}
	if agentRole == "reviewer" {
		tools = append(tools,
			ToolDef{
				Name:        "review_read_diff",
				Description: "Read the lead worker's current git status and unified diff against the base branch.",
				InputSchema: schemaObj(map[string]any{
					"path": strProp("Optional relative file path filter."),
				}),
			},
			ToolDef{
				Name:        "review_submit_findings",
				Description: "Submit a structured cross-model review round and inline file/line comments for this card.",
				InputSchema: schemaObj(map[string]any{
					"verdict": enumProp("Review verdict.", "approve", "changes_requested", "comment"),
					"summary": strProp("High-level review summary."),
					"comments": map[string]any{
						"type":        "array",
						"description": "Inline comments attached to specific files and lines.",
						"items": schemaObj(map[string]any{
							"file":     strProp("Repository-relative file path."),
							"line":     map[string]any{"type": "integer", "description": "1-based line number."},
							"end_line": map[string]any{"type": "integer", "description": "Optional end line number."},
							"body":     strProp("Actionable review comment."),
						}, "file", "line", "body"),
					},
				}, "verdict", "summary"),
			},
		)
	}
	return tools
}
