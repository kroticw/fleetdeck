package antigravity

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kroticw/fleetdeck/internal/executor"
)

func cleanTranscriptUserText(raw string) string {
	if _, after, ok := strings.Cut(raw, "<USER_REQUEST>"); ok {
		if inner, _, endOK := strings.Cut(after, "</USER_REQUEST>"); endOK {
			return strings.TrimSpace(inner)
		}
	}
	return raw
}

// Only the active conversation's public message rows are history. Never
// follow a path supplied by the model, or expose reasoning and tool inputs.
func (r *record) refreshTranscript() {
	s := r.Session
	if !s.Capabilities.Terminal || s.NativeID == "" {
		return
	}
	if _, _, err := executor.ParseKey("antigravity:" + s.NativeID); err != nil {
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	root, err := os.OpenRoot(filepath.Join(home, ".gemini", "antigravity-cli", "brain"))
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(filepath.Join(s.NativeID, ".system_generated", "logs", "transcript.jsonl"))
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	scan := bufio.NewScanner(f)
	scan.Buffer(nil, 16<<20)
	var rows []executor.Entry
	for scan.Scan() {
		var entry struct{ Type, Content string }
		if json.Unmarshal(scan.Bytes(), &entry) != nil || entry.Content == "" {
			continue
		}
		var role string
		text := entry.Content
		switch entry.Type {
		case "USER_INPUT":
			role = "user"
			text = cleanTranscriptUserText(text)
		case "PLANNER_RESPONSE":
			role = "assistant"
		default:
			continue
		}
		if text == "" {
			continue
		}
		rows = append(rows, executor.Entry{ID: "agy-" + strconv.Itoa(len(rows)), Text: text, Role: role})
	}
	if scan.Err() == nil && len(rows) > 0 {
		r.Entries = rows
	}
}
