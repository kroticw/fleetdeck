package codexruntime

import (
	"context"
	"testing"

	"github.com/coder/websocket"
)

func TestDiscoverReadsOnlyExternalThreads(t *testing.T) {
	const id = "01a1a6d4-90a4-70f3-9130-a59ec873d0ba"
	sock := nativeServer(t, func(ctx context.Context, c *websocket.Conn) {
		for _, method := range []string{"thread/list", "thread/loaded/list", "thread/read"} {
			req := nativeRead(ctx, t, c)
			if req.Method != method {
				t.Errorf("unexpected RPC %s", req.Method)
				return
			}
			var result any
			switch method {
			case "thread/list":
				result = map[string]any{"data": []any{map[string]string{"id": "01a1a6d4-90a4-70f3-9130-a59ec873d0bb"}}}
			case "thread/loaded/list":
				result = map[string]any{"data": []string{id, id}}
			case "thread/read":
				result = map[string]any{"thread": map[string]string{"id": id, "name": "external", "cwd": "/repo"}}
			}
			nativeWrite(ctx, t, c, map[string]any{"id": req.ID, "result": result})
		}
	})
	got, err := Discover(t.Context(), sock, map[string]bool{"01a1a6d4-90a4-70f3-9130-a59ec873d0bb": true})
	if err != nil || len(got) != 1 || got[0].Name != "external" || got[0].ID != id {
		t.Fatalf("%v %v", got, err)
	}
}
