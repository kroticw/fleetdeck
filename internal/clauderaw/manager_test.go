package clauderaw

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
)

func TestStreamJSONLifecycleToolsPermissionsAndModels(t *testing.T) {
	dir := t.TempDir()
	fakeClaude := filepath.Join(dir, "claude")
	script := `#!/usr/bin/env python3
import sys, json

def emit(obj):
    print(json.dumps(obj), flush=True)

for line in sys.stdin:
    req = json.loads(line)
    t = req.get("type")
    if t == "control_request":
        rid = req["request_id"]
        sub = req["request"]["subtype"]
        if sub == "initialize":
            emit({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": {
                "commands": [{"name": "compact", "description": "Compact context", "argumentHint": "[instructions]"}],
                "models": [
                    {"value": "default", "displayName": "Default (Opus)", "supportedEffortLevels": ["low", "medium", "high"]},
                    {"value": "sonnet", "displayName": "Sonnet", "supportedEffortLevels": ["low", "medium", "high"]}
                ]
            }}})
        elif sub == "set_model":
            emit({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": {}}})
        elif sub == "interrupt":
            emit({"type": "result", "subtype": "error_during_execution", "is_error": False, "total_cost_usd": 0.01})
    elif t == "user":
        blocks = req["message"]["content"]
        txt = blocks[0].get("text", "")
        if txt == "edit-with-perm":
            emit({"type": "control_request", "request_id": "perm-1", "request": {
                "subtype": "can_use_tool",
                "tool_name": "Edit",
                "decision_reason": "Needs permission to edit main.go",
                "input": {"file_path": "` + dir + `/main.go", "old_string": "old()", "new_string": "new()"}
            }})
        else:
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "delta": {"type": "text_delta", "text": "Hello "}}})
            emit({"type": "assistant", "uuid": "a-1", "message": {"content": [{"type": "text", "text": "Hello world"}]}})
            emit({"type": "result", "subtype": "success", "is_error": False, "total_cost_usd": 0.02})
    elif t == "control_response":
        resp = req["response"]
        if resp["request_id"] == "perm-1":
            beh = resp["response"]["behavior"]
            if beh == "allow":
                emit({"type": "assistant", "uuid": "a-tool", "message": {"content": [
                    {"type": "tool_use", "id": "tu-1", "name": "Edit", "input": {"file_path": "` + dir + `/main.go", "old_string": "old()", "new_string": "new()"}}
                ]}})
                emit({"type": "user", "message": {"content": [
                    {"type": "tool_result", "tool_use_id": "tu-1", "is_error": False, "content": "Updated main.go"}
                ]}})
                emit({"type": "assistant", "uuid": "a-2", "message": {"content": [{"type": "text", "text": "Done editing"}]}})
                emit({"type": "result", "subtype": "success", "is_error": False, "total_cost_usd": 0.05})
            else:
                emit({"type": "result", "subtype": "error", "is_error": True, "result": "Permission denied", "total_cost_usd": 0.01})
`
	if err := os.WriteFile(fakeClaude, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	mgr := New(ctx, func() []string { return []string{fakeClaude} })
	key := executor.Key("a1b2c3d4")
	sess, err := mgr.Start(ctx, LaunchOptions{
		Key:       key,
		SessionID: "11111111-2222-4333-8444-555555555555",
		CWD:       dir,
		Role:      executor.Worker,
		Name:      "test-worker",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mgr.Stop(ctx, key) }()

	if sess.Lifecycle != "live" || !sess.Capabilities.Chat || !sess.Capabilities.Steer {
		t.Fatalf("unexpected initial session: %+v", sess)
	}

	if err := mgr.Chat(ctx, key, executor.ChatAction{Model: "sonnet"}); err != nil {
		t.Fatalf("model switch failed: %v", err)
	}

	if err := mgr.Chat(ctx, key, executor.ChatAction{Text: "edit-with-perm"}); err != nil {
		t.Fatalf("send failed: %v", err)
	}

	var reqs []executor.PendingRequest
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		reqs, _ = mgr.Requests(key)
		if len(reqs) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(reqs) != 1 || reqs[0].Kind != "fileChange" || !strings.Contains(reqs[0].Command, "main.go") {
		t.Fatalf("expected pending fileChange request, got %+v", reqs)
	}

	if err := mgr.Respond(key, executor.Answer{Token: reqs[0].Token, Decision: "accept"}); err != nil {
		t.Fatalf("respond failed: %v", err)
	}

	for time.Now().Before(deadline) {
		page, ok := mgr.Page(key, nil)
		if ok && page.Controls != nil && !page.Controls.Working {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	page, ok := mgr.Page(key, nil)
	if !ok || page.Controls.Model != "sonnet" {
		t.Fatalf("unexpected page controls: %+v", page.Controls)
	}
	var foundTool, foundDone bool
	for _, e := range page.Entries {
		if e.Role == "tool" && e.Tool != nil && e.Tool.Target == "main.go" && e.Tool.Additions == 1 && e.Tool.Deletions == 1 {
			foundTool = true
			if out, has := mgr.ToolOutput(key, e.ID); !has || !strings.Contains(out, "Updated main.go") {
				t.Fatalf("missing tool output for %s: %q", e.ID, out)
			}
		}
		if e.Role == "assistant" && e.Text == "Done editing" {
			foundDone = true
		}
	}
	if !foundTool || !foundDone {
		t.Fatalf("expected structured tool diff and final assistant message, got %+v", page.Entries)
	}
}

func TestRejectedTurnClearsBusyAndShowsOneError(t *testing.T) {
	const message = "Not logged in"
	h := &host{streamIdx: 1, working: true, controls: executor.ChatControls{Working: true}, entries: []executor.Entry{
		{ID: "user", Role: "user", Text: "message"}, {ID: "provider-error", Role: "assistant", Text: message, Streaming: true},
	}}
	if !h.handleLine([]byte(`{"type":"result","is_error":true,"result":"Not logged in"}`)) {
		t.Fatal("result was ignored")
	}
	if h.working || h.controls.Working || len(h.entries) != 2 || h.entries[1].Role != "error" || h.entries[1].Streaming || h.entries[1].ID != "provider-error" {
		t.Fatal("expected a single settled error")
	}
}
