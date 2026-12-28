package transcript

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/kroticw/fleetdeck/internal/executor"
)

// ErrNoWords is a transcript holding nothing the session itself said. It is
// separate from ErrNoTranscript because the two lead somewhere different: a
// missing file is a session whose history cannot be found, and this is a
// session that was started and never answered anything.
var ErrNoWords = errors.New("the transcript holds nothing the session said")

// LastWords is the newest thing the session said in its own voice, cut to max
// runes. It is what a session leaves behind when it is put out: the answer it
// finished on, which for a worker session is its hand-over.
//
// Only an assistant text block counts. A tool call is the session working and
// its result is the world answering; thinking is the model's own working and
// was never addressed to anyone. Walking back past all three is the difference
// between an archive entry carrying the session's conclusion and one carrying
// the tail of a shell command.
//
// It reads from the tail and stops at the first answer, so a transcript tens of
// megabytes long costs one chunk of it.
func LastWords(path string, limit int) (string, error) {
	answers, err := RecentAnswers(path, 1, limit)
	if err != nil {
		return "", err
	}
	return answers[0], nil
}

// RecentAnswers returns up to count assistant text messages, newest first.
// The transfer preview lets the operator select additional excerpts locally.
func RecentAnswers(path string, count, limit int) ([]string, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrNoTranscript, path)
	}
	if err != nil {
		return nil, fmt.Errorf("open transcript: %w", err)
	}
	defer func() { _ = f.Close() }()

	var answers []string
	visit := func(line []byte) bool {
		var r struct {
			Type    string `json:"type"`
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &r) != nil || r.Type != "assistant" {
			return false
		}
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(r.Message.Content, &blocks) != nil {
			return false
		}
		var parts []string
		for _, b := range blocks {
			if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
				parts = append(parts, strings.TrimSpace(b.Text))
			}
		}
		if len(parts) == 0 {
			return false
		}
		answers = append(answers, cut(strings.Join(parts, "\n"), limit))
		return len(answers) >= count
	}
	if err := reverseLines(f, visit); err != nil {
		return nil, err
	}
	if len(answers) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrNoWords, path)
	}
	return answers, nil
}

// cut trims text to max runes, never splitting one, and says so when it did.
func cut(text string, limit int) string {
	if limit <= 0 {
		return text
	}
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}

// RecentDialogue returns visible messages in reading order for a recovery
// draft. The local Claude transcript and Codex rollout use distinct envelopes.
func RecentDialogue(path string, count, limit int) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var result []string
	err = reverseLines(f, func(line []byte) bool {
		role, text := dialogueMessage(line)
		if role == "" {
			return false
		}
		result = append(result, role+" · "+cut(text, limit))
		return len(result) >= count
	})
	slices.Reverse(result)
	return result, err
}

func dialogueMessage(line []byte) (string, string) {
	type message struct {
		Type, Role string
		Content    json.RawMessage
	}
	var row struct {
		Type             string
		IsMeta           bool
		Message, Payload message
	}
	if json.Unmarshal(line, &row) != nil || row.IsMeta {
		return "", ""
	}
	msg, role := row.Message, row.Type
	if role == "response_item" && row.Payload.Type == "message" {
		msg, role = row.Payload, row.Payload.Role
	}
	if role != "assistant" && role != "user" {
		return "", ""
	}
	var text string
	if json.Unmarshal(msg.Content, &text) != nil {
		var blocks []struct{ Type, Text string }
		if json.Unmarshal(msg.Content, &blocks) != nil {
			return "", ""
		}
		for _, b := range blocks {
			if b.Type == "text" || b.Type == "input_text" || b.Type == "output_text" {
				text += "\n" + b.Text
			}
		}
	}
	text = strings.TrimSpace(text)
	if text == "" || strings.HasPrefix(text, "<environment_context>") || strings.HasPrefix(text, "# AGENTS.md") || strings.HasPrefix(text, "<system-reminder>") {
		return "", ""
	}
	return role, text
}

// CodexPreview uses only the first visible user message near the start of
// the conversation. File.ReadAt keeps it independent of the metadata decoder.
func CodexPreview(f *os.File) string {
	const limit = 512 << 10
	scan := bufio.NewScanner(io.NewSectionReader(f, 0, limit))
	scan.Buffer(nil, limit)
	for scan.Scan() {
		if !bytes.Contains(scan.Bytes(), []byte(`"response_item"`)) {
			continue
		}
		if role, text := dialogueMessage(scan.Bytes()); role == "user" {
			return cut(text, 240)
		}
	}
	return ""
}

// Journal tools are summaries only. Do not copy command input, environment,
// raw tool output or hidden model content into the conversation.
func journalTool(line []byte) *executor.ToolDetail {
	var r struct {
		Payload struct{ Type, Name, Status string }
	}
	if json.Unmarshal(line, &r) != nil || (r.Payload.Type != "function_call" && r.Payload.Type != "custom_tool_call") {
		return nil
	}
	category, name := "tool", "Tool"
	switch r.Payload.Name {
	case "exec", "exec_command", "shell_command", "shell":
		category, name = "execute", "Command"
	case "apply_patch":
		category, name = "edit", "Patch"
	case "read_file":
		category, name = "read", "Read"
	}
	status := "unknown"
	if r.Payload.Status == "completed" || r.Payload.Status == "failed" {
		status = r.Payload.Status
	}
	return &executor.ToolDetail{Category: category, Name: name, Status: status}
}

// CodexPage reads visible messages and safe action summaries before end.
// The byte cursor remains stable when Desktop appends to the conversation.
func CodexPage(ctx context.Context, f *os.File, end int64) ([]executor.Entry, int64, error) {
	return CodexPageWithPartials(ctx, f, end, nil)
}

// CodexPageWithPartials anchors saved fragments to the exact abort marker,
// keeping the ordinary byte cursor even when more turns have followed.
func CodexPageWithPartials(ctx context.Context, f *os.File, end int64, partial func(string) (executor.Entry, bool)) ([]executor.Entry, int64, error) {
	var entries []executor.Entry
	var next int64
	pos := end
	var last [1]byte
	if _, err := f.ReadAt(last[:], end-1); err != nil {
		return nil, 0, err
	}
	if last[0] != '\n' {
		pos++
	}
	err := reverseLines(io.NewSectionReader(f, 0, end), func(line []byte) bool {
		if ctx.Err() != nil {
			return true
		}
		pos -= int64(len(line) + 1)
		if partial != nil && bytes.Contains(line, []byte("turn_aborted")) {
			var event struct {
				Type    string
				Payload struct {
					Type string
					Turn string `json:"turn_id"`
				}
			}
			if json.Unmarshal(line, &event) == nil && event.Type == "event_msg" && event.Payload.Type == "turn_aborted" && event.Payload.Turn != "" {
				if entry, ok := partial(event.Payload.Turn); ok {
					if len(entries) == 25 {
						next = pos + int64(len(line)+1)
						return true
					}
					entries = append(entries, entry)
				}
				return false
			}
		}
		if !bytes.Contains(line, []byte(`"response_item"`)) {
			return false
		}
		role, text := dialogueMessage(line)
		var tool *executor.ToolDetail
		if role == "" {
			tool = journalTool(line)
			if tool == nil {
				return false
			}
			role, text = "tool", tool.Category+" "+tool.Status
		}
		if len(entries) == 25 {
			next = pos + int64(len(line)+1)
			return true
		}
		entries = append(entries, executor.Entry{ID: fmt.Sprintf("row-codex-%d", pos), Role: role, Text: cut(text, 16000), Tool: tool})
		return false
	})
	slices.Reverse(entries)
	return entries, next, errors.Join(err, ctx.Err())
}

// ClaudeConversation keeps only visible dialogue. Tool output and hidden
// reasoning can contain arbitrary file contents and never reach the chat.
func ClaudeConversation(ctx context.Context, path string) ([]executor.Entry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var entries []executor.Entry
	err = reverseLines(f, func(line []byte) bool {
		if ctx.Err() != nil {
			return true
		}
		role, text := dialogueMessage(line)
		if role != "" {
			var item struct {
				UUID              string
				IsAPIErrorMessage bool
			}
			if json.Unmarshal(line, &item) != nil {
				return false
			}
			if item.IsAPIErrorMessage {
				role = "error"
			}
			entries = append(entries, executor.Entry{ID: item.UUID, Role: role, Text: text})
		}
		return false
	})
	if err != nil {
		return nil, err
	}
	slices.Reverse(entries)
	return entries, ctx.Err()
}
