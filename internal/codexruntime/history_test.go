package codexruntime

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

// historyNative serves fixed turn pages (newest first) or fails listing.
func historyNative(t *testing.T, turns []map[string]any, fail bool) *nativeControl {
	t.Helper()
	socket := nativeServer(t, func(ctx context.Context, conn *websocket.Conn) {
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var m nativeMessage
			if json.Unmarshal(raw, &m) != nil {
				return
			}
			var reply map[string]any
			if fail {
				reply = map[string]any{"id": m.ID, "error": map[string]any{"code": -32603, "message": "boom"}}
			} else {
				var p struct {
					Cursor        string
					Limit         int
					SortDirection string `json:"sortDirection"`
					ItemsView     string `json:"itemsView"`
				}
				_ = json.Unmarshal(m.Params, &p)
				if p.SortDirection != "desc" || p.ItemsView != "full" {
					t.Errorf("history params %s", m.Params)
				}
				rows, next := turns, "older"
				if len(turns) > 50 {
					if p.Limit != 50 {
						t.Errorf("unexpected limit %d", p.Limit)
					}
					switch p.Cursor {
					case "":
						rows = turns[:50]
					case "older":
						rows, next = turns[50:], ""
					default:
						t.Errorf("unexpected cursor %q", p.Cursor)
					}
				}
				reply = map[string]any{"id": m.ID, "result": map[string]any{"data": rows, "nextCursor": next}}
			}
			raw, _ = json.Marshal(reply)
			if conn.Write(ctx, websocket.MessageText, raw) != nil {
				return
			}
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	c, err := openNativeControl(ctx, socket, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	c.own(nativeThread)
	return c
}

func user(text string) map[string]any {
	return map[string]any{"type": "userMessage", "id": "u-" + text, "content": []map[string]string{{"type": "text", "text": text}}}
}

func agent(text, phase string) map[string]any {
	m := map[string]any{"type": "agentMessage", "id": "a-" + text, "text": text}
	if phase != "" {
		m["phase"] = phase
	}
	return m
}

func TestHistoryIsChronologicalAndCarriesItsCursor(t *testing.T) {
	native := historyNative(t, []map[string]any{
		{"id": "t2", "status": "completed", "items": []any{user("second"), agent("done", "final_answer")}},
		{"id": "t1", "status": "completed", "items": []any{user("first"), map[string]any{"type": "reasoning", "id": "r"}, agent("ok", "")}},
	}, false)
	h, err := readHistory(context.Background(), native, nativeThread, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range h.Entries {
		got = append(got, e.Role+":"+e.Text)
	}
	want := []string{"user:first", "assistant:ok", "user:second", "assistant:done"}
	if len(got) != len(want) || h.Next != "older" {
		t.Fatalf("history %v next=%q", got, h.Next)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("history %v", got)
		}
	}
}

func TestLastWordsDistinguishesAnswerNoAnswerAndReadFailure(t *testing.T) {
	ctx := context.Background()
	said, err := lastWords(ctx, historyNative(t, []map[string]any{
		{"id": "t3", "status": "inProgress", "items": []any{user("more")}},
		{"id": "t2", "status": "completed", "items": []any{user("go"), agent("thinking", "commentary"), agent("all done", "final_answer")}},
	}, false), nativeThread)
	if err != nil || said.Words != "all done" || said.NoFinalAnswer {
		t.Fatalf("answer: %+v %v", said, err)
	}
	said, err = lastWords(ctx, historyNative(t, []map[string]any{
		{"id": "t2", "status": "interrupted", "items": []any{user("go"), agent("working on it", "commentary")}},
	}, false), nativeThread)
	if err != nil || !said.NoFinalAnswer || said.Words != "" {
		t.Fatalf("no answer: %+v %v", said, err)
	}
	if _, err := lastWords(ctx, historyNative(t, nil, true), nativeThread); err == nil || errors.Is(err, ErrInvalidFrame) {
		t.Fatalf("read failure must be an error of its own: %v", err)
	}
}

func TestManagedHistoryAcrossFiftyTurns(t *testing.T) {
	var turns []map[string]any
	for i := 60; i > 0; i-- {
		id := strconv.Itoa(i)
		turns = append(turns, map[string]any{"id": id, "status": "completed", "items": []any{user(id), agent("reply "+id, "final_answer")}})
	}
	native := historyNative(t, turns, false)
	head, err := readHistory(t.Context(), native, nativeThread, "", 50)
	if err != nil || len(head.Entries) != 100 || head.Next != "older" || head.Entries[0].Text != "11" || head.Entries[99].Text != "reply 60" {
		t.Fatal("latest", len(head.Entries), head.Next, err)
	}
	older, err := readHistory(t.Context(), native, nativeThread, head.Next, 50)
	if err != nil || len(older.Entries) != 20 || older.Next != "" || older.Entries[0].Text != "1" || older.Entries[19].Text != "reply 10" {
		t.Fatal("older", len(older.Entries), older.Next, err)
	}
}

func TestStructuredToolHistoryAndOutputs(t *testing.T) {
	exitOne := 1
	dur := int64(240)
	native := historyNative(t, []map[string]any{
		{
			"id":     "t1",
			"status": "completed",
			"items": []any{
				user("fix build"),
				map[string]any{
					"type":             "commandExecution",
					"id":               "cmd-1",
					"command":          "go test ./...",
					"cwd":              "/repo",
					"status":           "completed",
					"exitCode":         exitOne,
					"durationMs":       dur,
					"aggregatedOutput": "FAIL\nAuthorization: Bearer topsecret999\nexit status 1\n",
				},
				map[string]any{
					"type":   "fileChange",
					"id":     "fc-1",
					"status": "completed",
					"changes": []map[string]any{
						{"path": "/repo/internal/app.go", "diff": "@@ -1 +1,2 @@\n-old\n+new\n+line2\n"},
					},
				},
				map[string]any{
					"type":   "mcpToolCall",
					"id":     "mcp-1",
					"server": "fleetdeck",
					"tool":   "team_status",
					"status": "completed",
				},
				agent("fixed", "final_answer"),
			},
		},
	}, false)
	outputs := map[string]string{}
	h, err := readHistoryWithCWD(t.Context(), native, nativeThread, "/repo", "", 20, outputs)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Entries) != 5 {
		t.Fatalf("entries = %d", len(h.Entries))
	}
	cmdRow := h.Entries[1]
	if cmdRow.Role != "tool" || cmdRow.Tool == nil || cmdRow.Tool.Status != "failed" || cmdRow.Tool.DurationMs != 240 || !cmdRow.Tool.HasFullOutput {
		t.Fatalf("command row: %+v", cmdRow)
	}
	if got := outputs["cmd-1"]; got == "" || strings.Contains(got, "topsecret999") || !strings.Contains(got, "[redacted]") {
		t.Fatalf("missing or unredacted cached output: %q", got)
	}
	fcRow := h.Entries[2]
	if fcRow.Tool == nil || fcRow.Tool.Target != "internal/app.go" || fcRow.Tool.Additions != 2 || fcRow.Tool.Deletions != 1 {
		t.Fatalf("fileChange row: %+v", fcRow.Tool)
	}
	mcpRow := h.Entries[3]
	if mcpRow.Tool == nil || mcpRow.Tool.Name != "fleetdeck/team_status" {
		t.Fatalf("mcp row: %+v", mcpRow.Tool)
	}
}

func TestToolInspectionExcludesPayloadFromHistory(t *testing.T) {
	for _, kind := range []string{"mcpToolCall", "dynamicToolCall"} {
		item := map[string]any{"type": kind, "tool": "lookup", "server": "notes", "id": "call", "status": "completed", "durationMs": 55,
			"arguments": map[string]any{"query": "find this", "headers": map[string]string{"Authorization": "Bearer abcdef", "X-API-Key": "hide123"}},
			"result":    map[string]any{"content": []any{map[string]any{"type": "text", "text": "found this"}, map[string]any{"type": "image", "data": "hidden_binary"}}, "structuredContent": map[string]any{"access_token": "bad_secret"}},
		}
		if kind == "dynamicToolCall" {
			delete(item, "result")
			delete(item, "server")
			item["namespace"] = "notes"
			item["contentItems"] = []any{map[string]any{"type": "inputText", "text": "found this"}}
		}
		raw, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		e, out, ok := entry("", raw)
		if !ok || e.Tool == nil || !e.Tool.HasFullOutput || e.Tool.DurationMs != 55 || e.Tool.Target != "" || e.Tool.Name != "notes/lookup" {
			t.Fatalf("missing metadata: %+v", e.Tool)
		}
		if !strings.Contains(out, "find this") || !strings.Contains(out, "found this") {
			t.Fatal("missing arguments or result")
		}
		page, _ := json.Marshal(e)
		for _, secret := range []string{"abcdef", "hide123", "bad_secret", "hidden_binary"} {
			if strings.Contains(out, secret) {
				t.Fatal("sensitive content in output")
			}
		}
		if strings.Contains(string(page), "find this") || strings.Contains(string(page), "found this") {
			t.Fatal("private payload in snapshot")
		}
	}
}

func TestToolInspectionErrorAndEmptyRows(t *testing.T) {
	e, out, ok := entry("", []byte(`{"type":"mcpToolCall","id":"m","tool":"lookup","error":{"message":"request failed","token":"hidden_value"}}`))
	if !ok || e.Tool.Status != "failed" || !e.Tool.HasFullOutput || !strings.Contains(out, "request failed") || strings.Contains(out, "hidden_value") {
		t.Fatal("missing or unsafe tool failure")
	}
	e, out, ok = entry("", []byte(`{"type":"dynamicToolCall","tool":"lookup","arguments":{},"contentItems":[]}`))
	if !ok || e.Tool.HasFullOutput || out != "" {
		t.Fatal("empty tool exposed as expandable")
	}
}
