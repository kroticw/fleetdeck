package executor

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCleanTargetAndSecretRedaction(t *testing.T) {
	got := CleanTarget("/Users/op/repo", "/Users/op/repo/internal/server/api.go", true)
	if got != "internal/server/api.go" {
		t.Fatalf("expected relative path, got %q", got)
	}
	outside := CleanTarget("/Users/op/repo", "/Users/op/.ssh/id_ed25519", true)
	if outside != "id_ed25519" {
		t.Fatalf("expected outside path to strip parent dirs, got %q", outside)
	}
	cmd := CleanTarget("/Users/op/repo", "curl -H 'Authorization: Bearer customjwt999' API_KEY=topsecret https://example.com", false)
	if strings.Contains(cmd, "customjwt999") || strings.Contains(cmd, "topsecret") {
		t.Fatalf("secret leaked in command target: %q", cmd)
	}
}

func TestBuildEditDiffAndErrorTail(t *testing.T) {
	diff, add, del, trunc := BuildEditDiff("main.go", "old1\nold2", "new1\nnew2\nnew3")
	if add != 3 || del != 2 || trunc {
		t.Fatalf("unexpected diff stats: add=%d del=%d trunc=%v diff=%q", add, del, trunc, diff)
	}
	var huge strings.Builder
	for i := 0; i < 250; i++ {
		huge.WriteString("+line\n")
	}
	_, add, _, trunc = SummarizeDiff(huge.String())
	if add != 250 || !trunc {
		t.Fatalf("expected truncation at 200 lines: add=%d trunc=%v", add, trunc)
	}

	var stderr strings.Builder
	for i := 0; i < 35; i++ {
		stderr.WriteString("err line\n")
	}
	stderr.WriteString("TOKEN=ghp_secretvalue12345\nfinal failure\n")
	tail := ExtractErrorTail(stderr.String())
	if strings.Contains(tail, "ghp_secretvalue12345") || !strings.HasSuffix(tail, "final failure") {
		t.Fatalf("unexpected error tail: %q", tail)
	}
	if len(strings.Split(tail, "\n")) > MaxErrorTailLines {
		t.Fatalf("error tail exceeded line limit: %d", len(strings.Split(tail, "\n")))
	}
}

func TestRichEntryJSONCompatibility(t *testing.T) {
	e := Entry{
		ID:        "e1",
		Role:      "tool",
		Text:      "edit completed",
		ToolSteps: []string{"in_progress", "completed"},
		Tool: &ToolDetail{
			Category:   "edit",
			Name:       "Edit",
			Target:     "internal/chat.go",
			Status:     "completed",
			DurationMs: 120,
			Additions:  8,
			Deletions:  2,
		},
	}
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	var back Entry
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.Tool == nil || back.Tool.Target != "internal/chat.go" || back.Tool.Additions != 8 {
		t.Fatalf("lost tool detail on round-trip: %+v", back)
	}
}
