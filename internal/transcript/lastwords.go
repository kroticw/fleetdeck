package transcript

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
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
			return false
		}
		msg, role := row.Message, row.Type
		if role == "response_item" && row.Payload.Type == "message" {
			msg, role = row.Payload, row.Payload.Role
		}
		if role != "assistant" && role != "user" {
			return false
		}
		var text string
		if json.Unmarshal(msg.Content, &text) != nil {
			var blocks []struct{ Type, Text string }
			if json.Unmarshal(msg.Content, &blocks) != nil {
				return false
			}
			for _, b := range blocks {
				if b.Type == "text" || b.Type == "input_text" || b.Type == "output_text" {
					text += "\n" + b.Text
				}
			}
		}
		text = strings.TrimSpace(text)
		if text == "" || strings.HasPrefix(text, "<environment_context>") || strings.HasPrefix(text, "# AGENTS.md") || strings.HasPrefix(text, "<system-reminder>") {
			return false
		}
		result = append(result, role+" · "+cut(text, limit))
		return len(result) >= count
	})
	slices.Reverse(result)
	return result, err
}
