package acp

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
)

func TestParseConfigModelsExtractsGroupedJunieCatalog(t *testing.T) {
	raw := `[
		{
			"id": "model",
			"category": "model",
			"currentValue": "mix.hard",
			"options": [
				{
					"group": "default",
					"name": "Default",
					"options": [
						{
							"value": "mix.normal",
							"name": "Normal",
							"description": "Everyday tasks",
							"_meta": {"jetbrains": {"air": {"modelDisplayName": "GPT-6.1 Terra", "reasoningEfforts": {"values": ["low", "medium", "high"], "recommended": "low"}}}}
						},
						{
							"value": "mix.hard",
							"name": "Hard",
							"description": "Complex tasks",
							"_meta": {"jetbrains": {"air": {"modelDisplayName": "Claude Opus 5.5", "reasoningEfforts": {"values": ["medium", "high", "max"], "recommended": "medium"}}}}
						}
					]
				}
			]
		},
		{
			"id": "effort",
			"category": "thought_level",
			"currentValue": "high",
			"options": [{"value": "low"}, {"value": "medium"}, {"value": "high"}, {"value": "max"}]
		}
	]`
	var opts []ConfigOption
	if err := json.Unmarshal([]byte(raw), &opts); err != nil {
		t.Fatal(err)
	}
	models, curModel, efforts, curEffort, ok := ParseConfigModels(opts)
	if !ok || curModel != "mix.hard" || curEffort != "high" || len(models) != 2 || len(efforts) != 4 {
		t.Fatalf("unexpected parsed config options: ok=%v model=%q effort=%q models=%+v efforts=%v", ok, curModel, curEffort, models, efforts)
	}
	if !strings.Contains(models[1].Name, "Claude Opus 5.5") || len(models[1].Efforts) != 3 {
		t.Fatalf("expected display name and efforts on model[1], got %+v", models[1])
	}
}

func TestApplyToolUpdatePreservesLegacyFieldsAndBuildsStructuredDiff(t *testing.T) {
	var entries []executor.Entry
	tracked := map[string]*TrackedTool{}
	start := time.Unix(1700000000, 0)

	idx, _ := ApplyToolUpdate("/Users/op/repo", &entries, tracked, ToolUpdate{
		ToolCallID: "call-1",
		Kind:       "edit",
		Title:      "Edit file",
		Status:     "in_progress",
		RawInput:   json.RawMessage(`{"file_path":"/Users/op/repo/internal/foo.go","old_string":"a\nb","new_string":"a\nc\nd"}`),
	}, start)
	if idx != 0 || entries[0].Text != "edit in_progress" {
		t.Fatalf("unexpected initial entry: %+v", entries[0])
	}
	if entries[0].Tool == nil || entries[0].Tool.Target != "internal/foo.go" || entries[0].Tool.Additions != 3 || entries[0].Tool.Deletions != 2 {
		t.Fatalf("unexpected tool detail: %+v", entries[0].Tool)
	}

	published := entries[0]
	idx, out := ApplyToolUpdate("/Users/op/repo", &entries, tracked, ToolUpdate{
		ToolCallID: "call-1",
		Status:     "failed",
		RawOutput:  json.RawMessage(`{"stderr":"TOKEN=sk-1234567890abcdef\nsyntax error on line 12"}`),
	}, start.Add(350*time.Millisecond))
	if published.Tool.Status != "in_progress" {
		t.Fatal("live tool update mutated a previously published frame")
	}
	if idx != 0 || entries[0].Text != "edit failed" || len(entries[0].ToolSteps) != 2 {
		t.Fatalf("unexpected updated entry: %+v", entries[0])
	}
	if entries[0].Tool.DurationMs != 350 || strings.Contains(entries[0].Tool.ErrorTail, "sk-1234567890abcdef") || !strings.Contains(entries[0].Tool.ErrorTail, "syntax error on line 12") {
		t.Fatalf("unexpected failure metadata: %+v", entries[0].Tool)
	}
	if !entries[0].Tool.HasFullOutput || strings.Contains(out, "sk-1234567890abcdef") {
		t.Fatalf("expected redacted full output, got %q", out)
	}
}

func TestIsMutatingPermission(t *testing.T) {
	if !IsMutatingPermission("edit", "Edit file") || !IsMutatingPermission("execute", "Run tests") {
		t.Fatal("expected edit and execute to be mutating")
	}
	if IsMutatingPermission("read", "Read file") || IsMutatingPermission("search", "Search code") {
		t.Fatal("expected read and search to be non-mutating")
	}
}

func TestGenericToolInspectionMergesPartialUpdatesWithoutPersistingInput(t *testing.T) {
	var rows []executor.Entry
	calls := map[string]*TrackedTool{}
	now := time.Now()
	_, _ = ApplyToolUpdate("", &rows, calls, ToolUpdate{ToolCallID: "m", Kind: "tool", Title: "mcp__docs__list", Status: "in_progress", RawInput: json.RawMessage(`{"query":"needle","password":"sensitive1"}`)}, now)
	_, out := ApplyToolUpdate("", &rows, calls, ToolUpdate{ToolCallID: "m", Status: "completed", RawOutput: json.RawMessage(`{"rows":["result123"],"nested":{"apiKey":"sensitive2"}}`)}, now.Add(time.Second))
	raw, _ := json.Marshal(rows)
	if len(rows) != 1 || !rows[0].Tool.HasFullOutput || !strings.Contains(out, "needle") || !strings.Contains(out, "result123") || strings.Contains(out, "sensitive") {
		t.Fatal("unsafe or incomplete detail")
	}
	if strings.Contains(string(raw), "needle") || strings.Contains(string(raw), "result123") {
		t.Fatal("raw payload in history")
	}
}

func TestToolUpdateWithoutKindKeepsCommandAndDiff(t *testing.T) {
	var rows []executor.Entry
	calls := map[string]*TrackedTool{}
	now := time.Now()
	ApplyToolUpdate("", &rows, calls, ToolUpdate{ToolCallID: "run", Kind: "execute", RawInput: json.RawMessage(`{"cmd":"echo ok"}`)}, now)
	_, out := ApplyToolUpdate("", &rows, calls, ToolUpdate{ToolCallID: "run", Status: "completed", RawOutput: json.RawMessage(`"ok"`)}, now)
	if rows[0].Tool.Target != "echo ok" || out != "ok" {
		t.Fatal("missing command detail")
	}
	ApplyToolUpdate("", &rows, calls, ToolUpdate{ToolCallID: "d", Content: []json.RawMessage{json.RawMessage(`{"type":"diff","path":"example","oldText":"a","newText":"b"}`)}}, now)
	if rows[1].Tool.Diff == "" {
		t.Fatal("lost explicit diff when kind was omitted")
	}
}
