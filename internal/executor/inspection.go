package executor

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Only the in-memory, operator-only output cache receives these values.
// Leave space for two fields and JSON escaping in the runtime frame.
const maxInspectionField = 64 << 10

var (
	privateField  = regexp.MustCompile(`(?i)(token|password|passwd|secret|api[-_]?key|auth(entication|orization)?|cookie|credential|private[-_]?key|signature|session[-_]?id|^(_?meta|env|headers|data|blob|bytes|base64|imageUrl|rawContent|reasoning|encryptedContent)$)`)
	sensitiveLine = regexp.MustCompile(`(?i)(?:token|passw(?:or)?d|secret|api[-_]?key|authorization|cookie|credential|private[-_]?key|signature)["']?\s*(?:[:=]|\s+)|://[^/\s]+:[^/\s]+@|data:[^,]*;base64,`)
)

func inspectionText(s string) string {
	if strings.Contains(s, "PRIVATE KEY-----") {
		return "[redacted]"
	}
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if sensitiveLine.MatchString(line) {
			lines[i] = "[redacted]"
		}
	}
	return RedactSecrets(strings.Join(lines, "\n"))
}

// Tool results can contain encoded JSON inside a text block. Redact
// before truncating so the boundary cannot split a credential.
func scrubInspection(value any, depth int) any {
	if depth >= 20 {
		return "[omitted]"
	}
	switch v := value.(type) {
	case map[string]any:
		switch v["type"] {
		case "image", "audio", "inputImage", "inputAudio", "resource", "image_url":
			return "[attachment omitted]"
		}
		for key, child := range v {
			if privateField.MatchString(key) {
				v[key] = "[redacted]"
			} else {
				v[key] = scrubInspection(child, depth+1)
			}
		}
	case []any:
		for i, child := range v {
			v[i] = scrubInspection(child, depth+1)
		}
	case string:
		trimmed := strings.TrimSpace(v)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			var nested any
			if json.Unmarshal([]byte(trimmed), &nested) == nil {
				return scrubInspection(nested, depth+1)
			}
		}
		return inspectionText(v)
	}
	return value
}

func InspectionValue(raw json.RawMessage) string {
	var v any
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil || v == nil {
		return ""
	}
	switch x := v.(type) {
	case map[string]any:
		if len(x) == 0 {
			return ""
		}
	case []any:
		if len(x) == 0 {
			return ""
		}
	}
	v = scrubInspection(v, 0)
	text, ok := v.(string)
	if !ok {
		b, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return ""
		}
		text = string(b)
	}
	if len(text) > maxInspectionField {
		end := maxInspectionField - 16
		for !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[:end] + "\n[truncated]"
	}
	return text
}

func ToolInspection(input, result string) string {
	if input == "" {
		return result
	}
	if result == "" {
		return "Arguments\n" + input
	}
	return "Arguments\n" + input + "\n\nResult\n" + result
}
