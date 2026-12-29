package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/kroticw/fleetdeck/internal/daemon"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
	"github.com/kroticw/fleetdeck/internal/team"
)

func TestClaudeConversationBinding(t *testing.T) {
	root := t.TempDir()
	const uuid = "01a1a6d4-90a4-70f3-9130-a59ec873d0ba"
	project := filepath.Join(root, "project")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	lines := `{"uuid":"1","type":"user","message":{"content":"fleetdeck: ordinary message"}}
{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"private"},{"type":"text","text":"ok"}]}}
{"type":"user","message":{"content":[{"type":"tool_result","content":"secret"}]}}
{"type":"user","isMeta":true,"message":{"content":"hidden"}}
`
	if err := os.WriteFile(filepath.Join(project, uuid+".jsonl"), []byte(lines), 0600); err != nil {
		t.Fatal(err)
	}
	history := claudeHistory(root, func(context.Context) ([]daemon.Session, error) {
		return []daemon.Session{{Short: "abcdef12", SessionID: uuid}}, nil
	})
	if _, err := history(t.Context(), "abcdef"); err == nil {
		t.Fatal("accepted prefix")
	}
	rows, err := history(t.Context(), "abcdef12")
	if err != nil || len(rows) != 2 || rows[0].Role != "user" || rows[1].Text != "ok" {
		t.Fatal(rows, err)
	}
}

func TestChatAssignment(t *testing.T) {
	for _, lang := range []string{"en", "ru"} {
		for _, task := range []func(string, string) string{orchestrator.Task, orchestrator.CodexTask} {
			text := task(lang, "/example/cards/task.md")
			rows := []executor.Entry{{Role: "user", Text: text}, {Role: "user", Text: text}, {Role: "user", Text: "fleetdeck: hi"}}
			prepareConversation(rows)
			if rows[0].Role != "assignment" || rows[0].Text != text || rows[1].Role != "user" || rows[2].Role != "user" || rows[1].ID == rows[2].ID {
				t.Fatal(rows)
			}
		}
	}
}

func TestAssignmentWithTeamBrief(t *testing.T) {
	opts := runOpts{teams: &team.Manager{}, teamExe: "/tmp/test's app/fleetdeck", teamPort: 18213}
	for _, lang := range []string{"ru", "en"} {
		for _, id := range []string{"abc123", "codex:fake", "junie:fake", "antigravity:fake"} {
			task := orchestrator.CodexTask
			if id == "abc123" {
				task = orchestrator.Task
			}
			base := task(lang, "/mock space/cards/task.md")
			full := base + opts.teamBrief("example's fleet", "task", id)
			if !isAssignment(full) {
				t.Error(lang, id, "lost assignment")
			}
			for _, ordinary := range []string{full + " more", base + " For operator-enabled helpers only, arbitrary text", "fleetdeck: hello"} {
				if isAssignment(ordinary) {
					t.Error(lang, id, "ordinary message hidden")
				}
			}
		}
	}
}

func TestClaudeUnchangedJournalReusesParsedRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.jsonl")
	if err := os.WriteFile(path, []byte("start"), 0600); err != nil {
		t.Fatal(err)
	}
	reads := 0
	cache := journalCache{read: func(context.Context, string) ([]executor.Entry, error) {
		reads++
		return []executor.Entry{{Role: "user"}}, nil
	}}
	for i := 0; i < 3; i++ {
		if i == 2 {
			if err := os.WriteFile(path, []byte("new data"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		rows, err := cache.history(t.Context(), path)
		if err != nil || rows[0].Role != "user" {
			t.Fatal(rows, err)
		}
		rows[0].Role = "assignment"
	}
	if reads != 2 {
		t.Fatal(reads)
	}
}

func TestMemoryReferenceIsHiddenOnlyInAssistantMetadata(t *testing.T) {
	const meta = "<oai-mem-citation>\n<citation_entries>\nfile.md:1|note=[context]\n</citation_entries>\n</oai-mem-citation>"
	rows := []executor.Entry{{Role: "user", Text: meta}, {Role: "assistant", Text: "answer\n\n" + meta}, {Role: "assistant", Text: "literal <oai-mem-citation> tag"}}
	prepareConversation(rows)
	if rows[0].Text != meta || rows[1].Text != "answer" || rows[2].Text != "literal <oai-mem-citation> tag" {
		t.Fatal("citation visibility")
	}
}
