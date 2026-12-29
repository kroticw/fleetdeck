package codexruntime

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/kroticw/fleetdeck/internal/executor"
)

type ExternalThread struct {
	DesktopProfile bool   `json:"desktopProfile,omitempty"`
	Managed        bool   `json:"managed,omitempty"`
	Preview        string `json:"preview,omitempty"`
	ID             string `json:"id"`
	CWD            string `json:"cwd"`
	Name           string `json:"name"`
	Updated        int64  `json:"updatedAt"`
	Status         struct {
		Type string `json:"type"`
	} `json:"status"`
	Source json.RawMessage `json:"source,omitempty"`
}

// Discover never subscribes or resumes. Loaded threads can be missing from
// storage for a short time, so include them by native identity.
func Discover(ctx context.Context, socket string, managed map[string]bool) ([]ExternalThread, error) {
	c, err := openNativeControl(ctx, socket, func(nativeMessage) {})
	if err != nil {
		return nil, err
	}
	defer c.Close()
	out := []ExternalThread{}
	seen := map[string]bool{}
	for _, method := range []string{"thread/list", "thread/loaded/list"} {
		params := map[string]any{"limit": 100}
		if method == "thread/list" {
			params["modelProviders"] = []string{}
			params["sourceKinds"] = []string{"cli", "vscode", "appServer", "exec", "unknown"}
		}
		cursors := map[string]bool{}
		for {
			var page struct {
				Data []json.RawMessage `json:"data"`
				Next string            `json:"nextCursor"`
			}
			if err := c.call(ctx, method, params, &page); err != nil {
				return nil, err
			}
			for _, raw := range page.Data {
				var th ExternalThread
				if method == "thread/list" {
					if err := json.Unmarshal(raw, &th); err != nil {
						return nil, err
					}
				} else if err := json.Unmarshal(raw, &th.ID); err != nil {
					return nil, err
				}
				if _, _, err := executor.ParseKey("codex:" + th.ID); err != nil || managed[th.ID] || seen[th.ID] {
					continue
				}
				seen[th.ID] = true
				if method == "thread/loaded/list" {
					var read struct {
						Thread ExternalThread `json:"thread"`
					}
					if err := c.call(ctx, "thread/read", map[string]any{"threadId": th.ID, "includeTurns": false}, &read); err != nil || read.Thread.ID != th.ID {
						continue
					}
					th = read.Thread
				}
				if len(th.Source) > 0 && th.Source[0] == '{' {
					continue
				}
				th.Source = nil
				th.Managed = false
				th.DesktopProfile = false
				if preview := []rune(th.Preview); len(preview) > 240 {
					th.Preview = string(preview[:240])
				}
				out = append(out, th)
			}
			if page.Next == "" {
				break
			}
			if cursors[page.Next] || len(cursors) >= 100 {
				return nil, errors.New("thread list pagination exceeded its bound")
			}
			cursors[page.Next] = true
			params["cursor"] = page.Next
		}
	}
	return out, nil
}

func ExternalHistory(ctx context.Context, socket, id, cursor string) (History, error) {
	return ReadThreadPage(ctx, socket, Record{ThreadID: id}, cursor, 25)
}

// ReadThreadPage reads a saved thread without resuming it or claiming any
// server requests. Each size retry gets a fresh, disposable connection.
func ReadThreadPage(ctx context.Context, socket string, r Record, cursor string, limit int) (History, error) {
	id := r.ThreadID
	if _, _, err := executor.ParseKey("codex:" + id); err != nil {
		return History{}, err
	}
	c := &nativeControl{historySocket: socket}
	h, err := readHistoryForRecord(ctx, c, r, cursor, limit, nil)
	var rpc *nativeRPCError
	if cursor == "" && errors.As(err, &rpc) && rpc.Code == -32600 && rpc.Message == "thread "+id+" is not materialized yet; thread/turns/list is unavailable before first user message" {
		return History{Entries: []executor.Entry{}}, nil
	}
	return h, err
}
