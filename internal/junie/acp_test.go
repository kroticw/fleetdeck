package junie

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
)

func TestJunieACPChatModelsToolsPermissionsAndOrchestratorRole(t *testing.T) {
	dir := t.TempDir()
	cli := filepath.Join(dir, "junie")
	script := `#!/usr/bin/env python3
import sys, json

if "list-models" in sys.argv:
    print(json.dumps({"models": [{"id": "mix.normal", "displayName": "Normal", "efforts": ["low", "medium", "high"]}]}))
    sys.exit(0)

def emit(**fields):
    print(json.dumps(dict(jsonrpc="2.0", **fields)), flush=True)

def update(**data):
    emit(method="session/update", params=dict(sessionId="session-junie-1", update=data))

for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    i = req.get("id")
    p = req.get("params", {})
    if m == "initialize":
        emit(id=i, result=dict(protocolVersion=1, agentCapabilities=dict(promptCapabilities=dict(image=True))))
    elif m in ("session/new", "session/load"):
        emit(id=i, result=dict(
            sessionId="session-junie-1",
            configOptions=[
                dict(id="model", category="model", currentValue="mix.normal", options=[
                    dict(value="mix.normal", name="Normal"),
                    dict(value="mix.hard", name="Hard"),
                ]),
                dict(id="effort", category="thought_level", currentValue="low", options=[
                    dict(value="low"), dict(value="high")
                ]),
            ],
        ))
    elif m == "session/set_config_option":
        emit(id=i, result={})
    elif m == "session/prompt":
        txt = p["prompt"][0]["text"]
        if txt == "need-perm":
            emit(id="p1", method="session/request_permission", params=dict(
                sessionId="session-junie-1",
                toolCall=dict(title="Edit app.go", kind="edit", rawInput=dict(file_path="` + dir + `/app.go")),
                options=[dict(kind="allow_once", optionId="opt-allow", name="Allow"), dict(kind="reject_once", optionId="opt-deny", name="Deny")],
            ))
            resp = json.loads(sys.stdin.readline())
            assert resp["result"]["outcome"]["optionId"] == "opt-allow"
        update(sessionUpdate="tool_call", toolCallId="tc1", kind="edit", title="Edit app.go", status="in_progress", rawInput=dict(file_path="` + dir + `/app.go", old_string="x", new_string="y"))
        update(sessionUpdate="tool_call_update", toolCallId="tc1", status="completed")
        update(sessionUpdate="agent_message_chunk", content=dict(type="text", text="Junie done"))
        emit(id=i, result=dict(stopReason="end_turn"))
`
	if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	mgr := New(ctx, dir, cli)
	mgr.ChatMode = func() bool { return true }
	a := mgr.Adapter()

	sess, err := a.Start(ctx, executor.StartRequest{Role: executor.Orchestrator, CWD: dir, Name: "junie-lead"})
	if err != nil {
		t.Fatalf("start Junie ACP orchestrator failed: %v", err)
	}
	defer func() { _ = a.Stop(ctx, sess.Key) }()

	if err := a.Chat(ctx, sess.Key, executor.ChatAction{Model: "mix.hard"}); err != nil {
		t.Fatalf("switch model failed: %v", err)
	}
	if err := a.Chat(ctx, sess.Key, executor.ChatAction{Effort: "high"}); err != nil {
		t.Fatalf("switch effort failed: %v", err)
	}

	if err := a.Chat(ctx, sess.Key, executor.ChatAction{Text: "need-perm"}); err != nil {
		t.Fatalf("chat prompt failed: %v", err)
	}

	deadline := time.Now().Add(4 * time.Second)
	var reqs []executor.PendingRequest
	for time.Now().Before(deadline) {
		reqs, _ = a.Requests(ctx, sess.Key)
		if len(reqs) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(reqs) != 1 || reqs[0].Kind != "fileChange" {
		t.Fatalf("expected pending permission request, got %+v", reqs)
	}
	if err := a.Respond(ctx, sess.Key, executor.Answer{Token: reqs[0].Token, Decision: "accept"}); err != nil {
		t.Fatalf("respond failed: %v", err)
	}

	for time.Now().Before(deadline) {
		p, err := a.HistoryPage(ctx, sess.Key, "")
		if err == nil && p.Controls != nil && !p.Controls.Working {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	page, err := a.HistoryPage(ctx, sess.Key, "")
	if err != nil || page.Controls.Model != "mix.hard" || page.Controls.Effort != "high" {
		t.Fatalf("unexpected history page: %+v err=%v", page.Controls, err)
	}
	var hasTool, hasReply bool
	for _, e := range page.Entries {
		if e.Role == "tool" && e.Tool != nil && e.Tool.Target == "app.go" && e.Tool.Additions == 1 {
			hasTool = true
		}
		if e.Role == "assistant" && strings.Contains(e.Text, "Junie done") {
			hasReply = true
		}
	}
	if !hasTool || !hasReply {
		t.Fatalf("missing tool or reply in Junie ACP entries: %+v", page.Entries)
	}
}
