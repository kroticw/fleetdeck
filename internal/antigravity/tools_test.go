package antigravity

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestInterleavedToolCalls(t *testing.T) {
	var d dialog
	d.Session.NativeID = "s"
	for _, update := range []string{
		`{"sessionUpdate":"tool_call","toolCallId":"a","kind":"read","status":"pending","title":"/private/path"}`,
		`{"sessionUpdate":"tool_call","toolCallId":"b","kind":"read","status":"in_progress","title":"secret"}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"a","status":"failed"}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"b","status":"completed"}`,
	} {
		var p packet
		if err := json.Unmarshal([]byte(`{"method":"session/update","params":{"sessionId":"s","update":`+update+"}}"), &p); err != nil {
			t.Fatal(err)
		}
		d.update(p)
	}
	if len(d.Entries) != 2 || d.Entries[0].Text != "read failed" || d.Entries[1].Text != "read completed" {
		t.Fatal(d.Entries)
	}
	for _, e := range d.Entries {
		if len(e.ToolSteps) != 2 {
			t.Fatal("missing tool stages", e)
		}
		if strings.HasPrefix(e.ID, "tool:") || strings.Contains(e.Text, "secret") {
			t.Fatal("leaked native tool ID or title")
		}
	}
}
