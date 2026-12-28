// Package clauderaw hosts Claude Code sessions over bidirectional stream-json
// stdio (-p --input-format=stream-json --output-format=stream-json --permission-prompts=host)
// so chat sessions get live streaming deltas, structured tool diffs, images, model
// switching, steering, interruption, and inline permission/question handling while
// sharing the exact same sessionId and .jsonl transcript as background PTY sessions.
package clauderaw

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // Accepted chat attachment formats.
	_ "image/png"
	"io"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kroticw/fleetdeck/internal/acp"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/userenv"
)

// LaunchOptions describes how one Claude stream-json process should be configured.
type LaunchOptions struct {
	Key            executor.Key
	SessionID      string
	Resume         bool
	Role           executor.Role
	ReadOnly       bool
	CWD            string
	Name           string
	Model          string
	Effort         string
	PermissionMode string
	MCPConfig      string
	ExtraFlags     []string
}

type Manager struct {
	ctx      context.Context
	cli      func() []string
	OnChange func(executor.Key)

	mu   sync.Mutex
	live map[executor.Key]*host
}

func New(ctx context.Context, cli func() []string) *Manager {
	return &Manager{
		ctx:  ctx,
		cli:  cli,
		live: make(map[executor.Key]*host),
	}
}

type pendingReq struct {
	requestID string
	toolName  string
	rawInput  json.RawMessage
	view      executor.PendingRequest
}

type modelWait struct {
	requestID string
	model     string
	done      chan error
}

type host struct {
	mu             sync.Mutex
	opts           LaunchOptions
	session        executor.Session
	controls       executor.ChatControls
	mcpServers     []executor.MCPServerInfo
	permissionMode string
	entries        []executor.Entry
	operations     []string
	tracked        map[string]*acp.TrackedTool
	outputs        map[string]string
	pending        map[string]pendingReq
	modelChange    *modelWait
	input          io.WriteCloser
	output         *bufio.Scanner
	cancel         context.CancelFunc
	done           chan struct{}
	working        bool
	stopping       bool
	streamIdx      int
}

func (m *Manager) notify(k executor.Key) {
	if m.OnChange != nil {
		m.OnChange(k)
	}
}

// Has reports whether key is currently hosted in stream-json chat mode.
func (m *Manager) Has(k executor.Key) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.live[k] != nil
}

// Session returns the live observation for key when hosted here.
func (m *Manager) Session(k executor.Key) (executor.Session, bool) {
	h := m.lookup(k)
	if h == nil {
		return executor.Session{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.session, true
}

// List returns every currently running stream-json Claude session.
func (m *Manager) List() []executor.Session {
	m.mu.Lock()
	hosts := make([]*host, 0, len(m.live))
	for _, h := range m.live {
		hosts = append(hosts, h)
	}
	m.mu.Unlock()

	out := make([]executor.Session, 0, len(hosts))
	for _, h := range hosts {
		h.mu.Lock()
		out = append(out, h.session)
		h.mu.Unlock()
	}
	return out
}

func (m *Manager) lookup(k executor.Key) *host {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.live[k]
}

// Start launches a managed stream-json Claude process for opts.Key and performs
// the control_request initialize handshake before returning.
func (m *Manager) Start(ctx context.Context, opts LaunchOptions) (executor.Session, error) {
	if opts.Key == "" || opts.SessionID == "" || !filepath.IsAbs(opts.CWD) {
		return executor.Session{}, executor.ErrInvalidKey
	}
	base := m.cli()
	if len(base) == 0 || base[0] == "" {
		return executor.Session{}, fmt.Errorf("%w: claude executable not configured", executor.ErrUnavailable)
	}

	m.mu.Lock()
	if m.live[opts.Key] != nil {
		m.mu.Unlock()
		return executor.Session{}, executor.ErrConflict
	}
	h := &host{
		opts:      opts,
		tracked:   map[string]*acp.TrackedTool{},
		outputs:   map[string]string{},
		pending:   map[string]pendingReq{},
		done:      make(chan struct{}),
		streamIdx: -1,
		session: executor.Session{
			Key:        opts.Key,
			Executor:   executor.Claude,
			NativeID:   opts.SessionID,
			Name:       opts.Name,
			CWD:        opts.CWD,
			Role:       string(opts.Role),
			ModelID:    opts.Model,
			Effort:     opts.Effort,
			Lifecycle:  "live",
			Activity:   "idle",
			NeedsHuman: executor.No,
			ObservedAt: time.Now(),
			Capabilities: executor.Capabilities{
				Chat:          true,
				SwitchView:    true,
				Send:          true,
				Steer:         true,
				Queue:         true,
				Images:        true,
				Models:        true,
				Efforts:       true,
				SlashCommands: true,
				ToolDiffs:     true,
				Interrupt:     true,
				Stop:          true,
				Resume:        true,
				History:       true,
			},
		},
	}
	m.live[opts.Key] = h
	m.mu.Unlock()

	args := append([]string{}, base[1:]...)
	args = append(args,
		"-p",
		"--verbose",
		"--input-format=stream-json",
		"--output-format=stream-json",
		"--include-partial-messages",
		"--replay-user-messages",
		"--permission-prompts=host",
	)
	if opts.Resume {
		args = append(args, "--resume", opts.SessionID)
	} else {
		args = append(args, "--session-id", opts.SessionID)
	}
	if opts.Name != "" && !opts.Resume {
		args = append(args, "--name", opts.Name)
	}
	if opts.Model != "" {
		args = append(args, "--model", opts.Model)
	}
	if opts.Effort != "" {
		args = append(args, "--effort", opts.Effort)
	}
	if opts.PermissionMode != "" {
		args = append(args, "--permission-mode", opts.PermissionMode)
	}
	if opts.ReadOnly {
		args = append(args, "--tools", "Read,Grep,Glob")
	}
	if opts.MCPConfig != "" {
		args = append(args, "--mcp-config", opts.MCPConfig)
	}
	args = append(args, opts.ExtraFlags...)

	life, cancel := context.WithCancel(m.ctx)
	h.cancel = cancel
	cmd := exec.CommandContext(life, base[0], args...)
	cmd.Dir = opts.CWD
	cmd.Env = userenv.Environ()

	ready := false
	defer func() {
		if !ready {
			cancel()
			if cmd.Process != nil {
				_ = cmd.Wait()
			}
			m.release(h)
		}
	}()

	inPipe, err := cmd.StdinPipe()
	if err != nil {
		return executor.Session{}, err
	}
	outPipe, err := cmd.StdoutPipe()
	if err != nil {
		return executor.Session{}, err
	}
	h.input = inPipe
	h.output = bufio.NewScanner(outPipe)
	h.output.Buffer(nil, 16<<20)

	if err := cmd.Start(); err != nil {
		return executor.Session{}, err
	}
	h.session.PID = cmd.Process.Pid

	initCtx, finish := context.WithTimeout(ctx, 25*time.Second)
	defer finish()
	stopInit := context.AfterFunc(initCtx, cancel)
	err = h.initialize()
	if !stopInit() {
		return executor.Session{}, initCtx.Err()
	}
	if err != nil {
		return executor.Session{}, err
	}

	ready = true
	go m.run(h, cmd)
	return h.session, nil
}

func (m *Manager) release(h *host) {
	m.mu.Lock()
	if m.live[h.session.Key] == h {
		delete(m.live, h.session.Key)
	}
	m.mu.Unlock()
	select {
	case <-h.done:
	default:
		close(h.done)
	}
}

func (h *host) writeJSON(v any) error {
	return json.NewEncoder(h.input).Encode(v)
}

func (h *host) initialize() error {
	reqID := "init-" + rand.Text()
	if err := h.writeJSON(map[string]any{
		"type":       "control_request",
		"request_id": reqID,
		"request":    map[string]any{"subtype": "initialize"},
	}); err != nil {
		return err
	}
	for h.output.Scan() {
		line := h.output.Bytes()
		var env struct {
			Type     string `json:"type"`
			Response struct {
				Subtype   string `json:"subtype"`
				RequestID string `json:"request_id"`
				Error     string `json:"error"`
				Response  struct {
					Commands []struct {
						Name         string `json:"name"`
						Description  string `json:"description"`
						ArgumentHint string `json:"argumentHint"`
					} `json:"commands"`
					Models []struct {
						Value                 string   `json:"value"`
						ResolvedModel         string   `json:"resolvedModel"`
						DisplayName           string   `json:"displayName"`
						Description           string   `json:"description"`
						SupportedEffortLevels []string `json:"supportedEffortLevels"`
					} `json:"models"`
				} `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal(line, &env) != nil {
			continue
		}
		if env.Type != "control_response" || env.Response.RequestID != reqID {
			continue
		}
		if env.Response.Subtype != "success" {
			return fmt.Errorf("claude initialize failed: %s", env.Response.Error)
		}
		h.controls.Images = true
		h.controls.ViewMode = "chat"
		h.controls.CanSwitchView = true
		h.controls.CanInterrupt = true
		h.controls.CanSteer = true
		h.controls.CanQueue = true
		for _, cmd := range env.Response.Response.Commands {
			if cmd.Name == "" {
				continue
			}
			cc := executor.ChatCommand{Name: cmd.Name, Description: cmd.Description}
			if cmd.ArgumentHint != "" {
				cc.Input = &executor.ChatCommandInput{Hint: cmd.ArgumentHint}
			}
			h.controls.Commands = append(h.controls.Commands, cc)
		}
		for _, mod := range env.Response.Response.Models {
			if mod.Value == "" {
				continue
			}
			label := cmp.Or(mod.DisplayName, mod.Value)
			h.controls.Models = append(h.controls.Models, executor.ChatModel{
				ModelID:     mod.Value,
				Name:        label,
				Description: mod.Description,
				Efforts:     slices.Clone(mod.SupportedEffortLevels),
			})
			if len(h.controls.Efforts) == 0 && len(mod.SupportedEffortLevels) > 0 {
				h.controls.Efforts = slices.Clone(mod.SupportedEffortLevels)
			}
		}
		cur := cmp.Or(h.opts.Model, "default")
		h.controls.Model = cur
		h.controls.Effort = h.opts.Effort
		h.permissionMode = cmp.Or(h.opts.PermissionMode, "default")
		h.session.ModelID = cur
		for _, mod := range h.controls.Models {
			if mod.ModelID == cur {
				h.session.Model = &executor.Metric[string]{Value: mod.Name, Source: "claude-sdk", ObservedAt: time.Now()}
				break
			}
		}
		return nil
	}
	return errors.New("claude stream-json exited during initialize")
}

func (m *Manager) run(h *host, cmd *exec.Cmd) {
	for h.output.Scan() {
		line := bytes.Clone(h.output.Bytes())
		h.mu.Lock()
		changed := h.handleLine(line)
		h.mu.Unlock()
		if changed {
			m.notify(h.session.Key)
		}
	}
	h.cancel()
	_ = h.input.Close()
	_ = cmd.Wait()
	h.mu.Lock()
	h.stopping = true
	h.working = false
	h.session.Lifecycle = "stopped"
	h.session.Activity = "idle"
	h.session.NeedsHuman = executor.No
	h.session.PID = 0
	clear(h.pending)
	if h.modelChange != nil {
		h.modelChange.done <- executor.ErrUnavailable
		h.modelChange = nil
	}
	h.mu.Unlock()
	m.release(h)
	m.notify(h.session.Key)
}

func (h *host) handleLine(line []byte) bool {
	var head struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(line, &head) != nil {
		return false
	}
	now := time.Now()
	h.session.ObservedAt = now

	switch head.Type {
	case "system":
		var sys struct {
			Subtype        string   `json:"subtype"`
			Model          string   `json:"model"`
			PermissionMode string   `json:"permissionMode"`
			SlashCommands  []string `json:"slash_commands"`
			MCPServers     []struct {
				Name   string `json:"name"`
				Status string `json:"status"`
			} `json:"mcp_servers"`
		}
		if json.Unmarshal(line, &sys) != nil || sys.Subtype != "init" {
			return false
		}
		if sys.PermissionMode != "" {
			h.permissionMode = sys.PermissionMode
		}
		if len(sys.MCPServers) > 0 {
			servers := make([]executor.MCPServerInfo, 0, len(sys.MCPServers))
			for _, s := range sys.MCPServers {
				if s.Name != "" {
					servers = append(servers, executor.MCPServerInfo{Name: s.Name, Status: cmp.Or(s.Status, "connected")})
				}
			}
			h.mcpServers = servers
		}
		if len(sys.SlashCommands) > 0 {
			var extra []executor.ChatCommand
			for _, name := range sys.SlashCommands {
				if name != "" {
					extra = append(extra, executor.ChatCommand{Name: name})
				}
			}
			h.controls.Commands = executor.MergeCommands(h.controls.Commands, extra)
		}
		return true

	case "stream_event":
		var ev struct {
			Event struct {
				Type  string `json:"type"`
				Delta struct {
					Type     string `json:"type"`
					Text     string `json:"text"`
					Thinking string `json:"thinking"`
				} `json:"delta"`
			} `json:"event"`
		}
		if json.Unmarshal(line, &ev) != nil || ev.Event.Type != "content_block_delta" {
			return false
		}
		if ev.Event.Delta.Type == "thinking_delta" && ev.Event.Delta.Thinking != "" {
			chunk := executor.RedactSecrets(ev.Event.Delta.Thinking)
			if n := len(h.entries); n > 0 && h.entries[n-1].Role == "thinking" {
				h.entries[n-1].Text += chunk
				h.entries[n-1].Streaming = true
				return true
			}
			h.entries = append(h.entries, executor.Entry{
				ID:        "think:" + rand.Text(),
				Role:      "thinking",
				Text:      chunk,
				Streaming: true,
				At:        &now,
			})
			return true
		}
		if ev.Event.Delta.Type != "text_delta" || ev.Event.Delta.Text == "" {
			return false
		}
		for i := range h.entries {
			if h.entries[i].Role == "thinking" {
				h.entries[i].Streaming = false
			}
		}
		if h.streamIdx >= 0 && h.streamIdx < len(h.entries) && h.entries[h.streamIdx].Role == "assistant" {
			h.entries[h.streamIdx].Text += ev.Event.Delta.Text
			h.entries[h.streamIdx].Streaming = true
			return true
		}
		h.entries = append(h.entries, executor.Entry{
			ID:        rand.Text(),
			Role:      "assistant",
			Text:      ev.Event.Delta.Text,
			Streaming: true,
			At:        &now,
		})
		h.streamIdx = len(h.entries) - 1
		return true

	case "assistant":
		var msg struct {
			UUID    string `json:"uuid"`
			Message struct {
				Content []struct {
					Type     string          `json:"type"`
					Text     string          `json:"text"`
					Thinking string          `json:"thinking"`
					ID       string          `json:"id"`
					Name     string          `json:"name"`
					Input    json.RawMessage `json:"input"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &msg) != nil {
			return false
		}
		var textParts []string
		changed := false
		for _, b := range msg.Message.Content {
			switch b.Type {
			case "thinking":
				if trimmed := strings.TrimSpace(b.Thinking); trimmed != "" {
					if n := len(h.entries); n > 0 && h.entries[n-1].Role == "thinking" {
						h.entries[n-1].Text = executor.RedactSecrets(trimmed)
						h.entries[n-1].Streaming = false
					} else {
						h.entries = append(h.entries, executor.Entry{
							ID:   "think:" + cmp.Or(msg.UUID, rand.Text()),
							Role: "thinking",
							Text: executor.RedactSecrets(trimmed),
							At:   &now,
						})
					}
					changed = true
				}
			case "text":
				for i := range h.entries {
					if h.entries[i].Role == "thinking" {
						h.entries[i].Streaming = false
					}
				}
				if b.Text != "" {
					textParts = append(textParts, b.Text)
				}
			case "tool_use":
				for i := range h.entries {
					if h.entries[i].Role == "thinking" {
						h.entries[i].Streaming = false
					}
				}
				// Close current text stream before placing a tool card after it.
				if h.streamIdx >= 0 && h.streamIdx < len(h.entries) {
					h.entries[h.streamIdx].Streaming = false
					h.streamIdx = -1
				}
				kind := claudeToolCategory(b.Name)
				idx, out := acp.ApplyToolUpdate(h.session.CWD, &h.entries, h.tracked, acp.ToolUpdate{
					ToolCallID: b.ID,
					Kind:       kind,
					Title:      b.Name,
					Status:     "in_progress",
					RawInput:   b.Input,
				}, now)
				if out != "" && idx >= 0 && idx < len(h.entries) {
					h.outputs[h.entries[idx].ID] = out
				}
				changed = true
			}
		}
		if full := strings.Join(textParts, "\n"); full != "" {
			if h.streamIdx >= 0 && h.streamIdx < len(h.entries) && h.entries[h.streamIdx].Role == "assistant" {
				h.entries[h.streamIdx].Text = full
				h.entries[h.streamIdx].Streaming = false
				if msg.UUID != "" {
					h.entries[h.streamIdx].ID = msg.UUID
				}
			} else {
				id := cmp.Or(msg.UUID, rand.Text())
				h.entries = append(h.entries, executor.Entry{ID: id, Role: "assistant", Text: full, At: &now})
			}
			h.streamIdx = -1
			changed = true
		}
		return changed

	case "user":
		var msg struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &msg) != nil {
			return false
		}
		var blocks []struct {
			Type      string          `json:"type"`
			ToolUseID string          `json:"tool_use_id"`
			IsError   bool            `json:"is_error"`
			Content   json.RawMessage `json:"content"`
		}
		if json.Unmarshal(msg.Message.Content, &blocks) != nil {
			return false
		}
		changed := false
		for _, b := range blocks {
			if b.Type != "tool_result" || b.ToolUseID == "" {
				continue
			}
			status := "completed"
			if b.IsError {
				status = "failed"
			}
			outRaw := extractToolResultText(b.Content)
			rawJSON, _ := json.Marshal(outRaw)
			idx, out := acp.ApplyToolUpdate(h.session.CWD, &h.entries, h.tracked, acp.ToolUpdate{
				ToolCallID: b.ToolUseID,
				Status:     status,
				RawOutput:  rawJSON,
			}, now)
			if out != "" && idx >= 0 && idx < len(h.entries) {
				h.outputs[h.entries[idx].ID] = out
			}
			changed = true
		}
		return changed

	case "control_request":
		var cr struct {
			RequestID string `json:"request_id"`
			Request   struct {
				Subtype  string          `json:"subtype"`
				ToolName string          `json:"tool_name"`
				Input    json.RawMessage `json:"input"`
				Reason   string          `json:"decision_reason"`
			} `json:"request"`
		}
		if json.Unmarshal(line, &cr) != nil || cr.RequestID == "" {
			return false
		}
		if cr.Request.Subtype != "can_use_tool" {
			_ = h.writeJSON(map[string]any{
				"type": "control_response",
				"response": map[string]any{
					"subtype":    "error",
					"request_id": cr.RequestID,
					"error":      "unsupported control request",
				},
			})
			return false
		}
		if h.opts.ReadOnly && acp.IsMutatingPermission(claudeToolCategory(cr.Request.ToolName), cr.Request.ToolName) {
			_ = h.writeJSON(map[string]any{
				"type": "control_response",
				"response": map[string]any{
					"subtype":    "success",
					"request_id": cr.RequestID,
					"response": map[string]any{
						"behavior": "deny",
						"message":  "Read-only role cannot modify files or execute mutating commands",
					},
				},
			})
			return false
		}
		req := buildClaudePendingRequest(h.session.CWD, cr.RequestID, cr.Request.ToolName, cr.Request.Reason, cr.Request.Input)
		h.pending[req.view.Token] = req
		h.refreshWaiting()
		return true

	case "control_response":
		var cr struct {
			Response struct {
				Subtype   string `json:"subtype"`
				RequestID string `json:"request_id"`
				Error     string `json:"error"`
			} `json:"response"`
		}
		if json.Unmarshal(line, &cr) != nil {
			return false
		}
		if mc := h.modelChange; mc != nil && mc.requestID == cr.Response.RequestID {
			h.modelChange = nil
			if cr.Response.Subtype != "success" {
				mc.done <- fmt.Errorf("claude set_model: %s", cmp.Or(cr.Response.Error, "rejected"))
				return true
			}
			h.controls.Model = mc.model
			h.session.ModelID = mc.model
			label := mc.model
			for _, mod := range h.controls.Models {
				if mod.ModelID == mc.model {
					label = mod.Name
					break
				}
			}
			h.session.Model = &executor.Metric[string]{Value: label, Source: "claude-sdk", ObservedAt: now}
			mc.done <- nil
			return true
		}
		return false

	case "result":
		var res struct {
			Subtype      string  `json:"subtype"`
			IsError      bool    `json:"is_error"`
			Result       string  `json:"result"`
			TotalCostUSD float64 `json:"total_cost_usd"`
			Usage        struct {
				InputTokens         int64 `json:"input_tokens"`
				OutputTokens        int64 `json:"output_tokens"`
				CacheCreationTokens int64 `json:"cache_creation_input_tokens"`
				CacheReadTokens     int64 `json:"cache_read_input_tokens"`
			} `json:"usage"`
			ModelUsage map[string]struct {
				ContextWindow int64 `json:"contextWindow"`
			} `json:"modelUsage"`
		}
		if json.Unmarshal(line, &res) != nil {
			return false
		}
		if h.streamIdx >= 0 && h.streamIdx < len(h.entries) {
			h.entries[h.streamIdx].Streaming = false
			h.streamIdx = -1
		}
		h.working = false
		h.controls.Working = false
		h.controls.Started = 0
		clear(h.pending)
		h.refreshWaiting()
		h.session.Cost = &executor.Metric[float64]{Value: res.TotalCostUSD, Source: "claude-sdk", ObservedAt: now}
		var maxWindow int64
		for _, mu := range res.ModelUsage {
			if mu.ContextWindow > maxWindow {
				maxWindow = mu.ContextWindow
			}
		}
		totalTok := res.Usage.InputTokens + res.Usage.OutputTokens + res.Usage.CacheCreationTokens + res.Usage.CacheReadTokens
		if totalTok > 0 && maxWindow > 0 {
			h.session.Context = &executor.Metric[executor.ContextUse]{
				Value:      executor.ContextUse{Tokens: totalTok, Window: maxWindow},
				Source:     "claude-sdk",
				ObservedAt: now,
			}
		}
		if res.IsError {
			h.session.Activity = "error"
			if res.Result != "" {
				text := executor.RedactSecrets(res.Result)
				if last := len(h.entries) - 1; last >= 0 && h.entries[last].Role == "assistant" && strings.TrimSpace(h.entries[last].Text) == strings.TrimSpace(text) {
					h.entries[last].Role = "error"
					h.entries[last].Streaming = false
					h.entries[last].Text = text
				} else {
					h.entries = append(h.entries, executor.Entry{ID: rand.Text(), Role: "error", Text: text, At: &now})
				}
			}
		} else {
			h.session.Activity = "idle"
		}
		return true
	}
	return false
}

func (h *host) refreshWaiting() {
	if len(h.pending) > 0 {
		h.session.NeedsHuman = executor.Yes
		h.session.Reason = "Claude Code"
	} else {
		h.session.NeedsHuman = executor.No
		h.session.Reason = ""
	}
}

func buildClaudePendingRequest(cwd, reqID, toolName, reason string, input json.RawMessage) pendingReq {
	view := executor.PendingRequest{
		Token:  rand.Text(),
		Method: "can_use_tool",
		CWD:    cwd,
		Reason: executor.RedactSecrets(reason),
	}
	if toolName == "AskUserQuestion" {
		view.Kind = "userInput"
		var payload struct {
			Questions []struct {
				Header   string `json:"header"`
				Question string `json:"question"`
				Options  []struct {
					Label       string `json:"label"`
					Description string `json:"description"`
				} `json:"options"`
			} `json:"questions"`
		}
		_ = json.Unmarshal(input, &payload)
		for i, q := range payload.Questions {
			id := fmt.Sprintf("q%d", i)
			eq := executor.Question{
				ID:       id,
				Header:   q.Header,
				Question: q.Question,
				IsOther:  true,
			}
			hasDesc := false
			for _, o := range q.Options {
				if o.Label != "" {
					eq.Options = append(eq.Options, o.Label)
					eq.OptionDescriptions = append(eq.OptionDescriptions, o.Description)
					if o.Description != "" {
						hasDesc = true
					}
				}
			}
			if !hasDesc {
				eq.OptionDescriptions = nil
			}
			view.Questions = append(view.Questions, eq)
		}
		if len(view.Questions) == 0 {
			view.Questions = []executor.Question{{ID: "q0", Question: cmp.Or(reason, "Answer Claude's question")}}
		}
		return pendingReq{requestID: reqID, toolName: toolName, rawInput: input, view: view}
	}

	cat := claudeToolCategory(toolName)
	view.Kind = "command"
	if cat == "edit" {
		view.Kind = "fileChange"
	}
	var m map[string]any
	_ = json.Unmarshal(input, &m)
	cmd := toolName
	for _, k := range []string{"command", "file_path", "path"} {
		if s, ok := m[k].(string); ok && s != "" {
			cmd = toolName + ": " + executor.CleanTarget(cwd, s, k != "command")
			break
		}
	}
	view.Command = cmd
	if view.Reason == "" && len(input) > 0 {
		view.Reason = executor.ExtractErrorTail(string(input))
	}
	return pendingReq{requestID: reqID, toolName: toolName, rawInput: input, view: view}
}

func claudeToolCategory(name string) string {
	switch name {
	case "Read", "NotebookRead", "LS":
		return "read"
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		return "edit"
	case "Grep", "Glob", "ToolSearch":
		return "search"
	case "Bash":
		return "execute"
	case "WebFetch", "WebSearch":
		return "fetch"
	default:
		return "tool"
	}
}

func extractToolResultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		var parts []string
		for _, b := range blocks {
			if b.Text != "" {
				parts = append(parts, b.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func validateImages(pics []executor.ChatImage) error {
	remaining := 6 << 20
	for _, pic := range pics {
		remaining -= len(pic.Data)
		cfg, format, err := image.DecodeConfig(bytes.NewReader(pic.Data))
		if len(pics) > 4 || remaining < 0 || err != nil || ("image/"+format) != pic.MIME || (format != "jpeg" && format != "png") || cfg.Height <= 0 || cfg.Width <= 0 || cfg.Width > 16_000_000/cfg.Height {
			return errors.New("use up to four PNG or JPEG images, 6 MiB total, 16 megapixels each")
		}
		if _, _, err := image.Decode(bytes.NewReader(pic.Data)); err != nil {
			return errors.New("invalid image data")
		}
	}
	return nil
}

// Send submits a turn (or steers an active turn when allowBusy is true).
func (m *Manager) Send(k executor.Key, msg executor.Message, images []executor.ChatImage, mentions []string, allowBusy bool) (executor.Receipt, error) {
	r := executor.Receipt{OperationID: msg.OperationID, State: executor.Failed}
	h := m.lookup(k)
	if h == nil {
		return r, executor.ErrUnavailable
	}
	if err := validateImages(images); err != nil {
		return r, err
	}
	h.mu.Lock()
	if h.stopping || len(h.pending) > 0 || (h.working && !allowBusy) {
		h.mu.Unlock()
		return r, executor.ErrConflict
	}
	if msg.OperationID != "" && slices.Contains(h.operations, msg.OperationID) {
		h.mu.Unlock()
		return r, executor.ErrConflict
	}
	if strings.TrimSpace(msg.Text) == "" && len(images) == 0 {
		h.mu.Unlock()
		return r, executor.ErrUnsupported
	}
	var content []any
	if msg.Text != "" {
		content = append(content, map[string]any{"type": "text", "text": msg.Text})
	}
	for _, pic := range images {
		content = append(content, map[string]any{
			"type": "image",
			"source": map[string]any{
				"type":       "base64",
				"media_type": pic.MIME,
				"data":       base64.StdEncoding.EncodeToString(pic.Data),
			},
		})
	}
	if msg.OperationID != "" {
		h.operations = append(h.operations, msg.OperationID)
	}
	now := time.Now()
	delivery := "accepted"
	if h.working && allowBusy {
		delivery = "steering"
	}
	entryID := cmp.Or(msg.OperationID, rand.Text())
	clear(h.tracked)
	h.entries = append(h.entries, executor.Entry{
		ID:         entryID,
		Role:       "user",
		Text:       msg.Text,
		ImageCount: len(images),
		Mentions:   slices.Clone(mentions),
		Delivery:   delivery,
		At:         &now,
	})
	h.working = true
	h.controls.Working = true
	if h.controls.Started == 0 {
		h.controls.Started = now.UnixMilli()
	}
	h.session.Activity = "working"
	err := h.writeJSON(map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": content,
		},
	})
	if err != nil {
		h.cancel()
		h.mu.Unlock()
		r.State = executor.DeliveryUnknown
		return r, errors.Join(executor.ErrDeliveryUnknown, err)
	}
	h.mu.Unlock()
	m.notify(k)
	r.State = executor.Accepted
	return r, nil
}

// Chat executes a rich chat action (message, images, model switch, interrupt, or steer).
func (m *Manager) Chat(ctx context.Context, k executor.Key, q executor.ChatAction) error {
	if q.Interrupt {
		return m.Interrupt(ctx, k)
	}
	if q.Model != "" {
		if q.Text != "" || len(q.Images) > 0 {
			return executor.ErrConflict
		}
		return m.SelectModel(ctx, k, q.Model)
	}
	if q.Permission != "" {
		return m.SetPermissionMode(k, q.Permission)
	}
	op := rand.Text()
	if q.ClientID != "" {
		op = "chat:" + strings.ToLower(q.ClientID)
	}
	_, err := m.Send(k, executor.Message{OperationID: op, Text: q.Text}, q.Images, q.Mentions, q.Mode == "steer")
	return err
}

// SelectModel changes the active model on a live stream-json Claude session.
func (m *Manager) SelectModel(ctx context.Context, k executor.Key, model string) error {
	h := m.lookup(k)
	if h == nil {
		return executor.ErrUnavailable
	}
	h.mu.Lock()
	if h.stopping || h.working || h.modelChange != nil || len(h.pending) > 0 {
		h.mu.Unlock()
		return executor.ErrConflict
	}
	if len(h.controls.Models) > 0 && !slices.ContainsFunc(h.controls.Models, func(cm executor.ChatModel) bool { return cm.ModelID == model }) {
		h.mu.Unlock()
		return executor.ErrUnsupported
	}
	if h.controls.Model == model {
		h.mu.Unlock()
		return nil
	}
	reqID := "model-" + rand.Text()
	wait := &modelWait{requestID: reqID, model: model, done: make(chan error, 1)}
	h.modelChange = wait
	err := h.writeJSON(map[string]any{
		"type":       "control_request",
		"request_id": reqID,
		"request": map[string]any{
			"subtype": "set_model",
			"model":   model,
		},
	})
	if err != nil {
		h.modelChange = nil
		h.cancel()
		h.mu.Unlock()
		return executor.ErrDeliveryUnknown
	}
	h.mu.Unlock()

	select {
	case err := <-wait.done:
		return err
	case <-h.done:
		return executor.ErrUnavailable
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(15 * time.Second):
		return executor.ErrDeliveryUnknown
	}
}

// Interrupt cancels the in-flight turn via control_request interrupt.
func (m *Manager) Interrupt(_ context.Context, k executor.Key) error {
	h := m.lookup(k)
	if h == nil {
		return executor.ErrUnavailable
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.working || h.stopping {
		return executor.ErrConflict
	}
	if err := h.writeJSON(map[string]any{
		"type":       "control_request",
		"request_id": "int-" + rand.Text(),
		"request":    map[string]any{"subtype": "interrupt"},
	}); err != nil {
		return err
	}
	clear(h.pending)
	h.refreshWaiting()
	return nil
}

// Stop terminates the stream-json host cleanly (conversation remains on disk).
func (m *Manager) Stop(ctx context.Context, k executor.Key) error {
	h := m.lookup(k)
	if h == nil {
		return executor.ErrUnavailable
	}
	h.mu.Lock()
	h.stopping = true
	_ = h.input.Close()
	h.cancel()
	h.mu.Unlock()
	select {
	case <-h.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// SetPermissionMode updates Claude Code's runtime permission mode over control_request.
func (m *Manager) SetPermissionMode(k executor.Key, mode string) error {
	if !slices.Contains([]string{"default", "acceptEdits", "plan", "bypassPermissions"}, mode) {
		return executor.ErrUnsupported
	}
	h := m.lookup(k)
	if h == nil {
		return executor.ErrUnavailable
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopping || h.opts.ReadOnly {
		return executor.ErrConflict
	}
	if err := h.writeJSON(map[string]any{
		"type":       "control_request",
		"request_id": "perm-" + rand.Text(),
		"request": map[string]any{
			"subtype": "set_permission_mode",
			"mode":    mode,
		},
	}); err != nil {
		return err
	}
	h.permissionMode = mode
	return nil
}

// Page returns the live entries and controls for key; baseEntries are prepended
// when the session was resumed from an existing .jsonl transcript on disk.
func (m *Manager) Page(k executor.Key, baseEntries []executor.Entry) (executor.HistoryPage, bool) {
	h := m.lookup(k)
	if h == nil {
		return executor.HistoryPage{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.controls
	c.Changing = h.modelChange != nil
	c.Commands = executor.MergeCommands(executor.BuiltinChatCommands(len(c.Models) > 0, len(c.Efforts) > 0, !h.opts.ReadOnly, true), c.Commands)
	meta := &executor.SessionMeta{
		NativeID:       h.session.NativeID,
		CWD:            h.session.CWD,
		GitBranch:      executor.ReadGitBranch(h.session.CWD),
		PermissionMode: h.permissionMode,
		MCPServers:     slices.Clone(h.mcpServers),
	}
	if !h.opts.ReadOnly {
		meta.AvailablePermissions = []string{"default", "acceptEdits", "plan", "bypassPermissions"}
	} else {
		meta.Sandbox = "read-only"
	}
	if h.session.Context != nil && h.session.Context.Value.Window > 0 {
		tok := h.session.Context.Value.Tokens
		win := h.session.Context.Value.Window
		meta.ContextTokens = tok
		meta.ContextWindow = win
		meta.ContextPercent = int((tok*100 + win/2) / win)
	}
	if h.session.Cost != nil {
		cost := h.session.Cost.Value
		meta.CostUSD = &cost
	}
	c.Session = meta
	merged := make([]executor.Entry, 0, len(baseEntries)+len(h.entries))
	seen := map[string]bool{}
	for _, e := range baseEntries {
		merged = append(merged, e)
		if e.ID != "" {
			seen[e.ID] = true
		}
	}
	for _, e := range h.entries {
		if e.ID != "" && seen[e.ID] {
			continue
		}
		merged = append(merged, e)
	}
	return executor.HistoryPage{Controls: &c, Entries: merged}, true
}

// ToolOutput returns the retained redacted output for one tool entry ID.
func (m *Manager) ToolOutput(k executor.Key, itemID string) (string, bool) {
	h := m.lookup(k)
	if h == nil {
		return "", false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	out, ok := h.outputs[itemID]
	return out, ok
}

// Requests lists unanswered permission or user-input prompts for key.
func (m *Manager) Requests(k executor.Key) ([]executor.PendingRequest, bool) {
	h := m.lookup(k)
	if h == nil {
		return nil, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]executor.PendingRequest, 0, len(h.pending))
	for _, r := range h.pending {
		out = append(out, r.view)
	}
	slices.SortFunc(out, func(a, b executor.PendingRequest) int { return strings.Compare(a.Token, b.Token) })
	return out, true
}

// Respond replies to one pending permission or question prompt.
func (m *Manager) Respond(k executor.Key, a executor.Answer) error {
	h := m.lookup(k)
	if h == nil {
		return executor.ErrUnavailable
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	req, ok := h.pending[a.Token]
	if !ok || h.stopping {
		return executor.ErrConflict
	}

	var respPayload map[string]any
	if req.view.Kind == "userInput" {
		if a.Decision == "cancel" || a.Decision == "decline" {
			respPayload = map[string]any{"behavior": "deny", "message": "Cancelled by operator"}
		} else {
			answers := map[string]string{}
			for _, q := range req.view.Questions {
				vals := a.Answers[q.ID]
				if len(vals) != 1 || strings.TrimSpace(vals[0]) == "" {
					return executor.ErrConflict
				}
				answers[q.Question] = vals[0]
			}
			var updated map[string]any
			_ = json.Unmarshal(req.rawInput, &updated)
			if updated == nil {
				updated = map[string]any{}
			} else {
				updated = maps.Clone(updated)
			}
			updated["answers"] = answers
			respPayload = map[string]any{"behavior": "allow", "updatedInput": updated}
		}
	} else {
		switch a.Decision {
		case "accept", "acceptForSession":
			var orig any = map[string]any{}
			if len(req.rawInput) > 0 {
				_ = json.Unmarshal(req.rawInput, &orig)
			}
			respPayload = map[string]any{"behavior": "allow", "updatedInput": orig}
		case "decline", "cancel":
			respPayload = map[string]any{"behavior": "deny", "message": "Declined by operator"}
		default:
			return executor.ErrConflict
		}
	}

	delete(h.pending, a.Token)
	h.refreshWaiting()
	if err := h.writeJSON(map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype":    "success",
			"request_id": req.requestID,
			"response":   respPayload,
		},
	}); err != nil {
		h.cancel()
		return executor.ErrDeliveryUnknown
	}
	return nil
}
