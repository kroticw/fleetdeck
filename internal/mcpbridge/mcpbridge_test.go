package mcpbridge

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/kroticw/fleetdeck/internal/executor"
)

func TestRoleScopedMCPStdioAndRevocation(t *testing.T) {
	hub, err := Listen(t.TempDir(), "/usr/local/bin/fleetdeck", func(_ context.Context, g Grant, tool string, args json.RawMessage) (any, error) {
		return map[string]any{
			"fleet": g.Fleet,
			"role":  g.Role,
			"card":  g.CardID,
			"tool":  tool,
			"args":  json.RawMessage(args),
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hub.Close() }()

	// Verify Binding never puts grant token into CLI arguments.
	orchBind, _, err := hub.Issue(Grant{
		Fleet:      "alpha",
		BoardDir:   "/boards/alpha",
		SessionKey: "junie:orch-1",
		Role:       executor.Orchestrator,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range orchBind.ACPServer().Args {
		if strings.Contains(arg, orchBind.GrantToken) {
			t.Fatalf("grant token leaked in ACP CLI args: %v", orchBind.ACPServer().Args)
		}
	}
	claudeJSON, err := orchBind.ClaudeConfigJSON()
	if err != nil || !strings.Contains(claudeJSON, EnvGrant) {
		t.Fatalf("unexpected claude mcp config: %s err=%v", claudeJSON, err)
	}

	runClient := func(b Binding) (send func(id int, method string, params any) map[string]any, closeFn func()) {
		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		done := make(chan error, 1)
		go func() {
			done <- ServeStdio(t.Context(), b.SocketPath, b.GrantToken, inR, outW)
			_ = outW.Close()
		}()
		sc := bufio.NewScanner(outR)
		sc.Buffer(nil, 1<<20)
		return func(id int, method string, params any) map[string]any {
				t.Helper()
				frame := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
				if params != nil {
					frame["params"] = params
				}
				raw, _ := json.Marshal(frame)
				if _, wErr := inW.Write(append(raw, '\n')); wErr != nil {
					t.Fatal(wErr)
				}
				if !sc.Scan() {
					t.Fatalf("no response for %s: %v", method, sc.Err())
				}
				var reply map[string]any
				if uErr := json.Unmarshal(sc.Bytes(), &reply); uErr != nil {
					t.Fatal(uErr)
				}
				return reply
			}, func() {
				_ = inW.Close()
				<-done
			}
	}

	// 1. Orchestrator tools check.
	orchCall, orchClose := runClient(orchBind)
	defer orchClose()
	initResp := orchCall(1, "initialize", map[string]any{"protocolVersion": "2024-11-05"})
	if initResp["result"] == nil {
		t.Fatalf("initialize failed: %v", initResp)
	}
	listResp := orchCall(2, "tools/list", nil)
	toolsRaw, _ := json.Marshal(listResp["result"])
	if !strings.Contains(string(toolsRaw), "fleet_dispatch") || strings.Contains(string(toolsRaw), "team_spawn") {
		t.Fatalf("orchestrator tools mismatch: %s", toolsRaw)
	}

	// 2. Implementer vs Reviewer helper isolation check.
	implBind, _, err := hub.Issue(Grant{
		Fleet:      "alpha",
		BoardDir:   "/boards/alpha",
		CardID:     "T-010",
		JobID:      "job-1",
		Handle:     "impl-1",
		SessionKey: "claude:helper-1",
		Role:       executor.Helper,
		AgentRole:  "implementer",
	})
	if err != nil {
		t.Fatal(err)
	}
	implCall, implClose := runClient(implBind)
	defer implClose()

	implTools := implCall(1, "tools/list", nil)
	var parsedTools struct {
		Tools []ToolDef `json:"tools"`
	}
	bRaw, _ := json.Marshal(implTools["result"])
	_ = json.Unmarshal(bRaw, &parsedTools)
	names := make([]string, 0, len(parsedTools.Tools))
	for _, td := range parsedTools.Tools {
		names = append(names, td.Name)
	}
	if !slices.Contains(names, "peer_context") || slices.Contains(names, "review_submit_findings") || slices.Contains(names, "team_spawn") {
		t.Fatalf("implementer helper got wrong tools: %v", names)
	}

	// Privilege escalation attempt: implementer calling team_spawn or review_submit_findings must fail with isError=true.
	esc := implCall(2, "tools/call", map[string]any{"name": "team_spawn", "arguments": map[string]any{"provider": "codex", "task": "hack"}})
	escRes, _ := esc["result"].(map[string]any)
	if escRes["isError"] != true {
		t.Fatalf("expected forbidden error on privilege escalation, got %v", esc)
	}
	escRev := implCall(3, "tools/call", map[string]any{"name": "review_submit_findings", "arguments": map[string]any{"verdict": "approve", "summary": "lgtm"}})
	if escRev["result"].(map[string]any)["isError"] != true {
		t.Fatalf("implementer was allowed to submit review findings: %v", escRev)
	}

	// Authorized call works.
	okCall := implCall(4, "tools/call", map[string]any{"name": "peer_context", "arguments": map[string]any{}})
	okRes := okCall["result"].(map[string]any)
	if okRes["isError"] == true {
		t.Fatalf("peer_context failed: %v", okCall)
	}

	// 3. Reviewer helper gets review_read_diff and review_submit_findings.
	revBind, _, err := hub.Issue(Grant{
		Fleet:      "alpha",
		BoardDir:   "/boards/alpha",
		CardID:     "T-010",
		JobID:      "job-2",
		Handle:     "rev-1",
		SessionKey: "antigravity:rev-1",
		Role:       executor.Helper,
		AgentRole:  "reviewer",
	})
	if err != nil {
		t.Fatal(err)
	}
	revCall, revClose := runClient(revBind)
	defer revClose()
	revRes := revCall(1, "tools/call", map[string]any{"name": "review_submit_findings", "arguments": map[string]any{"verdict": "approve", "summary": "clean"}})
	if revRes["result"].(map[string]any)["isError"] == true {
		t.Fatalf("reviewer could not submit findings: %v", revRes)
	}

	// 4. Revocation immediately blocks further calls.
	hub.RevokeSession("antigravity:rev-1")
	afterRevoke := revCall(2, "tools/call", map[string]any{"name": "peer_context", "arguments": map[string]any{}})
	if afterRevoke["result"].(map[string]any)["isError"] != true {
		t.Fatalf("revoked grant still succeeded: %v", afterRevoke)
	}
}
