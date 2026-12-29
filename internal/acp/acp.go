// Package acp implements a reusable Agent Client Protocol (JSON-RPC 2.0 over stdio)
// engine shared by Antigravity (agy acp) and Junie (junie --acp=true).
package acp

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
)

// EnvVar is an ACP v1 stdio MCP server environment variable entry.
type EnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// MCPServer describes one stdio MCP server injected into session/new or session/load.
type MCPServer struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Env     []EnvVar `json:"env"`
}

func (s MCPServer) MarshalJSON() ([]byte, error) {
	type wire struct {
		Name    string   `json:"name"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
		Env     []EnvVar `json:"env"`
	}
	w := wire(s)
	if w.Args == nil {
		w.Args = []string{}
	}
	if w.Env == nil {
		w.Env = []EnvVar{}
	}
	return json.Marshal(w)
}

func (s MCPServer) EnvMap() map[string]string {
	if len(s.Env) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(s.Env))
	for _, kv := range s.Env {
		if kv.Name != "" {
			out[kv.Name] = kv.Value
		}
	}
	return out
}

// ConfigOption describes an ACP v1 session configuration selector (used by Junie ACP).
type ConfigOption struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Category     string         `json:"category,omitempty"`
	CurrentValue string         `json:"currentValue"`
	Options      []SelectChoice `json:"options,omitempty"`
}

type SelectChoice struct {
	Value       string         `json:"value,omitempty"`
	Name        string         `json:"name,omitempty"`
	Description string         `json:"description,omitempty"`
	Group       string         `json:"group,omitempty"`
	Options     []SelectChoice `json:"options,omitempty"`
	Meta        struct {
		JetBrains struct {
			Air struct {
				ModelDisplayName string `json:"modelDisplayName"`
				ReasoningEfforts struct {
					Values      []string `json:"values"`
					Recommended string   `json:"recommended"`
				} `json:"reasoningEfforts"`
			} `json:"air"`
		} `json:"jetbrains"`
	} `json:"_meta,omitempty"`
}

// ParseConfigModels extracts available models, current model ID, available efforts,
// and current effort from ACP configOptions (such as Junie's session/new response).
func ParseConfigModels(opts []ConfigOption) (models []executor.ChatModel, currentModel string, efforts []string, currentEffort string, hasConfigModel bool) {
	var flatten func([]SelectChoice) []executor.ChatModel
	flatten = func(items []SelectChoice) []executor.ChatModel {
		var out []executor.ChatModel
		for _, item := range items {
			if len(item.Options) > 0 {
				out = append(out, flatten(item.Options)...)
				continue
			}
			if item.Value == "" {
				continue
			}
			label := cmp.Or(item.Name, item.Value)
			if disp := item.Meta.JetBrains.Air.ModelDisplayName; disp != "" && disp != label {
				label = label + " (" + disp + ")"
			}
			out = append(out, executor.ChatModel{
				ModelID:       item.Value,
				Name:          label,
				Description:   item.Description,
				Efforts:       slices.Clone(item.Meta.JetBrains.Air.ReasoningEfforts.Values),
				DefaultEffort: item.Meta.JetBrains.Air.ReasoningEfforts.Recommended,
			})
		}
		return out
	}

	for _, opt := range opts {
		switch {
		case opt.ID == "model" || opt.Category == "model":
			hasConfigModel = true
			currentModel = opt.CurrentValue
			models = flatten(opt.Options)
		case opt.ID == "effort" || opt.Category == "thought_level":
			currentEffort = opt.CurrentValue
			for _, c := range opt.Options {
				if c.Value != "" {
					efforts = append(efforts, c.Value)
				}
			}
		}
	}
	if currentModel != "" && !slices.ContainsFunc(models, func(m executor.ChatModel) bool { return m.ModelID == currentModel }) {
		models = append([]executor.ChatModel{{ModelID: currentModel, Name: currentModel}}, models...)
	}
	return models, currentModel, efforts, currentEffort, hasConfigModel
}

// ToolUpdate carries the fields an ACP session/update frame provides for a tool call.
type ToolUpdate struct {
	ToolCallID string
	Kind       string
	Title      string
	Status     string
	RawInput   json.RawMessage
	RawOutput  json.RawMessage
	Locations  []struct {
		Path string `json:"path"`
	}
	Content []json.RawMessage
}

// TrackedTool stores transient turn-scoped timing and bounded output for one tool call.
type TrackedTool struct {
	Index     int
	StartedAt time.Time
	Output    string
	arguments string
	result    string
}

const maxRetainedToolOutput = 256 << 10

// ApplyToolUpdate updates or appends a structured tool Entry while preserving the
// legacy "<category> <status>" Text and ToolSteps fields expected by existing consumers.
func ApplyToolUpdate(cwd string, entries *[]executor.Entry, tracked map[string]*TrackedTool, u ToolUpdate, now time.Time) (int, string) {
	category := normalizeCategory(u.Kind, u.Title)
	status := normalizeStatus(u.Status)

	target, diff, add, del, trunc := inspectToolInput(cwd, category, u.Title, u.RawInput, u.Locations)
	contentDiff, cAdd, cDel, cTrunc, outText := inspectToolContent(u.Content, u.RawOutput)
	if contentDiff != "" {
		diff, add, del, trunc = contentDiff, cAdd, cDel, cTrunc
	}
	// The start event carries arguments, the completion often only a
	// result. Neither payload may enter the serialized conversation.
	var arguments, result string
	tr := tracked[u.ToolCallID]
	generic := category == "tool"
	if tr != nil && tr.Index >= 0 && tr.Index < len(*entries) {
		prior := (*entries)[tr.Index]
		generic = generic && strings.HasPrefix(prior.Text, "tool ")
	}
	if generic {
		if tr != nil {
			arguments, result = tr.arguments, tr.result
		}
		if input := executor.InspectionValue(u.RawInput); input != "" {
			arguments = input
		}
		if value := executor.InspectionValue(u.RawOutput); value != "" {
			result = value
		} else if outText != "" {
			raw, _ := json.Marshal(outText)
			result = executor.InspectionValue(raw)
		}
		if tr != nil {
			tr.arguments, tr.result = arguments, result
		}
		// Keep explicit ACP locations and diffs even if the kind is
		// omitted, but never copy generic input fields to a persisted row.
		target, _, _, _, _ = inspectToolInput(cwd, category, u.Title, nil, u.Locations)
		diff, add, del, trunc = contentDiff, cAdd, cDel, cTrunc
		outText = executor.ToolInspection(arguments, result)
	}
	var errTail string
	if !generic && status == "failed" && outText != "" {
		errTail = executor.ExtractErrorTail(outText)
	}
	if len(outText) > maxRetainedToolOutput {
		outText = outText[:maxRetainedToolOutput]
	}

	if u.ToolCallID != "" {
		if tr, ok := tracked[u.ToolCallID]; ok && tr.Index >= 0 && tr.Index < len(*entries) {
			e := &(*entries)[tr.Index]
			oldCat, oldState, _ := strings.Cut(e.Text, " ")
			if outText != "" {
				tr.Output = executor.RedactSecrets(outText)
			}
			if e.Tool == nil {
				e.Tool = &executor.ToolDetail{Category: oldCat, Status: oldState}
			} else {
				// A live page may still reference the previous tool state.
				detail := *e.Tool
				e.Tool = &detail
			}
			if category != "tool" {
				e.Tool.Category = category
			}
			if u.Title != "" && e.Tool.Name == "" {
				e.Tool.Name = executor.CleanTarget(cwd, u.Title, false)
			}
			if target != "" {
				e.Tool.Target = target
			}
			if diff != "" {
				e.Tool.Diff = diff
				e.Tool.Additions = add
				e.Tool.Deletions = del
				e.Tool.DiffTruncated = trunc
			}
			if errTail != "" {
				e.Tool.ErrorTail = errTail
			}
			e.Tool.HasFullOutput = tr.Output != ""

			if oldState == "failed" || status == "" || status == oldState || (oldState == "completed" && status != "failed") {
				return tr.Index, tr.Output
			}
			cat := category
			if cat == "tool" {
				cat = oldCat
			}
			e.Text = cat + " " + status
			e.Tool.Category = cat
			e.Tool.Status = status
			if (status == "completed" || status == "failed") && !tr.StartedAt.IsZero() {
				e.Tool.DurationMs = max(0, now.Sub(tr.StartedAt).Milliseconds())
			}
			e.ToolSteps = append(e.ToolSteps[:len(e.ToolSteps):len(e.ToolSteps)], status)
			return tr.Index, tr.Output
		}
	}

	status = cmp.Or(status, "pending")
	name := ""
	if u.Title != "" {
		name = executor.CleanTarget(cwd, u.Title, false)
	}
	redactedOut := ""
	if outText != "" {
		redactedOut = executor.RedactSecrets(outText)
	}
	detail := &executor.ToolDetail{
		Category:      category,
		Name:          name,
		Target:        target,
		Status:        status,
		Additions:     add,
		Deletions:     del,
		Diff:          diff,
		DiffTruncated: trunc,
		ErrorTail:     errTail,
		HasFullOutput: redactedOut != "",
	}
	at := now
	*entries = append(*entries, executor.Entry{
		ID:        rand.Text(),
		Role:      "tool",
		Text:      category + " " + status,
		ToolSteps: []string{status},
		Tool:      detail,
		At:        &at,
	})
	idx := len(*entries) - 1
	if u.ToolCallID != "" && tracked != nil {
		tracked[u.ToolCallID] = &TrackedTool{Index: idx, StartedAt: now, Output: redactedOut, arguments: arguments, result: result}
	}
	return idx, redactedOut
}

// IsMutatingPermission reports whether an ACP permission request mutates workspace state.
// Used to enforce read-only sandboxing for reviewer and researcher team roles.
func IsMutatingPermission(kind, title string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "edit", "write", "delete", "move", "execute":
		return true
	case "read", "search", "think", "fetch":
		return false
	}
	lower := strings.ToLower(title)
	for _, prefix := range []string{"edit", "write", "create", "delete", "remove", "bash", "run", "exec"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return true
}

func normalizeCategory(kind, title string) string {
	switch kind {
	case "read", "edit", "delete", "move", "search", "execute", "think", "fetch", "switch_mode":
		return kind
	}
	lower := strings.ToLower(strings.TrimSpace(title))
	switch {
	case strings.HasPrefix(lower, "read"), strings.HasPrefix(lower, "view"):
		return "read"
	case strings.HasPrefix(lower, "edit"), strings.HasPrefix(lower, "write"), strings.HasPrefix(lower, "patch"):
		return "edit"
	case strings.HasPrefix(lower, "search"), strings.HasPrefix(lower, "grep"), strings.HasPrefix(lower, "glob"), strings.HasPrefix(lower, "find"):
		return "search"
	case strings.HasPrefix(lower, "run"), strings.HasPrefix(lower, "bash"), strings.HasPrefix(lower, "exec"), strings.HasPrefix(lower, "command"):
		return "execute"
	}
	return "tool"
}

func normalizeStatus(status string) string {
	switch status {
	case "pending", "in_progress", "completed", "failed":
		return status
	default:
		return ""
	}
}

func inspectToolInput(cwd, category, title string, raw json.RawMessage, locs []struct {
	Path string `json:"path"`
}) (target, diff string, add, del int, trunc bool) {
	for _, loc := range locs {
		if loc.Path != "" {
			target = executor.CleanTarget(cwd, loc.Path, true)
			break
		}
	}
	if len(raw) > 0 {
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil {
			for _, key := range []string{"path", "file_path", "filePath", "TargetFile", "file"} {
				if s, ok := m[key].(string); ok && s != "" && target == "" {
					target = executor.CleanTarget(cwd, s, true)
				}
			}
			for _, key := range []string{"command", "cmd", "CommandLine", "query", "pattern"} {
				if s, ok := m[key].(string); ok && s != "" && target == "" {
					target = executor.CleanTarget(cwd, s, false)
				}
			}
			oldStr, _ := m["old_string"].(string)
			newStr, _ := m["new_string"].(string)
			if oldStr == "" && newStr == "" {
				oldStr, _ = m["oldText"].(string)
				newStr, _ = m["newText"].(string)
			}
			if oldStr == "" && newStr == "" {
				oldStr, _ = m["TargetContent"].(string)
				newStr, _ = m["ReplacementContent"].(string)
			}
			if oldStr != "" || newStr != "" {
				diff, add, del, trunc = executor.BuildEditDiff(target, oldStr, newStr)
			} else if patch, ok := m["diff"].(string); ok && patch != "" {
				diff, add, del, trunc = executor.SummarizeDiff(patch)
			} else if content, ok := m["content"].(string); ok && content != "" && category == "edit" {
				diff, add, del, trunc = executor.BuildEditDiff(target, "", content)
			}
		}
	}
	if target == "" && title != "" {
		// Many ACP servers put a path in title such as "Edit internal/foo.go".
		parts := strings.Fields(title)
		if len(parts) == 2 && (strings.Contains(parts[1], "/") || filepath.Ext(parts[1]) != "") {
			target = executor.CleanTarget(cwd, parts[1], true)
		}
	}
	return target, diff, add, del, trunc
}

func inspectToolContent(items []json.RawMessage, rawOut json.RawMessage) (diff string, add, del int, trunc bool, output string) {
	var outParts []string
	for _, raw := range items {
		var item struct {
			Type    string `json:"type"`
			Path    string `json:"path"`
			OldText string `json:"oldText"`
			NewText string `json:"newText"`
			Patch   string `json:"diff"`
			Text    string `json:"text"`
			Content *struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(raw, &item) != nil {
			continue
		}
		switch item.Type {
		case "diff":
			if item.Patch != "" {
				diff, add, del, trunc = executor.SummarizeDiff(item.Patch)
			} else if item.OldText != "" || item.NewText != "" {
				diff, add, del, trunc = executor.BuildEditDiff(item.Path, item.OldText, item.NewText)
			}
		case "content":
			if item.Content != nil && item.Content.Text != "" {
				outParts = append(outParts, item.Content.Text)
			} else if item.Text != "" {
				outParts = append(outParts, item.Text)
			}
		default:
			if item.Text != "" {
				outParts = append(outParts, item.Text)
			}
		}
	}
	if len(rawOut) > 0 {
		var s string
		if json.Unmarshal(rawOut, &s) == nil && s != "" {
			outParts = append(outParts, s)
		} else {
			var m map[string]any
			if json.Unmarshal(rawOut, &m) == nil {
				for _, k := range []string{"stderr", "error", "stdout", "output"} {
					if v, ok := m[k].(string); ok && v != "" {
						outParts = append(outParts, v)
					}
				}
			}
		}
	}
	return diff, add, del, trunc, strings.Join(outParts, "\n")
}
