package executor

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestInspectionMasksNestedSecretsAndBinaryData(t *testing.T) {
	input, _ := json.Marshal(map[string]any{
		"password": "bad1", "token": "bad2", "cookie": "bad3", "privateKey": "bad4", "api_key": "bad5",
		"nested": []any{map[string]string{"X-Auth-Token": "bad6", "name": "safe"}},
		"value":  "Bearer bad7", "message": "https://name:bad8@example.test",
		"note":     "-----BEGIN PRIVATE KEY-----\nbad9\n-----END PRIVATE KEY-----",
		"embedded": "{\"client_secret\":\"bad10\"}",
		"output":   "result text password=\"bad11 and bad12\"",
		"example":  "hello, {\"access_token\": \"bad13\"}",
		"data":     "binary-blob",
	})
	out := InspectionValue(input)
	if !strings.Contains(out, "safe") || strings.Contains(out, "bad") || strings.Contains(out, "binary-blob") {
		t.Fatal("mixed payload was not safely filtered")
	}
	for _, raw := range []string{"", "null", "{}", "[]", "broken JSON"} {
		if InspectionValue([]byte(raw)) != "" {
			t.Fatal("empty or malformed payload exposed")
		}
	}
	long, _ := json.Marshal(strings.Repeat("界", 150000))
	got := InspectionValue(long)
	if !utf8.ValidString(got) || len(got) > 128<<10 || !strings.HasSuffix(got, "[truncated]") {
		t.Fatal("unbounded or malformed inspection")
	}
}
