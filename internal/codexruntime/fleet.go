package codexruntime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
)

// The panel can pull a call only through the runtime owning this native thread.
// Neither the model nor a child shell supplies the fleet, lead or board path.
type FleetCall struct {
	Token, Tool string
	Arguments   json.RawMessage
}
type FleetReply struct {
	Token, Text string
	OK          bool
}

func toolsFor(role executor.Role, reviewer bool) []any {
	tool := func(name, description string, fields ...string) any {
		props := map[string]any{}
		for _, key := range fields {
			props[key] = map[string]any{"type": "string"}
		}
		if name == "fleet_create_card" {
			props["executor"] = map[string]any{"type": "string", "enum": []string{"claude", "codex", "junie", "antigravity"}}
		}
		return map[string]any{"type": "function", "name": name, "description": description, "inputSchema": map[string]any{"type": "object", "properties": props, "additionalProperties": false, "required": append([]string{}, fields...)}}
	}
	switch role {
	case executor.Helper:
		tools := []any{tool("team_context", "Read the latest task, shared log and linked artifact paths from your assigned card.")}
		if !reviewer {
			return tools
		}
		tools = append(tools, map[string]any{
			"type": "function", "name": "review_read_diff",
			"description": "Read the lead worker's diff, including changes absent from the isolated review checkout. Optionally restrict it to a relative path.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}, "additionalProperties": false},
		})
		return append(tools, map[string]any{
			"type":        "function",
			"name":        "review_submit_findings",
			"description": "Submit structured cross-model code review findings into the card's Review tab.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"verdict": map[string]any{"type": "string", "enum": []string{"approve", "changes_requested", "comment"}},
					"summary": map[string]any{"type": "string"},
					"comments": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"file":     map[string]any{"type": "string"},
								"line":     map[string]any{"type": "integer"},
								"end_line": map[string]any{"type": "integer"},
								"body":     map[string]any{"type": "string"},
							},
							"required":             []string{"file", "line", "body"},
							"additionalProperties": false,
						},
					},
				},
				"required":             []string{"verdict", "summary"},
				"additionalProperties": false,
			},
		})
	case executor.Worker:
		return []any{
			tool("team_delegate", "Start one isolated helper for this card. Use only executors allowed by the operator. Returns a job ID. Use team_result to collect it.", "provider", "task"),
			tool("team_result", "Read your own helper's status, result and Git worktree. Call again if it is still working.", "id"),
		}
	case executor.Orchestrator:
	default:
		return nil
	}
	return []any{
		tool("fleet_status", "List this fleet's cards, owners and stages."),
		tool("fleet_create_card", "Create one new card on this board. Use a repository relative to the home directory.", "title", "zone", "repo", "description", "executor"),
		tool("fleet_dispatch", "Start the assigned executor of one unclaimed new card by its board ID.", "id"),
	}
}

func FleetTools() []any { return toolsFor(executor.Orchestrator, false) }
func toolRole(name string) executor.Role {
	switch name {
	case "fleet_status", "fleet_create_card", "fleet_dispatch":
		return executor.Orchestrator
	case "team_delegate", "team_result":
		return executor.Worker
	case "team_context", "review_read_diff", "review_submit_findings":
		return executor.Helper
	}
	return ""
}

func fleetRequest(m nativeMessage) (FleetCall, bool) {
	var call FleetCall
	if m.Method != "item/tool/call" || json.Unmarshal(m.Params, &call) != nil {
		return call, false
	}
	call.Token = m.Token
	return call, toolRole(call.Tool) != ""
}

func claimFleet(c *nativeControl, s *runtimeState) (FleetCall, error) {
	r := s.snapshot()
	if r.ThreadID == "" || r.Role == "" {
		return FleetCall{}, executor.ErrUnsupported
	}
	for _, m := range c.pending() {
		call, ok := fleetRequest(m)
		if !ok || toolRole(call.Tool) != r.Role {
			continue
		}
		var p struct{ ThreadID, CallID string }
		if json.Unmarshal(m.Params, &p) != nil || p.ThreadID != r.ThreadID || p.CallID == "" {
			return FleetCall{}, ErrInvalidFrame
		}
		id := fmt.Sprintf("fleet-%x", sha256.Sum256([]byte(p.CallID)))
		// Save the claim before returning arguments, including across panel restarts.
		if _, ok := r.Operations[id]; ok {
			continue
		}
		err := s.update(func(record *Record) error {
			if _, ok := record.Operations[id]; ok {
				return errAlreadyJournaled
			}
			if record.Operations == nil {
				record.Operations = map[string]Operation{}
			}
			if len(record.Operations) >= maxOperations && !prune(record.Operations, time.Now()) {
				return executor.ErrUnavailable
			}
			record.Operations[id] = Operation{Kind: "fleet", Phase: "claimed", UpdatedAt: time.Now().UTC()}
			return nil
		})
		if errors.Is(err, errAlreadyJournaled) {
			continue
		}
		if err != nil {
			return FleetCall{}, err
		}
		return call, nil
	}
	return FleetCall{}, nil
}

func replyFleet(ctx context.Context, c *nativeControl, reply FleetReply) error {
	for _, m := range c.pending() {
		if _, ok := fleetRequest(m); ok && m.Token == reply.Token {
			return c.respond(ctx, m.Token, map[string]any{"success": reply.OK, "contentItems": []any{map[string]string{"type": "inputText", "text": reply.Text}}})
		}
	}
	return executor.ErrConflict
}
