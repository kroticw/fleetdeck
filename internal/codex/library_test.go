package codex

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalLibraryReadsDesktopWithoutASocket(t *testing.T) {
	home := t.TempDir()
	const id = "01a1a6d4-90a4-70f3-9130-a59ec873d0ba"
	dir := filepath.Join(home, "sessions", "2026", "12", "13")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, text string) {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, "session_index.jsonl"), fmt.Sprintf(`{"id":"%s","thread_name":"Old"}
{"id":"%s","thread_name":"Desktop task"}
`, id, id))
	path := filepath.Join(dir, "rollout-date-"+id+".jsonl")
	meta := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"%s","cwd":"/repo","source":"vscode"}}`+"\n", id)
	message := func(role, text string) string {
		return fmt.Sprintf(`{"type":"response_item","payload":{"type":"message","role":"%s","content":[{"type":"input_text","text":"%s"}]}}`+"\n", role, text)
	}
	body := meta + message("developer", "private") + message("user", "# AGENTS.md instructions") + message("user", "first")
	for i := range 26 {
		body += message("assistant", fmt.Sprint(i))
	}
	write(path, body)
	child := strings.ReplaceAll(meta, id, id[:35]+"b")
	write(filepath.Join(dir, "rollout-date-"+id[:35]+"b.jsonl"), strings.Replace(child, `"vscode"`, `{"subagent":{}}`, 1))
	rows, err := LocalThreads(t.Context(), home)
	if err != nil || len(rows) != 1 || rows[0].ID != id || rows[0].Name != "Desktop task" || rows[0].Preview != "first" || rows[0].CWD != "/repo" {
		t.Fatal(rows, err)
	}
	page, err := LocalHistory(t.Context(), home, id, "")
	if err != nil || len(page.Entries) != 25 || page.Next == "" || page.Entries[24].Text != "25" {
		t.Fatal(page, err)
	}
	earlier, err := LocalHistory(t.Context(), home, id, page.Next)
	if err != nil || len(earlier.Entries) != 2 || earlier.Entries[0].Text != "first" || earlier.Next != "" {
		t.Fatal(earlier, err)
	}
	for _, bad := range []string{"-1", "bad", "900000000000"} {
		if _, err := LocalHistory(t.Context(), home, id, bad); err == nil {
			t.Fatal("invalid cursor", bad)
		}
	}
	write(path, child)
	if _, err := LocalHistory(t.Context(), home, id, ""); err == nil {
		t.Fatal("thread identity changed")
	}
}
