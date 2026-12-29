package codexruntime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/kroticw/fleetdeck/internal/executor"
)

// History is one page of a thread's conversation, oldest first; Next pages
// further back.
type History = executor.HistoryPage

type historyTurn struct {
	ID     string            `json:"id"`
	Status string            `json:"status"`
	Items  []json.RawMessage `json:"items"`
}

func (c *nativeControl) historyCall(ctx context.Context, params, page any) error {
	reader := c
	if c.historySocket != "" {
		var err error
		reader, err = openNativeWithLimit(ctx, c.historySocket, nil, 8<<20)
		if err != nil {
			return err
		}
		defer reader.Close()
	}
	err := reader.call(ctx, "thread/turns/list", params, page)
	if err != nil && reader.oversized.Load() {
		return ErrFrameTooLarge
	}
	return err
}

func listTurns(ctx context.Context, native *nativeControl, thread, cursor string, limit int) ([]historyTurn, string, error) {
	limit = max(1, min(limit, 50))
	params := map[string]any{"threadId": thread, "itemsView": "full", "sortDirection": "desc", "limit": limit}
	if cursor != "" {
		params["cursor"] = cursor
	}
	var page struct {
		Data       []historyTurn `json:"data"`
		NextCursor *string       `json:"nextCursor"`
	}
	for {
		err := native.historyCall(ctx, params, &page)
		if err == nil {
			break
		}
		if !errors.Is(err, ErrFrameTooLarge) || limit <= 1 {
			return nil, "", err
		}
		limit /= 2
		params["limit"] = limit
	}
	next := ""
	if page.NextCursor != nil {
		next = *page.NextCursor
	}
	return page.Data, next, nil
}

type historyItem struct {
	Arguments        json.RawMessage
	Result           json.RawMessage
	ContentItems     json.RawMessage
	Error            json.RawMessage
	Namespace        string
	Type             string          `json:"type"`
	ID               string          `json:"id"`
	ClientID         string          `json:"clientId"`
	Text             string          `json:"text"`
	Phase            string          `json:"phase"`
	Command          string          `json:"command"`
	CWD              string          `json:"cwd"`
	Status           string          `json:"status"`
	ExitCode         *int            `json:"exitCode"`
	DurationMs       *int64          `json:"durationMs"`
	AggregatedOutput string          `json:"aggregatedOutput"`
	Server           string          `json:"server"`
	Tool             string          `json:"tool"`
	Summary          []string        `json:"summary"`
	Content          json.RawMessage `json:"content"`
	Changes          []struct {
		Path string `json:"path"`
		Diff string `json:"diff"`
	} `json:"changes"`
}

func mapCodexToolStatus(raw string, exitCode *int) string {
	switch raw {
	case "inProgress":
		return "in_progress"
	case "completed":
		if exitCode != nil && *exitCode != 0 {
			return "failed"
		}
		return "completed"
	case "failed", "declined":
		return "failed"
	default:
		return "pending"
	}
}

// entry maps conversation messages, reasoning summaries, and structured tool items.
func entry(cwd string, raw json.RawMessage) (executor.Entry, string, bool) {
	var item historyItem
	if json.Unmarshal(raw, &item) != nil {
		return executor.Entry{}, "", false
	}
	switch item.Type {
	case "userMessage":
		var content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		_ = json.Unmarshal(item.Content, &content)
		var parts []string
		images := 0
		for _, c := range content {
			switch c.Type {
			case "text":
				parts = append(parts, c.Text)
			case "image", "localImage":
				images++
			}
		}
		id := item.ID
		if item.ClientID != "" {
			clean := strings.TrimPrefix(strings.ToLower(item.ClientID), "chat:")
			id = "chat:" + clean
		}
		return executor.Entry{ID: id, Role: "user", Text: strings.Join(parts, "\n"), ImageCount: images}, "", true
	case "reasoning":
		var parts []string
		for _, s := range item.Summary {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				parts = append(parts, executor.RedactSecrets(trimmed))
			}
		}
		if len(parts) == 0 {
			return executor.Entry{}, "", false
		}
		return executor.Entry{ID: "think:" + item.ID, Role: "thinking", Text: strings.Join(parts, "\n\n")}, "", true
	case "agentMessage":
		return executor.Entry{ID: item.ID, Role: "assistant", Text: item.Text}, "", true
	case "commandExecution":
		st := mapCodexToolStatus(item.Status, item.ExitCode)
		baseCWD := cwd
		if baseCWD == "" {
			baseCWD = item.CWD
		}
		target := executor.CleanTarget(baseCWD, item.Command, false)
		var dur int64
		if item.DurationMs != nil && *item.DurationMs > 0 {
			dur = *item.DurationMs
		}
		out := executor.RedactSecrets(item.AggregatedOutput)
		errTail := ""
		if st == "failed" {
			errTail = executor.ExtractErrorTail(out)
		}
		if len(out) > 256<<10 {
			out = out[:256<<10]
		}
		return executor.Entry{
			ID:        item.ID,
			Role:      "tool",
			Text:      "execute " + st,
			ToolSteps: []string{st},
			Tool: &executor.ToolDetail{
				Category:      "execute",
				Name:          "Command",
				Target:        target,
				Status:        st,
				DurationMs:    dur,
				ErrorTail:     errTail,
				HasFullOutput: out != "",
			},
		}, out, true
	case "fileChange":
		st := mapCodexToolStatus(item.Status, nil)
		var paths []string
		var diffs []string
		totalAdd, totalDel, anyTrunc := 0, 0, false
		for _, ch := range item.Changes {
			if ch.Path != "" {
				paths = append(paths, executor.CleanTarget(cwd, ch.Path, true))
			}
			if ch.Diff != "" {
				comp, a, d, tr := executor.SummarizeDiff(ch.Diff)
				diffs = append(diffs, comp)
				totalAdd += a
				totalDel += d
				anyTrunc = anyTrunc || tr
			}
		}
		combinedDiff, _, _, trunc2 := executor.SummarizeDiff(strings.Join(diffs, "\n"))
		return executor.Entry{
			ID:        item.ID,
			Role:      "tool",
			Text:      "edit " + st,
			ToolSteps: []string{st},
			Tool: &executor.ToolDetail{
				Category:      "edit",
				Name:          "FileChange",
				Target:        strings.Join(paths, ", "),
				Status:        st,
				Additions:     totalAdd,
				Deletions:     totalDel,
				Diff:          combinedDiff,
				DiffTruncated: anyTrunc || trunc2,
			},
		}, "", true
	case "mcpToolCall", "dynamicToolCall":
		st := mapCodexToolStatus(item.Status, nil)
		name := item.Tool
		server := item.Server
		if server == "" {
			server = item.Namespace
		}
		if server != "" && name != "" {
			name = server + "/" + name
		}
		result := executor.InspectionValue(item.Result)
		if result == "" {
			result = executor.InspectionValue(item.ContentItems)
		}
		if msg := executor.InspectionValue(item.Error); msg != "" {
			result = msg
			st = "failed"
		}
		out := executor.ToolInspection(executor.InspectionValue(item.Arguments), result)
		detail := &executor.ToolDetail{Category: "tool", Name: executor.CleanTarget(cwd, name, false), Status: st, HasFullOutput: out != "" && item.ID != ""}
		if item.DurationMs != nil {
			detail.DurationMs = max(0, *item.DurationMs)
		}
		return executor.Entry{ID: item.ID, Role: "tool", Text: "tool " + st, ToolSteps: []string{st}, Tool: detail}, out, true
	}
	return executor.Entry{}, "", false
}

func readHistory(ctx context.Context, native *nativeControl, thread, cursor string, limit int) (History, error) {
	return readHistoryWithCWD(ctx, native, thread, "", cursor, limit, nil)
}

func readHistoryWithCWD(ctx context.Context, native *nativeControl, thread, cwd, cursor string, limit int, outputs map[string]string) (History, error) {
	return readHistoryForRecord(ctx, native, Record{ThreadID: thread, CWD: cwd}, cursor, limit, outputs)
}

// The runtime's delivery journal names the accepted turn even if Codex
// returns a provider-generated ID for its initial user message.
func readHistoryForRecord(ctx context.Context, native *nativeControl, r Record, cursor string, limit int, outputs map[string]string) (History, error) {
	return readStoredHistory(ctx, native, nil, r, cursor, limit, outputs)
}

func readStoredHistory(ctx context.Context, native *nativeControl, store *Store, r Record, cursor string, limit int, outputs map[string]string) (History, error) {
	turns, next, err := listTurns(ctx, native, r.ThreadID, cursor, limit)
	if err != nil {
		return History{}, err
	}
	h := History{Next: next}
	byTurn := make(map[string]string)
	for op, receipt := range r.Operations {
		if receipt.TurnID != "" && receipt.Receipt == executor.Accepted {
			byTurn[receipt.TurnID] = "chat:" + strings.TrimPrefix(strings.ToLower(op), "chat:")
		}
	}
	for _, turn := range slices.Backward(turns) {
		from := len(h.Entries)
		client := byTurn[turn.ID]
		for _, raw := range turn.Items {
			if e, out, ok := entry(r.CWD, raw); ok {
				if e.Role == "user" && client != "" {
					if !strings.HasPrefix(e.ID, "chat:") {
						e.ID = client
					}
					client = ""
				}
				h.Entries = append(h.Entries, e)
				if out != "" && outputs != nil && e.ID != "" {
					outputs[e.ID] = out
				}
			}
		}
		if turn.Status == "interrupted" || turn.Status == "failed" {
			if part, ok := store.Partial(r, turn.ID); ok {
				h.Entries = mergePartial(h.Entries, from, part)
			}
		}
	}
	// Reserve room for controls and the IPC envelope. Re-query with
	// the same cursor so Codex supplies a correct continuation.
	raw, err := json.Marshal(h)
	if err != nil {
		return History{}, err
	}
	if len(raw) > 3*maxFrameSize/4 {
		if limit <= 1 || len(turns) <= 1 {
			return History{}, ErrFrameTooLarge
		}
		clear(outputs)
		return readStoredHistory(ctx, native, store, r, cursor, max(1, min(limit, len(turns))/2), outputs)
	}
	return h, nil
}

// lastWords is the final answer of the newest finished turn. A finished turn
// without one is NoFinalAnswer; failing to read is an error, not silence.
func lastWords(ctx context.Context, native *nativeControl, thread string) (executor.Said, error) {
	turns, _, err := listTurns(ctx, native, thread, "", 10)
	if err != nil {
		return executor.Said{}, err
	}
	for _, turn := range turns {
		if turn.Status == "inProgress" {
			continue
		}
		words := ""
		for _, raw := range turn.Items {
			var item historyItem
			// Commentary is narration; an unset phase is a legacy answer.
			if json.Unmarshal(raw, &item) == nil && item.Type == "agentMessage" && item.Phase != "commentary" && item.Phase != "partial_answer" {
				words = item.Text
			}
		}
		return executor.Said{Words: words, NoFinalAnswer: words == ""}, nil
	}
	return executor.Said{NoFinalAnswer: true}, nil
}
