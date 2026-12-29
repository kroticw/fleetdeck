package transcript

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kroticw/fleetdeck/internal/executor"
)

func TestLastWordsAreTheNewestThingTheSessionSaid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	writeLines(t, path,
		assistantText("2026-09-24T10:00:00Z", "an older answer"),
		userPrompt("2026-09-24T10:01:00Z", "and now?"),
		assistantText("2026-09-24T10:02:00Z", "the branch is pushed"),
	)

	words, err := LastWords(path, 4000)
	if err != nil {
		t.Fatalf("LastWords: %v", err)
	}
	if words != "the branch is pushed" {
		t.Fatalf("the newest answer is what the session left behind, got %q", words)
	}
}

// A tool call is the session working, not the session speaking, and the words
// worth keeping are behind it.
func TestLastWordsLookPastToolCallsAndTheirResults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	writeLines(t, path,
		assistantText("2026-09-24T10:00:00Z", "done, MR is open"),
		assistantToolUse("2026-09-24T10:01:00Z", "t1", "Bash"),
		toolResult("2026-09-24T10:02:00Z", "t1"),
	)

	words, err := LastWords(path, 4000)
	if err != nil {
		t.Fatalf("LastWords: %v", err)
	}
	if words != "done, MR is open" {
		t.Fatalf("a call and its result are not words, got %q", words)
	}
}

// The archive holds one row per session, so the words have to fit one. Cut on a
// rune boundary: the sessions here answer in Russian as often as in English.
func TestLastWordsAreCutToTheLimitOnARuneBoundary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	writeLines(t, path, assistantText("2026-09-24T10:00:00Z", strings.Repeat("я", 50)))

	words, err := LastWords(path, 10)
	if err != nil {
		t.Fatalf("LastWords: %v", err)
	}
	if []rune(words)[0] != 'я' || len([]rune(words)) > 11 {
		t.Fatalf("the cut must keep whole runes and stay near the limit, got %q", words)
	}
	if !strings.HasSuffix(words, "…") {
		t.Fatalf("a cut answer must say it was cut: %q", words)
	}
}

// Nothing said is not an empty digest: an archive entry with no words in it is
// the loss the archive exists to prevent, so the caller has to see this fail.
func TestLastWordsRefuseATranscriptTheSessionNeverSpokeIn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	writeLines(t, path, userPrompt("2026-09-24T10:00:00Z", "take the card"))

	if _, err := LastWords(path, 4000); !errors.Is(err, ErrNoWords) {
		t.Fatalf("a transcript with nothing said must be ErrNoWords, got %v", err)
	}
}

func TestLastWordsReportAMissingTranscript(t *testing.T) {
	_, err := LastWords(filepath.Join(t.TempDir(), "gone.jsonl"), 4000)
	if !errors.Is(err, ErrNoTranscript) {
		t.Fatalf("a transcript that is not there must be ErrNoTranscript, got %v", err)
	}
}

// Thinking is not an answer: it is the model's own working, and it is not what
// the session told the operator.
func TestLastWordsSkipThinkingWithNoTextBesideIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	writeLines(t, path,
		assistantText("2026-09-24T10:00:00Z", "the fix is in"),
		assistantThinking("2026-09-24T10:01:00Z"),
	)

	words, err := LastWords(path, 4000)
	if err != nil {
		t.Fatalf("LastWords: %v", err)
	}
	if words != "the fix is in" {
		t.Fatalf("thinking is not speech, got %q", words)
	}
}

func TestRecentAnswersExcludeToolAndUserContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	writeLines(t, path, assistantText("2026-09-24T10:00:00Z", "first"), userPrompt("2026-09-24T10:01:00Z", "unshared"), `{"type":"assistant","message":{"content":[{"type":"thinking","text":"private"}]}}`, assistantText("2026-09-24T10:02:00Z", "last"))
	answers, err := RecentAnswers(path, 2, 100)
	if err != nil || strings.Join(answers, " ") != "last first" {
		t.Fatal(answers, err)
	}
}

func TestRecoveryDialogueUsesOnlyConversationInOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.jsonl")
	writeLines(t, path,
		userPrompt("2026-01-01", "task"), assistantText("2026-01-02", "done"),
		`{"type":"user","isMeta":true,"message":{"content":"hidden"}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"hidden"}]}}`,
		`{"type":"response_item","payload":{"role":"developer","type":"message","content":[{"type":"input_text","text":"hidden"}]}}`,
		`{"type":"response_item","payload":{"role":"assistant","type":"message","content":[{"type":"output_text","text":"verified"}]}}`)
	got, err := RecentDialogue(path, 5, 200)
	if err != nil || strings.Join(got, "|") != "user · task|assistant · done|assistant · verified" {
		t.Fatal(got, err)
	}
}

func TestCodexPageKeepsSafeToolSummariesAndStableIDs(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "events")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	lines := []string{
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"go"}]}}`,
		`{"type":"response_item","payload":{"type":"custom_tool_call","name":"exec","status":"completed","call_id":"c","input":"private body"}}`,
		`{"type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"c","output":"private body"}}`,
		`{"type":"response_item","payload":{"type":"function_call","name":"apply_patch","arguments":"private body","call_id":"d"}}`,
	}
	data := strings.Join(lines, "\n") + "\n"
	if _, err = f.WriteString(data); err != nil {
		t.Fatal(err)
	}
	rows, _, err := CodexPage(t.Context(), f, int64(len(data)))
	if err != nil || len(rows) != 3 || rows[0].ID == "" || rows[1].Tool == nil || rows[1].Tool.Category != "execute" || rows[2].Tool == nil || rows[2].Tool.Category != "edit" {
		t.Fatalf("missing visible actions: %v rows=%d", err, len(rows))
	}
	raw, err := json.Marshal(rows)
	if err != nil || strings.Contains(string(raw), "private body") {
		t.Fatal("raw tool data in journal page")
	}
	n, err := f.WriteString(lines[0] + "\n")
	if err != nil {
		t.Fatal(err)
	}
	newer, _, err := CodexPage(t.Context(), f, int64(len(data)+n))
	if err != nil || len(newer) != 4 || newer[0].ID != rows[0].ID || newer[3].ID == rows[0].ID {
		t.Fatal("unstable local IDs")
	}
}

func TestOfflineInterruptedAnswer(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "journal")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	data := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"ask"}]}}
{"type":"event_msg","payload":{"type":"turn_aborted","turn_id":"t1"}}
{"type":"event_msg","payload":{"type":"turn_aborted","turn_id":"t2"}}
`
	if _, err = f.WriteString(data); err != nil {
		t.Fatal(err)
	}
	rows, _, err := CodexPageWithPartials(t.Context(), f, int64(len(data)), func(id string) (executor.Entry, bool) {
		return executor.Entry{ID: "a", Role: "assistant", Text: "partial", Delivery: "interrupted"}, id == "t1"
	})
	if err != nil || len(rows) != 2 || rows[0].Text != "ask" || rows[1].Delivery != "interrupted" {
		t.Fatal("missing local answer", err)
	}
}
