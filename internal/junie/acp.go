package junie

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
	_ "image/jpeg" // Accepted ACP image formats.
	_ "image/png"
	"io"
	"maps"
	"os"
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

type acpRecord struct {
	Session    executor.Session `json:"session"`
	Entries    []executor.Entry `json:"entries"`
	Operations []string         `json:"operations,omitempty"`
}

type acpPending struct {
	id      json.RawMessage
	view    executor.PendingRequest
	choices map[string]map[string]string
	grants  map[string]string
}

type acpChange struct {
	id     string
	model  string
	effort string
	done   chan error
}

type acpWorker struct {
	mu          sync.Mutex
	record      acpRecord
	jsonPath    string
	acpPath     string
	controls    executor.ChatControls
	tracked     map[string]*acp.TrackedTool
	outputs     map[string]string
	pending     map[string]acpPending
	change      *acpChange
	mcpServers  []acp.MCPServer
	readOnly    bool
	input       io.WriteCloser
	output      *bufio.Scanner
	cancel      context.CancelFunc
	done        chan struct{}
	turn        string
	turnDone    chan struct{}
	liveThought string
	stopping    bool
	notify      func()
}

type rpcFrame struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id,omitempty"`
	Method  string `json:"method,omitempty"`
	Params  any    `json:"params,omitempty"`
	Result  any    `json:"result,omitempty"`
	Error   any    `json:"error,omitempty"`
}

type rpcPacket struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			SessionUpdate     string                 `json:"sessionUpdate"`
			Title             string                 `json:"title"`
			Status            string                 `json:"status"`
			Kind              string                 `json:"kind"`
			ToolCallID        string                 `json:"toolCallId"`
			AvailableCommands []executor.ChatCommand `json:"availableCommands"`
			Content           json.RawMessage        `json:"content"`
			RawInput          json.RawMessage        `json:"rawInput"`
			RawOutput         json.RawMessage        `json:"rawOutput"`
			Locations         []struct {
				Path string `json:"path"`
			} `json:"locations"`
		} `json:"update"`
		Mode            string `json:"mode"`
		Message         string `json:"message"`
		RequestedSchema struct {
			Properties map[string]struct {
				Type        string   `json:"type"`
				Title       string   `json:"title"`
				Description string   `json:"description"`
				Enum        []string `json:"enum"`
				OneOf       []struct {
					Const string `json:"const"`
					Title string `json:"title"`
				} `json:"oneOf"`
			} `json:"properties"`
		} `json:"requestedSchema"`
		Options []struct {
			Kind     string `json:"kind"`
			OptionID string `json:"optionId"`
			Name     string `json:"name"`
		} `json:"options"`
		ToolCall struct {
			Title    string          `json:"title"`
			Kind     string          `json:"kind"`
			RawInput json.RawMessage `json:"rawInput"`
		} `json:"toolCall"`
	} `json:"params"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Result struct {
		ProtocolVersion   int `json:"protocolVersion"`
		AgentCapabilities struct {
			PromptCapabilities struct {
				Image bool `json:"image"`
			} `json:"promptCapabilities"`
		} `json:"agentCapabilities"`
		StopReason    string             `json:"stopReason"`
		SessionID     string             `json:"sessionId"`
		ConfigOptions []acp.ConfigOption `json:"configOptions"`
	} `json:"result"`
}

func (m *Manager) writeMCPLocation(k executor.Key, servers []acp.MCPServer) (string, error) {
	dir := m.path(k, "mcp")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	entries := map[string]any{}
	for _, s := range servers {
		args := s.Args
		if args == nil {
			args = []string{}
		}
		entries[s.Name] = map[string]any{
			"command": s.Command,
			"args":    args,
			"env":     s.EnvMap(),
		}
	}
	raw, err := json.Marshal(map[string]any{"mcpServers": entries})
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "mcp.json"), raw, 0600); err != nil {
		return "", err
	}
	return dir, nil
}

func (m *Manager) getACP(k executor.Key) *acpWorker {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.acpLive[k]
}

func (m *Manager) readACPState(k executor.Key) (executor.Session, []executor.Entry, bool) {
	if id, _, err := executor.ParseKey(string(k)); err != nil || id != executor.Junie {
		return executor.Session{}, nil, false
	}
	if aw := m.getACP(k); aw != nil {
		aw.mu.Lock()
		defer aw.mu.Unlock()
		return aw.record.Session, slices.Clone(aw.record.Entries), true
	}
	if m.get(k) != nil {
		return executor.Session{}, nil, false
	}
	raw, err := os.ReadFile(m.path(k, "acp.json"))
	if err != nil {
		return executor.Session{}, nil, false
	}
	var rec acpRecord
	if json.Unmarshal(raw, &rec) != nil || rec.Session.Key != k {
		return executor.Session{}, nil, false
	}
	s := rec.Session
	s.Lifecycle, s.Activity, s.NeedsHuman, s.PID = "stopped", "idle", executor.No, 0
	if s.NativeID == "" {
		s.Lifecycle = "dead"
	}
	return s, rec.Entries, true
}

func (m *Manager) launchACP(ctx context.Context, s executor.Session) (executor.Session, error) {
	if m.cli == "" {
		return executor.Session{}, fmt.Errorf("%w: junie not found in PATH", executor.ErrUnavailable)
	}
	opts := Options{}
	if m.Options != nil {
		opts = m.Options(executor.Role(s.Role))
	}
	if opts.Disabled {
		return executor.Session{}, fmt.Errorf("%w: Junie is disabled", executor.ErrUnavailable)
	}
	if !filepath.IsAbs(s.CWD) {
		return executor.Session{}, errors.New("junie needs an absolute working directory")
	}
	if err := os.MkdirAll(m.dir, 0700); err != nil {
		return executor.Session{}, err
	}
	if s.NativeID == "" {
		s.ModelID = cmp.Or(s.ModelID, opts.Model)
		s.Effort = cmp.Or(s.Effort, opts.Effort)
	}

	m.mu.Lock()
	if m.live[s.Key] != nil || m.acpLive[s.Key] != nil {
		m.mu.Unlock()
		return executor.Session{}, executor.ErrConflict
	}
	var prevEntries []executor.Entry
	var prevOps []string
	if raw, err := os.ReadFile(m.path(s.Key, "acp.json")); err == nil {
		var old acpRecord
		if json.Unmarshal(raw, &old) == nil {
			prevEntries = old.Entries
			prevOps = old.Operations
		}
	}
	var mcps []acp.MCPServer
	if m.MCPServers != nil {
		mcps = m.MCPServers(s.Key, executor.Role(s.Role))
	}
	aw := &acpWorker{
		record:     acpRecord{Session: s, Entries: prevEntries, Operations: prevOps},
		jsonPath:   m.path(s.Key, "json"),
		acpPath:    m.path(s.Key, "acp.json"),
		tracked:    map[string]*acp.TrackedTool{},
		outputs:    map[string]string{},
		pending:    map[string]acpPending{},
		mcpServers: mcps,
		readOnly:   m.ReadOnly != nil && m.ReadOnly(s.Key),
		done:       make(chan struct{}),
		notify: func() {
			if m.OnChange != nil {
				m.OnChange(s.Key)
			}
		},
	}
	m.acpLive[s.Key] = aw
	m.mu.Unlock()

	life, cancel := context.WithCancel(m.ctx)
	aw.cancel = cancel
	args := []string{"--skip-update-check", "--acp=true"}
	if executor.Role(s.Role) == executor.Helper && m.trustProject(opts.Trust, executor.Helper, s.NativeID != "", s.CWD) {
		args = append(args, "--trust-project")
	}
	cmd := exec.CommandContext(life, m.cli, args...)
	cmd.Dir = s.CWD
	cmd.Env = userenv.Environ()

	ready := false
	defer func() {
		if !ready {
			cancel()
			if cmd.Process != nil {
				_ = cmd.Wait()
			}
			m.releaseACP(aw)
		}
	}()

	var err error
	aw.input, err = cmd.StdinPipe()
	if err != nil {
		return executor.Session{}, err
	}
	outPipe, err := cmd.StdoutPipe()
	if err != nil {
		return executor.Session{}, err
	}
	aw.output = bufio.NewScanner(outPipe)
	aw.output.Buffer(nil, 16<<20)
	if err := cmd.Start(); err != nil {
		return executor.Session{}, err
	}

	initCtx, finish := context.WithTimeout(ctx, 30*time.Second)
	defer finish()
	stopInit := context.AfterFunc(initCtx, cancel)
	err = aw.initialize()
	if !stopInit() {
		return executor.Session{}, initCtx.Err()
	}
	if err != nil {
		return executor.Session{}, err
	}

	aw.record.Session.PID = cmd.Process.Pid
	aw.record.Session.Lifecycle = "live"
	aw.record.Session.Activity = "idle"
	aw.record.Session.NeedsHuman = executor.No
	aw.record.Session.ObservedAt = time.Now()
	aw.record.Session.Capabilities = executor.Capabilities{
		Chat:          true,
		SwitchView:    true,
		Send:          true,
		Queue:         true,
		Images:        aw.controls.Images,
		Models:        len(aw.controls.Models) > 0,
		Efforts:       len(aw.controls.Efforts) > 0,
		SlashCommands: true,
		ToolDiffs:     true,
		Interrupt:     true,
		Stop:          true,
		Resume:        true,
		History:       true,
	}
	if err := aw.save(); err != nil {
		return executor.Session{}, err
	}

	ready = true
	go m.runACP(aw, cmd)
	return aw.record.Session, nil
}

func (m *Manager) releaseACP(aw *acpWorker) {
	m.mu.Lock()
	if m.acpLive[aw.record.Session.Key] == aw {
		delete(m.acpLive, aw.record.Session.Key)
	}
	m.mu.Unlock()
	select {
	case <-aw.done:
	default:
		close(aw.done)
	}
}

func (aw *acpWorker) write(f rpcFrame) error {
	f.JSONRPC = "2.0"
	return json.NewEncoder(aw.input).Encode(f)
}

func (aw *acpWorker) call(method string, params any) (rpcPacket, error) {
	id := rand.Text()
	if err := aw.write(rpcFrame{ID: id, Method: method, Params: params}); err != nil {
		return rpcPacket{}, err
	}
	for aw.output.Scan() {
		var pkt rpcPacket
		if err := json.Unmarshal(aw.output.Bytes(), &pkt); err != nil {
			return pkt, err
		}
		if pkt.Method != "" {
			aw.applyUpdate(pkt)
			continue
		}
		if string(pkt.ID) != fmt.Sprintf("%q", id) {
			return pkt, errors.New("unexpected Junie ACP startup response")
		}
		if pkt.Error != nil {
			return pkt, fmt.Errorf("junie %s: %s (%d)", method, pkt.Error.Message, pkt.Error.Code)
		}
		return pkt, nil
	}
	return rpcPacket{}, errors.New("junie --acp=true exited during startup")
}

func (aw *acpWorker) initialize() error {
	pkt, err := aw.call("initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{"elicitation": map[string]any{"form": struct{}{}}},
	})
	if err != nil {
		return err
	}
	if pkt.Result.ProtocolVersion != 1 {
		return errors.New("unsupported Junie ACP protocol version")
	}
	aw.controls.Images = pkt.Result.AgentCapabilities.PromptCapabilities.Image
	aw.controls.ViewMode = "chat"
	aw.controls.CanSwitchView = true
	aw.controls.CanInterrupt = true
	aw.controls.CanSteer = true
	aw.controls.CanQueue = true

	s := &aw.record.Session
	mcps := make([]any, 0, len(aw.mcpServers))
	for _, srv := range aw.mcpServers {
		mcps = append(mcps, srv)
	}
	params := map[string]any{"cwd": s.CWD, "mcpServers": mcps}
	method := "session/new"
	prev := aw.record.Entries
	if s.NativeID != "" {
		method = "session/load"
		params["sessionId"] = s.NativeID
		aw.record.Entries = nil
	}
	pkt, err = aw.call(method, params)
	if err != nil {
		return err
	}
	if s.NativeID == "" {
		s.NativeID = pkt.Result.SessionID
		if s.NativeID == "" {
			return executor.ErrNotResumable
		}
	} else if len(aw.record.Entries) == 0 {
		aw.record.Entries = prev
	}

	models, curModel, efforts, curEffort, _ := acp.ParseConfigModels(pkt.Result.ConfigOptions)
	aw.controls.Models = models
	aw.controls.Efforts = efforts
	wantModel := s.ModelID
	if wantModel != "" && wantModel != curModel {
		if _, err := aw.call("session/set_config_option", map[string]string{
			"sessionId": s.NativeID,
			"configId":  "model",
			"value":     wantModel,
		}); err != nil {
			return err
		}
		curModel = wantModel
	}
	wantEffort := s.Effort
	if wantEffort != "" && wantEffort != curEffort {
		if _, err := aw.call("session/set_config_option", map[string]string{
			"sessionId": s.NativeID,
			"configId":  "effort",
			"value":     wantEffort,
		}); err != nil {
			return err
		}
		curEffort = wantEffort
	}
	s.ModelID = cmp.Or(curModel, wantModel, "junie-lite")
	s.Effort = cmp.Or(curEffort, wantEffort)
	aw.controls.Model = s.ModelID
	aw.controls.Effort = s.Effort
	label := s.ModelID
	for _, mod := range models {
		if mod.ModelID == s.ModelID {
			label = mod.Name
			break
		}
	}
	s.Model = &executor.Metric[string]{Value: label, Source: "ACP", ObservedAt: time.Now()}
	return nil
}

func (aw *acpWorker) save() error {
	rawACP, err := json.Marshal(aw.record)
	if err != nil {
		return err
	}
	if err := os.WriteFile(aw.acpPath+".tmp", rawACP, 0600); err != nil {
		return err
	}
	if err := os.Rename(aw.acpPath+".tmp", aw.acpPath); err != nil {
		return err
	}
	// Keep <uuid>.json present as well so m.list() discovers the session uniformly.
	rawSess, err := json.Marshal(aw.record.Session)
	if err != nil {
		return err
	}
	if err := os.WriteFile(aw.jsonPath+".tmp", rawSess, 0600); err != nil {
		return err
	}
	return os.Rename(aw.jsonPath+".tmp", aw.jsonPath)
}

func (m *Manager) runACP(aw *acpWorker, cmd *exec.Cmd) {
	var runErr error
	for aw.output.Scan() {
		line := bytes.Clone(aw.output.Bytes())
		aw.mu.Lock()
		runErr = aw.receive(line)
		notify := aw.notify
		aw.mu.Unlock()
		if notify != nil {
			notify()
		}
		if runErr != nil {
			break
		}
	}
	aw.cancel()
	_ = aw.input.Close()
	_ = cmd.Wait()
	aw.mu.Lock()
	if !aw.stopping && runErr != nil {
		now := time.Now()
		aw.record.Entries = append(aw.record.Entries, executor.Entry{ID: rand.Text(), Role: "error", Text: runErr.Error(), At: &now})
	}
	aw.stopping = true
	aw.turn = ""
	aw.record.Session.Lifecycle = "stopped"
	aw.record.Session.Activity = "idle"
	aw.record.Session.NeedsHuman = executor.No
	aw.record.Session.PID = 0
	clear(aw.pending)
	if aw.change != nil {
		aw.change.done <- executor.ErrUnavailable
		aw.change = nil
	}
	_ = aw.save()
	notify := aw.notify
	aw.mu.Unlock()
	m.releaseACP(aw)
	if notify != nil {
		notify()
	}
}

func (aw *acpWorker) applyUpdate(pkt rpcPacket) {
	if pkt.Method != "session/update" || pkt.Params.SessionID == "" {
		return
	}
	if aw.record.Session.NativeID != "" && pkt.Params.SessionID != aw.record.Session.NativeID {
		return
	}
	u := pkt.Params.Update
	now := time.Now()
	switch u.SessionUpdate {
	case "available_commands_update":
		aw.controls.Commands = u.AvailableCommands
	case "agent_thought_chunk":
		var c struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(u.Content, &c) != nil || c.Type != "text" || c.Text == "" || aw.turn == "" {
			return
		}
		aw.liveThought += c.Text
	case "user_message_chunk", "agent_message_chunk":
		var c struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(u.Content, &c) != nil || c.Type != "text" || c.Text == "" {
			return
		}
		if u.SessionUpdate == "agent_message_chunk" {
			aw.liveThought = ""
		}
		role := "assistant"
		if u.SessionUpdate == "user_message_chunk" {
			role = "user"
		}
		n := len(aw.record.Entries)
		if n > 0 && aw.record.Entries[n-1].Role == role {
			aw.record.Entries[n-1].Text += c.Text
			if role == "assistant" && aw.turn != "" {
				aw.record.Entries[n-1].Streaming = true
			}
			return
		}
		aw.record.Entries = append(aw.record.Entries, executor.Entry{
			ID:        rand.Text(),
			Role:      role,
			Text:      c.Text,
			Streaming: role == "assistant" && aw.turn != "",
			At:        &now,
		})
	case "tool_call", "tool_call_update":
		aw.liveThought = ""
		var contentSlice []json.RawMessage
		if len(u.Content) > 0 {
			if json.Unmarshal(u.Content, &contentSlice) != nil {
				contentSlice = []json.RawMessage{u.Content}
			}
		}
		idx, out := acp.ApplyToolUpdate(aw.record.Session.CWD, &aw.record.Entries, aw.tracked, acp.ToolUpdate{
			ToolCallID: u.ToolCallID,
			Kind:       u.Kind,
			Title:      u.Title,
			Status:     u.Status,
			RawInput:   u.RawInput,
			RawOutput:  u.RawOutput,
			Locations:  u.Locations,
			Content:    contentSlice,
		}, now)
		if out != "" && idx >= 0 && idx < len(aw.record.Entries) {
			aw.outputs[aw.record.Entries[idx].ID] = out
		}
	}
}

func (aw *acpWorker) receive(line []byte) error {
	var pkt rpcPacket
	if err := json.Unmarshal(line, &pkt); err != nil {
		return err
	}
	if pkt.Method != "" {
		if len(pkt.ID) > 0 {
			return aw.handleRequest(pkt)
		}
		aw.applyUpdate(pkt)
		return nil
	}
	if ch := aw.change; ch != nil && string(pkt.ID) == fmt.Sprintf("%q", ch.id) {
		aw.change = nil
		if pkt.Error != nil {
			ch.done <- fmt.Errorf("junie config change rejected: %s", pkt.Error.Message)
			return nil
		}
		if ch.model != "" {
			aw.record.Session.ModelID = ch.model
			aw.controls.Model = ch.model
			label := ch.model
			for _, mod := range aw.controls.Models {
				if mod.ModelID == ch.model {
					label = mod.Name
					break
				}
			}
			aw.record.Session.Model = &executor.Metric[string]{Value: label, Source: "ACP", ObservedAt: time.Now()}
		}
		if ch.effort != "" {
			aw.record.Session.Effort = ch.effort
			aw.controls.Effort = ch.effort
		}
		err := aw.save()
		ch.done <- err
		return err
	}
	if aw.turn == "" || string(pkt.ID) != fmt.Sprintf("%q", aw.turn) {
		return nil
	}
	for i := range aw.record.Entries {
		aw.record.Entries[i].Streaming = false
	}
	clear(aw.pending)
	aw.refreshWaiting()
	aw.liveThought = ""
	aw.turn = ""
	if aw.turnDone != nil {
		close(aw.turnDone)
		aw.turnDone = nil
	}
	aw.record.Session.Activity = "idle"
	now := time.Now()
	switch {
	case pkt.Error != nil:
		aw.record.Session.Activity = "error"
		aw.record.Entries = append(aw.record.Entries, executor.Entry{ID: rand.Text(), Role: "error", Text: fmt.Sprintf("Junie could not complete the turn (ACP error %d).", pkt.Error.Code), At: &now})
	case pkt.Result.StopReason == "cancelled":
		aw.record.Entries = append(aw.record.Entries, executor.Entry{ID: rand.Text(), Role: "cancelled", Text: "", At: &now})
	}
	return aw.save()
}

func (aw *acpWorker) refreshWaiting() {
	if len(aw.pending) > 0 {
		aw.record.Session.NeedsHuman = executor.Yes
		aw.record.Session.Reason = "Junie"
	} else {
		aw.record.Session.NeedsHuman = executor.No
		aw.record.Session.Reason = ""
	}
}

func (aw *acpWorker) handleRequest(pkt rpcPacket) error {
	p := pkt.Params
	refuse := func() error {
		return aw.write(rpcFrame{ID: pkt.ID, Error: map[string]any{"code": -32601, "message": "Unsupported request"}})
	}
	if p.SessionID != aw.record.Session.NativeID || aw.turn == "" {
		return refuse()
	}
	req := acpPending{
		id:      pkt.ID,
		view:    executor.PendingRequest{Token: rand.Text(), Method: pkt.Method, CWD: aw.record.Session.CWD},
		choices: map[string]map[string]string{},
		grants:  map[string]string{},
	}
	switch pkt.Method {
	case "session/request_permission":
		if aw.readOnly && acp.IsMutatingPermission(p.ToolCall.Kind, p.ToolCall.Title) {
			for _, o := range p.Options {
				if o.Kind == "reject_once" {
					return aw.write(rpcFrame{ID: pkt.ID, Result: map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": o.OptionID}}})
				}
			}
			return aw.write(rpcFrame{ID: pkt.ID, Result: map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}})
		}
		req.view.Kind = "command"
		if p.ToolCall.Kind == "edit" {
			req.view.Kind = "fileChange"
		}
		req.view.Command = p.ToolCall.Title
		req.view.Reason = executor.RedactSecrets(string(p.ToolCall.RawInput))
		for _, o := range p.Options {
			if o.Kind == "allow_once" {
				req.grants["accept"] = o.OptionID
			}
			if o.Kind == "reject_once" {
				req.grants["decline"] = o.OptionID
			}
		}
	case "elicitation/create":
		props := p.RequestedSchema.Properties
		if (p.Mode != "" && p.Mode != "form") || len(props) == 0 {
			return refuse()
		}
		if trust, ok := props["trustProject"]; ok && len(props) == 1 && trust.Type == "boolean" {
			// This is a session permission, not a string question. Never
			// infer consent from the schema default or from a previous turn.
			req.view.Kind = "projectTrust"
			req.view.Command = p.Message
			break
		}
		req.view.Kind = "userInput"
		for _, id := range slices.Sorted(maps.Keys(props)) {
			v := props[id]
			if v.Type != "string" {
				return refuse()
			}
			q := executor.Question{ID: id, Header: p.Message, Question: cmp.Or(v.Title, v.Description, id)}
			choices := map[string]string{}
			for _, o := range v.OneOf {
				title := cmp.Or(o.Title, o.Const)
				choices[title] = o.Const
				q.Options = append(q.Options, title)
			}
			for _, s := range v.Enum {
				choices[s] = s
				q.Options = append(q.Options, s)
			}
			req.choices[id] = choices
			req.view.Questions = append(req.view.Questions, q)
		}
	default:
		return refuse()
	}
	aw.pending[req.view.Token] = req
	aw.refreshWaiting()
	return aw.save()
}

func validateJunieImages(pics []executor.ChatImage) error {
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

func (m *Manager) sendACP(aw *acpWorker, msg executor.Message, images []executor.ChatImage, mentions []string, chat bool) (executor.Receipt, error) {
	r := executor.Receipt{OperationID: msg.OperationID, State: executor.Failed}
	if err := validateJunieImages(images); err != nil {
		return r, err
	}
	aw.mu.Lock()
	if aw.stopping || aw.change != nil || len(aw.pending) > 0 || aw.turn != "" || (msg.OperationID != "" && slices.Contains(aw.record.Operations, msg.OperationID)) {
		aw.mu.Unlock()
		return r, executor.ErrConflict
	}
	if len(images) > 0 && !aw.controls.Images {
		aw.mu.Unlock()
		return r, executor.ErrUnsupported
	}
	if strings.TrimSpace(msg.Text) == "" && len(images) == 0 {
		aw.mu.Unlock()
		return r, executor.ErrUnsupported
	}
	blocks := make([]any, 0, 1+len(images))
	if msg.Text != "" {
		blocks = append(blocks, map[string]string{"type": "text", "text": msg.Text})
	}
	for _, pic := range images {
		blocks = append(blocks, map[string]string{
			"type":     "image",
			"mimeType": pic.MIME,
			"data":     base64.StdEncoding.EncodeToString(pic.Data),
		})
	}
	op := cmp.Or(msg.OperationID, rand.Text())
	aw.record.Operations = append(aw.record.Operations, op)
	aw.turn = rand.Text()
	aw.turnDone = make(chan struct{})
	aw.record.Session.Activity = "working"
	now := time.Now()
	clear(aw.tracked)
	entryID := rand.Text()
	if chat && msg.OperationID != "" {
		entryID = msg.OperationID
	}
	aw.record.Entries = append(aw.record.Entries, executor.Entry{
		ID:         entryID,
		Role:       "user",
		Text:       msg.Text,
		ImageCount: len(images),
		Mentions:   slices.Clone(mentions),
		At:         &now,
	})
	aw.controls.Started = now.UnixMilli()
	if err := aw.save(); err != nil {
		aw.cancel()
		aw.mu.Unlock()
		return r, err
	}
	err := aw.write(rpcFrame{
		ID:     aw.turn,
		Method: "session/prompt",
		Params: map[string]any{"sessionId": aw.record.Session.NativeID, "prompt": blocks},
	})
	notify := aw.notify
	aw.mu.Unlock()
	if notify != nil {
		notify()
	}
	if err != nil {
		aw.cancel()
		r.State = executor.DeliveryUnknown
		return r, errors.Join(executor.ErrDeliveryUnknown, err)
	}
	r.State = executor.Accepted
	return r, nil
}

func (m *Manager) stopACP(ctx context.Context, aw *acpWorker) error {
	aw.mu.Lock()
	aw.stopping = true
	aw.cancel()
	_ = aw.input.Close()
	aw.mu.Unlock()
	select {
	case <-aw.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *Manager) HistoryPage(_ context.Context, k executor.Key, cursor string) (executor.HistoryPage, error) {
	if cursor != "" {
		return executor.HistoryPage{}, executor.ErrUnsupported
	}
	if aw := m.getACP(k); aw != nil {
		aw.mu.Lock()
		defer aw.mu.Unlock()
		c := aw.controls
		c.Model = aw.record.Session.ModelID
		c.Effort = aw.record.Session.Effort
		c.ViewMode = "chat"
		c.CanSwitchView = aw.record.Session.NativeID != ""
		c.Working = aw.turn != ""
		c.Changing = aw.change != nil
		meta := &executor.SessionMeta{
			NativeID:  aw.record.Session.NativeID,
			CWD:       aw.record.Session.CWD,
			GitBranch: executor.ReadGitBranch(aw.record.Session.CWD),
		}
		if aw.readOnly {
			meta.Sandbox = "read-only"
		}
		for _, srv := range aw.mcpServers {
			if srv.Name != "" {
				meta.MCPServers = append(meta.MCPServers, executor.MCPServerInfo{Name: srv.Name, Status: "connected"})
			}
		}
		c.Session = meta
		entries := slices.Clone(aw.record.Entries)
		if aw.turn != "" && aw.liveThought != "" {
			entries = append(entries, executor.Entry{
				ID:        fmt.Sprintf("thought:%s:%d", aw.turn, len(entries)),
				Role:      "thinking",
				Text:      executor.RedactSecrets(aw.liveThought),
				Streaming: true,
			})
		}
		return executor.HistoryPage{Controls: &c, Entries: entries}, nil
	}
	s, rows, err := m.read(k)
	if err != nil {
		return executor.HistoryPage{}, err
	}
	viewMode := "terminal"
	if m.get(k) == nil && m.ChatMode != nil && m.ChatMode() {
		viewMode = "chat"
	}
	ctrl := executor.ChatControls{
		Model:         s.ModelID,
		Effort:        s.Effort,
		ViewMode:      viewMode,
		CanSwitchView: s.NativeID != "",
	}
	return executor.HistoryPage{Controls: &ctrl, Entries: rows}, nil
}

func (m *Manager) Chat(ctx context.Context, k executor.Key, q executor.ChatAction) error {
	if q.Interrupt {
		return m.Interrupt(ctx, k)
	}
	aw := m.getACP(k)
	if aw == nil {
		if q.Model != "" || q.Effort != "" || len(q.Images) > 0 {
			return executor.ErrUnsupported
		}
		_, err := m.send(ctx, k, executor.Message{OperationID: rand.Text(), Text: q.Text})
		return err
	}
	if q.Model != "" || q.Effort != "" {
		if q.Text != "" || len(q.Images) > 0 {
			return executor.ErrConflict
		}
		return m.setACPConfig(ctx, aw, q.Model, q.Effort)
	}
	op := rand.Text()
	if q.ClientID != "" {
		op = "chat:" + strings.ToLower(q.ClientID)
	}
	if q.Mode == "steer" {
		aw.mu.Lock()
		waitCh := aw.turnDone
		if !aw.stopping && aw.turn != "" {
			_ = aw.write(rpcFrame{Method: "session/cancel", Params: map[string]string{"sessionId": aw.record.Session.NativeID}})
			clear(aw.pending)
			aw.refreshWaiting()
		} else {
			waitCh = nil
		}
		aw.mu.Unlock()
		if waitCh != nil {
			select {
			case <-waitCh:
			case <-ctx.Done():
			case <-time.After(3 * time.Second):
			}
		}
	}
	_, err := m.sendACP(aw, executor.Message{OperationID: op, Text: q.Text}, q.Images, q.Mentions, true)
	return err
}

func (m *Manager) setACPConfig(ctx context.Context, aw *acpWorker, model, effort string) error {
	aw.mu.Lock()
	if aw.stopping || aw.turn != "" || aw.change != nil || len(aw.pending) > 0 {
		aw.mu.Unlock()
		return executor.ErrConflict
	}
	configID, val := "model", model
	if model == "" {
		configID, val = "effort", effort
	}
	ch := &acpChange{id: rand.Text(), model: model, effort: effort, done: make(chan error, 1)}
	aw.change = ch
	err := aw.write(rpcFrame{
		ID:     ch.id,
		Method: "session/set_config_option",
		Params: map[string]string{"sessionId": aw.record.Session.NativeID, "configId": configID, "value": val},
	})
	if err != nil {
		aw.change = nil
		aw.cancel()
		aw.mu.Unlock()
		return executor.ErrDeliveryUnknown
	}
	aw.mu.Unlock()
	select {
	case err := <-ch.done:
		return err
	case <-aw.done:
		return executor.ErrUnavailable
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(15 * time.Second):
		return executor.ErrDeliveryUnknown
	}
}

func (m *Manager) Interrupt(_ context.Context, k executor.Key) error {
	aw := m.getACP(k)
	if aw == nil {
		return executor.ErrUnsupported
	}
	aw.mu.Lock()
	defer aw.mu.Unlock()
	if aw.turn == "" || aw.stopping {
		return executor.ErrConflict
	}
	return aw.write(rpcFrame{Method: "session/cancel", Params: map[string]string{"sessionId": aw.record.Session.NativeID}})
}

func (m *Manager) Requests(_ context.Context, k executor.Key) ([]executor.PendingRequest, error) {
	aw := m.getACP(k)
	if aw == nil {
		return []executor.PendingRequest{}, nil
	}
	aw.mu.Lock()
	defer aw.mu.Unlock()
	out := make([]executor.PendingRequest, 0, len(aw.pending))
	for _, r := range aw.pending {
		out = append(out, r.view)
	}
	slices.SortFunc(out, func(a, b executor.PendingRequest) int { return strings.Compare(a.Token, b.Token) })
	return out, nil
}

func (m *Manager) Respond(_ context.Context, k executor.Key, a executor.Answer) error {
	aw := m.getACP(k)
	if aw == nil {
		return executor.ErrConflict
	}
	aw.mu.Lock()
	defer aw.mu.Unlock()
	req, ok := aw.pending[a.Token]
	if !ok || aw.stopping {
		return executor.ErrConflict
	}
	var res any
	if req.view.Kind == "projectTrust" {
		switch a.Decision {
		case "accept", "decline":
			res = map[string]any{"action": "accept", "content": map[string]bool{"trustProject": a.Decision == "accept"}}
		case "cancel":
			res = map[string]string{"action": "cancel"}
		default:
			return executor.ErrConflict
		}
	} else if req.view.Kind != "userInput" {
		outcome := map[string]string{"outcome": "cancelled"}
		if id := req.grants[a.Decision]; id != "" {
			outcome = map[string]string{"outcome": "selected", "optionId": id}
		} else if a.Decision != "cancel" && a.Decision != "decline" {
			return executor.ErrConflict
		}
		res = map[string]any{"outcome": outcome}
	} else if a.Decision == "cancel" {
		res = map[string]string{"action": "cancel"}
	} else {
		vals := map[string]string{}
		for _, q := range req.view.Questions {
			v := a.Answers[q.ID]
			if len(v) != 1 || strings.TrimSpace(v[0]) == "" {
				return executor.ErrConflict
			}
			if raw, has := req.choices[q.ID][v[0]]; has {
				vals[q.ID] = raw
			} else {
				vals[q.ID] = v[0]
			}
		}
		res = map[string]any{"action": "accept", "content": vals}
	}
	delete(aw.pending, a.Token)
	aw.refreshWaiting()
	_ = aw.save()
	return aw.write(rpcFrame{ID: req.id, Result: res})
}

func (m *Manager) ViewMode(k executor.Key) string {
	if m.getACP(k) != nil {
		return "chat"
	}
	if m.get(k) != nil {
		return "terminal"
	}
	return ""
}

func (m *Manager) ToolOutput(_ context.Context, k executor.Key, itemID string) (string, error) {
	aw := m.getACP(k)
	if aw == nil {
		return "", executor.ErrUnavailable
	}
	aw.mu.Lock()
	defer aw.mu.Unlock()
	out, ok := aw.outputs[itemID]
	if !ok {
		return "", executor.ErrUnsupported
	}
	return out, nil
}

// SwitchView transitions a Junie session between ACP chat mode (--acp=true) and
// interactive PTY mode (--resume --session-id) while keeping the same junie:<uuid> key.
func (m *Manager) SwitchView(ctx context.Context, k executor.Key, mode string, interrupt bool) error {
	if mode != "chat" && mode != "terminal" {
		return executor.ErrUnsupported
	}
	if cur := m.ViewMode(k); cur == mode {
		return nil
	}
	s, _, err := m.read(k)
	if err != nil || s.NativeID == "" {
		return executor.ErrNotResumable
	}
	if s.Activity == "working" && !interrupt {
		return executor.ErrConflict
	}
	if interrupt && m.getACP(k) != nil {
		_ = m.Interrupt(ctx, k)
	}
	if err := m.stop(ctx, k); err != nil {
		return err
	}
	s.Lifecycle = "stopped"
	if mode == "chat" {
		_, err = m.launchACP(ctx, s)
	} else {
		_, err = m.launch(ctx, s)
	}
	if err == nil && m.OnChange != nil {
		m.OnChange(k)
	}
	return err
}
